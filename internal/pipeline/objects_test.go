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
)

func seedService(t *testing.T, state string) {
	t.Helper()
	kubetest.SeedObject(t, state, "apps", map[string]any{
		"apiVersion": "v1", "kind": "Service",
		"metadata": map[string]any{
			"name": "api", "namespace": "apps", "resourceVersion": "77", "uid": "u-1",
			"labels": map[string]any{"app": "api"},
			"annotations": map[string]any{
				"kubectl.kubernetes.io/last-applied-configuration": `{"big":"blob"}`,
				"team": "core",
			},
		},
		"spec": map[string]any{
			"type":     "ClusterIP",
			"selector": map[string]any{"app": "api"},
			"ports":    []any{map[string]any{"name": "http", "port": 80, "targetPort": 8080, "protocol": "TCP"}},
		},
		"status": map[string]any{"loadBalancer": map[string]any{}},
	})
}

// setupObject edits service/api: the editor replaces old with new in the text
// it opens on, once per pair.
func setupObject(t *testing.T, answers string, pairs ...[2]string) *wlFixture {
	t.Helper()
	client, state := kubetest.New(t)
	seedService(t, state)
	raw, err := client.GetYAML(context.Background(), "apps", "service/api")
	if err != nil {
		t.Fatal(err)
	}
	change := editkey.Object("service/api", editor.Custom("fake-editor"))
	change.Open = func(_ context.Context, _, path string) error {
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
		Kube: client, Namespace: "apps", Resource: "service/api",
		RawYAML: raw, Change: change,
		BaseDir: t.TempDir(), Now: t0,
		In: strings.NewReader(answers), Out: out,
		Restart: pipeline.RestartOptions{Timeout: time.Second, Interval: 5 * time.Millisecond},
	}}
}

func (f *wlFixture) svc(t *testing.T) map[string]any {
	t.Helper()
	return kubetest.ReadObject(t, f.state, "apps", "service/api")
}

func TestEditObjectAddsAPortWithDefaults(t *testing.T) {
	// A new port without a protocol: the server adds TCP, which dexter shows
	// at the dry run and expects at the verify.
	f := setupObject(t, "yes\n", [2]string{"      targetPort: 8080\n", "      targetPort: 8080\n    - name: metrics\n      port: 9090\n"})
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	if testing.Verbose() {
		t.Log(f.out.String())
	}
	f.mustSay(t, f.out.String(),
		"service: apps/api", "edits: spec, labels and annotations",
		"only spec, labels and annotations: the dry run checks the rest",
		"the API server fills in defaults", "+ spec.ports.1.protocol  TCP",
		`+ spec.ports.1  {"name":"metrics","port":9090}`,
		"clients of a port you change or remove lose it at once",
		"live service holds the new content",
		"a Service change applies at once")
	ports := f.svc(t)["spec"].(map[string]any)["ports"].([]any)
	want := []any{
		map[string]any{"name": "http", "port": float64(80), "protocol": "TCP", "targetPort": float64(8080)},
		map[string]any{"name": "metrics", "port": float64(9090), "protocol": "TCP"},
	}
	if !reflect.DeepEqual(ports, want) {
		t.Fatalf("ports = %v", ports)
	}
	ann := f.svc(t)["metadata"].(map[string]any)["annotations"].(map[string]any)
	if ann["kubectl.kubernetes.io/last-applied-configuration"] == nil {
		t.Fatal("a hidden annotation was removed")
	}
	m := f.meta(t)
	if m.Feature != "edit-object" || m.Resource != "service/api" || m.Status != pipeline.StatusApplied || m.AppliedFile == "" {
		t.Fatalf("run.json = %+v", m)
	}
	for _, name := range []string{"service-backup.yaml", "before.service-api.yaml", "after.service-api.yaml", "applied.service-api.yaml", "service-after.yaml"} {
		if _, err := os.Stat(filepath.Join(m.Dir, name)); err != nil {
			t.Fatalf("missing %s", name)
		}
	}

	// Roll it back: one port again, and no false "changed after that run"
	// although the server added a default.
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
	f.mustSay(t, out2.String(), "unchanged since that run", "not its side effects")
	if ports := f.svc(t)["spec"].(map[string]any)["ports"].([]any); len(ports) != 1 {
		t.Fatalf("after rollback: %v", ports)
	}
}

