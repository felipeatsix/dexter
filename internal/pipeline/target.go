package pipeline

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/felipeatsix/dexter/internal/content"
	"gopkg.in/yaml.v3"

	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/objects"
	"github.com/felipeatsix/dexter/internal/workload"
)

// target is the object a run changes, and the text in it that the run's
// change edits: a data key of a ConfigMap, the resources of one container of
// a workload, or the spec, labels and annotations of an object.
type target interface {
	// ref names the object as kubectl does: configmap/settings, deployment/api.
	ref() string
	// kindName is the object's kind in messages: configmap, deployment...
	kindName() string
	// fieldLabel and fieldValue describe the edited text in the workspace
	// step: "data key" and its name, or "container" and its name.
	fieldLabel() string
	fieldValue() string
	// what names the edited text in sentences.
	what() string
	// fileName is the edited text as a file name: before.<fileName>.
	fileName() string
	// filePrefix starts the names of the object's files: <prefix>-backup.yaml.
	filePrefix() string
	// resourceVersion is the object's, as read when the change was chosen.
	resourceVersion() string
	// read parses the object, as fetched, and returns the edited text.
	read(raw []byte) (object, error)
	// patch returns the patch that sets the edited text to text, built on the
	// object read when the change was chosen. With guarded it fails on the
	// server if what it changes changed since.
	patch(text string, guarded bool) ([]byte, error)
	// rollbackPatch returns the unguarded patch that puts orig back once
	// updated is live.
	rollbackPatch(orig, updated string) ([]byte, error)
	patchType() string
	// changes lists what differs between two texts, one line each; nil when
	// the diff says it best.
	changes(before, after string) []string
	// defaulted reports whether the API server adds defaults to the text, so
	// the dry run's result, not the edit, is what the live object will hold.
	defaulted() bool
	// kind forces what the text holds; nil means detect it.
	kind() *content.Kind
	// same reports whether two texts mean the same to the API server.
	same(a, b string) bool
	summary(k content.Kind, text string) string
	// validate checks the text beyond its kind's own validation.
	validate(text string) []content.Check
	// conflict reports whether a patch error means the object changed after
	// dexter read it.
	conflict(err error) bool
}

// object is one read of the target's object.
type object struct {
	text      string
	managedBy []string
	info      [][2]string // shown after the backup, like the data keys
}

func newTarget(o Options) (target, error) {
	if o.Resource != "" {
		k, name, ok := objects.KindOf(o.Resource)
		if !ok {
			return nil, fmt.Errorf("%s is not a kind the generic edit allows", o.Resource)
		}
		base, err := objects.Extract(o.RawYAML)
		if err != nil {
			return nil, err
		}
		return &objectTarget{kind_: k, name: name, base: base, rv: resourceVersionOf(o.RawYAML)}, nil
	}
	if o.Workload == "" {
		if o.CM == nil {
			return nil, errors.New("no configmap to change")
		}
		return &configMapTarget{name: o.ConfigMap, key: o.Key, cm: o.CM}, nil
	}
	obj, err := workload.Parse(o.RawYAML)
	if err != nil {
		return nil, err
	}
	c, ok := obj.Container(o.Container)
	if !ok {
		return nil, fmt.Errorf("%s has no container %q", o.Workload, o.Container)
	}
	sections := o.Sections
	if len(sections) == 0 {
		return nil, fmt.Errorf("no section of container %s to edit", o.Container)
	}
	return &workloadTarget{ref_: o.Workload, obj: obj, c: c, sections: sections}, nil
}

// ---- a data key of a ConfigMap ----

type configMapTarget struct {
	name, key string
	cm        *kube.ConfigMap
}

func (t *configMapTarget) ref() string             { return "configmap/" + t.name }
func (t *configMapTarget) kindName() string        { return "configmap" }
func (t *configMapTarget) fieldLabel() string      { return "data key" }
func (t *configMapTarget) fieldValue() string      { return t.key }
func (t *configMapTarget) what() string            { return fmt.Sprintf("%q", t.key) }
func (t *configMapTarget) fileName() string        { return t.key }
func (t *configMapTarget) filePrefix() string      { return "cm" }
func (t *configMapTarget) resourceVersion() string { return t.cm.Metadata.ResourceVersion }
func (t *configMapTarget) patchType() string       { return "merge" }
func (t *configMapTarget) kind() *content.Kind     { return nil }
func (t *configMapTarget) same(a, b string) bool   { return a == b }

