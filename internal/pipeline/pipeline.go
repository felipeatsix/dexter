// Package pipeline runs a change to one data key of a ConfigMap, or to the
// resources of one container of a workload: backup, edit, checks, server dry
// run, confirmation, guarded patch, verification, a follow-up (reloading
// Prometheus, offering to restart the workloads whose pods need it, or
// waiting for a workload's rollout) and rollback instructions. Features
// supply only the edit and its own checks; the content kind (Prometheus
// config, YAML, JSON, plain text) and the target supply validation and
// summaries.
package pipeline

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/felipeatsix/dexter/internal/confirm"
	"github.com/felipeatsix/dexter/internal/content"
	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/promcfg"
	"github.com/felipeatsix/dexter/internal/ui"
)

// DirLayout names each run's folder: dd-mm-yyyy_hh-mm-ss.
const DirLayout = "02-01-2006_15-04-05"

// maxInlineDiffLines is the largest diff printed to the terminal; bigger ones
// are only written to changes.diff.
const maxInlineDiffLines = 200

const totalSteps = 9

var (
	// ErrAborted means the user answered no (or pressed Ctrl+C) before the
	// patch. Nothing was changed, and the run is marked aborted.
	ErrAborted = errors.New("aborted: nothing was changed in the cluster")
	// ErrSaved means the user answered save before the patch. Nothing was
	// changed, and the run stays pending, for "Resume a pending run".
	ErrSaved = errors.New("saved for later: nothing was changed in the cluster")
	// ErrNoChange means the key already holds what the change would produce.
	ErrNoChange = errors.New("nothing to change: the cluster already holds this content")
)

// Env is what a Change can use while it runs.
type Env struct {
	P *ui.Printer
	// AskYesOrSave asks a [YES/no/save] question, for a harmless retry: an
	// empty answer is a yes; see confirm.AskYesOrSave. Return ErrAborted on a
	// no and ErrSaved on a save.
	AskYesOrSave func(question string) confirm.Answer
	// Dir is the run folder (private), for scratch files.
	Dir string
	// Key is the data key being changed, and Kind what it holds.
	Key  string
	Kind content.Kind
	// Validate runs the kind's validation, and the target's, on text saved
	// at file.
	Validate func(ctx context.Context, file, text string) []content.Check
	// Same reports whether two texts mean the same to the API server, such
	// as quantities 1000m and 1 in resources.
	Same func(a, b string) bool
	// Summary describes a text in a few words.
	Summary func(text string) string
}

// Change is one feature's edit of a data key.
type Change interface {
	// Feature is a short id stored in run.json: remove-jobs, remove-targets,
	// edit, edit-resources, restore.
	Feature() string
	// Title names step 4.
	Title() string
	// Items lists what changes, one line each, for run.json and summary.txt.
	Items() []string
	// Apply returns the new content and prints what it did.
	Apply(ctx context.Context, env *Env, orig string) (string, error)
	// Check prints feature-specific checks and reports whether they passed.
	Check(env *Env, orig, updated string) bool
	// Summarize prints the change above the confirmation prompt.
	Summarize(p *ui.Printer)
}

// Selector is a Change that needs more than its feature to be redone, such as
// the jobs picked. Selection is stored in run.json, so "Resume a pending run"
// can rebuild the same change.
type Selector interface {
	Selection() any
}

// ReloadOptions controls the Prometheus reload in step 9.
type ReloadOptions struct {
	Skip     bool
	Timeout  time.Duration // default 3m
	Interval time.Duration // default 10s
}

// RestartOptions controls the restart offer in step 9, for keys that are not
// a Prometheus config.
type RestartOptions struct {
	// Skip only prints the restart commands, without asking.
	Skip bool
	// Timeout is how long to wait for each rollout, and for what a generic
	// edit waits for (a load balancer address...); default 5m.
	Timeout time.Duration
	// Interval is how often a generic edit re-reads the object while it
	// waits; default 5s.
	Interval time.Duration
}

