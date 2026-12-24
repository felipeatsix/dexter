package pipeline_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/felipeatsix/dexter/internal/jobremoval"
	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/kube/kubetest"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/promcfg"
	"github.com/felipeatsix/dexter/internal/restore"
	"github.com/felipeatsix/dexter/internal/targetremoval"
)

func TestMain(m *testing.M) {
	kubetest.MaybeRunFake()
	os.Exit(m.Run())
}

const (
	ns  = "compute"
	cmn = "prometheus-config"
	key = "prometheus.yml"
)

var (
	removeJobs = []string{"dns-tech-bind-exporter", "dns-pub-node-exporter"}
	t0         = time.Date(2026, 12, 16, 9, 5, 7, 0, time.UTC)
)

type fixture struct {
	opts  pipeline.Options
	state string
	orig  string
	out   *bytes.Buffer
}

func setup(t *testing.T, answers string) *fixture {
	t.Helper()
	b, err := os.ReadFile("../promcfg/testdata/prometheus.yml")
	if err != nil {
		t.Fatal(err)
	}
	// Trailing whitespace, like the ConfigMap that started this tool: it is
	// what makes editors show the config as one quoted string.
	orig := strings.Replace(string(b), "job_name: prometheus\n", "job_name: prometheus   \n", 1)
	orig = strings.Replace(orig, "scrape_interval: 30s\n", "scrape_interval: 30s\t\n", 1)
	return setupWith(t, orig, jobremoval.New(removeJobs), answers)
}

func setupWith(t *testing.T, orig string, change pipeline.Change, answers string) *fixture {
	t.Helper()
	client, state := kubetest.New(t)
	raw := kubetest.Seed(t, state, ns, cmn, key, orig, "100")
	cm, err := kube.ParseConfigMap(raw)
	if err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	return &fixture{
		state: state,
		orig:  orig,
		out:   out,
		opts: pipeline.Options{
			Kube: client, Namespace: ns, ConfigMap: cmn, Key: key,
			RawYAML: raw, CM: cm, Change: change,
			BaseDir: t.TempDir(), Now: t0,
			In: strings.NewReader(answers), Out: out,
			Promtool: "-",
			Reload:   pipeline.ReloadOptions{Interval: 5 * time.Millisecond, Timeout: time.Minute},
		},
	}
}

func (f *fixture) live(t *testing.T) string {
	return kubetest.Read(t, f.state, ns, cmn).Data[key]
}

func (f *fixture) runDir() string { return filepath.Join(f.opts.BaseDir, "16-12-2026_09-05-07") }

