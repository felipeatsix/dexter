package pipeline_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/felipeatsix/dexter/internal/editkey"
	"github.com/felipeatsix/dexter/internal/editor"
	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/kube/kubetest"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/restore"
	"github.com/felipeatsix/dexter/internal/workload"
)

const apiResources = "requests:\n  cpu: 250m\n  memory: 256Mi\nlimits:\n  cpu: \"1\"\n  memory: 512Mi\n"

type wlFixture struct {
	opts  pipeline.Options
	state string
	out   *bytes.Buffer
}

// setupWorkload seeds deployment/api (a sidecar, then the api container) and
// returns options that edit the api container's resources: the editor
// writes each of edits in turn.
func setupWorkload(t *testing.T, w kubetest.FakeWorkload, answers string, edits ...string) *wlFixture {
	t.Helper()
	client, state := kubetest.New(t)
	if w.Ref == "" {
		w.Ref = "deployment/api"
	}
	if w.Strategy == "" {
		w.Strategy = "RollingUpdate"
	}
	w.Replicas, w.ResourceVersion = 3, 10
	w.Containers = []kubetest.FakeContainer{
		{Name: "istio-proxy"},
		{Name: "api", Resources: map[string]any{
			"requests": map[string]any{"cpu": "250m", "memory": "256Mi"},
			"limits":   map[string]any{"cpu": "1", "memory": "512Mi"},
		}},
	}
	kubetest.SeedWorkload(t, state, "apps", w)
	raw, err := client.GetYAML(context.Background(), "apps", w.Ref)
	if err != nil {
		t.Fatal(err)
	}
	change := editkey.Container("api", []string{"resources"}, editor.Custom("fake-editor"))
	change.Open = func(_ context.Context, _, path string) error {
		if len(edits) == 0 {
			t.Fatal("the editor opened once too often")
		}
		b, _ := os.ReadFile(path)
		if string(b) != workload.FromResourcesText(apiResources) && !strings.Contains(string(b), "cpu: 3") {
			t.Fatalf("the editor opened on:\n%s", b)
		}
		err := os.WriteFile(path, []byte(workload.FromResourcesText(edits[0])), 0o600)
		edits = edits[1:]
		return err
	}
	out := &bytes.Buffer{}
	return &wlFixture{state: state, out: out, opts: pipeline.Options{
		Kube: client, Namespace: "apps", Workload: w.Ref, Container: "api", Sections: []string{"resources"},
		RawYAML: raw, Change: change,
		BaseDir: t.TempDir(), Now: t0,
		In: strings.NewReader(answers), Out: out,
		Restart: pipeline.RestartOptions{Timeout: time.Minute},
	}}
}

func (f *wlFixture) api(t *testing.T) map[string]any {
	t.Helper()
	return kubetest.ReadWorkload(t, f.state, "apps", f.opts.Workload).Containers[1].Resources
}