// Options describes one run. It changes either a data key of a ConfigMap
// (ConfigMap, Key and CM) or the resources of a container of a workload
// (Workload and Container).
type Options struct {
	Kube      *kube.Client
	Namespace string
	ConfigMap string
	Key       string
	// Workload, like deployment/api, and Container name the container whose
	// resources the run changes.
	Workload  string
	Container string
	// Sections are the parts of the container the run edits: image, env,
	// envFrom, resources (see workload.Sections).
	Sections []string
	// Resource, like service/api, names the object whose spec, labels and
	// annotations the run changes (the generic edit, see package objects).
	Resource string
	RawYAML  []byte          // the object as fetched when the change was chosen
	CM       *kube.ConfigMap // parsed RawYAML, for a ConfigMap
	Change   Change
	// Kind overrides content detection for the key.
	Kind     *content.Kind
	BaseDir  string // run folders are created under it
	Now      time.Time
	In       io.Reader // answers to [yes/NO] prompts
	Out      io.Writer
	Promtool string // promtool binary; "" looks it up in PATH, "-" skips it
	Reload   ReloadOptions
	Restart  RestartOptions
	// RestoredFrom is the run folder a restore comes from.
	RestoredFrom string
	// Resume is the pending run to continue, in its own folder. Its
	// ConfigMap must not have changed since it started: see the resume
	// package.
	Resume *RunMeta
}

type run struct {
	Options
	t    target
	p    *ui.Printer
	in   *bufio.Reader
	dir  string
	kind content.Kind
	meta RunMeta
	env  *Env
	// strategy is a workload's update strategy, read before the apply
	// question; "" if unknown.
	strategy string
}

// Run executes the change. It returns ErrAborted if the user answers no or
// presses Ctrl+C before the patch, ErrSaved if they answer save (the run
// stays pending), and ErrNoChange if there is nothing to do. A run that stops
// before its patch for any other reason is aborted too.
func Run(ctx context.Context, o Options) error {
	if o.Reload.Timeout == 0 {
		o.Reload.Timeout = 3 * time.Minute
	}
	if o.Reload.Interval == 0 {
		o.Reload.Interval = 10 * time.Second
	}
	if o.Restart.Timeout == 0 {
		o.Restart.Timeout = 5 * time.Minute
	}
	if o.Restart.Interval == 0 {
		o.Restart.Interval = 5 * time.Second
	}
	t, err := newTarget(o)
	if err != nil {
		return err
	}
	r := &run{Options: o, t: t, p: ui.NewPrinter(o.Out), in: bufio.NewReader(o.In)}
	err = r.execute(ctx)
	// A run that stops before its patch is aborted, unless you saved it.
	if err != nil && r.meta.Status == StatusPending {
		switch {
		case errors.Is(err, ErrNoChange): // its folder is deleted
		case errors.Is(err, ErrSaved):
			r.p.Blank()
			r.p.Line(ui.Success.Render(fmt.Sprintf("Run %s saved: continue it later with \"Resume a pending run\"", r.name())))
		default:
			r.abort()
		}
	}
	return err
}

// name is the run folder's base name, its start time.
func (r *run) name() string { return filepath.Base(r.dir) }

func (r *run) path(name string) string { return filepath.Join(r.dir, name) }

func (r *run) write(name string, data []byte) (string, error) {
	p := r.path(name)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		return "", fmt.Errorf("writing %s: %w", p, err)
	}
	return p, nil
}

