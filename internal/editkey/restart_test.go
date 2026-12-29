package editkey_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/felipeatsix/dexter/internal/kube/kubetest"
	"github.com/felipeatsix/dexter/internal/pipeline"
)

// restartFixture edits app.yaml of a ConfigMap that deployment/api reads
// through an env var and statefulset/worker through a subPath mount: both
// need a restart to see the change. answers starts with the patch's yes.
func restartFixture(t *testing.T, answers string, api, worker kubetest.FakeWorkload) *fixture {
	t.Helper()
	f := setup(t, "app.yaml", "port: 8080\n", answers, "port: 9090\n")
	env := map[string]any{"name": "app", "env": []any{map[string]any{
		"name": "APP_YAML", "valueFrom": map[string]any{"configMapKeyRef": map[string]any{"name": cmn, "key": "app.yaml"}},
	}}}
	sub := map[string]any{"name": "w", "volumeMounts": []any{map[string]any{
		"name": "cfg", "mountPath": "/etc/app/app.yaml", "subPath": "app.yaml",
	}}}
	kubetest.SeedPods(t, f.state,
		deploymentPod("api-7d9f8-abcde", "api-7d9f8", "7d9f8", env),
		statefulSetPod("worker-0", "worker", sub))
	api.Ref, worker.Ref = "deployment/api", "statefulset/worker"
	kubetest.SeedWorkload(t, f.state, ns, api)
	kubetest.SeedWorkload(t, f.state, ns, worker)
	return f
}

func rolling(replicas int) kubetest.FakeWorkload {
	return kubetest.FakeWorkload{Replicas: replicas, Strategy: "RollingUpdate"}
}

// restarts returns the restarts recorded in run.json, as workload=result.
func (f *fixture) restarts(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.opts.BaseDir, t0.Format(pipeline.DirLayout), pipeline.MetaFile))
	if err != nil {
		t.Fatal(err)
	}
	var m pipeline.RunMeta
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	var parts []string
	for _, r := range m.Restarts {
		parts = append(parts, r.Workload+"="+r.Result)
	}
	return strings.Join(parts, " ")
}

func (f *fixture) restarted(t *testing.T, ref string) int {
	t.Helper()
	return kubetest.ReadWorkload(t, f.state, ns, ref).Restarts
}

func (f *fixture) mustContain(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(out, s) {
			t.Errorf("output lacks %q", s)
		}
	}
	if t.Failed() {
		t.Log(out)
	}
}

func TestRestartAfterYes(t *testing.T) {
	f := restartFixture(t, "yes\nyes\nyes\n", rolling(3), rolling(2))
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if f.restarted(t, "deployment/api") != 1 || f.restarted(t, "statefulset/worker") != 1 {
		t.Fatal("both workloads should have been restarted once")
	}
	f.mustContain(t, f.out.String(),
		"Restart deployment/api now (3 pods · RollingUpdate)",
		"deployment/api rolled out: its pods run with the new content",
		"Restart statefulset/worker now (2 pods · RollingUpdate)",
		"statefulset/worker rolled out")
	if got := f.restarts(t); got != "deployment/api=rolled-out statefulset/worker=rolled-out" {
		t.Fatalf("run.json restarts: %s", got)
	}
}

func TestRestartDeclinedPrintsTheCommand(t *testing.T) {
	// Only exactly "yes" restarts: an empty answer and "y" are a no.
	f := restartFixture(t, "yes\n\ny\n", rolling(3), rolling(2))
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if f.restarted(t, "deployment/api")+f.restarted(t, "statefulset/worker") != 0 {
		t.Fatal("nothing should have been restarted")
	}
	f.mustContain(t, f.out.String(),
		"not restarting; when you are ready:",
		"rollout restart deployment/api\n",
		"rollout restart statefulset/worker\n")
	if got := f.restarts(t); got != "deployment/api=declined statefulset/worker=declined" {
		t.Fatalf("run.json restarts: %s", got)
	}
}

