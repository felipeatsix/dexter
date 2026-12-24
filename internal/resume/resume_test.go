package resume_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/felipeatsix/dexter/internal/editkey"
	"github.com/felipeatsix/dexter/internal/editor"
	"github.com/felipeatsix/dexter/internal/jobremoval"
	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/kube/kubetest"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/promcfg"
	"github.com/felipeatsix/dexter/internal/restore"
	"github.com/felipeatsix/dexter/internal/resume"
)

func TestMain(m *testing.M) {
	kubetest.MaybeRunFake()
	os.Exit(m.Run())
}

const (
	ns  = "apps"
	cmn = "api-config"
)

var t0 = time.Date(2026, 12, 16, 9, 5, 7, 0, time.UTC)

type fixture struct {
	client *kube.Client
	state  string
	base   string
	key    string
}

func newFixture(t *testing.T, key, orig string) *fixture {
	t.Helper()
	client, state := kubetest.New(t)
	kubetest.Seed(t, state, ns, cmn, key, orig, "100")
	return &fixture{client: client, state: state, base: t.TempDir(), key: key}
}

func (f *fixture) live(t *testing.T) string { return kubetest.Read(t, f.state, ns, cmn).Data[f.key] }

func (f *fixture) newClient(_ context.Context, kubeContext string) (*kube.Client, error) {
	if kubeContext != "fake-ctx" {
		return nil, errors.New("wrong context " + kubeContext)
	}
	return f.client, nil
}

// start runs change from scratch with answers, at t0 plus offset.
func (f *fixture) start(t *testing.T, change pipeline.Change, answers string, offset time.Duration) (*bytes.Buffer, error) {
	t.Helper()
	raw, err := f.client.GetConfigMapYAML(context.Background(), ns, cmn)
	if err != nil {
		t.Fatal(err)
	}
	cm, err := kube.ParseConfigMap(raw)
	if err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	return out, pipeline.Run(context.Background(), pipeline.Options{
		Kube: f.client, Namespace: ns, ConfigMap: cmn, Key: f.key,
		RawYAML: raw, CM: cm, Change: change,
		BaseDir: f.base, Now: t0.Add(offset),
		In: strings.NewReader(answers), Out: out, Promtool: "-",
		Reload: pipeline.ReloadOptions{Skip: true}, Restart: pipeline.RestartOptions{Skip: true},
	})
}

// run reads the run started at t0 plus offset.
func (f *fixture) run(t *testing.T, offset time.Duration) pipeline.RunMeta {
	t.Helper()
	m, err := pipeline.ReadRun(filepath.Join(f.base, t0.Add(offset).Format(pipeline.DirLayout)))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// resume continues run with answers; editor is the editor command.
func (f *fixture) resume(t *testing.T, run pipeline.RunMeta, ed, answers string) (*bytes.Buffer, error) {
	t.Helper()
	prep, err := resume.Prepare(context.Background(), run, editor.Custom(ed), f.newClient)
	if err != nil {
		return nil, err
	}
	out := &bytes.Buffer{}
	return out, pipeline.Run(context.Background(), pipeline.Options{
		Kube: prep.Kube, Namespace: run.Namespace, ConfigMap: run.ConfigMap, Key: run.Key,
		RawYAML: prep.RawYAML, CM: prep.CM, Change: prep.Change,
		BaseDir: f.base, Now: t0.Add(time.Hour), RestoredFrom: run.RestoredFrom, Resume: &run,
		In: strings.NewReader(answers), Out: out, Promtool: "-",
		Reload: pipeline.ReloadOptions{Skip: true}, Restart: pipeline.RestartOptions{Skip: true},
	})
}

// scriptEditor is an editor that writes content to the file, after checking
// the file holds want when want is not empty.
func scriptEditor(t *testing.T, want, content string) string {
	t.Helper()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "want"), []byte(want), 0o600)
	os.WriteFile(filepath.Join(dir, "content"), []byte(content), 0o600)
	script := filepath.Join(dir, "editor.sh")
	body := "#!/bin/sh\n"
	if want != "" {
		body += "cmp -s \"$1\" '" + filepath.Join(dir, "want") + "' || exit 7\n"
	}
	body += "cp '" + filepath.Join(dir, "content") + "' \"$1\"\n"
	os.WriteFile(script, []byte(body), 0o700)
	return script
}

func editChange(key, ed string) editkey.Change { return editkey.New(key, editor.Custom(ed)) }

func TestResumeEditSavedInTheEditor(t *testing.T) {
	f := newFixture(t, "values.yaml", "a: 1\n")
	// The edit does not validate, and the user saves it for later.
	if _, err := f.start(t, editChange("values.yaml", scriptEditor(t, "", "a: [1\n")), "save\n", 0); !errors.Is(err, pipeline.ErrSaved) {
		t.Fatalf("start: %v", err)
	}
	run := f.run(t, 0)
	if run.Status != pipeline.StatusPending {
		t.Fatalf("status %q", run.Status)
	}
	// Resume reopens the editor on the unfinished edit, not on the key.
	out, err := f.resume(t, run, scriptEditor(t, "a: [1\n", "a: [1]\n"), "yes\n")
	if err != nil {
		t.Fatalf("resume: %v\n%s", err, out)
	}
	if f.live(t) != "a: [1]\n" {
		t.Fatalf("live = %q", f.live(t))
	}
	got := f.run(t, 0)
	if got.Status != pipeline.StatusApplied || len(got.Resumed) != 1 {
		t.Fatalf("run after resume: %+v", got)
	}
	for _, s := range []string{"resuming run 16-12-2026_09-05-07 in its folder", "reopening the edit you saved", "choose run 16-12-2026_09-05-07"} {
		if !strings.Contains(out.String(), s) {
			t.Fatalf("output lacks %q:\n%s", s, out)
		}
	}
	// Resuming did not create another run folder.
	if runs, _ := pipeline.ListRuns(f.base); len(runs) != 1 {
		t.Fatalf("runs: %d", len(runs))
	}
}