func (r *run) execute(ctx context.Context) error {
	p := r.p

	// 1. Workspace -------------------------------------------------------
	p.Step(1, totalSteps, "Workspace")
	if r.Resume != nil {
		if r.Resume.Status != StatusPending {
			return fmt.Errorf("run %s is %s: only a pending run can be resumed", r.Resume.Name(), statusName(r.Resume.Status))
		}
		r.dir = r.Resume.Dir
		r.meta = *r.Resume
		r.meta.Resumed = append(r.meta.Resumed, r.Now)
	} else {
		r.dir = filepath.Join(r.BaseDir, r.Now.Format(DirLayout))
		if err := os.MkdirAll(r.dir, 0o700); err != nil {
			return fmt.Errorf("creating run folder: %w", err)
		}
		r.meta = RunMeta{
			Version:               1,
			Feature:               r.Change.Feature(),
			Started:               r.Now,
			Context:               r.Kube.Context(),
			Namespace:             r.Namespace,
			ConfigMap:             r.ConfigMap,
			Key:                   r.Key,
			Workload:              r.Workload,
			Resource:              r.Resource,
			Container:             r.Container,
			Items:                 r.Change.Items(),
			ResourceVersionBefore: r.t.resourceVersion(),
			Status:                StatusPending,
			RestoredFrom:          r.RestoredFrom,
			BeforeFile:            "before." + r.t.fileName(),
			AfterFile:             "after." + r.t.fileName(),
		}
		if sel, ok := r.Change.(Selector); ok && sel.Selection() != nil {
			b, err := json.Marshal(sel.Selection())
			if err != nil {
				return err
			}
			r.meta.Selection = b
		}
	}
	if err := r.writeMeta(); err != nil {
		return err
	}
	if r.Resume != nil {
		p.OK("resuming run %s in its folder (status: pending)", r.name())
	} else {
		p.OK("run folder created (private: may contain credentials from the %s)", r.t.kindName())
	}
	p.File("folder", r.dir)
	p.KV("context", r.Kube.Context())
	p.KV(r.t.kindName(), r.shortObject())
	p.KV(r.t.fieldLabel(), r.t.fieldValue())

	// 2. Backup ----------------------------------------------------------
	p.Step(2, totalSteps, "Backup")
	backup, err := r.write(r.t.filePrefix()+"-backup.yaml", r.RawYAML)
	if err != nil {
		return err
	}
	if r.Resume != nil {
		p.OK("full %s saved again: unchanged since the run started", r.t.kindName())
	} else {
		p.OK("full %s saved, as fetched when you made your choice", r.t.kindName())
	}
	p.File("backup", backup)
	p.KV("resourceVersion", r.t.resourceVersion())
	read, err := r.t.read(r.RawYAML)
	for _, kv := range read.info {
		p.KV(kv[0], kv[1])
	}

	// 3. Extract ---------------------------------------------------------
	if r.isConfigMap() {
		p.Step(3, totalSteps, "Extract "+r.Key)
	} else {
		p.Step(3, totalSteps, "Extract "+r.t.what())
	}
	if err != nil {
		p.Fail("%v", err)
		return err
	}
	orig := read.text
	switch {
	case r.Kind != nil:
		r.kind = *r.Kind
	case r.t.kind() != nil:
		r.kind = *r.t.kind()
	default:
		r.kind = content.Detect(r.t.fileName(), orig)
	}
	origPath, err := r.write(r.meta.BeforeFile, []byte(orig))
	if err != nil {
		return err
	}
	if r.isConfigMap() {
		p.OK("%s · %s", r.kind, r.summary(orig))
	} else {
		p.OK("%s", r.summary(orig))
	}
	p.File("original", origPath)
	origWS := promcfg.TrailingWhitespaceLines(orig)
	if r.isConfigMap() && origWS > 0 && r.kind != content.Text {
		p.Info("%d line(s) end in whitespace: that is why editors show this key as one quoted string full of \\n", origWS)
	}
	r.env = &Env{
		P: p,
		AskYesOrSave: func(q string) confirm.Answer {
			return confirm.AskYesOrSave(ctx, r.in, r.p, q)
		},
		Dir:  r.dir,
		Key:  r.t.fileName(),
		Kind: r.kind,
		Validate: func(ctx context.Context, file, text string) []content.Check {
			return append(r.kind.Validate(ctx, r.Promtool, file, text), r.t.validate(text)...)
		},
		Same:    r.t.same,
		Summary: r.summary,
	}

	// 4. Change ----------------------------------------------------------
	p.Step(4, totalSteps, r.Change.Title())
	updated, err := r.Change.Apply(ctx, r.env, orig)
	if err != nil {
		switch {
		case errors.Is(err, ErrAborted), errors.Is(err, ErrSaved):
			p.Warn("%v", err)
		default:
			p.Fail("%v", err)
		}
		return err
	}
	if r.t.same(updated, orig) {
		p.OK("no changes: the %s already holds this content", r.t.kindName())
		r.discard()
		return ErrNoChange
	}
	newPath, err := r.write(r.meta.AfterFile, []byte(updated))
	if err != nil {
		return err
	}
	if r.isConfigMap() && r.kind != content.Text {
		p.OK("lines with trailing whitespace: %d → %d", origWS, promcfg.TrailingWhitespaceLines(updated))
		if n := promcfg.TabLines(updated); n > 0 {
			p.Warn("%d line(s) contain tab characters; editors may show the key as a quoted string", n)
		}
	}
	p.File("updated", newPath)

	// 5. Checks ----------------------------------------------------------
	p.Step(5, totalSteps, "Checks")
	if !r.checks(ctx, read.managedBy, orig, updated, origPath, newPath) {
		p.Blank()
		p.Fail("checks failed: nothing was changed in the cluster")
		p.Info("inspect the files in %s", r.dir)
		return errors.New("checks failed")
	}

	// 6. Dry run ---------------------------------------------------------
	p.Step(6, totalSteps, "Server-side dry run")
	patchPath, err := r.writePatch("patch.json", updated, true)
	if err != nil {
		return err
	}
	// Written now so it exists whatever happens next. Not guarded, so it
	// still applies after the patch.
	rb, err := r.t.rollbackPatch(orig, updated)
	if err != nil {
		return err
	}
	rollbackPath, err := r.write("rollback-patch.json", rb)
	if err != nil {
		return err
	}
	p.File("patch", patchPath)
	p.File("rollback patch", rollbackPath)
	dry, err := r.Kube.Patch(ctx, r.Namespace, r.t.ref(), r.t.patchType(), patchPath, true)
	if err != nil {
		p.Fail("dry run rejected by the API server")
		p.Indented(err.Error())
		r.conflictHint(err)
		return errors.New("dry run failed: nothing was changed in the cluster")
	}
	dryPath, err := r.write("patch-dry-run.yaml", dry)
	if err != nil {
		return err
	}
	// expected is what the live object must hold after the patch: the
	// edit itself, or for an object the dry run's result, with the defaults
	// the API server fills in.
	expected := updated
	if r.t.defaulted() {
		obj, err := r.t.read(dry)
		if err != nil {
			p.Fail("%v", err)
			return errors.New("dry run result cannot be read: nothing was changed in the cluster")
		}
		expected = obj.text
		p.OK("API server accepted the patch")
		if added := r.t.changes(updated, expected); len(added) > 0 {
			p.Info("the API server fills in defaults and normalizes values; it will store:")
			for _, c := range added {
				p.Change(c)
			}
		}
		r.meta.AppliedFile = "applied." + r.t.fileName()
		if _, err := r.write(r.meta.AppliedFile, []byte(expected)); err != nil {
			return err
		}
		if err := r.writeMeta(); err != nil {
			p.Warn("%v", err)
		}
	} else {
		if err := r.expectContent(dry, updated); err != nil {
			p.Fail("%v", err)
			return errors.New("dry run result is not what was expected: nothing was changed in the cluster")
		}
		p.OK("API server accepted the patch; result holds exactly the new content (%s)", r.summary(updated))
	}
	p.File("dry-run result", dryPath)

	// 7. Confirm & patch -------------------------------------------------
	p.Step(7, totalSteps, "Apply")
	p.KV("context", ui.Warning.Render(r.Kube.Context()))
	p.KV(r.t.kindName(), r.shortObject()+" ("+r.t.fieldLabel()+" "+r.t.fieldValue()+")")
	p.KV("before", r.summary(orig))
	p.KV("after", r.summary(updated))
	for _, c := range r.t.changes(orig, updated) {
		p.Change(c)
	}
	r.Change.Summarize(p)
	switch {
	case r.isWorkload():
		r.rolloutNotes(ctx)
	case r.isObject():
		r.objectNotes(orig, updated)
	}
	p.Blank()
	switch confirm.AskOrSave(ctx, r.in, r.p, fmt.Sprintf("Apply this patch to %s in context %s", r.object(), r.Kube.Context())) {
	case confirm.No:
		p.Warn("%v", ErrAborted)
		return ErrAborted
	case confirm.Save:
		p.Warn("%v", ErrSaved)
		return ErrSaved
	}
	res, err := r.Kube.Patch(ctx, r.Namespace, r.t.ref(), r.t.patchType(), patchPath, false)
	if err != nil {
		p.Fail("patch failed")
		p.Indented(err.Error())
		r.conflictHint(err)
		return errors.New("patch failed")
	}
	if _, err := r.write("patch-result.yaml", res); err != nil {
		return err
	}
	r.meta.Status = StatusApplied
	var after struct {
		Metadata kube.Metadata `yaml:"metadata"`
	}
	if yaml.Unmarshal(res, &after) == nil {
		r.meta.ResourceVersionAfter = after.Metadata.ResourceVersion
	}
	if err := r.writeMeta(); err != nil {
		p.Warn("%v", err)
	}
	p.OK("%s patched", r.t.kindName())

	// From here on the change is live: always end with rollback instructions.
	// The kubectl command is only kept in summary.txt, for admins: dexter's way
	// back is "Rollback a previous run".
	r.writeSummary(r.Kube.PatchCommand(r.Namespace, r.t.ref(), r.t.patchType(), rollbackPath))

	// 8. Verify ----------------------------------------------------------
	p.Step(8, totalSteps, "Verify")
	verifyErr := r.verifyLive(ctx, expected)

	// 9. Follow-up -------------------------------------------------------
	var followErr error
	switch {
	case r.isWorkload():
		p.Step(9, totalSteps, "Rollout of "+r.t.ref())
		followErr = r.rollout(ctx)
	case r.isObject():
		p.Step(9, totalSteps, "After the change")
		followErr = r.objectFollowUp(ctx, orig, updated)
	case r.kind == content.Prometheus:
		p.Step(9, totalSteps, "Reload Prometheus")
		followErr = r.reload(ctx, updated)
	default:
		p.Step(9, totalSteps, "Who uses "+r.Key)
		followErr = r.consumers(ctx)
	}

	r.printNextSteps()
	return errors.Join(verifyErr, followErr)
}

