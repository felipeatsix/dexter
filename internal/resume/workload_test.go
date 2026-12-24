package resume_test

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/felipeatsix/dexter/internal/editkey"
	"github.com/felipeatsix/dexter/internal/editor"
	"github.com/felipeatsix/dexter/internal/kube/kubetest"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/resume"
)

const (
	before = "resources:\n  requests:\n    cpu: 250m\n  limits: {}\n"
	after  = "resources:\n  requests:\n    cpu: 500m\n  limits:\n    cpu: \"1\"\n"
)

// startResources edits the api container's resources of deployment/api with
// editor, answering answers.
func startResources(t *testing.T, ed, answers string) (*fixture, *bytes.Buffer, error) {
	t.Helper()
	client, state := kubetest.New(t)
	kubetest.SeedWorkload(t, state, ns, kubetest.FakeWorkload{
		Ref: "deployment/api", Replicas: 2, Strategy: "RollingUpdate", ResourceVersion: 5,
		Containers: []kubetest.FakeContainer{{Name: "api", Resources: map[string]any{"requests": map[string]any{"cpu": "250m"}}}},
	})
	f := &fixture{client: client, state: state, base: t.TempDir()}
	raw, err := client.GetYAML(context.Background(), ns, "deployment/api")
	if err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	return f, out, pipeline.Run(context.Background(), pipeline.Options{
		Kube: client, Namespace: ns, Workload: "deployment/api", Container: "api",
		Sections: []string{"resources"},
		RawYAML:  raw, Change: editkey.Container("api", []string{"resources"}, editor.Custom(ed)),
		BaseDir: f.base, Now: t0,
		In: strings.NewReader(answers), Out: out,
		Restart: pipeline.RestartOptions{Timeout: time.Minute},
	})
}

func (f *fixture) resumeResources(t *testing.T, run pipeline.RunMeta, ed, answers string) (*bytes.Buffer, error) {
	t.Helper()
	prep, err := resume.Prepare(context.Background(), run, editor.Custom(ed), f.newClient)
	if err != nil {
		return nil, err
	}
	out := &bytes.Buffer{}
	return out, pipeline.Run(context.Background(), pipeline.Options{
		Kube: prep.Kube, Namespace: run.Namespace, Workload: run.Workload, Container: run.Container, Sections: run.ContainerSections(),
		RawYAML: prep.RawYAML, Change: prep.Change,
		BaseDir: f.base, Now: t0.Add(time.Hour), Resume: &run,
		In: strings.NewReader(answers), Out: out,
		Restart: pipeline.RestartOptions{Timeout: time.Minute},
	})
}

func TestResumeEditResourcesSavedAtApply(t *testing.T) {
	f, out, err := startResources(t, scriptEditor(t, before, after), "save\n")
	if !errors.Is(err, pipeline.ErrSaved) {
		t.Fatalf("got %v\n%s", err, out)
	}
	run := f.run(t, 0)
	if run.Status != pipeline.StatusPending || run.Feature != "edit-container" {
		t.Fatalf("run = %+v", run)
	}
	// Pods becoming ready bump the resourceVersion: that does not stop a
	// resume, only a change to the container's resources does.
	w := kubetest.ReadWorkload(t, f.state, ns, "deployment/api")
	w.ResourceVersion += 3
	kubetest.SeedWorkload(t, f.state, ns, w)

	// The saved edit is reused: an editor that fails proves it never opens.
	out, err = f.resumeResources(t, run, "false", "yes\n")
	if err != nil {
		t.Fatalf("resume: %v\n%s", err, out)
	}
	want := map[string]any{"requests": map[string]any{"cpu": "500m"}, "limits": map[string]any{"cpu": "1"}}
	if got := kubetest.ReadWorkload(t, f.state, ns, "deployment/api").Containers[0].Resources; !reflect.DeepEqual(got, want) {
		t.Fatalf("live = %v", got)
	}
}

func TestStaleResourcesRunCannotBeResumed(t *testing.T) {
	f, _, err := startResources(t, scriptEditor(t, before, after), "save\n")
	if !errors.Is(err, pipeline.ErrSaved) {
		t.Fatal(err)
	}
	w := kubetest.ReadWorkload(t, f.state, ns, "deployment/api")
	w.Containers[0].Resources = map[string]any{"requests": map[string]any{"cpu": "2"}}
	kubetest.SeedWorkload(t, f.state, ns, w)

	_, err = f.resumeResources(t, f.run(t, 0), "false", "yes\n")
	var cannot *resume.CannotResume
	if !errors.As(err, &cannot) || !strings.Contains(err.Error(), "resources of container api") {
		t.Fatalf("got %v", err)
	}
}