func TestEditObjectGuardIsPerPath(t *testing.T) {
	// A teammate changes the same path after dexter read it: refused.
	f := setupObject(t, "yes\n", [2]string{"team: core", "team: sre"})
	obj := f.svc(t)
	obj["metadata"].(map[string]any)["annotations"].(map[string]any)["team"] = "payments"
	kubetest.SeedObject(t, f.state, "apps", obj)
	err := pipeline.Run(context.Background(), f.opts)
	if err == nil || errors.Is(err, pipeline.ErrAborted) {
		t.Fatalf("got %v", err)
	}
	f.mustSay(t, f.out.String(), "testing value /metadata/annotations/team failed", "the service changed after it was read")
	if got := f.svc(t)["metadata"].(map[string]any)["annotations"].(map[string]any)["team"]; got != "payments" {
		t.Fatalf("overwrote the teammate: %v", got)
	}

	// A teammate changes another path: the edit still applies, and theirs stays.
	f = setupObject(t, "yes\n", [2]string{"team: core", "team: sre"})
	obj = f.svc(t)
	obj["metadata"].(map[string]any)["labels"].(map[string]any)["tier"] = "web"
	kubetest.SeedObject(t, f.state, "apps", obj)
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	md := f.svc(t)["metadata"].(map[string]any)
	if md["annotations"].(map[string]any)["team"] != "sre" || md["labels"].(map[string]any)["tier"] != "web" {
		t.Fatalf("metadata = %v", md)
	}
	f.mustSay(t, f.out.String(), "only labels and annotations change")
}

func TestEditObjectRefusesAFieldAddedMeanwhile(t *testing.T) {
	// Both you and a teammate add the same annotation: refused, theirs stays.
	f := setupObject(t, "yes\n", [2]string{"team: core\n", "team: core\n    owner: me\n"})
	obj := f.svc(t)
	obj["metadata"].(map[string]any)["annotations"].(map[string]any)["owner"] = "payments"
	kubetest.SeedObject(t, f.state, "apps", obj)
	err := pipeline.Run(context.Background(), f.opts)
	if got := f.svc(t)["metadata"].(map[string]any)["annotations"].(map[string]any)["owner"]; got != "payments" {
		t.Errorf("overwrote the teammate's annotation: owner = %v", got)
	}
	if err == nil || errors.Is(err, pipeline.ErrAborted) {
		t.Errorf("same annotation: got %v, want a refused patch", err)
	}

	// The object has no annotations and you add one, while a teammate adds
	// another: theirs must not go with the map.
	f = setupObject(t, "yes\n", [2]string{"spec:\n", "  annotations:\n    owner: me\nspec:\n"})
	obj = f.svc(t)
	md := obj["metadata"].(map[string]any)
	delete(md, "annotations")
	kubetest.SeedObject(t, f.state, "apps", obj)
	if f.opts.RawYAML, err = f.opts.Kube.GetYAML(context.Background(), "apps", "service/api"); err != nil {
		t.Fatal(err)
	}
	md["annotations"] = map[string]any{"team": "payments"}
	kubetest.SeedObject(t, f.state, "apps", obj)
	err = pipeline.Run(context.Background(), f.opts)
	if got := f.svc(t)["metadata"].(map[string]any)["annotations"].(map[string]any); got["team"] != "payments" {
		t.Errorf("removed the teammate's annotation: annotations = %v", got)
	}
	if err == nil || errors.Is(err, pipeline.ErrAborted) {
		t.Errorf("first annotation: got %v, want a refused patch", err)
	}
	f.mustSay(t, f.out.String(), "testing value /metadata/annotations failed", "the service changed after it was read")
}

func TestEditObjectWaitsForALoadBalancer(t *testing.T) {
	f := setupObject(t, "yes\n", [2]string{"type: ClusterIP", "type: LoadBalancer"})
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	f.mustSay(t, f.out.String(), "the type changes from ClusterIP to LoadBalancer at once", "a rollback may not get the same address back",
		"a load balancer address: 203.0.113.10")
}

func TestEditObjectRefusesWhatItDoesNotEdit(t *testing.T) {
	// The editor adds status: refused, and NO aborts with nothing changed.
	f := setupObject(t, "no\n", [2]string{"spec:\n", "status:\n  x: 1\nspec:\n"})
	if err := pipeline.Run(context.Background(), f.opts); !errors.Is(err, pipeline.ErrAborted) {
		t.Fatalf("got %v\n%s", err, f.out)
	}
	f.mustSay(t, f.out.String(), `"status" cannot be edited here`)
	want := f.svc(t)
	seedService(t, f.state)
	if !reflect.DeepEqual(want, f.svc(t)) {
		t.Fatal("the service changed")
	}
}