// checks runs every pre-patch check, printing each result. It reports whether
// all blocking checks passed.
func (r *run) checks(ctx context.Context, managedBy []string, orig, updated, origPath, newPath string) bool {
	p := r.p
	ok := r.Change.Check(r.env, orig, updated)
	if !r.printChecks(r.env.Validate(ctx, newPath, updated)) {
		ok = false
	}
	if r.isWorkload() && !r.printChecks(r.envRefChecks(ctx, orig, updated)) {
		ok = false
	}
	if r.isObject() && !r.printChecks(r.selectorChecks(ctx, orig, updated)) {
		ok = false
	}
	if r.isObject() && !r.printChecks(r.backendChecks(ctx, orig, updated)) {
		ok = false
	}
	r.textDiff(origPath, newPath)
	if hints := managedBy; len(hints) > 0 {
		p.Warn("this %s looks managed by another tool; it may undo this change on its next sync:", r.t.kindName())
		for _, h := range hints {
			p.Indented(h)
		}
		p.Info("also make the change in the source (Helm values, Git repo) to keep it")
	} else {
		p.OK("no Helm / Argo CD / Flux ownership labels or annotations found")
	}
	return ok
}

// printChecks prints validation results and reports whether all passed.
func (r *run) printChecks(checks []content.Check) bool {
	for _, c := range checks {
		switch {
		case !c.OK:
			r.p.Fail("%s", c.Msg)
		case c.Warn:
			r.p.Warn("%s", c.Msg)
		default:
			r.p.OK("%s", c.Msg)
		}
		if c.Detail != "" {
			r.p.Indented(c.Detail)
		}
	}
	return content.AllOK(checks)
}