func TestRemoveJobsPatchesAndKeepsFiles(t *testing.T) {
	f := setup(t, "yes\n")
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if testing.Verbose() {
		t.Log("\n" + f.out.String())
	}

	names, err := promcfg.JobNames(f.live(t))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(names, ",") != "prometheus,dns-pub-node-exporter-old,kubernetes-pods" {
		t.Fatalf("live jobs = %v", names)
	}
	dir := f.runDir()
	for _, name := range []string{"run.json", "cm-backup.yaml", "before.prometheus.yml", "after.prometheus.yml", "changes.diff", "patch.json", "rollback-patch.json", "patch-dry-run.yaml", "patch-result.yaml", "cm-after.yaml", "summary.txt"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("missing %s: %v", name, err)
		}
	}
	if st, err := os.Stat(dir); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("run folder should be 0700: %v %v", st.Mode(), err)
	}
	var meta pipeline.RunMeta
	mb, _ := os.ReadFile(filepath.Join(dir, "run.json"))
	if err := json.Unmarshal(mb, &meta); err != nil || meta.Status != pipeline.StatusApplied || meta.Feature != "remove-jobs" || meta.ResourceVersionAfter != "101" || len(meta.Items) != 2 {
		t.Fatalf("run.json = %s (%v)", mb, err)
	}
	// The selection is saved, so a pending run can be resumed.
	var jobs []string
	if err := json.Unmarshal(meta.Selection, &jobs); err != nil || strings.Join(jobs, ",") != strings.Join(removeJobs, ",") {
		t.Fatalf("selection = %s (%v)", meta.Selection, err)
	}

	calls := kubetest.Calls(t, f.state)
	want := []string{"--dry-run=server", "patch configmap/", " get configmap/", " get pods"}
	if len(calls) != len(want) {
		t.Fatalf("unexpected kubectl calls:\n%s", strings.Join(calls, "\n"))
	}
	for i, w := range want {
		if !strings.Contains(calls[i], w) || (i == 1 && strings.Contains(calls[i], "--dry-run")) {
			t.Fatalf("call %d %q should contain %q", i, calls[i], w)
		}
		if !strings.HasPrefix(calls[i], "--context fake-ctx ") {
			t.Fatalf("call not pinned to context: %s", calls[i])
		}
	}

	out := f.out.String()
	for _, s := range []string{"lines with trailing whitespace: 2 → 0", "no running Prometheus pod in compute mounts this configmap"} {
		if !strings.Contains(out, s) {
			t.Fatalf("output lacks %q:\n%s", s, out)
		}
	}
	if f.live(t) != promcfg.CleanWhitespace(f.live(t)) {
		t.Fatal("live config still has trailing whitespace")
	}
	// The way back is "Rollback a previous run"; the manual kubectl command is
	// only kept in summary.txt, for admins.
	if !strings.Contains(out, `pick "Rollback a previous run" and choose run 16-12-2026_09-05-07`) {
		t.Fatalf("restore instructions not printed; output:\n%s", out)
	}
	manual := "kubectl --context fake-ctx -n compute patch configmap/prometheus-config --type merge --patch-file " + filepath.Join(dir, "rollback-patch.json")
	if strings.Contains(out, manual) {
		t.Fatalf("the manual rollback command is printed as a way back; output:\n%s", out)
	}
	if summary, err := os.ReadFile(filepath.Join(dir, "summary.txt")); err != nil || !strings.Contains(string(summary), manual) {
		t.Fatalf("summary.txt lacks the manual rollback command: %v\n%s", err, summary)
	}
	// The rollback patch really restores the original content.
	if _, err := f.opts.Kube.PatchConfigMap(context.Background(), ns, cmn, filepath.Join(dir, "rollback-patch.json"), false); err != nil {
		t.Fatal(err)
	}
	if f.live(t) != f.orig {
		t.Fatal("rollback did not restore the original config")
	}
}

// status reads the run's status from its run.json.
func (f *fixture) status(t *testing.T) pipeline.Status {
	t.Helper()
	m, err := pipeline.ReadRun(f.runDir())
	if err != nil {
		t.Fatal(err)
	}
	return m.Status
}

func (f *fixture) noRealPatch(t *testing.T) {
	t.Helper()
	if f.live(t) != f.orig {
		t.Fatal("configmap changed")
	}
	for _, c := range kubetest.Calls(t, f.state) {
		if strings.Contains(c, "patch") && !strings.Contains(c, "--dry-run=server") {
			t.Fatalf("real patch issued: %s", c)
		}
	}
}

func TestNoAbortsTheRun(t *testing.T) {
	f := setup(t, "no\n")
	if err := pipeline.Run(context.Background(), f.opts); !errors.Is(err, pipeline.ErrAborted) {
		t.Fatalf("expected ErrAborted, got %v", err)
	}
	f.noRealPatch(t)
	// The folder stays, aborted, until `dexter clean`.
	if st := f.status(t); st != pipeline.StatusAborted {
		t.Fatalf("status %q", st)
	}
	out := f.out.String()
	for _, s := range []string{"Apply this patch to compute/prometheus-config in context fake-ctx [yes/NO/save]? ", "run 16-12-2026_09-05-07 aborted: its files stay in"} {
		if !strings.Contains(out, s) {
			t.Fatalf("output lacks %q:\n%s", s, out)
		}
	}
}

func TestSaveKeepsTheRunPending(t *testing.T) {
	for _, answer := range []string{"save\n", "SAVE\n"} {
		f := setup(t, answer)
		if err := pipeline.Run(context.Background(), f.opts); !errors.Is(err, pipeline.ErrSaved) {
			t.Fatalf("expected ErrSaved, got %v", err)
		}
		f.noRealPatch(t)
		if st := f.status(t); st != pipeline.StatusPending {
			t.Fatalf("status %q", st)
		}
		out := f.out.String()
		if !strings.Contains(out, `Run 16-12-2026_09-05-07 saved: continue it later with "Resume a pending run"`) || strings.Contains(out, "aborted") {
			t.Fatalf("output:\n%s", out)
		}
	}
}

