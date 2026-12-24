// Package resume is "Resume a pending run": it continues a run you saved
// before its patch (the save answer), in the run's own folder,
// context and ConfigMap (or workload). The run starts again at step 4 with
// the work it saved, and every check, the dry run and the apply question run
// again.
package resume

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/felipeatsix/dexter/internal/editkey"
	"github.com/felipeatsix/dexter/internal/editor"
	"github.com/felipeatsix/dexter/internal/jobremoval"
	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/objects"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/promcfg"
	"github.com/felipeatsix/dexter/internal/restore"
	"github.com/felipeatsix/dexter/internal/targetremoval"
	"github.com/felipeatsix/dexter/internal/workload"
)

// Prepared is everything needed to start the pipeline for a resume.
type Prepared struct {
	Kube    *kube.Client    // pinned to the run's context
	RawYAML []byte          // the live object, unchanged since the run started
	CM      *kube.ConfigMap // the live ConfigMap; nil for a workload
	Change  pipeline.Change
}

// CannotResume means the run cannot continue, for good: its ConfigMap (or
// container's resources) changed since it started, or what it needs is gone. The run can only be
// aborted, and a new run started.
type CannotResume struct{ Reason string }

func (e *CannotResume) Error() string { return e.Reason }

// Prepare fetches the run's ConfigMap from the run's context, checks it is
// unchanged since the run started, and rebuilds the run's change. editor is
// the editor command for an edit run.
func Prepare(ctx context.Context, run pipeline.RunMeta, ed editor.Editor, newClient func(ctx context.Context, kubeContext string) (*kube.Client, error)) (*Prepared, error) {
	if run.Status != pipeline.StatusPending {
		return nil, fmt.Errorf("run %s is not pending", run.Name())
	}
	change, err := changeOf(run, ed)
	if err != nil {
		return nil, err
	}
	k, err := newClient(ctx, run.Context)
	if err != nil {
		return nil, err
	}
	if run.Resource != "" {
		raw, err := unchangedObject(ctx, k, run)
		if err != nil {
			return nil, err
		}
		return &Prepared{Kube: k, RawYAML: raw, Change: change}, nil
	}
	if run.Workload != "" {
		raw, err := unchangedWorkload(ctx, k, run)
		if err != nil {
			return nil, err
		}
		return &Prepared{Kube: k, RawYAML: raw, Change: change}, nil
	}
	raw, err := k.GetConfigMapYAML(ctx, run.Namespace, run.ConfigMap)
	if err != nil {
		return nil, err
	}
	cm, err := kube.ParseConfigMap(raw)
	if err != nil {
		return nil, err
	}
	if rv := cm.Metadata.ResourceVersion; rv != run.ResourceVersionBefore {
		return nil, &CannotResume{Reason: fmt.Sprintf(
			"%s/%s changed in context %s since run %s started (resourceVersion %s, now %s): its backup and change were made against older content",
			run.Namespace, run.ConfigMap, run.Context, run.Name(), run.ResourceVersionBefore, rv)}
	}
	if _, ok := cm.Data[run.Key]; !ok {
		return nil, &CannotResume{Reason: fmt.Sprintf("data key %q is missing from %s/%s", run.Key, run.Namespace, run.ConfigMap)}
	}
	return &Prepared{Kube: k, RawYAML: raw, CM: cm, Change: change}, nil
}

// unchangedWorkload fetches the run's workload and checks that its
// container's resources are those the run started from. Its resourceVersion
// is not compared: a workload's status changes it all the time.
func unchangedWorkload(ctx context.Context, k *kube.Client, run pipeline.RunMeta) ([]byte, error) {
	raw, err := k.GetYAML(ctx, run.Namespace, run.Workload)
	if err != nil {
		return nil, err
	}
	obj, err := workload.Parse(raw)
	if err != nil {
		return nil, err
	}
	c, ok := obj.Container(run.Container)
	if !ok {
		return nil, &CannotResume{Reason: fmt.Sprintf("container %q is missing from %s/%s", run.Container, run.Namespace, run.Workload)}
	}
	before, err := readFile(run, run.BeforeFile)
	if err != nil {
		return nil, err
	}
	if before == nil {
		return nil, &CannotResume{Reason: fmt.Sprintf("run %s has no %s", run.Name(), run.BeforeFile)}
	}
	if run.Feature == "edit-resources" {
		*before = workload.FromResourcesText(*before)
	}
	// Only the run's sections are compared: a change to another one (a CI
	// image deploy during a resources edit) does not block the resume.
	sections := run.ContainerSections()
	if live := c.Text(sections); !workload.Same(live, *before) {
		return nil, &CannotResume{Reason: fmt.Sprintf(
			"%s in %s/%s changed in context %s since run %s started (now: %s): its change was made against older values",
			pipeline.SectionsOf(sections, run.Container), run.Namespace, run.Workload, run.Context, run.Name(), workload.Summary(live))}
	}
	return raw, nil
}