func (r *run) textDiff(origPath, newPath string) {
	p := r.p
	diffBin, err := exec.LookPath("diff")
	if err != nil {
		p.Warn("diff not found; skipping text diff")
		return
	}
	out, err := exec.Command(diffBin, "-u", "-L", filepath.Base(origPath), "-L", filepath.Base(newPath), origPath, newPath).Output()
	var exitErr *exec.ExitError
	if err != nil && !(errors.As(err, &exitErr) && exitErr.ExitCode() == 1) {
		p.Warn("text diff failed: %v", err)
		return
	}
	diffPath, werr := r.write("changes.diff", out)
	if werr != nil {
		p.Warn("%v", werr)
		return
	}
	removed, added := diffStats(string(out))
	p.OK("text diff: −%d +%d lines (whitespace-only lines included)", removed, added)
	p.File("diff", diffPath)
	if n := content.LineCount(string(out)); n > 0 && n <= maxInlineDiffLines {
		p.Diff(string(out))
	} else if n > maxInlineDiffLines {
		p.Info("diff is %d lines; open the file above to read it", n)
	}
}

// writePatch writes the patch that sets the target's text; see target.patch.
func (r *run) writePatch(name, text string, guarded bool) (string, error) {
	data, err := r.t.patch(text, guarded)
	if err != nil {
		return "", err
	}
	return r.write(name, data)
}

