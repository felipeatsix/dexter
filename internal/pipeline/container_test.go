package pipeline_test

import (
	"bytes"
	"context"
	"encoding/json"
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
)

var apiEnv = []any{
	map[string]any{"name": "LOG_LEVEL", "value": "info"},
	map[string]any{"name": "DB_PASSWORD", "valueFrom": map[string]any{"secretKeyRef": map[string]any{"name": "db", "key": "password"}}},
}

// setupContainer seeds deployment/api with one container, api, and edits
// sections of it: the editor applies each pair of replacements once.
func setupContainer(t *testing.T, sections []string, answers string, pairs ...[2]string) *wlFixture {
	t.Helper()
	client, state := kubetest.New(t)
	kubetest.SeedWorkload(t, state, "apps", kubetest.FakeWorkload{
		Ref: "deployment/api", Replicas: 2, Strategy: "RollingUpdate", ResourceVersion: 4,
		Containers: []kubetest.FakeContainer{{
			Name: "api", Image: "registry.example/shop/api:1.4.1", Env: apiEnv,
			Resources: map[string]any{"requests": map[string]any{"cpu": "250m"}},
		}},
	})
	kubetest.SeedSecret(t, state, "apps", "db", "password")
	kubetest.SeedData(t, state, "apps", "flags", map[string]string{"FEATURE_X": "on"}, "1")
	raw, err := client.GetYAML(context.Background(), "apps", "deployment/api")
	if err != nil {
		t.Fatal(err)
	}
	change := editkey.Container("api", sections, editor.Custom("fake-editor"))
	opened := 0
	change.Open = func(_ context.Context, _, path string) error {
		opened++
		if opened > 1 {
			t.Fatal("the editor opened again")
		}
		b, _ := os.ReadFile(path)
		text := string(b)
		for _, pr := range pairs {
			if !strings.Contains(text, pr[0]) {
				t.Fatalf("the editor text lacks %q:\n%s", pr[0], text)
			}
			text = strings.Replace(text, pr[0], pr[1], 1)
		}
		return os.WriteFile(path, []byte(text), 0o600)
	}
	out := &bytes.Buffer{}
	return &wlFixture{state: state, out: out, opts: pipeline.Options{
		Kube: client, Namespace: "apps", Workload: "deployment/api", Container: "api", Sections: sections,
		RawYAML: raw, Change: change,
		BaseDir: t.TempDir(), Now: t0,
		In: strings.NewReader(answers), Out: out,
		Restart: pipeline.RestartOptions{Timeout: time.Minute},
	}}
}

func (f *wlFixture) container(t *testing.T) kubetest.FakeContainer {
	t.Helper()
	return kubetest.ReadWorkload(t, f.state, "apps", "deployment/api").Containers[0]
}

func TestEditContainerImageAndEnvInOnePatch(t *testing.T) {
	f := setupContainer(t, []string{"image", "env"}, "yes\n",
		[2]string{"api:1.4.1", "api:1.5.0"},
		[2]string{"env:\n", "env:\n  - name: FEATURE_X\n    valueFrom:\n      configMapKeyRef: {name: flags, key: FEATURE_X}\n"})
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if testing.Verbose() {
		t.Log(f.out.String())
	}
	f.mustSay(t, f.out.String(),
		"Extract the image and env of container api",
		"~ image  registry.example/shop/api:1.4.1 → registry.example/shop/api:1.5.0",
		"+ env FEATURE_X  from configmap flags/FEATURE_X",
		"the 2 ConfigMap/Secret reference(s) of env and envFrom resolve",
		"deployment/api rolled out")
	w := kubetest.ReadWorkload(t, f.state, "apps", "deployment/api")
	c := w.Containers[0]
	if w.Patches != 1 || c.Image != "registry.example/shop/api:1.5.0" || len(c.Env) != 3 {
		t.Fatalf("workload = %+v", w)
	}
	if !reflect.DeepEqual(c.Resources, map[string]any{"requests": map[string]any{"cpu": "250m"}}) {
		t.Fatalf("resources were touched: %v", c.Resources)
	}
	m := f.meta(t)
	var sel []string
	_ = json.Unmarshal(m.Selection, &sel)
	if m.Feature != "edit-container" || strings.Join(sel, ",") != "image,env" || m.Field() != "the image and env of container api" {
		t.Fatalf("run.json = %+v (%v)", m, sel)
	}

	// Roll it back: image and env as before, in one patch.
	runs, _ := pipeline.ListRuns(f.opts.BaseDir)
	prep, err := restore.Prepare(context.Background(), runs[0], func(context.Context, string) (*kube.Client, error) { return f.opts.Kube, nil })
	if err != nil {
		t.Fatal(err)
	}
	out2 := &bytes.Buffer{}
	opts := f.opts
	opts.RawYAML, opts.Change, opts.RestoredFrom, opts.Sections = prep.RawYAML, prep.Change, runs[0].Name(), runs[0].ContainerSections()
	opts.Now, opts.Out, opts.In = t0.Add(time.Minute), out2, strings.NewReader("yes\n")
	if err := pipeline.Run(context.Background(), opts); err != nil {
		t.Fatalf("rollback: %v\n%s", err, out2)
	}
	if c := f.container(t); c.Image != "registry.example/shop/api:1.4.1" || !reflect.DeepEqual(c.Env, apiEnv) {
		t.Fatalf("after rollback: %+v", c)
	}
}