func (f *wlFixture) meta(t *testing.T) pipeline.RunMeta {
	t.Helper()
	m, err := pipeline.ReadRun(filepath.Join(f.opts.BaseDir, "16-12-2026_09-05-07"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func (f *wlFixture) mustSay(t *testing.T, out string, wants ...string) {
	t.Helper()
	for _, s := range wants {
		if !strings.Contains(out, s) {
			t.Fatalf("output lacks %q:\n%s", s, out)
		}
	}
}

const newResources = "requests:\n  cpu: 500m\n  memory: 256Mi\nlimits:\n  cpu: 1000m\n  memory: 1Gi\n"

func TestEditResourcesAppliesAndRollsOut(t *testing.T) {
	f := setupWorkload(t, kubetest.FakeWorkload{}, "yes\n", newResources)
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	want := map[string]any{
		"requests": map[string]any{"cpu": "500m", "memory": "256Mi"},
		"limits":   map[string]any{"cpu": "1000m", "memory": "1Gi"},
	}
	if got := f.api(t); !reflect.DeepEqual(got, want) {
		t.Fatalf("live resources = %v", got)
	}
	if w := kubetest.ReadWorkload(t, f.state, "apps", "deployment/api"); w.Patches != 1 || w.Containers[0].Resources != nil && len(w.Containers[0].Resources) > 0 {
		t.Fatalf("workload after: %+v", w)
	}
	out := f.out.String()
	if testing.Verbose() {
		t.Log(out)
	}
	f.mustSay(t, out,
		"deployment: apps/api", "container: api", "Extract the resources of container api",
		"~ requests.cpu  250m → 500m", "~ limits.memory  512Mi → 1Gi",
		"applying replaces the pods of deployment/api with a rolling update (3 pods · RollingUpdate)",
		"every request is within its limit",
		"deployment/api rolled out")
	if strings.Contains(out, "limits.cpu") {
		t.Fatalf("1 and 1000m are the same limit:\n%s", out)
	}
	m := f.meta(t)
	if m.Status != pipeline.StatusApplied || m.Workload != "deployment/api" || m.Container != "api" || m.Feature != "edit-container" ||
		len(m.Restarts) != 1 || m.Restarts[0].Result != pipeline.RestartRolledOut || m.ConfigMap != "" {
		t.Fatalf("run.json = %+v", m)
	}
	for _, name := range []string{"deployment-backup.yaml", "before.api.yaml", "after.api.yaml", "edit.api.yaml", "deployment-after.yaml", "rollback-patch.json", "summary.txt"} {
		if _, err := os.Stat(filepath.Join(m.Dir, name)); err != nil {
			t.Fatalf("missing %s", name)
		}
	}

	// Roll it back: the old resources come back, through the same pipeline.
	runs, _ := pipeline.ListRuns(f.opts.BaseDir)
	prep, err := restore.Prepare(context.Background(), runs[0], func(context.Context, string) (*kube.Client, error) { return f.opts.Kube, nil })
	if err != nil {
		t.Fatal(err)
	}
	out2 := &bytes.Buffer{}
	opts := f.opts
	opts.RawYAML, opts.Change, opts.RestoredFrom = prep.RawYAML, prep.Change, runs[0].Name()
	opts.Now, opts.Out, opts.In = t0.Add(time.Minute), out2, strings.NewReader("yes\n")
	if err := pipeline.Run(context.Background(), opts); err != nil {
		t.Fatalf("rollback: %v\n%s", err, out2)
	}
	f.mustSay(t, out2.String(), "unchanged since that run", "~ requests.cpu  500m → 250m")
	original := map[string]any{
		"requests": map[string]any{"cpu": "250m", "memory": "256Mi"},
		"limits":   map[string]any{"cpu": "1", "memory": "512Mi"},
	}
	if got := f.api(t); !reflect.DeepEqual(got, original) {
		t.Fatalf("after rollback: %v", got)
	}
}

func TestEditResourcesRefusesAChangeMadeMeanwhile(t *testing.T) {
	f := setupWorkload(t, kubetest.FakeWorkload{}, "yes\n", newResources)
	// Someone else changes the container's resources after dexter read them.
	w := kubetest.ReadWorkload(t, f.state, "apps", "deployment/api")
	w.Containers[1].Resources = map[string]any{"requests": map[string]any{"cpu": "2"}}
	kubetest.SeedWorkload(t, f.state, "apps", w)

	err := pipeline.Run(context.Background(), f.opts)
	if err == nil || errors.Is(err, pipeline.ErrAborted) {
		t.Fatalf("got %v", err)
	}
	f.mustSay(t, f.out.String(), "testing value", "the deployment changed after it was read")
	if w := kubetest.ReadWorkload(t, f.state, "apps", "deployment/api"); w.Patches != 0 {
		t.Fatal("patched over someone else's change")
	}
	if m := f.meta(t); m.Status != pipeline.StatusAborted {
		t.Fatalf("status %s", m.Status)
	}
}

func TestEditResourcesFailedRollout(t *testing.T) {
	f := setupWorkload(t, kubetest.FakeWorkload{FailRollout: true}, "yes\n", newResources)
	err := pipeline.Run(context.Background(), f.opts)
	if err == nil || !strings.Contains(err.Error(), "did not finish rolling out") {
		t.Fatalf("got %v", err)
	}
	f.mustSay(t, f.out.String(), "deployment/api did not roll out", "Rollback a previous run")
	if m := f.meta(t); m.Status != pipeline.StatusApplied || len(m.Restarts) != 1 || m.Restarts[0].Result != pipeline.RestartFailed {
		t.Fatalf("run.json = %+v", m)
	}
}

func TestEditResourcesOnDelete(t *testing.T) {
	f := setupWorkload(t, kubetest.FakeWorkload{Ref: "statefulset/api", Strategy: "OnDelete"}, "yes\n", newResources)
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	f.mustSay(t, f.out.String(), "statefulset: apps/api (container api)", "its pods keep running unchanged until you delete them")
	for _, c := range kubetest.Calls(t, f.state) {
		if strings.Contains(c, "rollout status") {
			t.Fatalf("waited for a rollout that OnDelete never starts: %s", c)
		}
	}
	if m := f.meta(t); len(m.Restarts) != 1 || m.Restarts[0].Result != pipeline.RestartManual {
		t.Fatalf("run.json = %+v", m)
	}
}

func TestEditResourcesRequestAboveLimit(t *testing.T) {
	// The first edit is refused in the editor loop; the second fixes it.
	tooHigh := "requests:\n  cpu: 3\nlimits:\n  cpu: 2\n"
	f := setupWorkload(t, kubetest.FakeWorkload{}, "\nyes\n", tooHigh, newResources)
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	f.mustSay(t, f.out.String(), "requests.cpu (3) is above limits.cpu (2)", "Open the editor again to fix it")

	// Answering no aborts, with nothing changed.
	f = setupWorkload(t, kubetest.FakeWorkload{}, "no\n", tooHigh)
	if err := pipeline.Run(context.Background(), f.opts); !errors.Is(err, pipeline.ErrAborted) {
		t.Fatalf("got %v", err)
	}
	if w := kubetest.ReadWorkload(t, f.state, "apps", "deployment/api"); w.Patches != 0 {
		t.Fatal("patched")
	}
}

func TestEditResourcesSameQuantitiesIsNoChange(t *testing.T) {
	same := "requests:\n  cpu: 0.25\n  memory: 256Mi\nlimits:\n  cpu: 1000m\n  memory: 512Mi\n"
	f := setupWorkload(t, kubetest.FakeWorkload{}, "", same)
	if err := pipeline.Run(context.Background(), f.opts); !errors.Is(err, pipeline.ErrNoChange) {
		t.Fatalf("got %v\n%s", err, f.out)
	}
}

func TestEditResourcesAddsAClaim(t *testing.T) {
	withClaim := apiResources + "claims:\n  - name: gpu\n"
	f := setupWorkload(t, kubetest.FakeWorkload{}, "yes\n", withClaim)
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	f.mustSay(t, f.out.String(), "+ claims  gpu", "· claims gpu")
	claims, _ := f.api(t)["claims"].([]any)
	if len(claims) != 1 || claims[0].(map[string]any)["name"] != "gpu" {
		t.Fatalf("live resources = %v", f.api(t))
	}
}