func TestFailedRolloutStopsTheOtherRestarts(t *testing.T) {
	api := rolling(3)
	api.FailRollout = true
	f := restartFixture(t, "yes\nyes\nyes\n", api, rolling(2))
	err := pipeline.Run(context.Background(), f.opts)
	if err == nil || !strings.Contains(err.Error(), "deployment/api did not finish restarting") {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if f.restarted(t, "deployment/api") != 1 || f.restarted(t, "statefulset/worker") != 0 {
		t.Fatal("only deployment/api should have been restarted")
	}
	out := f.out.String()
	f.mustContain(t, out,
		"deployment/api did not roll out",
		"Rollback a previous run",
		"not offering the other restarts after a failed rollout",
		"rollout restart statefulset/worker\n")
	if strings.Contains(out, "Restart statefulset/worker now") {
		t.Error("asked to restart another workload after a failed rollout")
	}
	if got := f.restarts(t); got != "deployment/api=failed statefulset/worker=printed" {
		t.Fatalf("run.json restarts: %s", got)
	}
}

func TestNoRestartOnlyPrints(t *testing.T) {
	f := restartFixture(t, "yes\n", rolling(3), rolling(2))
	f.opts.Restart.Skip = true
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if f.restarted(t, "deployment/api")+f.restarted(t, "statefulset/worker") != 0 {
		t.Fatal("nothing should have been restarted")
	}
	out := f.out.String()
	f.mustContain(t, out, "(--no-restart)", "rollout restart deployment/api\n", "rollout restart statefulset/worker\n")
	if strings.Contains(out, "now (") {
		t.Error("asked to restart despite --no-restart")
	}
	if got := f.restarts(t); got != "deployment/api=printed statefulset/worker=printed" {
		t.Fatalf("run.json restarts: %s", got)
	}
}

func TestOnDeleteStatefulSetIsLeftToYou(t *testing.T) {
	worker := kubetest.FakeWorkload{Replicas: 2, Strategy: "OnDelete"}
	f := restartFixture(t, "yes\nyes\n", rolling(3), worker)
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	if f.restarted(t, "deployment/api") != 1 || f.restarted(t, "statefulset/worker") != 0 {
		t.Fatal("only deployment/api should have been restarted")
	}
	f.mustContain(t, f.out.String(),
		"statefulset/worker uses the OnDelete update strategy",
		"-n apps delete pod worker-0\n")
	if got := f.restarts(t); got != "deployment/api=rolled-out statefulset/worker=manual" {
		t.Fatalf("run.json restarts: %s", got)
	}
}

func TestRecreateStrategyIsWarned(t *testing.T) {
	api := kubetest.FakeWorkload{Replicas: 1, Strategy: "Recreate"}
	f := restartFixture(t, "yes\n\n\n", api, rolling(2))
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	f.mustContain(t, f.out.String(),
		"deployment/api uses the Recreate strategy: all its pods stop before new ones start",
		"Restart deployment/api now (1 pod · Recreate)")
}

// asInit moves a pod's container to its init containers.
func asInit(pod map[string]any) map[string]any {
	spec := pod["spec"].(map[string]any)
	spec["initContainers"] = spec["containers"]
	spec["containers"] = []any{map[string]any{"name": "main"}}
	return pod
}

func TestInitContainersNeedARestart(t *testing.T) {
	// An init container ran before the change: even a mounted file, which the
	// kubelet updates, is only read again when the pod is replaced.
	f := setup(t, "app.yaml", "port: 8080\n", "yes\nyes\nyes\n", "port: 9090\n")
	kubetest.SeedPods(t, f.state,
		asInit(deploymentPod("api-7d9f8-abcde", "api-7d9f8", "7d9f8", map[string]any{
			"name": "render", "volumeMounts": []any{map[string]any{"name": "cfg", "mountPath": "/etc/app"}},
		})),
		asInit(statefulSetPod("worker-0", "worker", map[string]any{
			"name": "migrate", "envFrom": []any{map[string]any{"configMapRef": map[string]any{"name": cmn}}},
		})))
	api, worker := rolling(3), rolling(2)
	api.Ref, worker.Ref = "deployment/api", "statefulset/worker"
	kubetest.SeedWorkload(t, f.state, ns, api)
	kubetest.SeedWorkload(t, f.state, ns, worker)
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	f.mustContain(t, f.out.String(),
		"api-7d9f8-abcde/render: init container, mounted at /etc/app · sees the change after a restart",
		"worker-0/migrate: init container, envFrom (all keys as env vars) · sees the change after a restart")
	if f.restarted(t, "deployment/api") != 1 || f.restarted(t, "statefulset/worker") != 1 {
		t.Fatalf("both workloads should have been restarted once:\n%s", f.out)
	}
}

func TestSidecarInitContainerFollowsAMountedFile(t *testing.T) {
	// An init container with restartPolicy Always keeps running next to the
	// others: a mounted file reaches it without a restart.
	f := setup(t, "app.yaml", "port: 8080\n", "yes\n", "port: 9090\n")
	kubetest.SeedPods(t, f.state, asInit(deploymentPod("api-7d9f8-abcde", "api-7d9f8", "7d9f8", map[string]any{
		"name": "proxy", "restartPolicy": "Always",
		"volumeMounts": []any{map[string]any{"name": "cfg", "mountPath": "/etc/app"}},
	})))
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("Run: %v\n%s", err, f.out)
	}
	f.mustContain(t, f.out.String(),
		"api-7d9f8-abcde/proxy: mounted at /etc/app · file updated by the kubelet",
		"no restart needed for the file to change")
}
