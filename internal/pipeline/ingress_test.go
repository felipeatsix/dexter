package pipeline_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/felipeatsix/dexter/internal/editkey"
	"github.com/felipeatsix/dexter/internal/editor"
	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/kube/kubetest"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/restore"
)

// backend is an Ingress backend: a Service and a port, like number: 80.
func backend(service, port string) string {
	return fmt.Sprintf("{service: {name: %s, port: {%s}}}", service, port)
}

// routes is an Ingress's spec for shop.example, from path and backend pairs.
func routes(pairs ...string) string {
	spec := "spec:\n  rules:\n    - host: shop.example\n      http:\n        paths:\n"
	for i := 0; i < len(pairs); i += 2 {
		spec += fmt.Sprintf("          - {path: %s, pathType: Prefix, backend: %s}\n", pairs[i], pairs[i+1])
	}
	return spec
}

// setupIngress edits ingress/web from one spec to another, next to the Services
// api (port 80, named http), ext (an ExternalName) and bare (without ports).
func setupIngress(t *testing.T, before, after string) *wlFixture {
	t.Helper()
	client, state := kubetest.New(t)
	seedService(t, state)
	for name, spec := range map[string]any{
		"ext":  map[string]any{"type": "ExternalName", "externalName": "api.example.com"},
		"bare": map[string]any{"clusterIP": "None"},
	} {
		kubetest.SeedObject(t, state, "apps", map[string]any{"apiVersion": "v1", "kind": "Service", "metadata": meta(name, 1), "spec": spec})
	}
	ing := map[string]any{"apiVersion": "networking.k8s.io/v1", "kind": "Ingress", "metadata": meta("web", 1)}
	if err := yaml.Unmarshal([]byte(before), &ing); err != nil {
		t.Fatal(err)
	}
	kubetest.SeedObject(t, state, "apps", ing)
	raw, err := client.GetYAML(context.Background(), "apps", "ingress.networking.k8s.io/web")
	if err != nil {
		t.Fatal(err)
	}
	change := editkey.Object("ingress/web", editor.Custom("fake-editor"))
	change.Open = func(_ context.Context, _, path string) error { return os.WriteFile(path, []byte(after), 0o600) }
	out := &bytes.Buffer{}
	return &wlFixture{state: state, out: out, opts: pipeline.Options{
		Kube: client, Namespace: "apps", Resource: "ingress/web",
		RawYAML: raw, Change: change,
		BaseDir: t.TempDir(), Now: t0,
		In: strings.NewReader("yes\n"), Out: out,
		Restart: pipeline.RestartOptions{Timeout: time.Second, Interval: 5 * time.Millisecond},
	}}
}

// backendLines are the lines of step 5 about the backends.
func backendLines(out string) []string {
	_, checks, _ := strings.Cut(out, "[5/9]")
	checks, _, _ = strings.Cut(checks, "[6/9]")
	var lines []string
	for _, l := range strings.Split(checks, "\n") {
		l = strings.TrimSpace(l)
		if (strings.HasPrefix(l, "✔") || strings.HasPrefix(l, "⚠")) && (strings.Contains(l, "Service") || strings.Contains(l, "backend")) {
			lines = append(lines, l)
		}
	}
	return lines
}

