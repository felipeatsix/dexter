package resume_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/felipeatsix/dexter/internal/editkey"
	"github.com/felipeatsix/dexter/internal/editor"
	"github.com/felipeatsix/dexter/internal/kube/kubetest"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/resume"
)

func startObject(t *testing.T, ed, answers string) (*fixture, error) {
	t.Helper()
	client, state := kubetest.New(t)
	kubetest.SeedObject(t, state, ns, map[string]any{
		"apiVersion": "v1", "kind": "Service",
		"metadata": map[string]any{"name": "api", "namespace": ns, "resourceVersion": "9", "labels": map[string]any{"app": "api"}},
		"spec":     map[string]any{"type": "ClusterIP", "ports": []any{map[string]any{"port": 80, "protocol": "TCP"}}},
	})
	f := &fixture{client: client, state: state, base: t.TempDir()}
	raw, err := client.GetYAML(context.Background(), ns, "service/api")
	if err != nil {
		t.Fatal(err)
	}
	return f, pipeline.Run(context.Background(), pipeline.Options{
		Kube: client, Namespace: ns, Resource: "service/api",
		RawYAML: raw, Change: editkey.Object("service/api", editor.Custom(ed)),
		BaseDir: f.base, Now: t0,
		In: strings.NewReader(answers), Out: &bytes.Buffer{},
	})
}

func (f *fixture) resumeObject(t *testing.T, run pipeline.RunMeta, answers string) (*bytes.Buffer, error) {
	t.Helper()
	prep, err := resume.Prepare(context.Background(), run, editor.Custom("false"), f.newClient)
	if err != nil {
		return nil, err
	}
	out := &bytes.Buffer{}
	return out, pipeline.Run(context.Background(), pipeline.Options{
		Kube: prep.Kube, Namespace: run.Namespace, Resource: run.Resource,
		RawYAML: prep.RawYAML, Change: prep.Change,
		BaseDir: f.base, Now: t0.Add(time.Hour), Resume: &run,
		In: strings.NewReader(answers), Out: out,
	})
}

const (
	svcBefore = "metadata:\n  labels:\n    app: api\nspec:\n  ports:\n    - port: 80\n      protocol: TCP\n  type: ClusterIP\n"
	svcAfter  = "metadata:\n  labels:\n    app: api\n    tier: web\nspec:\n  ports:\n    - port: 80\n      protocol: TCP\n  type: ClusterIP\n"
)

func TestResumeEditObject(t *testing.T) {
	f, err := startObject(t, scriptEditor(t, svcBefore, svcAfter), "save\n")
	if !errors.Is(err, pipeline.ErrSaved) {
		t.Fatalf("got %v", err)
	}
	// Status changes (here only the resourceVersion) do not block a resume.
	obj := kubetest.ReadObject(t, f.state, ns, "service/api")
	obj["metadata"].(map[string]any)["resourceVersion"] = "12"
	kubetest.SeedObject(t, f.state, ns, obj)

	out, err := f.resumeObject(t, f.run(t, 0), "yes\n")
	if err != nil {
		t.Fatalf("resume: %v\n%s", err, out)
	}
	labels := kubetest.ReadObject(t, f.state, ns, "service/api")["metadata"].(map[string]any)["labels"].(map[string]any)
	if labels["tier"] != "web" {
		t.Fatalf("labels = %v", labels)
	}
}

func TestStaleObjectRunCannotBeResumed(t *testing.T) {
	f, err := startObject(t, scriptEditor(t, svcBefore, svcAfter), "save\n")
	if !errors.Is(err, pipeline.ErrSaved) {
		t.Fatal(err)
	}
	// A change elsewhere in the spec: resuming would undo it, so it is refused.
	obj := kubetest.ReadObject(t, f.state, ns, "service/api")
	obj["spec"].(map[string]any)["type"] = "NodePort"
	kubetest.SeedObject(t, f.state, ns, obj)
	_, err = f.resumeObject(t, f.run(t, 0), "yes\n")
	var cannot *resume.CannotResume
	if !errors.As(err, &cannot) || !strings.Contains(err.Error(), "spec.type") {
		t.Fatalf("got %v", err)
	}
}