func TestEditContainerGuardIsPerSection(t *testing.T) {
	ciDeploy := func(f *wlFixture) {
		w := kubetest.ReadWorkload(t, f.state, "apps", "deployment/api")
		w.Containers[0].Image = "registry.example/shop/api:1.4.9"
		kubetest.SeedWorkload(t, f.state, "apps", w)
	}
	// A CI deploy changes the image during a resources edit: it still applies.
	f := setupContainer(t, []string{"resources"}, "yes\n", [2]string{"cpu: 250m", "cpu: 500m"})
	ciDeploy(f)
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if c := f.container(t); c.Image != "registry.example/shop/api:1.4.9" {
		t.Fatalf("the deploy was undone: %s", c.Image)
	}
	// The same deploy during an image edit: refused, the deploy stays.
	f = setupContainer(t, []string{"image"}, "yes\n", [2]string{"api:1.4.1", "api:1.5.0"})
	ciDeploy(f)
	if err := pipeline.Run(context.Background(), f.opts); err == nil {
		t.Fatal("patched over a newer image")
	}
	f.mustSay(t, f.out.String(), "testing value /spec/template/spec/containers/0/image failed")
	if c := f.container(t); c.Image != "registry.example/shop/api:1.4.9" {
		t.Fatalf("image = %s", c.Image)
	}
}

func TestEditContainerRefusesASectionSetMeanwhile(t *testing.T) {
	// The container has no resources and no env when dexter reads it.
	bare := func(f *wlFixture) kubetest.FakeWorkload {
		w := kubetest.ReadWorkload(t, f.state, "apps", "deployment/api")
		w.Containers[0].Resources, w.Containers[0].Env = nil, nil
		kubetest.SeedWorkload(t, f.state, "apps", w)
		raw, err := f.opts.Kube.GetYAML(context.Background(), "apps", "deployment/api")
		if err != nil {
			t.Fatal(err)
		}
		f.opts.RawYAML = raw
		return w
	}

	// Someone else sets a memory limit before you apply yours.
	f := setupContainer(t, []string{"resources"}, "yes\n", [2]string{"limits: {}", "limits:\n    memory: 256Mi"})
	w := bare(f)
	theirs := map[string]any{"limits": map[string]any{"memory": "1Gi"}}
	w.Containers[0].Resources = theirs
	kubetest.SeedWorkload(t, f.state, "apps", w)
	err := pipeline.Run(context.Background(), f.opts)
	if got := f.container(t).Resources; !reflect.DeepEqual(got, theirs) {
		t.Errorf("overwrote their resources: %v", got)
	}
	if err == nil || errors.Is(err, pipeline.ErrAborted) {
		t.Errorf("resources: got %v, want a refused patch", err)
	}

	// Someone else sets a variable before you apply yours.
	f = setupContainer(t, []string{"env"}, "yes\n", [2]string{"env: []", "env:\n  - name: MINE\n    value: \"1\""})
	w = bare(f)
	w.Containers[0].Env = []any{map[string]any{"name": "THEIRS", "value": "1"}}
	kubetest.SeedWorkload(t, f.state, "apps", w)
	err = pipeline.Run(context.Background(), f.opts)
	if got := f.container(t).Env; !reflect.DeepEqual(got, w.Containers[0].Env) {
		t.Errorf("overwrote their env: %v", got)
	}
	if err == nil || errors.Is(err, pipeline.ErrAborted) {
		t.Errorf("env: got %v, want a refused patch", err)
	}
}