func TestIngressBackends(t *testing.T) {
	api, named := backend("api", "number: 80"), backend("api", "name: http")
	good := routes("/api", api)
	const already = " (already so before this edit)"
	for _, tc := range []struct {
		name, before, after string
		want                []string // nil when nothing is checked
	}{
		{"port by number", good, routes("/v2", api), []string{"✔ every backend's Service and port exist (1 backend)"}},
		{"port by name", good, routes("/api", api, "/v2", named), []string{"✔ every backend's Service and port exist (2 backends)"}},
		{"missing Service", good, routes("/api", backend("apii", "number: 80")), []string{"⚠ shop.example/api: no Service apii in apps"}},
		{"wrong port number", good, routes("/api", backend("api", "number: 8080")), []string{"⚠ shop.example/api: Service api has no port 8080, only 80 (http)"}},
		{"wrong port name", good, routes("/api", backend("api", "name: web")), []string{"⚠ shop.example/api: Service api has no port web, only 80 (http)"}},
		{"Service without ports", good, routes("/api", backend("bare", "number: 80")), []string{"⚠ shop.example/api: Service bare has no port 80: it lists none"}},
		{"same problem on two paths", good, routes("/api", backend("apii", "number: 80"), "/v2", backend("apii", "name: http")),
			[]string{"⚠ shop.example/api, shop.example/v2: no Service apii in apps"}},
		{"default backend", good, good + "  defaultBackend: " + backend("apii", "number: 80") + "\n", []string{"⚠ default backend: no Service apii in apps"}},
		{"any host", good, strings.Replace(routes("/api", backend("apii", "number: 80")), "host: shop.example\n      http", "http", 1),
			[]string{"⚠ */api: no Service apii in apps"}},
		{"already broken", routes("/api", api, "/old", backend("legacy", "number: 80")), routes("/v2", api, "/old", backend("legacy", "number: 80")),
			[]string{"⚠ shop.example/old: no Service legacy in apps" + already}},
		{"newly sent to a Service already missing", routes("/api", api, "/old", backend("legacy", "number: 80")),
			routes("/api", backend("legacy", "number: 80"), "/old", backend("legacy", "number: 80")),
			[]string{"⚠ shop.example/api: no Service legacy in apps", "⚠ shop.example/old: no Service legacy in apps" + already}},
		{"ExternalName lists no ports", good, routes("/api", backend("ext", "number: 443")), []string{"✔ every backend's Service and port exist (1 backend)"}},
		{"resource and use-annotation", good, routes("/", backend("redirect", "name: use-annotation"), "/static", "{resource: {kind: Bucket, name: static}}"), nil},
		{"malformed backends", good, routes("/", "{service: apii}", "/a", "[]", "/b", "{service: {name: apii}}", "/c", backend("apii", `name: ""`)), nil},
		{"routing unchanged", routes("/api", backend("apii", "number: 80")), "metadata:\n  labels:\n    team: core\n" + routes("/api", backend("apii", "number: 80")), nil},
		{"rules removed", good, "spec:\n  ingressClassName: nginx\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupIngress(t, tc.before, tc.after)
			// Never blocks: the edit applies whatever the Services are.
			if err := pipeline.Run(context.Background(), f.opts); err != nil {
				t.Fatalf("%v\n%s", err, f.out)
			}
			out := f.out.String()
			if got := backendLines(out); strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Fatalf("got %q, want %q:\n%s", got, tc.want, out)
			}
			calls := strings.Join(kubetest.Calls(t, f.state), "\n")
			if listed := strings.Contains(calls, "get services"); listed != (tc.want != nil) {
				t.Fatalf("listed the Services: %v\n%s", listed, calls)
			}
			// Step 7 still warns that the change applies at once.
			if tc.want != nil {
				f.mustSay(t, out, "⚠ routing changes at once for the hosts and paths you changed")
			}
		})
	}
}

func TestIngressBackendsWithoutRBAC(t *testing.T) {
	// Not allowed to list Services: said, and the edit goes on.
	f := setupIngress(t, routes("/api", backend("api", "number: 80")), routes("/api", backend("apii", "number: 80")))
	kubetest.ForbidList(t, f.state, "services")
	if err := pipeline.Run(context.Background(), f.opts); err != nil {
		t.Fatalf("%v\n%s", err, f.out)
	}
	f.mustSay(t, f.out.String(), "⚠ could not check that the backends' Services exist: ", "services is forbidden", "ingress patched")
}

func TestIngressBackendsRollback(t *testing.T) {
	f := setupIngress(t, routes("/api", backend("api", "number: 80")), routes("/api", backend("apii", "number: 80")))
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
	f.mustSay(t, out.String(), "✔ every backend's Service and port exist (1 backend)")
}