// expectContent checks that an object (as YAML) holds text in the target.
func (r *run) expectContent(raw []byte, text string) error {
	obj, err := r.t.read(raw)
	if err != nil {
		return err
	}
	if !r.t.same(obj.text, text) {
		return fmt.Errorf("%s does not match the updated content", r.t.what())
	}
	return nil
}

func (r *run) verifyLive(ctx context.Context, updated string) error {
	p := r.p
	kind := r.t.kindName()
	raw, err := r.Kube.GetYAML(ctx, r.Namespace, r.t.ref())
	if err != nil {
		p.Fail("could not re-read the %s: %v", kind, err)
		return fmt.Errorf("patched, but verification could not read the %s", kind)
	}
	after, err := r.write(r.t.filePrefix()+"-after.yaml", raw)
	if err != nil {
		return err
	}
	if err := r.expectContent(raw, updated); err != nil {
		p.Fail("live %s differs from what was applied: %v", kind, err)
		p.File("live "+kind, after)
		return fmt.Errorf("patched, but the live %s does not match", kind)
	}
	p.OK("live %s holds the new content (%s)", kind, r.summary(updated))
	p.File("live "+kind, after)
	return nil
}

// isConfigMap reports whether the run changes a ConfigMap key.
func (r *run) isConfigMap() bool { return r.Workload == "" && r.Resource == "" }

// isWorkload reports whether the run changes a workload container's resources.
func (r *run) isWorkload() bool { return r.Workload != "" }

// isObject reports whether the run is a generic edit of an object.
func (r *run) isObject() bool { return r.Resource != "" }

// object names the changed object: namespace/name for a ConfigMap,
// namespace/kind/name for a workload.
func (r *run) object() string {
	switch {
	case r.isWorkload():
		return r.Namespace + "/" + r.Workload
	case r.isObject():
		return r.Namespace + "/" + r.Resource
	}
	return r.Namespace + "/" + r.ConfigMap
}