func (t *configMapTarget) summary(k content.Kind, text string) string { return k.Summary(text) }

func (t *configMapTarget) validate(string) []content.Check { return nil }

func (t *configMapTarget) rollbackPatch(orig, _ string) ([]byte, error) { return t.patch(orig, false) }
func (t *configMapTarget) changes(_, _ string) []string                 { return nil }
func (t *configMapTarget) defaulted() bool                              { return false }

func (t *configMapTarget) read(raw []byte) (object, error) {
	cm, err := kube.ParseConfigMap(raw)
	if err != nil {
		return object{}, err
	}
	text, ok := cm.Data[t.key]
	if !ok {
		return object{}, fmt.Errorf("data key %q is missing", t.key)
	}
	return object{text: text, managedBy: cm.ManagedBy(), info: [][2]string{{"data keys", strings.Join(cm.DataKeys(), ", ")}}}, nil
}

func (t *configMapTarget) patch(text string, guarded bool) ([]byte, error) {
	patch := map[string]any{"data": map[string]string{t.key: text}}
	if guarded {
		// A resourceVersion in a merge patch makes it conditional: the API
		// server rejects it with a conflict if the ConfigMap changed since we
		// read it, instead of overwriting someone else's change.
		patch["metadata"] = map[string]string{"resourceVersion": t.resourceVersion()}
	}
	return json.MarshalIndent(patch, "", "  ")
}

func (t *configMapTarget) conflict(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "conflict") || strings.Contains(msg, "modified")
}

// ---- the resources of a container of a workload ----

type workloadTarget struct {
	ref_ string
	obj  *workload.Object
	c    workload.Container // as read when the change was chosen
	// sections are the ones the run edits: image, env, envFrom, resources.
	sections []string
}

func (t *workloadTarget) ref() string             { return t.ref_ }
func (t *workloadTarget) kindName() string        { k, _, _ := strings.Cut(t.ref_, "/"); return k }
func (t *workloadTarget) fieldLabel() string      { return "container" }
func (t *workloadTarget) fieldValue() string      { return t.c.Name }
func (t *workloadTarget) what() string            { return SectionsOf(t.sections, t.c.Name) }
func (t *workloadTarget) fileName() string        { return workload.FileName(t.c.Name) }
func (t *workloadTarget) filePrefix() string      { return t.kindName() }
func (t *workloadTarget) resourceVersion() string { return t.obj.Metadata.ResourceVersion }
func (t *workloadTarget) patchType() string       { return "json" }
func (t *workloadTarget) kind() *content.Kind     { k := content.YAML; return &k }
func (t *workloadTarget) same(a, b string) bool   { return workload.Same(a, b) }

func (t *workloadTarget) summary(_ content.Kind, text string) string { return workload.Summary(text) }

func (t *workloadTarget) validate(text string) []content.Check {
	checks := workload.Validate(text, t.sections)
	if content.AllOK(checks) {
		checks = append(checks, workload.Warnings(t.c.Text(t.sections), text)...)
	}
	return checks
}

func (t *workloadTarget) rollbackPatch(orig, updated string) ([]byte, error) {
	return workload.RollbackPatch(t.c, orig, updated)
}
func (t *workloadTarget) changes(before, after string) []string {
	return workload.Changes(before, after)
}

// defaulted: the API server fills in defaults in a container (an env
// fieldRef's apiVersion), so the dry run's result is what is expected.
func (t *workloadTarget) defaulted() bool { return true }

func (t *workloadTarget) read(raw []byte) (object, error) {
	obj, err := workload.Parse(raw)
	if err != nil {
		return object{}, err
	}
	c, ok := obj.Container(t.c.Name)
	if !ok {
		return object{}, fmt.Errorf("container %q is missing", t.c.Name)
	}
	return object{text: c.Text(t.sections), managedBy: obj.ManagedBy(), info: [][2]string{{"containers", strings.Join(obj.ContainerNames(), ", ")}}}, nil
}

func (t *workloadTarget) patch(text string, guarded bool) ([]byte, error) {
	return workload.Patch(t.c, text, guarded)
}