// editKind seeds obj in namespace apps and edits it, the editor replacing
// old with new.
func editKind(t *testing.T, obj map[string]any, ref, old, new string) *wlFixture {
	t.Helper()
	client, state := kubetest.New(t)
	kubetest.SeedObject(t, state, "apps", obj)
	k, name, _ := strings.Cut(ref, "/")
	kubectlRef := map[string]string{
		"ingress":                 "ingress.networking.k8s.io",
		"networkpolicy":           "networkpolicy.networking.k8s.io",
		"horizontalpodautoscaler": "horizontalpodautoscaler.autoscaling",
		"poddisruptionbudget":     "poddisruptionbudget.policy",
		"cronjob":                 "cronjob.batch",
	}[k] + "/" + name
	raw, err := client.GetYAML(context.Background(), "apps", kubectlRef)
	if err != nil {
		t.Fatal(err)
	}
	change := editkey.Object(ref, editor.Custom("fake-editor"))
	change.Open = func(_ context.Context, _, path string) error {
		b, _ := os.ReadFile(path)
		if !strings.Contains(string(b), old) {
			t.Fatalf("the editor text lacks %q:\n%s", old, b)
		}
		return os.WriteFile(path, []byte(strings.Replace(string(b), old, new, 1)), 0o600)
	}
	out := &bytes.Buffer{}
	f := &wlFixture{state: state, out: out, opts: pipeline.Options{
		Kube: client, Namespace: "apps", Resource: ref,
		RawYAML: raw, Change: change,
		BaseDir: t.TempDir(), Now: t0,
		In: strings.NewReader("yes\n"), Out: out,
		Restart: pipeline.RestartOptions{Timeout: time.Second, Interval: 5 * time.Millisecond},
	}}
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return f
}

func meta(name string, gen int) map[string]any {
	return map[string]any{"name": name, "namespace": "apps", "resourceVersion": "5", "generation": gen}
}

func TestEditObjectIngressClass(t *testing.T) {
	f := editKind(t, map[string]any{
		"apiVersion": "networking.k8s.io/v1", "kind": "Ingress", "metadata": meta("web", 1),
		"spec": map[string]any{"ingressClassName": "nginx", "rules": []any{map[string]any{"host": "shop.example"}}},
	}, "ingress/web", "ingressClassName: nginx", "ingressClassName: traefik")
	f.mustSay(t, f.out.String(), "another Ingress controller serves it", "an address: traefik.lb.example")
	if calls := strings.Join(kubetest.Calls(t, f.state), "\n"); !strings.Contains(calls, "patch ingress.networking.k8s.io/web") {
		t.Fatalf("not patched with its group:\n%s", calls)
	}
}

func TestEditObjectNetworkPolicy(t *testing.T) {
	f := editKind(t, map[string]any{
		"apiVersion": "networking.k8s.io/v1", "kind": "NetworkPolicy", "metadata": meta("deny", 1),
		"spec": map[string]any{"podSelector": map[string]any{}, "policyTypes": []any{"Ingress"}},
	}, "networkpolicy/deny", "    - Ingress\n", "    - Ingress\n    - Egress\n")
	f.mustSay(t, f.out.String(), "applies to traffic at once", "nothing to wait for: it applies at once")
}

func TestEditObjectHPAWaitsForTheController(t *testing.T) {
	f := editKind(t, map[string]any{
		"apiVersion": "autoscaling/v2", "kind": "HorizontalPodAutoscaler", "metadata": meta("api", 3),
		"spec":   map[string]any{"minReplicas": 2, "maxReplicas": 5, "scaleTargetRef": map[string]any{"kind": "Deployment", "name": "api"}},
		"status": map[string]any{"observedGeneration": 3, "currentReplicas": 2, "desiredReplicas": 2},
	}, "horizontalpodautoscaler/api", "maxReplicas: 5", "maxReplicas: 10")
	f.mustSay(t, f.out.String(), "~ spec.maxReplicas  5 → 10", "the HPA may scale api at once",
		"the controller to read the new spec: 2 replicas now, 2 wanted")
}

func TestEditObjectPDB(t *testing.T) {
	f := editKind(t, map[string]any{
		"apiVersion": "policy/v1", "kind": "PodDisruptionBudget", "metadata": meta("api", 1),
		"spec":   map[string]any{"minAvailable": 2, "selector": map[string]any{"matchLabels": map[string]any{"app": "api"}}},
		"status": map[string]any{"observedGeneration": 1, "disruptionsAllowed": 1, "currentHealthy": 3, "desiredHealthy": 2},
	}, "poddisruptionbudget/api", "minAvailable: 2", "minAvailable: 1")
	f.mustSay(t, f.out.String(), "from the next voluntary disruption", "1 disruption(s) allowed · 3 pods healthy, 2 needed")
}

func TestEditObjectCronJob(t *testing.T) {
	cj := map[string]any{
		"apiVersion": "batch/v1", "kind": "CronJob", "metadata": meta("report", 1),
		"spec": map[string]any{"schedule": "0 3 * * *", "suspend": false,
			"jobTemplate": map[string]any{"spec": map[string]any{"template": map[string]any{"spec": map[string]any{}}}}},
		"status": map[string]any{"lastScheduleTime": "2026-12-16T03:00:00Z"},
	}
	f := editKind(t, cj, "cronjob/report", `schedule: 0 3 * * *`, "schedule: 30 2 * * *\n  timeZone: Europe/Lisbon")
	f.mustSay(t, f.out.String(), `schedule "30 2 * * *" (Europe/Lisbon): next job at`, "last scheduled: 2026-12-16T03:00:00Z")

	f = editKind(t, cj, "cronjob/report", "suspend: false", "suspend: true")
	f.mustSay(t, f.out.String(), "no new job starts until suspend is false again", "suspended: no job starts")
}