// shortObject names the changed object after its kind: namespace/name.
func (r *run) shortObject() string {
	ref := r.Workload + r.Resource
	if ref == "" {
		return r.Namespace + "/" + r.ConfigMap
	}
	_, name, _ := strings.Cut(ref, "/")
	return r.Namespace + "/" + name
}

// summary describes the target's text in a few words.
func (r *run) summary(text string) string { return r.t.summary(r.kind, text) }

// ask asks a [yes/NO] question; see confirm.Ask.
func (r *run) ask(ctx context.Context, question string) bool {
	return confirm.Ask(ctx, r.in, r.p, question)
}

// abort marks the run aborted. Its folder stays, so its files can still be
// read, until `dexter clean` deletes it.
func (r *run) abort() {
	r.meta.Status = StatusAborted
	if err := r.writeMeta(); err != nil {
		r.p.Warn("could not mark the run aborted: %v", err)
		return
	}
	r.p.Info("run %s aborted: its files stay in %s until `dexter clean`", r.name(), r.dir)
}

// discard deletes the run folder of a run with nothing to change: it would
// only hold a copy of the ConfigMap.
func (r *run) discard() {
	if r.dir == "" || filepath.Dir(r.dir) != filepath.Clean(r.BaseDir) {
		return // never delete anything but this run's own folder
	}
	if err := os.RemoveAll(r.dir); err != nil {
		r.p.Warn("could not delete the run files in %s: %v", r.dir, err)
		return
	}
	r.p.Info("run files deleted: nothing was changed")
}

func (r *run) conflictHint(err error) {
	if r.t.conflict(err) {
		r.p.Info("the %s changed after it was read; run dexter again to start from the current version", r.t.kindName())
	}
}

func (r *run) printNextSteps() {
	p := r.p
	p.Blank()
	p.Line(ui.Warning.Render(fmt.Sprintf("If you need to roll back, run dexter, pick \"Rollback a previous run\" and choose run %s", r.name())))
	p.Info("it puts back only %s as it was before this run, through the same checks, dry run and confirmation", r.t.what())
	p.Info("everything from this run is in %s", r.dir)
}

func (r *run) writeMeta() error {
	data, err := json.MarshalIndent(r.meta, "", "  ")
	if err != nil {
		return err
	}
	_, err = r.write(MetaFile, data)
	return err
}

// writeSummary writes summary.txt, a record of the run for people. It ends
// with the kubectl command that applies rollback-patch.json, for admins: it
// skips every check, so dexter itself never offers it.
func (r *run) writeSummary(manualRollback string) {
	var b strings.Builder
	fmt.Fprintf(&b, "dexter run %s · %s\n\n", r.name(), r.Change.Feature())
	fmt.Fprintf(&b, "context:   %s\n", r.Kube.Context())
	fmt.Fprintf(&b, "%-10s %s\n", r.t.kindName()+":", r.shortObject())
	fmt.Fprintf(&b, "%-10s %s\n", r.t.fieldLabel()+":", r.t.fieldValue())
	fmt.Fprintf(&b, "resourceVersion before: %s\n\n", r.t.resourceVersion())
	b.WriteString("changes:\n")
	for _, it := range r.Change.Items() {
		fmt.Fprintf(&b, "  - %s\n", it)
	}
	b.WriteString("\nmanual rollback, for admins (no checks, no dry run, no confirmation; it also\n")
	b.WriteString("overwrites later changes). Users: run dexter and pick \"Rollback a previous run\".\n")
	fmt.Fprintf(&b, "  %s\n", manualRollback)
	if _, err := r.write("summary.txt", []byte(b.String())); err != nil {
		r.p.Warn("%v", err)
	}
}

func diffStats(diff string) (removed, added int) {
	for _, l := range strings.Split(diff, "\n") {
		switch {
		case strings.HasPrefix(l, "---"), strings.HasPrefix(l, "+++"):
		case strings.HasPrefix(l, "-"):
			removed++
		case strings.HasPrefix(l, "+"):
			added++
		}
	}
	return removed, added
}
