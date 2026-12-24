package editkey_test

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
	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/kube/kubetest"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/restore"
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
	opts  pipeline.Options
	state string
	out   *bytes.Buffer
	key   string
}

// setup seeds a ConfigMap with one key and returns options for editing it.
// edits are what the fake editor writes on each opening, in order.
func setup(t *testing.T, key, orig, answers string, edits ...string) *fixture {
	t.Helper()
	client, state := kubetest.New(t)
	raw := kubetest.Seed(t, state, ns, cmn, key, orig, "100")
	cm, err := kube.ParseConfigMap(raw)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	change := editkey.New(key, editor.Custom("fake-editor"))
	change.Open = func(_ context.Context, editor, path string) error {
		if editor != "fake-editor" {
			t.Fatalf("editor %q", editor)
		}
		if n >= len(edits) {
			t.Fatalf("editor opened %d times, only %d edits given", n+1, len(edits))
		}
		// A re-opened editor shows the previous attempt, not the original.
		if n > 0 {
			if b, _ := os.ReadFile(path); string(b) != edits[n-1] {
				t.Fatalf("reopened editor lost the previous edit: %q", b)
			}
		}
		err := os.WriteFile(path, []byte(edits[n]), 0o600)
		n++
		return err
	}
	out := &bytes.Buffer{}
	return &fixture{
		state: state, out: out, key: key,
		opts: pipeline.Options{
			Kube: client, Namespace: ns, ConfigMap: cmn, Key: key,
			RawYAML: raw, CM: cm, Change: change,
			BaseDir: t.TempDir(), Now: t0,
			In: strings.NewReader(answers), Out: out, Promtool: "-",
		},
	}
}

func (f *fixture) live(t *testing.T) string {
	return kubetest.Read(t, f.state, ns, cmn).Data[f.key]
}

func TestEditYAMLKey(t *testing.T) {
	orig := "server:\n  port: 8080   \n  debug: false\n"
	f := setup(t, "app.yaml", orig, "yes\n", "server:\n  port: 9090   \n  debug: false\n")
	kubetest.SeedPods(t, f.state, deploymentPod("api-7d9f8-abcde", "api-7d9f8", "7d9f8", map[string]any{
		"name": "app", "volumeMounts": []any{map[string]any{"name": "cfg", "mountPath": "/etc/app"}},
		"env": []any{map[string]any{"name": "APP_YAML", "valueFrom": map[string]any{"configMapKeyRef": map[string]any{"name": cmn, "key": "app.yaml"}}}},
	}), statefulSetPod("worker-0", "worker", map[string]any{
		"name": "w", "volumeMounts": []any{map[string]any{"name": "cfg", "mountPath": "/etc/app/app.yaml", "subPath": "app.yaml"}},
	}), statefulSetPod("other-0", "other", map[string]any{"name": "o"}))

	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if testing.Verbose() {
		t.Log("\n" + f.out.String())
	}
	if got := f.live(t); got != "server:\n  port: 9090\n  debug: false\n" {
		t.Fatalf("live = %q (YAML should be saved with trailing whitespace stripped)", got)
	}
	out := f.out.String()
	for _, s := range []string{
		"YAML · 3 lines",
		"valid YAML",
		"-  port: 8080",
		"+  port: 9090",
		"Who uses app.yaml",
		"api-7d9f8-abcde/app: mounted at /etc/app · file updated by the kubelet",
		"api-7d9f8-abcde/app: env APP_YAML · sees the change after a restart",
		"worker-0/w: mounted with subPath at /etc/app/app.yaml · sees the change after a restart",
		"rollout restart deployment/api\n",
		"rollout restart statefulset/worker",
	} {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q", s)
		}
	}
	if strings.Contains(out, "other-0") {
		t.Error("a pod that does not use the configmap was listed")
	}
	if strings.Contains(out, "Reload Prometheus") {
		t.Error("prometheus reload step ran for a non-Prometheus key")
	}
	if !t.Failed() {
		return
	}
	t.Log(out)
}

func TestInvalidJSONReopensEditor(t *testing.T) {
	orig := "{\"a\": 1}\n"
	// Enter reopens the editor ([YES/no]); "yes" then applies the patch.
	f := setup(t, "settings.json", orig, "\nyes\n", "{\"a\": 2,}\n", "{\"a\": 2}\n")
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if f.live(t) != "{\"a\": 2}\n" {
		t.Fatalf("live = %q", f.live(t))
	}
	if !strings.Contains(f.out.String(), "not valid JSON: line 1") ||
		!strings.Contains(f.out.String(), "Open the editor again to fix it [YES/no/save]? ") {
		t.Fatalf("output:\n%s", f.out)
	}
}

