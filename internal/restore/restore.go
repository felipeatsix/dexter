// Package restore is the "rollback a previous run" change: it puts back the
// content a run replaced, in the context and ConfigMap (or workload) that run
// changed.
package restore

import (
	"context"
	"fmt"

	"github.com/felipeatsix/dexter/internal/content"
	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/objects"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/promcfg"
	"github.com/felipeatsix/dexter/internal/ui"
	"github.com/felipeatsix/dexter/internal/workload"
)

// Change restores a run's original content.
type Change struct {
	Run     pipeline.RunMeta
	content string // the content before Run
	applied string // the content Run applied; "" if unknown
}

var _ pipeline.Change = (*Change)(nil)

// Prepared is everything needed to start the pipeline for a restore.
type Prepared struct {
	Kube    *kube.Client    // pinned to the run's context
	RawYAML []byte          // the live object
	CM      *kube.ConfigMap // the live ConfigMap; nil for a workload
	Change  *Change
}

// New returns the change that restores what run replaced. The run must be
// applied and still have its rollback patch.
func New(run pipeline.RunMeta) (*Change, error) {
	if !run.Restorable() {
		return nil, fmt.Errorf("run %s was not applied or has no rollback patch", run.Name())
	}
	text, err := pipeline.RollbackContent(run)
	if err != nil {
		return nil, fmt.Errorf("reading the rollback patch of %s: %w", run.Name(), err)
	}
	applied, _ := pipeline.AppliedContent(run)
	if run.Feature == "edit-resources" {
		// "edit resources" became "edit a container": its files hold only
		// the resources.
		text = workload.FromResourcesText(text)
		if applied != "" {
			applied = workload.FromResourcesText(applied)
		}
	}
	return &Change{Run: run, content: text, applied: applied}, nil
}

// Prepare reads the run's rollback content and fetches the live ConfigMap,
// or workload, from the run's context.
func Prepare(ctx context.Context, run pipeline.RunMeta, newClient func(ctx context.Context, kubeContext string) (*kube.Client, error)) (*Prepared, error) {
	change, err := New(run)
	if err != nil {
		return nil, err
	}
	k, err := newClient(ctx, run.Context)
	if err != nil {
		return nil, err
	}
	if ref := kubectlRef(run); ref != "" {
		raw, err := k.GetYAML(ctx, run.Namespace, ref)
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
	return &Prepared{Kube: k, RawYAML: raw, CM: cm, Change: change}, nil
}

// kubectlRef is the object a workload or generic-edit run changed, as kubectl
// names it; "" for a ConfigMap run.
func kubectlRef(run pipeline.RunMeta) string {
	if run.Workload != "" {
		return run.Workload
	}
	if k, name, ok := objects.KindOf(run.Resource); ok {
		return k.KubectlRef(name)
	}
	return run.Resource
}

func (c *Change) Feature() string { return "restore" }
func (c *Change) Title() string {
	return "Roll back " + c.Run.Field() + " to before run " + c.Run.Name()
}

func (c *Change) Items() []string {
	return []string{"roll back " + c.Run.Field() + " to before run " + c.Run.Name()}
}

func (c *Change) Apply(_ context.Context, env *pipeline.Env, live string) (string, error) {
	p := env.P
	p.Info("run %s (%s) changed:", c.Run.Name(), c.Run.Feature)
	for _, it := range c.Run.Items {
		p.Indented(it)
	}
	if env.Kind == content.Prometheus {
		from, err1 := promcfg.Fingerprint(live)
		to, err2 := promcfg.Fingerprint(c.content)
		if err1 == nil && err2 == nil {
			if diff := promcfg.FingerprintDiff(from, to); len(diff) > 0 {
				p.Info("rolling back brings back (+) and takes away (−):")
				for _, d := range diff {
					p.Change(d)
				}
			} else {
				p.Info("jobs and static targets are the same; other settings differ (see the diff)")
			}
		}
	}
	// The exact original bytes, including any whitespace, as a rollback should.
	return c.content, nil
}

func (c *Change) Check(env *pipeline.Env, live, restored string) bool {
	p := env.P
	switch {
	case c.applied == "":
		p.Warn("cannot tell whether %s changed after that run (its applied content is missing)", c.Run.Field())
	case live == c.applied || (env.Same != nil && env.Same(live, c.applied)):
		p.OK("%s is unchanged since that run: rolling back undoes exactly that run", c.Run.Field())
	default:
		p.Warn("%s changed after that run: rolling back also undoes those later changes (see the diff)", c.Run.Field())
	}
	return true
}

func (c *Change) Summarize(p *ui.Printer) {
	p.Info("roll back %s to before run %s", c.Run.Field(), c.Run.Name())
	if c.Run.Resource != "" {
		p.Info("this puts the spec back, not its side effects (a new load balancer address, jobs already run)")
	}
}