func TestFailedChecksKeepTheRunFolder(t *testing.T) {
	f := setup(t, "yes\n")
	f.opts.Promtool = writeFakePromtool(t, 1)
	if err := pipeline.Run(context.Background(), f.opts); err == nil || !strings.Contains(err.Error(), "checks failed") {
		t.Fatalf("expected checks failed, got %v", err)
	}
	for _, name := range []string{"run.json", "after.prometheus.yml", "changes.diff"} {
		if _, err := os.Stat(filepath.Join(f.runDir(), name)); err != nil {
			t.Fatalf("%s not kept after failed checks: %v", name, err)
		}
	}
	// A failed run is aborted: resuming it would redo the same change.
	if st := f.status(t); st != pipeline.StatusAborted {
		t.Fatalf("status %q", st)
	}
}

func TestStopsOnConflict(t *testing.T) {
	f := setup(t, "yes\n")
	// Someone changes the ConfigMap after dexter read it.
	kubetest.Seed(t, f.state, ns, cmn, key, f.orig, "101")
	err := pipeline.Run(context.Background(), f.opts)
	if err == nil || !strings.Contains(err.Error(), "dry run failed") {
		t.Fatalf("expected dry run failure, got %v", err)
	}
	if !strings.Contains(f.out.String(), "changed after it was read") {
		t.Fatalf("conflict hint missing:\n%s", f.out)
	}
	if st := f.status(t); st != pipeline.StatusAborted {
		t.Fatalf("status after a conflict %q", st)
	}
}

func TestPromtool(t *testing.T) {
	bin, err := exec.LookPath("promtool")
	if err != nil {
		t.Skip("promtool not installed")
	}
	f := setup(t, "yes\n")
	f.opts.Promtool = bin
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if !strings.Contains(f.out.String(), "promtool check config --syntax-only passed") {
		t.Fatalf("promtool result missing:\n%s", f.out)
	}
}

func TestCtrlCAtPromptCancels(t *testing.T) {
	f := setup(t, "")
	pr, pw := io.Pipe() // stdin that never answers
	defer pw.Close()
	f.opts.In = pr
	out := &syncBuffer{}
	f.opts.Out = out

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- pipeline.Run(ctx, f.opts) }()
	for !strings.Contains(out.String(), "[yes/NO/save]? ") {
		time.Sleep(10 * time.Millisecond)
	}
	cancel() // what Ctrl+C does via signal.NotifyContext

	select {
	case err := <-done:
		if !errors.Is(err, pipeline.ErrAborted) {
			t.Fatalf("expected ErrAborted, got %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Ctrl+C at the prompt did not cancel")
	}
	if f.live(t) != f.orig {
		t.Fatal("configmap changed after Ctrl+C")
	}
	if st := f.status(t); st != pipeline.StatusAborted {
		t.Fatalf("status after Ctrl+C %q", st)
	}
}

func TestOnlyExactYesApplies(t *testing.T) {
	for _, answer := range []string{"\n", "", "y\n", "no\n", "yess\n", " yes\n", "yes \n", "\tYES\n", "s\n", " save\n"} {
		f := setup(t, answer)
		if err := pipeline.Run(context.Background(), f.opts); !errors.Is(err, pipeline.ErrAborted) {
			t.Fatalf("answer %q: expected ErrAborted, got %v", answer, err)
		}
	}
	for _, answer := range []string{"yes\n", "YES\n", "Yes\n", "yEs\r\n"} {
		f := setup(t, answer)
		if err := pipeline.Run(context.Background(), f.opts); err != nil {
			t.Fatalf("answer %q: %v\n%s", answer, err, f.out)
		}
	}
}

// ---- reload ----

func withProm(t *testing.T, f *fixture, p kubetest.FakeProm) {
	t.Helper()
	p.Pod, p.Namespace, p.ConfigMap, p.Key = "prometheus-0", ns, cmn, key
	kubetest.SeedPrometheus(t, f.state, p, f.orig)
}