func TestResumeEditSavedAtApplyReusesTheEdit(t *testing.T) {
	f := newFixture(t, "values.yaml", "a: 1\n")
	if _, err := f.start(t, editChange("values.yaml", scriptEditor(t, "", "a: 2\n")), "save\n", 0); !errors.Is(err, pipeline.ErrSaved) {
		t.Fatalf("start: %v", err)
	}
	// The editor must not open: the saved edit had already validated.
	out, err := f.resume(t, f.run(t, 0), "false", "yes\n")
	if err != nil {
		t.Fatalf("resume: %v\n%s", err, out)
	}
	if f.live(t) != "a: 2\n" || !strings.Contains(out.String(), "using the edit you saved") {
		t.Fatalf("live %q\n%s", f.live(t), out)
	}
}

func TestResumeRemoveJobsRebuildsTheSelection(t *testing.T) {
	b, err := os.ReadFile("../promcfg/testdata/prometheus.yml")
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, "prometheus.yml", string(b))
	jobs := []string{"dns-tech-bind-exporter"}
	if _, err := f.start(t, jobremoval.New(jobs), "save\n", 0); !errors.Is(err, pipeline.ErrSaved) {
		t.Fatalf("start: %v", err)
	}
	out, err := f.resume(t, f.run(t, 0), "vi", "yes\n")
	if err != nil {
		t.Fatalf("resume: %v\n%s", err, out)
	}
	names, _ := promcfg.JobNames(f.live(t))
	for _, n := range names {
		if n == jobs[0] {
			t.Fatalf("job not removed: %v", names)
		}
	}
	// The feature's own checks ran again.
	if !strings.Contains(out.String(), "exactly the selected jobs are gone") {
		t.Fatalf("output:\n%s", out)
	}
}

func TestResumeRestore(t *testing.T) {
	f := newFixture(t, "values.yaml", "a: 1\n")
	if _, err := f.start(t, editChange("values.yaml", scriptEditor(t, "", "a: 2\n")), "yes\n", 0); err != nil {
		t.Fatal(err)
	}
	applied := f.run(t, 0)
	change, err := restore.New(applied)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := f.client.GetConfigMapYAML(context.Background(), ns, cmn)
	cm, _ := kube.ParseConfigMap(raw)
	err = pipeline.Run(context.Background(), pipeline.Options{
		Kube: f.client, Namespace: ns, ConfigMap: cmn, Key: f.key, RawYAML: raw, CM: cm, Change: change,
		BaseDir: f.base, Now: t0.Add(time.Minute), RestoredFrom: applied.Name(),
		In: strings.NewReader("save\n"), Out: &bytes.Buffer{}, Promtool: "-",
		Restart: pipeline.RestartOptions{Skip: true},
	})
	if !errors.Is(err, pipeline.ErrSaved) {
		t.Fatalf("restore: %v", err)
	}
	out, err := f.resume(t, f.run(t, time.Minute), "vi", "yes\n")
	if err != nil {
		t.Fatalf("resume: %v\n%s", err, out)
	}
	if f.live(t) != "a: 1\n" || f.run(t, time.Minute).Status != pipeline.StatusApplied {
		t.Fatalf("live %q\n%s", f.live(t), out)
	}
}

func TestResumeAndAnswerNo(t *testing.T) {
	f := newFixture(t, "values.yaml", "a: 1\n")
	if _, err := f.start(t, editChange("values.yaml", scriptEditor(t, "", "a: 2\n")), "save\n", 0); !errors.Is(err, pipeline.ErrSaved) {
		t.Fatalf("start: %v", err)
	}
	// A no on resume aborts the run.
	if _, err := f.resume(t, f.run(t, 0), "false", "no\n"); !errors.Is(err, pipeline.ErrAborted) {
		t.Fatalf("resume: %v", err)
	}
	if f.live(t) != "a: 1\n" || f.run(t, 0).Status != pipeline.StatusAborted {
		t.Fatalf("live %q status %q", f.live(t), f.run(t, 0).Status)
	}
	// An aborted run cannot be resumed.
	if _, err := f.resume(t, f.run(t, 0), "false", "yes\n"); err == nil || !strings.Contains(err.Error(), "not pending") {
		t.Fatalf("resuming an aborted run: %v", err)
	}
}

func TestStaleRunCannotBeResumed(t *testing.T) {
	f := newFixture(t, "values.yaml", "a: 1\n")
	if _, err := f.start(t, editChange("values.yaml", scriptEditor(t, "", "a: 2\n")), "save\n", 0); !errors.Is(err, pipeline.ErrSaved) {
		t.Fatalf("start: %v", err)
	}
	// A teammate changes the ConfigMap after the run started.
	kubetest.Seed(t, f.state, ns, cmn, "values.yaml", "a: 3\n", "200")
	run := f.run(t, 0)
	_, err := f.resume(t, run, "false", "yes\n")
	var cannot *resume.CannotResume
	if !errors.As(err, &cannot) || !strings.Contains(err.Error(), "resourceVersion 100, now 200") {
		t.Fatalf("got %v", err)
	}
	if f.live(t) != "a: 3\n" {
		t.Fatal("the teammate's change was touched")
	}
	if err := pipeline.MarkAborted(run); err != nil || f.run(t, 0).Status != pipeline.StatusAborted {
		t.Fatalf("mark aborted: %v", err)
	}
}