// unchangedObject fetches the run's object and checks that its spec, labels
// and annotations are those the run started from. The whole text is compared,
// not only the paths the run changes: the saved edit was written against
// that text, so applying it to a text changed elsewhere would undo the other
// change. Status is not part of it, so pods and controllers do not block it.
func unchangedObject(ctx context.Context, k *kube.Client, run pipeline.RunMeta) ([]byte, error) {
	kind, name, ok := objects.KindOf(run.Resource)
	if !ok {
		return nil, &CannotResume{Reason: fmt.Sprintf("%s is not a kind the generic edit allows any more", run.Resource)}
	}
	raw, err := k.GetYAML(ctx, run.Namespace, kind.KubectlRef(name))
	if err != nil {
		return nil, err
	}
	live, err := objects.Extract(raw)
	if err != nil {
		return nil, err
	}
	before, err := readFile(run, run.BeforeFile)
	if err != nil {
		return nil, err
	}
	if before == nil {
		return nil, &CannotResume{Reason: fmt.Sprintf("run %s has no %s", run.Name(), run.BeforeFile)}
	}
	if !objects.Same(live, *before) {
		return nil, &CannotResume{Reason: fmt.Sprintf(
			"%s/%s changed in context %s since run %s started (%s): its edit was made against an older version",
			run.Namespace, run.Resource, run.Context, run.Name(), strings.Join(objects.ChangedPaths(*before, live), ", "))}
	}
	return raw, nil
}

// changeOf rebuilds the change a run was making.
func changeOf(run pipeline.RunMeta, ed editor.Editor) (pipeline.Change, error) {
	switch run.Feature {
	case "edit", "edit-resources", "edit-container", "edit-object":
		c := editkey.New(run.Key, ed)
		wrap := func(s *string) *string { return s }
		switch run.Feature {
		case "edit-resources":
			// "edit resources" became "edit a container": its files hold
			// only the resources, and its draft has the old name.
			c = editkey.Container(run.Container, []string{"resources"}, ed)
			c.ID, c.Key = run.Feature, run.Container+".resources.yaml"
			wrap = func(s *string) *string {
				w := workload.FromResourcesText(*s)
				return &w
			}
		case "edit-container":
			c = editkey.Container(run.Container, run.ContainerSections(), ed)
		case "edit-object":
			c = editkey.Object(run.Resource, ed)
		}
		// An edit that had validated is reused; one stopped in the editor
		// is reopened.
		if s, err := readFile(run, run.AfterFile); err != nil {
			return nil, err
		} else if s != nil {
			c.Saved = wrap(s)
		} else {
			// The draft's name depends on what the key holds (see
			// editkey.EditFile): the first that exists.
			for _, name := range editkey.EditFiles(c.Key) {
				s, err := readFile(run, name)
				if err != nil {
					return nil, err
				}
				if s != nil {
					c.Draft = wrap(s)
					break
				}
			}
		}
		return c, nil
	case "remove-jobs":
		var jobs []string
		if err := selection(run, &jobs); err != nil {
			return nil, err
		}
		return jobremoval.New(jobs), nil
	case "remove-targets":
		var targets []promcfg.JobTarget
		if err := selection(run, &targets); err != nil {
			return nil, err
		}
		return targetremoval.New(targets), nil
	case "restore":
		from, err := pipeline.ReadRun(filepath.Join(filepath.Dir(run.Dir), run.RestoredFrom))
		if err != nil {
			return nil, &CannotResume{Reason: fmt.Sprintf("run %s restores run %s, which can no longer be read: %v", run.Name(), run.RestoredFrom, err)}
		}
		c, err := restore.New(from)
		if err != nil {
			return nil, &CannotResume{Reason: fmt.Sprintf("run %s restores run %s: %v", run.Name(), run.RestoredFrom, err)}
		}
		return c, nil
	}
	return nil, &CannotResume{Reason: fmt.Sprintf("run %s is a %q run, which dexter cannot resume", run.Name(), run.Feature)}
}

func selection(run pipeline.RunMeta, v any) error {
	if len(run.Selection) == 0 {
		return &CannotResume{Reason: fmt.Sprintf("run %s has no saved selection in %s", run.Name(), pipeline.MetaFile)}
	}
	if err := json.Unmarshal(run.Selection, v); err != nil {
		return &CannotResume{Reason: fmt.Sprintf("run %s: cannot read its saved selection: %v", run.Name(), err)}
	}
	return nil
}

// readFile reads a file of the run folder; nil if it does not exist.
func readFile(run pipeline.RunMeta, name string) (*string, error) {
	if name == "" {
		return nil, nil
	}
	b, err := os.ReadFile(filepath.Join(run.Dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	s := string(b)
	return &s, nil
}