func TestEditContainerRefusals(t *testing.T) {
	// Deleting env: is refused (env: [] removes every variable).
	f := setupContainer(t, []string{"image", "env"}, "no\n", [2]string{"env:", "nope:"})
	if err := pipeline.Run(context.Background(), f.opts); !errors.Is(err, pipeline.ErrAborted) {
		t.Fatalf("got %v", err)
	}
	f.mustSay(t, f.out.String(), "env is missing: keep it (write env: [] to empty it)")

	// A new reference to a missing ConfigMap key is refused at the checks.
	f = setupContainer(t, []string{"env"}, "yes\n",
		[2]string{"env:\n", "env:\n  - name: X\n    valueFrom:\n      configMapKeyRef: {name: flags, key: NOPE}\n"})
	if err := pipeline.Run(context.Background(), f.opts); err == nil || errors.Is(err, pipeline.ErrAborted) {
		t.Fatalf("got %v", err)
	}
	f.mustSay(t, f.out.String(), "configmap/flags has no key NOPE: new pods would fail to start", "checks failed")
	if f.container(t).Env == nil || len(f.container(t).Env) != 2 {
		t.Fatal("env changed")
	}
}

func TestEditContainerOldResourcesRunRollsBack(t *testing.T) {
	// A run made by "edit resources", before it became "edit a container":
	// its files hold only the resources.
	f := setupContainer(t, []string{"resources"}, "")
	w := kubetest.ReadWorkload(t, f.state, "apps", "deployment/api")
	w.Containers[0].Resources = map[string]any{"requests": map[string]any{"cpu": "500m"}}
	kubetest.SeedWorkload(t, f.state, "apps", w)
	dir := filepath.Join(f.opts.BaseDir, "15-12-2026_10-00-00")
	_ = os.MkdirAll(dir, 0o700)
	write := func(name, text string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("before.api.resources.yaml", "requests:\n  cpu: 250m\nlimits: {}\n")
	write("after.api.resources.yaml", "requests:\n  cpu: 500m\nlimits: {}\n")
	write("rollback-patch.json", "[]")
	meta, _ := json.Marshal(pipeline.RunMeta{Version: 1, Feature: "edit-resources", Context: "fake-ctx", Namespace: "apps",
		Workload: "deployment/api", Container: "api", Status: pipeline.StatusApplied,
		BeforeFile: "before.api.resources.yaml", AfterFile: "after.api.resources.yaml", Items: []string{"edit the resources of container api"}})
	write("run.json", string(meta))

	run, err := pipeline.ReadRun(dir)
	if err != nil {
		t.Fatal(err)
	}
	prep, err := restore.Prepare(context.Background(), run, func(context.Context, string) (*kube.Client, error) { return f.opts.Kube, nil })
	if err != nil {
		t.Fatal(err)
	}
	opts := f.opts
	out := &bytes.Buffer{}
	opts.RawYAML, opts.Change, opts.RestoredFrom, opts.Sections = prep.RawYAML, prep.Change, run.Name(), run.ContainerSections()
	opts.Out, opts.In = out, strings.NewReader("yes\n")
	if err := pipeline.Run(context.Background(), opts); err != nil {
		t.Fatalf("rollback: %v\n%s", err, out)
	}
	f.mustSay(t, out.String(), "unchanged since that run", "~ requests.cpu  500m → 250m")
	if got := f.container(t).Resources; !reflect.DeepEqual(got, map[string]any{"requests": map[string]any{"cpu": "250m"}}) {
		t.Fatalf("after rollback: %v", got)
	}
}