func TestReloadWithReloaderSidecar(t *testing.T) {
	f := setup(t, "yes\n")
	withProm(t, f, kubetest.FakeProm{Reloader: true, SyncAfter: 3})
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	p, loaded := kubetest.ReadPrometheus(t, f.state)
	if loaded != f.live(t) || p.Posts != 0 {
		t.Fatalf("prometheus did not end up on the new config without POSTs (posts %d)", p.Posts)
	}
	for _, s := range []string{"reloader sidecar config-reloader", "prometheus-0 runs the new config and its last reload succeeded"} {
		if !strings.Contains(f.out.String(), s) {
			t.Fatalf("output lacks %q:\n%s", s, f.out)
		}
	}
	if strings.Contains(f.out.String(), "unrelated-0") {
		t.Fatal("a pod that does not mount the configmap was considered")
	}
}

func TestReloadWithLifecycleAPI(t *testing.T) {
	f := setup(t, "yes\nyes\n")
	withProm(t, f, kubetest.FakeProm{Lifecycle: true, SyncAfter: 2})
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	p, loaded := kubetest.ReadPrometheus(t, f.state)
	if loaded != f.live(t) || p.Posts < 3 {
		t.Fatalf("expected repeated POST /-/reload until the file synced; posts %d", p.Posts)
	}
}

func TestReloadDeclined(t *testing.T) {
	f := setup(t, "yes\n\n")
	withProm(t, f, kubetest.FakeProm{Lifecycle: true})
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if p, loaded := kubetest.ReadPrometheus(t, f.state); p.Posts != 0 || loaded != f.orig {
		t.Fatal("reload happened although it was declined")
	}
	if !strings.Contains(f.out.String(), "not reloading") {
		t.Fatalf("output:\n%s", f.out)
	}
}

func TestReloadNoWayToReload(t *testing.T) {
	f := setup(t, "yes\n")
	withProm(t, f, kubetest.FakeProm{})
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if !strings.Contains(f.out.String(), "cannot reload by itself") || !strings.Contains(f.out.String(), "delete pod prometheus-0") {
		t.Fatalf("output:\n%s", f.out)
	}
}

func TestReloadRejectedConfig(t *testing.T) {
	f := setup(t, "yes\n")
	withProm(t, f, kubetest.FakeProm{Reloader: true, SyncAfter: 1, RejectNew: true})
	err := pipeline.Run(context.Background(), f.opts)
	if err == nil || !strings.Contains(err.Error(), "did not confirm the new config") {
		t.Fatalf("expected reload failure, got %v", err)
	}
	if !strings.Contains(f.out.String(), "rejected the new config") || !strings.Contains(f.out.String(), "roll back") {
		t.Fatalf("output:\n%s", f.out)
	}
}

func TestReloadTimeout(t *testing.T) {
	f := setup(t, "yes\n")
	f.opts.Reload.Timeout = 100 * time.Millisecond
	withProm(t, f, kubetest.FakeProm{Reloader: true, SyncAfter: 1 << 30})
	err := pipeline.Run(context.Background(), f.opts)
	if err == nil || !strings.Contains(f.out.String(), "has not loaded the new config after") {
		t.Fatalf("expected timeout, got %v\n%s", err, f.out)
	}
	// The patch itself stands, and the rollback is still offered.
	if f.live(t) == f.orig || !strings.Contains(f.out.String(), "If you need to roll back") {
		t.Fatal("rollback instructions missing after a reload failure")
	}
}

func TestReloadForbiddenIsAWarning(t *testing.T) {
	f := setup(t, "yes\n")
	withProm(t, f, kubetest.FakeProm{Reloader: true, Forbidden: true})
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if !strings.Contains(f.out.String(), "no permission to read through the pod proxy") {
		t.Fatalf("output:\n%s", f.out)
	}
}

// ---- remove targets ----

func TestRemoveTargets(t *testing.T) {
	b, err := os.ReadFile("../promcfg/testdata/targets.yml")
	if err != nil {
		t.Fatal(err)
	}
	sel := []promcfg.JobTarget{{Job: "dns-node-exporter", Target: "198.51.100.41:9100"}}
	f := setupWith(t, string(b), targetremoval.New(sel), "yes\n")
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	fp, _ := promcfg.Fingerprint(f.live(t))
	if strings.Join(fp["dns-node-exporter"], ",") != "192.0.2.41:9100,198.51.100.40:9100" {
		t.Fatalf("live targets: %v", fp["dns-node-exporter"])
	}
	for _, s := range []string{"hostname=site-a-dns01", "exactly the selected targets are gone", "static targets: 5 before, 4 after"} {
		if !strings.Contains(f.out.String(), s) {
			t.Fatalf("output lacks %q:\n%s", s, f.out)
		}
	}
}