func (t *workloadTarget) conflict(err error) bool {
	// The container moved, or a section the patch changes did.
	return patchTestFailed(err)
}

// ---- the spec, labels and annotations of an object (the generic edit) ----

type objectTarget struct {
	kind_ objects.Kind
	name  string
	base  string // the text as read when the change was chosen
	rv    string
}

func (t *objectTarget) ref() string        { return t.kind_.KubectlRef(t.name) }
func (t *objectTarget) kindName() string   { return t.kind_.Name }
func (t *objectTarget) fieldLabel() string { return "edits" }
func (t *objectTarget) fieldValue() string { return "spec, labels and annotations" }
func (t *objectTarget) what() string {
	return "the spec, labels and annotations of " + t.kind_.Name + "/" + t.name
}
func (t *objectTarget) fileName() string        { return t.kind_.Name + "-" + t.name + ".yaml" }
func (t *objectTarget) filePrefix() string      { return t.kind_.Name }
func (t *objectTarget) resourceVersion() string { return t.rv }
func (t *objectTarget) patchType() string       { return "json" }
func (t *objectTarget) kind() *content.Kind     { k := content.YAML; return &k }
func (t *objectTarget) same(a, b string) bool   { return objects.Same(a, b) }
func (t *objectTarget) defaulted() bool         { return true }

func (t *objectTarget) summary(_ content.Kind, text string) string {
	return fmt.Sprintf("%d lines", content.LineCount(text))
}

func (t *objectTarget) validate(text string) []content.Check {
	problems := objects.Validate(text)
	if len(problems) == 0 {
		problems = objects.ValidateKind(t.kind_.Name, text)
	}
	if len(problems) == 0 {
		return []content.Check{{OK: true, Msg: "only spec, labels and annotations: the dry run checks the rest"}}
	}
	checks := make([]content.Check, len(problems))
	for i, p := range problems {
		checks[i] = content.Check{Msg: p}
	}
	return checks
}

func (t *objectTarget) read(raw []byte) (object, error) {
	text, err := objects.Extract(raw)
	if err != nil {
		return object{}, err
	}
	var obj struct {
		Metadata struct {
			kube.Metadata   `yaml:",inline"`
			OwnerReferences []struct {
				Kind string `yaml:"kind"`
				Name string `yaml:"name"`
			} `yaml:"ownerReferences"`
		} `yaml:"metadata"`
	}
	_ = yaml.Unmarshal(raw, &obj)
	hints := obj.Metadata.ManagedBy()
	for _, o := range obj.Metadata.OwnerReferences {
		hints = append(hints, "owned by "+o.Kind+"/"+o.Name)
	}
	return object{text: text, managedBy: hints}, nil
}

// patch is the edit as a JSON patch from the text read: only the paths you
// changed, each tested for the value read when guarded.
func (t *objectTarget) patch(text string, guarded bool) ([]byte, error) {
	return objects.Patch(t.base, text, guarded)
}

func (t *objectTarget) rollbackPatch(orig, updated string) ([]byte, error) {
	return objects.Patch(updated, orig, false)
}

func (t *objectTarget) changes(before, after string) []string { return objects.Changes(before, after) }

func (t *objectTarget) conflict(err error) bool { return patchTestFailed(err) }

// patchTestFailed reports whether a JSON patch was refused because the object
// is not as dexter read it. The API server does not say which operation
// failed: it answers with a generic message, which a value it rejects (named
// in its message) does not get. kubectl patch --local names the test.
func patchTestFailed(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "the server rejected our request due to an error in our request") ||
		strings.Contains(msg, "testing value")
}

// resourceVersionOf reads an object's resourceVersion.
func resourceVersionOf(raw []byte) string {
	var obj struct {
		Metadata kube.Metadata `yaml:"metadata"`
	}
	_ = yaml.Unmarshal(raw, &obj)
	return obj.Metadata.ResourceVersion
}

// SectionsOf names the sections of a container in sentences: "the image and
// env of container api".
func SectionsOf(sections []string, container string) string {
	s := strings.Join(sections, ", ")
	if i := strings.LastIndex(s, ", "); i >= 0 {
		s = s[:i] + " and " + s[i+2:]
	}
	return "the " + s + " of container " + container
}
