package pipeline_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/kube/kubetest"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/restore"
)

// svcPod is a running pod with labels, ready or not.
func svcPod(name string, ready bool, labels map[string]any) map[string]any {
	status := "False"
	if ready {
		status = "True"
	}
	return map[string]any{
		"metadata": map[string]any{"name": name, "labels": labels},
		"status": map[string]any{"phase": "Running", "conditions": []any{
			map[string]any{"type": "PodScheduled", "status": "True"},
			map[string]any{"type": "Ready", "status": status},
		}},
	}
}

// seedServicePods seeds two ready stable pods of app api, a canary one that is
// not ready, and pods a Service never sends traffic to.
func seedServicePods(t *testing.T, state string) {
	t.Helper()
	done := svcPod("api-job", false, map[string]any{"app": "api", "track": "done"})
	done["status"].(map[string]any)["phase"] = "Succeeded"
	evicted := svcPod("api-evicted", false, map[string]any{"app": "api", "track": "evicted"})
	evicted["status"].(map[string]any)["phase"] = "Failed"
	leaving := svcPod("api-old", true, map[string]any{"app": "api", "track": "old"})
	leaving["metadata"].(map[string]any)["deletionTimestamp"] = "2026-12-28T10:00:00Z"
	kubetest.SeedPods(t, state,
		svcPod("api-1", true, map[string]any{"app": "api", "track": "stable"}),
		svcPod("api-2", true, map[string]any{"app": "api", "track": "stable"}),
		svcPod("api-canary", false, map[string]any{"app": "api", "track": "canary"}),
		svcPod("web-1", true, map[string]any{"app": "web"}),
		done, evicted, leaving)
}

func TestServiceSelectorPods(t *testing.T) {
	const old = "  selector:\n    app: api\n"
	const before = "(before: 3 pods, 2 ready)"
	for _, tc := range []struct {
		name  string
		edits [][2]string
		want  string // "" when nothing is checked
	}{
		{"matches", [][2]string{{old, "  selector:\n    app: web\n"}},
			"✔ the new selector matches 1 pod, 1 ready " + before},
		{"every label must match", [][2]string{{old, old + "    track: stable\n"}},
			"✔ the new selector matches 2 pods, 2 ready " + before},
		{"typo", [][2]string{{old, "  selector:\n    app: apii\n    track: stable\n"}},
			"⚠ no pod matches the new selector app=apii,track=stable: the Service will have no endpoints " + before},
		{"none ready", [][2]string{{old, old + "    track: canary\n"}},
			"⚠ the new selector matches 1 pod, none ready: the Service will have no ready endpoints until one is " + before},
		{"none ready, but published", [][2]string{{old, "  publishNotReadyAddresses: true\n" + old + "    track: canary\n"}},
			"✔ the new selector matches 1 pod, 0 ready " + before},
		{"finished pods do not count", [][2]string{{old, old + "    track: done\n"}},
			"⚠ no pod matches the new selector app=api,track=done"},
		{"failed pods do not count", [][2]string{{old, old + "    track: evicted\n"}},
			"⚠ no pod matches the new selector app=api,track=evicted: the Service will have no endpoints " + before},
		{"pods being deleted do not count", [][2]string{{old, old + "    track: old\n"}},
			"⚠ no pod matches the new selector app=api,track=old"},
		{"selector unchanged", [][2]string{{"team: core", "team: sre"}}, ""},
		{"selector removed", [][2]string{{old, ""}}, ""},
		{"ExternalName", [][2]string{{old, "  selector:\n    app: apii\n"}, {"type: ClusterIP", "type: ExternalName\n  externalName: api.example.com"}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupObject(t, "yes\n", tc.edits...)
			seedServicePods(t, f.state)
			// Never blocks: the edit applies whatever the pods are.
			if err := pipeline.Run(context.Background(), f.opts); err != nil {
				t.Fatalf("%v\n%s", err, f.out)
			}
			out := f.out.String()
			if tc.want == "" {
				if strings.Contains(out, "new selector") {
					t.Fatalf("checked the selector:\n%s", out)
				}
				return
			}
			// Step 7 still warns that the change applies at once.
			f.mustSay(t, out, tc.want, "⚠ the selector changes which pods get the traffic, at once")
			if strings.Index(out, tc.want) > strings.Index(out, "Server-side dry run") {
				t.Fatalf("said after the checks:\n%s", out)
			}
		})
	}
}

func TestServiceSelectorAdded(t *testing.T) {
	f := setupObject(t, "yes\n", [2]string{"  type: ClusterIP", "  selector:\n    app: web\n  type: ClusterIP"})
	seedServicePods(t, f.state)
	obj := f.svc(t)
	delete(obj["spec"].(map[string]any), "selector")
	kubetest.SeedObject(t, f.state, "apps", obj)
	var err error
	if f.opts.RawYAML, err = f.opts.Kube.GetYAML(context.Background(), "apps", "service/api"); err != nil {
		t.Fatal(err)
	}
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	f.mustSay(t, f.out.String(), "✔ the new selector matches 1 pod, 1 ready (before: no selector)")
}

func TestServiceSelectorWithoutRBAC(t *testing.T) {
	// Not allowed to list pods: said, and the edit goes on.
	f := setupObject(t, "yes\n", [2]string{"    app: api\n  type", "    app: web\n  type"})
	kubetest.ForbidList(t, f.state, "pods")
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	f.mustSay(t, f.out.String(), "⚠ could not check which pods the new selector matches: ", "pods is forbidden", "service patched")
}

func TestServiceSelectorRollback(t *testing.T) {
	f := setupObject(t, "yes\n", [2]string{"    app: api\n  type", "    app: apii\n  type"})
	seedServicePods(t, f.state)
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	runs, _ := pipeline.ListRuns(f.opts.BaseDir)
	prep, err := restore.Prepare(context.Background(), runs[0], func(context.Context, string) (*kube.Client, error) { return f.opts.Kube, nil })
	if err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	opts := f.opts
	opts.RawYAML, opts.Change, opts.RestoredFrom = prep.RawYAML, prep.Change, runs[0].Name()
	opts.Now, opts.Out, opts.In = t0.Add(time.Minute), out, strings.NewReader("yes\n")
	if err := pipeline.Run(context.Background(), opts); err != nil {
		t.Fatalf("rollback: %v\n%s", err, out)
	}
	f.mustSay(t, out.String(), "✔ the new selector matches 3 pods, 2 ready (before: 0 pods, 0 ready)")
}