func TestInvalidAndDeclinedLeavesClusterUntouched(t *testing.T) {
	orig := "a: 1\n"
	f := setup(t, "values.yaml", orig, "no\n", "a: [1\n")
	err := pipeline.Run(context.Background(), f.opts)
	if !errors.Is(err, pipeline.ErrAborted) {
		t.Fatalf("expected ErrAborted, got %v", err)
	}
	// A no aborts the run; its folder stays until `dexter clean`.
	if m, err := pipeline.ReadRun(filepath.Join(f.opts.BaseDir, "16-12-2026_09-05-07")); err != nil || m.Status != pipeline.StatusAborted {
		t.Fatalf("status %q %v", m.Status, err)
	}
	if f.live(t) != orig {
		t.Fatal("configmap changed")
	}
	// The edit is kept so it is not lost.
	b, _ := os.ReadFile(filepath.Join(f.opts.BaseDir, "16-12-2026_09-05-07", "edit.values.yaml"))
	if string(b) != "a: [1\n" {
		t.Fatalf("edit not kept: %q", b)
	}
	for _, c := range kubetest.Calls(t, f.state) {
		if strings.Contains(c, "patch") {
			t.Fatalf("patch call after a declined edit: %s", c)
		}
	}
}

func TestInvalidAndSavedKeepsTheRunPending(t *testing.T) {
	orig := "a: 1\n"
	f := setup(t, "values.yaml", orig, "save\n", "a: [1\n")
	if err := pipeline.Run(context.Background(), f.opts); !errors.Is(err, pipeline.ErrSaved) {
		t.Fatalf("expected ErrSaved, got %v", err)
	}
	if f.live(t) != orig {
		t.Fatal("configmap changed")
	}
	if m, err := pipeline.ReadRun(filepath.Join(f.opts.BaseDir, "16-12-2026_09-05-07")); err != nil || m.Status != pipeline.StatusPending {
		t.Fatalf("status %q %v", m.Status, err)
	}
}

func TestNoEdit(t *testing.T) {
	f := setup(t, "values.yaml", "a: 1\n", "", "a: 1\n")
	if err := pipeline.Run(context.Background(), f.opts); !errors.Is(err, pipeline.ErrNoChange) {
		t.Fatalf("expected ErrNoChange, got %v", err)
	}
	// Nothing to change: the run folder is deleted.
	if _, err := os.Stat(filepath.Join(f.opts.BaseDir, "16-12-2026_09-05-07")); !os.IsNotExist(err) {
		t.Fatalf("run folder kept with nothing to change: %v", err)
	}
}

func TestPlainTextKeepsTrailingSpaces(t *testing.T) {
	orig := "server {\n  listen 80;\n}\n"
	edited := "server {\n  listen 8080;  \n}\n"
	f := setup(t, "nginx.conf", orig, "yes\n", edited)
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if f.live(t) != edited {
		t.Fatalf("plain text was altered: %q", f.live(t))
	}
	if !strings.Contains(f.out.String(), "plain text: no syntax to check") || !strings.Contains(f.out.String(), "no running pod in apps uses nginx.conf") {
		t.Fatalf("output:\n%s", f.out)
	}
}

func TestRestoreAnEdit(t *testing.T) {
	orig := "{\"a\": 1}\n"
	f := setup(t, "settings.json", orig, "yes\n", "{\"a\": 2}\n")
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	runs, err := pipeline.ListRuns(f.opts.BaseDir)
	if err != nil || len(runs) != 1 || runs[0].Feature != "edit" {
		t.Fatalf("runs %+v %v", runs, err)
	}
	prep, err := restore.Prepare(context.Background(), runs[0], func(context.Context, string) (*kube.Client, error) { return f.opts.Kube, nil })
	if err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	opts := f.opts
	opts.Kube, opts.RawYAML, opts.CM, opts.Change = prep.Kube, prep.RawYAML, prep.CM, prep.Change
	opts.Now, opts.Out, opts.In = t0.Add(time.Minute), out, strings.NewReader("yes\n")
	if err := pipeline.Run(context.Background(), opts); err != nil {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	if f.live(t) != orig {
		t.Fatalf("restore did not bring back the original: %q", f.live(t))
	}
	if !strings.Contains(out.String(), "unchanged since that run") || !strings.Contains(out.String(), "valid JSON") {
		t.Fatalf("output:\n%s", out)
	}
}

func deploymentPod(name, rs, hash string, container map[string]any) map[string]any {
	return pod(name, map[string]any{"name": rs, "kind": "ReplicaSet"}, map[string]any{"pod-template-hash": hash}, container)
}

func statefulSetPod(name, sts string, container map[string]any) map[string]any {
	return pod(name, map[string]any{"name": sts, "kind": "StatefulSet"}, nil, container)
}

func pod(name string, owner, labels map[string]any, container map[string]any) map[string]any {
	return map[string]any{
		"metadata": map[string]any{"name": name, "labels": labels, "ownerReferences": []any{owner}},
		"spec": map[string]any{
			"volumes":    []any{map[string]any{"name": "cfg", "configMap": map[string]any{"name": cmn}}},
			"containers": []any{container},
		},
		"status": map[string]any{"phase": "Running"},
	}
}