// ---- restore ----

func TestRestorePreviousRun(t *testing.T) {
	f := setup(t, "yes\n")
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("first run: %v\n%s", err, f.out)
	}
	runs, err := pipeline.ListRuns(f.opts.BaseDir)
	if err != nil || len(runs) != 1 || !runs[0].Restorable() {
		t.Fatalf("runs = %+v, %v", runs, err)
	}
	client := f.opts.Kube
	newClient := func(_ context.Context, kubeContext string) (*kube.Client, error) {
		if kubeContext != "fake-ctx" {
			t.Fatalf("restore used context %q", kubeContext)
		}
		return client, nil
	}

	restoreOnce := func(answers string, at time.Time) (*bytes.Buffer, error) {
		prep, err := restore.Prepare(context.Background(), runs[0], newClient)
		if err != nil {
			t.Fatal(err)
		}
		out := &bytes.Buffer{}
		opts := f.opts
		opts.Kube, opts.RawYAML, opts.CM, opts.Change = prep.Kube, prep.RawYAML, prep.CM, prep.Change
		opts.RestoredFrom, opts.Now, opts.Out, opts.In = runs[0].Name(), at, out, strings.NewReader(answers)
		return out, pipeline.Run(context.Background(), opts)
	}

	out, err := restoreOnce("yes\n", t0.Add(time.Minute))
	if err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	if f.live(t) != f.orig {
		t.Fatal("restore did not bring back the original config byte for byte")
	}
	for _, s := range []string{"unchanged since that run", "+ job dns-tech-bind-exporter"} {
		if !strings.Contains(out.String(), s) {
			t.Fatalf("output lacks %q:\n%s", s, out)
		}
	}
	// Restoring again: nothing to do.
	if _, err := restoreOnce("yes\n", t0.Add(2*time.Minute)); !errors.Is(err, pipeline.ErrNoChange) {
		t.Fatalf("second restore: expected ErrNoChange, got %v", err)
	}
	// The restore is itself a run that can be undone; the second restore had
	// nothing to change, so its folder was deleted.
	runs2, _ := pipeline.ListRuns(f.opts.BaseDir)
	if len(runs2) != 2 || runs2[0].Feature != "restore" || runs2[0].RestoredFrom != runs[0].Name() || !runs2[0].Restorable() {
		t.Fatalf("runs after restore: %+v", runs2)
	}
}

func TestRestoreWarnsAboutLaterChanges(t *testing.T) {
	f := setup(t, "yes\n")
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatal(err)
	}
	// Someone edits the ConfigMap after the run.
	edited := strings.Replace(f.live(t), "localhost:9090", "localhost:9091", 1)
	kubetest.Seed(t, f.state, ns, cmn, key, edited, "500")
	runs, _ := pipeline.ListRuns(f.opts.BaseDir)
	prep, err := restore.Prepare(context.Background(), runs[0], func(context.Context, string) (*kube.Client, error) { return f.opts.Kube, nil })
	if err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	opts := f.opts
	opts.Kube, opts.RawYAML, opts.CM, opts.Change = prep.Kube, prep.RawYAML, prep.CM, prep.Change
	opts.Now, opts.Out, opts.In = t0.Add(time.Minute), out, strings.NewReader("no\n")
	if err := pipeline.Run(context.Background(), opts); !errors.Is(err, pipeline.ErrAborted) {
		t.Fatalf("got %v", err)
	}
	if !strings.Contains(out.String(), "changed after that run") {
		t.Fatalf("output:\n%s", out)
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// writeFakePromtool writes a promtool that prints an error and exits with
// code, and returns its path.
func writeFakePromtool(t *testing.T, code int) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "promtool")
	script := "#!/bin/sh\necho 'FAILED: fake promtool error'\nexit " + strconv.Itoa(code) + "\n"
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin
}
