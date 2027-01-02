// Package kubetest provides a fake kubectl for tests.
//
// The test binary doubles as kubectl: a test package calls MaybeRunFake from
// TestMain, and kube.NewWithBinary(os.Args[0], ...) then runs the test binary
// itself, which serves `get` and `patch` from ConfigMap YAML files in a state
// folder. Each call is appended to calls.log in that folder.
package kubetest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/felipeatsix/dexter/internal/kube"
)

const envState = "DEXTER_FAKE_KUBECTL_STATE"

// MaybeRunFake acts as kubectl and exits if the process was started as one.
func MaybeRunFake() {
	dir := os.Getenv(envState)
	if dir == "" {
		return
	}
	os.Exit(fake(dir, os.Args[1:]))
}

// New returns a client backed by the fake, with its state folder.
func New(t *testing.T) (*kube.Client, string) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(envState, dir)
	return kube.NewWithBinary(os.Args[0], "fake-ctx"), dir
}

// Seed stores a ConfigMap with one data key.
func Seed(t *testing.T, dir, namespace, name, key, content, resourceVersion string) []byte {
	t.Helper()
	return SeedData(t, dir, namespace, name, map[string]string{key: content}, resourceVersion)
}

// SeedData stores a ConfigMap with the given data keys.
func SeedData(t *testing.T, dir, namespace, name string, data map[string]string, resourceVersion string) []byte {
	t.Helper()
	obj := map[string]any{
		"apiVersion": "v1",
		"kind":       "ConfigMap",
		"metadata":   map[string]any{"name": name, "namespace": namespace, "resourceVersion": resourceVersion},
		"data":       data,
	}
	raw, err := yaml.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath(dir, namespace, name), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	return raw
}

// Read returns the stored ConfigMap.
func Read(t *testing.T, dir, namespace, name string) *kube.ConfigMap {
	t.Helper()
	raw, err := os.ReadFile(statePath(dir, namespace, name))
	if err != nil {
		t.Fatal(err)
	}
	cm, err := kube.ParseConfigMap(raw)
	if err != nil {
		t.Fatal(err)
	}
	return cm
}

// Calls returns the logged kubectl invocations.
func Calls(t *testing.T, dir string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "calls.log"))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func statePath(dir, namespace, name string) string {
	return filepath.Join(dir, namespace+"_"+name+".yaml")
}

func fake(dir string, args []string) int {
	if f, err := os.OpenFile(filepath.Join(dir, "calls.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
		fmt.Fprintln(f, strings.Join(args, " "))
		f.Close()
	}
	var ns, patchFile, raw, output, kubeContext string
	var dryRun bool
	var pos []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; a {
		case "--context", "-n", "-o", "--type", "--patch-file", "--raw", "-f":
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "missing value for", a)
				return 1
			}
			i++
			switch a {
			case "-n":
				ns = args[i]
			case "--patch-file":
				patchFile = args[i]
			case "--raw":
				raw = args[i]
			case "-o":
				output = args[i]
			case "--context":
				kubeContext = args[i]
			}
		case "--dry-run=server":
			dryRun = true
		default:
			if strings.HasPrefix(a, "--timeout=") || strings.HasPrefix(a, "--request-timeout=") {
				continue
			}
			pos = append(pos, a)
		}
	}
	if len(pos) == 2 && pos[0] == "config" && pos[1] == "get-contexts" {
		return fakeContexts(dir)
	}
	if raw == "/version" {
		return fakeVersion(dir, kubeContext)
	}
	if raw != "" && len(pos) == 1 {
		return fakeProxy(dir, pos[0], raw)
	}
	// configmap/NAME is the same as configmap NAME.
	if len(pos) == 2 && strings.HasPrefix(pos[1], "configmap/") {
		pos = []string{pos[0], "configmap", strings.TrimPrefix(pos[1], "configmap/")}
	}
	if len(pos) == 2 && pos[0] == "get" && pos[1] == "deployments,statefulsets,daemonsets" {
		return fakeWorkloadList(dir, ns)
	}
	if len(pos) == 2 && pos[0] == "get" && objectPlurals[pos[1]] != "" {
		return fakeObjectList(dir, ns, pos[1])
	}
	if len(pos) == 2 && (pos[0] == "get" || pos[0] == "patch") && isObjectRef(pos[1]) {
		if pos[0] == "get" {
			return fakeObjectGet(dir, ns, pos[1], output)
		}
		return fakeObjectPatch(dir, ns, pos[1], patchFile, dryRun)
	}
	if len(pos) == 2 && pos[0] == "patch" && strings.Contains(pos[1], "/") {
		return fakeWorkloadPatch(dir, ns, pos[1], patchFile, dryRun)
	}
	if len(pos) == 2 && pos[0] == "get" && pos[1] == "pods" {
		return fakePods(dir, ns)
	}
	if len(pos) == 2 && pos[0] == "get" && (pos[1] == "namespaces" || pos[1] == "configmaps") {
		return fakeList(dir, pos[1], ns)
	}
	if len(pos) == 2 && pos[0] == "get" && strings.Contains(pos[1], "/") {
		return fakeWorkload(dir, ns, pos[1], output)
	}
	if len(pos) == 3 && pos[0] == "rollout" {
		return fakeRollout(dir, ns, pos[1], pos[2])
	}
	if len(pos) == 3 && pos[0] == "get" && pos[1] == "secret" {
		return fakeSecretKeys(dir, ns, pos[2])
	}
	if len(pos) != 3 || pos[1] != "configmap" {
		fmt.Fprintln(os.Stderr, "fake kubectl: unsupported command:", strings.Join(args, " "))
		return 1
	}
	verb, name := pos[0], pos[2]
	path := statePath(dir, ns, name)
	rawCM, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error from server (NotFound): configmaps %q not found\n", name)
		return 1
	}
	switch verb {
	case "get":
		os.Stdout.Write(rawCM)
		return 0
	case "patch":
		var obj map[string]any
		if err := yaml.Unmarshal(rawCM, &obj); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		pb, err := os.ReadFile(patchFile)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		var patch struct {
			Metadata struct {
				ResourceVersion string `json:"resourceVersion"`
			} `json:"metadata"`
			Data map[string]string `json:"data"`
		}
		if err := json.Unmarshal(pb, &patch); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		meta := obj["metadata"].(map[string]any)
		current := fmt.Sprint(meta["resourceVersion"])
		if rv := patch.Metadata.ResourceVersion; rv != "" && rv != current {
			fmt.Fprintf(os.Stderr, "Error from server (Conflict): Operation cannot be fulfilled on configmaps %q: the object has been modified; please apply your changes to the latest version and try again\n", name)
			return 1
		}
		data, _ := obj["data"].(map[string]any)
		if data == nil {
			data = map[string]any{}
			obj["data"] = data
		}
		for k, v := range patch.Data {
			data[k] = v
		}
		if !dryRun {
			n, _ := strconv.Atoi(current)
			meta["resourceVersion"] = strconv.Itoa(n + 1)
		}
		out, err := yaml.Marshal(obj)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if !dryRun {
			if err := os.WriteFile(path, out, 0o600); err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 1
			}
		}
		os.Stdout.Write(out)
		return 0
	}
	fmt.Fprintln(os.Stderr, "fake kubectl: unsupported verb", verb)
	return 1
}

// ---- fake Prometheus behind the pod proxy ----

// FakeProm is a Prometheus pod that mounts a ConfigMap. Its loaded config
// lives in prom-loaded.yaml in the state folder.
type FakeProm struct {
	Pod       string `json:"pod"`
	Namespace string `json:"namespace"`
	ConfigMap string `json:"configmap"`
	Key       string `json:"key"`
	Reloader  bool   `json:"reloader"`  // config-reloader sidecar
	Lifecycle bool   `json:"lifecycle"` // --web.enable-lifecycle
	// SyncAfter is how many status reads (reloader) or reloads (lifecycle)
	// pass before the mounted file has the new content: the kubelet delay.
	SyncAfter int  `json:"syncAfter"`
	RejectNew bool `json:"rejectNew"` // reloads of the new file fail
	Forbidden bool `json:"forbidden"` // pods/proxy is denied by RBAC
	ReloadOK  bool `json:"reloadOK"`
	Gets      int  `json:"gets"`
	Posts     int  `json:"posts"`
}

// SeedPrometheus adds a fake Prometheus pod running the loaded config.
func SeedPrometheus(t *testing.T, dir string, p FakeProm, loaded string) {
	t.Helper()
	p.ReloadOK = true
	writeProm(dir, p)
	if err := os.WriteFile(filepath.Join(dir, "prom-loaded.yaml"), []byte(loaded), 0o600); err != nil {
		t.Fatal(err)
	}
}

// ReadPrometheus returns the fake Prometheus state and its loaded config.
func ReadPrometheus(t *testing.T, dir string) (FakeProm, string) {
	t.Helper()
	p, ok := readProm(dir)
	if !ok {
		t.Fatal("no fake prometheus")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "prom-loaded.yaml"))
	return p, string(b)
}

func readProm(dir string) (FakeProm, bool) {
	var p FakeProm
	b, err := os.ReadFile(filepath.Join(dir, "prom.json"))
	if err != nil {
		return p, false
	}
	return p, json.Unmarshal(b, &p) == nil
}

func writeProm(dir string, p FakeProm) {
	b, _ := json.Marshal(p)
	_ = os.WriteFile(filepath.Join(dir, "prom.json"), b, 0o600)
}

// ForbidList makes the fake deny `get <resource>` ("namespaces",
// "configmaps", "pods" or "services") as RBAC would.
func ForbidList(t *testing.T, dir, resource string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "forbid-"+resource), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// fakeList lists namespaces (those of the seeded ConfigMaps, plus default
// and kube-system) or the ConfigMaps of a namespace.
func fakeList(dir, resource, ns string) int {
	if _, err := os.Stat(filepath.Join(dir, "forbid-"+resource)); err == nil {
		fmt.Fprintf(os.Stderr, "Error from server (Forbidden): %s is forbidden: User \"me\" cannot list resource \"%s\" in API group \"\"\n", resource, resource)
		return 1
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*_*.yaml"))
	if resource == "namespaces" {
		seen := map[string]bool{"default": true, "kube-system": true}
		for _, f := range files {
			n, _, _ := strings.Cut(filepath.Base(f), "_")
			seen[n] = true
		}
		names := make([]string, 0, len(seen))
		for n := range seen {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, n := range names {
			fmt.Println("namespace/" + n)
		}
		return 0
	}
	items := []any{}
	for _, f := range files {
		if !strings.HasPrefix(filepath.Base(f), ns+"_") {
			continue
		}
		b, _ := os.ReadFile(f)
		var obj map[string]any
		if yaml.Unmarshal(b, &obj) == nil {
			items = append(items, obj)
		}
	}
	b, _ := json.Marshal(map[string]any{"kind": "List", "items": items})
	os.Stdout.Write(b)
	return 0
}

// SeedPods adds pods (as `kubectl get pods -o json` items) to what the fake
// lists, next to the fake Prometheus pod if there is one.
func SeedPods(t *testing.T, dir string, pods ...map[string]any) {
	t.Helper()
	b, err := json.Marshal(pods)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pods.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func fakePods(dir, ns string) int {
	if _, err := os.Stat(filepath.Join(dir, "forbid-pods")); err == nil {
		fmt.Fprintln(os.Stderr, `Error from server (Forbidden): pods is forbidden: User "me" cannot list resource "pods" in API group ""`)
		return 1
	}
	p, ok := readProm(dir)
	items := []any{}
	if b, err := os.ReadFile(filepath.Join(dir, "pods.json")); err == nil {
		var extra []any
		_ = json.Unmarshal(b, &extra)
		items = append(items, extra...)
	}
	if ok && p.Namespace == ns {
		args := []string{"--config.file=/etc/prometheus/prometheus.yml", "--storage.tsdb.path=/prometheus"}
		if p.Lifecycle {
			args = append(args, "--web.enable-lifecycle")
		}
		containers := []any{map[string]any{
			"name": "prometheus", "image": "quay.io/prometheus/prometheus:v3.0.0", "args": args,
			"ports":        []any{map[string]any{"name": "web", "containerPort": 9090}},
			"volumeMounts": []any{map[string]any{"name": "config-volume"}},
		}}
		if p.Reloader {
			containers = append(containers, map[string]any{
				"name": "config-reloader", "image": "ghcr.io/jimmidyson/configmap-reload:v0.13",
				"volumeMounts": []any{map[string]any{"name": "config-volume"}},
			})
		}
		items = append(items, map[string]any{
			"metadata": map[string]any{"name": p.Pod},
			"spec": map[string]any{
				"volumes":    []any{map[string]any{"name": "config-volume", "configMap": map[string]any{"name": p.ConfigMap}}},
				"containers": containers,
			},
			"status": map[string]any{"phase": "Running"},
		})
		// A pod that does not mount the ConfigMap must be ignored.
		items = append(items, map[string]any{
			"metadata": map[string]any{"name": "unrelated-0"},
			"spec":     map[string]any{"containers": []any{map[string]any{"name": "app", "args": []string{"--config.file=x"}}}},
			"status":   map[string]any{"phase": "Running"},
		})
	}
	b, _ := json.Marshal(map[string]any{"kind": "List", "items": items})
	os.Stdout.Write(b)
	return 0
}

func fakeProxy(dir, verb, path string) int {
	p, ok := readProm(dir)
	if !ok {
		fmt.Fprintln(os.Stderr, "Error from server (NotFound): the server could not find the requested resource")
		return 1
	}
	if p.Forbidden {
		fmt.Fprintf(os.Stderr, "Error from server (Forbidden): pods %q is forbidden: User \"me\" cannot get resource \"pods/proxy\"\n", p.Pod)
		return 1
	}
	prefix := fmt.Sprintf("/api/v1/namespaces/%s/pods/%s:9090/proxy", p.Namespace, p.Pod)
	if !strings.HasPrefix(path, prefix) {
		fmt.Fprintln(os.Stderr, "Error from server (NotFound): wrong proxy path", path)
		return 1
	}
	path = strings.TrimPrefix(path, prefix)
	loadedPath := filepath.Join(dir, "prom-loaded.yaml")
	// The mounted file's content once the kubelet has synced it.
	mounted := func() string {
		cm, err := os.ReadFile(statePath(dir, p.Namespace, p.ConfigMap))
		if err != nil {
			return ""
		}
		var obj struct {
			Data map[string]string `yaml:"data"`
		}
		_ = yaml.Unmarshal(cm, &obj)
		return obj.Data[p.Key]
	}
	reloadFromFile := func() {
		if p.RejectNew {
			p.ReloadOK = false
			return
		}
		_ = os.WriteFile(loadedPath, []byte(mounted()), 0o600)
		p.ReloadOK = true
	}
	defer func() { writeProm(dir, p) }()

	switch {
	case verb == "get" && path == "/api/v1/status/config":
		p.Gets++
		if p.Reloader && p.Gets > p.SyncAfter {
			if cur, _ := os.ReadFile(loadedPath); string(cur) != mounted() {
				reloadFromFile()
			}
		}
		loaded, _ := os.ReadFile(loadedPath)
		b, _ := json.Marshal(map[string]any{"status": "success", "data": map[string]any{"yaml": string(loaded)}})
		os.Stdout.Write(b)
		return 0
	case verb == "get" && strings.HasPrefix(path, "/api/v1/query?"):
		v := "0"
		if p.ReloadOK {
			v = "1"
		}
		b, _ := json.Marshal(map[string]any{"status": "success", "data": map[string]any{
			"resultType": "vector",
			"result":     []any{map[string]any{"metric": map[string]any{}, "value": []any{1.7e9, v}}},
		}})
		os.Stdout.Write(b)
		return 0
	case verb == "create" && path == "/-/reload":
		if !p.Lifecycle {
			fmt.Fprintln(os.Stderr, "Error from server (Forbidden): Lifecycle API is not enabled.")
			return 1
		}
		p.Posts++
		if p.Posts > p.SyncAfter {
			reloadFromFile()
		}
		return 0
	}
	fmt.Fprintln(os.Stderr, "fake prometheus: unsupported", verb, path)
	return 1
}

// ---- fake workloads: get, rollout restart, rollout status ----

// FakeWorkload is a Deployment, StatefulSet or DaemonSet, such as
// deployment/api.
type FakeWorkload struct {
	Ref      string `json:"ref"`
	Replicas int    `json:"replicas"`
	Strategy string `json:"strategy"` // RollingUpdate, Recreate or OnDelete
	// FailRollout makes `rollout status` time out, as when new pods crash.
	FailRollout bool `json:"failRollout"`
	Restarts    int  `json:"restarts"` // how many times it was restarted
	// ResourceVersion is bumped by each patch.
	ResourceVersion int               `json:"resourceVersion"`
	Labels          map[string]string `json:"labels,omitempty"`
	Containers      []FakeContainer   `json:"containers,omitempty"`
	Patches         int               `json:"patches"` // patches applied (not dry runs)
}

// FakeContainer is a container of a FakeWorkload's pod template.
type FakeContainer struct {
	Name      string         `json:"name"`
	Image     string         `json:"image,omitempty"` // "" serves example/<name>
	Env       []any          `json:"env,omitempty"`
	EnvFrom   []any          `json:"envFrom,omitempty"`
	Resources map[string]any `json:"resources"`
}

// SeedWorkload adds a workload to what the fake serves.
func SeedWorkload(t *testing.T, dir, namespace string, w FakeWorkload) {
	t.Helper()
	all := readWorkloads(dir)
	all[namespace+"/"+w.Ref] = w
	writeWorkloads(dir, all)
}

// ReadWorkload returns a seeded workload's state.
func ReadWorkload(t *testing.T, dir, namespace, ref string) FakeWorkload {
	t.Helper()
	w, ok := readWorkloads(dir)[namespace+"/"+ref]
	if !ok {
		t.Fatalf("no fake workload %s/%s", namespace, ref)
	}
	return w
}

func readWorkloads(dir string) map[string]FakeWorkload {
	all := map[string]FakeWorkload{}
	if b, err := os.ReadFile(filepath.Join(dir, "workloads.json")); err == nil {
		_ = json.Unmarshal(b, &all)
	}
	return all
}

func writeWorkloads(dir string, all map[string]FakeWorkload) {
	b, _ := json.Marshal(all)
	_ = os.WriteFile(filepath.Join(dir, "workloads.json"), b, 0o600)
}

func fakeWorkload(dir, ns, ref, output string) int {
	w, ok := readWorkloads(dir)[ns+"/"+ref]
	if !ok {
		fmt.Fprintf(os.Stderr, "Error from server (NotFound): %s not found\n", ref)
		return 1
	}
	return printObject(workloadObject(ns, w), output)
}

func printObject(obj map[string]any, output string) int {
	var b []byte
	var err error
	if output == "yaml" {
		b, err = yaml.Marshal(obj)
	} else {
		b, err = json.Marshal(obj)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	os.Stdout.Write(b)
	return 0
}

// workloadObject is a FakeWorkload as the API server would serve it, after
// a JSON round trip so that it compares like decoded JSON.
func workloadObject(ns string, w FakeWorkload) map[string]any {
	kind, name, _ := strings.Cut(w.Ref, "/")
	spec := map[string]any{}
	status := map[string]any{}
	switch kind {
	case "deployment":
		spec["replicas"] = w.Replicas
		spec["strategy"] = map[string]any{"type": w.Strategy}
	case "statefulset":
		spec["replicas"] = w.Replicas
		spec["updateStrategy"] = map[string]any{"type": w.Strategy}
	case "daemonset":
		spec["updateStrategy"] = map[string]any{"type": w.Strategy}
		status["desiredNumberScheduled"] = w.Replicas
	}
	containers := []any{}
	for _, c := range w.Containers {
		res := c.Resources
		if res == nil {
			res = map[string]any{}
		}
		ct := map[string]any{"name": c.Name, "image": c.Image, "resources": res}
		if c.Image == "" {
			ct["image"] = "example/" + c.Name
		}
		if len(c.Env) > 0 {
			ct["env"] = c.Env
		}
		if len(c.EnvFrom) > 0 {
			ct["envFrom"] = c.EnvFrom
		}
		containers = append(containers, ct)
	}
	spec["template"] = map[string]any{"spec": map[string]any{"containers": containers}}
	meta := map[string]any{"name": name, "namespace": ns, "resourceVersion": strconv.Itoa(w.ResourceVersion)}
	if len(w.Labels) > 0 {
		meta["labels"] = w.Labels
	}
	kinds := map[string]string{"deployment": "Deployment", "statefulset": "StatefulSet", "daemonset": "DaemonSet"}
	obj := map[string]any{"apiVersion": "apps/v1", "kind": kinds[kind], "metadata": meta, "spec": spec, "status": status}
	b, _ := json.Marshal(obj)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return out
}

func fakeWorkloadList(dir, ns string) int {
	if _, err := os.Stat(filepath.Join(dir, "forbid-workloads")); err == nil {
		fmt.Fprintln(os.Stderr, `Error from server (Forbidden): deployments.apps is forbidden: User "me" cannot list resource "deployments"`)
		return 1
	}
	all := readWorkloads(dir)
	keys := make([]string, 0, len(all))
	for k := range all {
		if strings.HasPrefix(k, ns+"/") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	items := []any{}
	for _, k := range keys {
		items = append(items, workloadObject(ns, all[k]))
	}
	return printObject(map[string]any{"kind": "List", "items": items}, "json")
}

// fakeWorkloadPatch applies a JSON patch (test and add operations) to a
// workload's container resources, as the API server would.
func fakeWorkloadPatch(dir, ns, ref, patchFile string, dryRun bool) int {
	all := readWorkloads(dir)
	w, ok := all[ns+"/"+ref]
	if !ok {
		fmt.Fprintf(os.Stderr, "Error from server (NotFound): %s not found\n", ref)
		return 1
	}
	pb, err := os.ReadFile(patchFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var ops []struct {
		Op    string `json:"op"`
		Path  string `json:"path"`
		Value any    `json:"value"`
	}
	if err := json.Unmarshal(pb, &ops); err != nil {
		fmt.Fprintln(os.Stderr, "fake kubectl: not a JSON patch:", err)
		return 1
	}
	obj := workloadObject(ns, w)
	for _, op := range ops {
		parts := strings.Split(strings.TrimPrefix(op.Path, "/"), "/")
		parent, last, err := pointer(obj, parts)
		if err != nil {
			return refusePatch()
		}
		switch op.Op {
		case "test":
			// As the API server does, a missing path is null.
			if !reflect.DeepEqual(parent[last], op.Value) {
				return refusePatch()
			}
		case "add", "replace":
			parent[last] = op.Value
		case "remove":
			delete(parent, last)
		default:
			fmt.Fprintln(os.Stderr, "fake kubectl: unsupported patch op", op.Op)
			return 1
		}
	}
	// Read the containers back into the fake.
	cs := obj["spec"].(map[string]any)["template"].(map[string]any)["spec"].(map[string]any)["containers"].([]any)
	for i, c := range cs {
		m := c.(map[string]any)
		res, _ := m["resources"].(map[string]any)
		w.Containers[i].Resources = res
		w.Containers[i].Image, _ = m["image"].(string)
		w.Containers[i].Env, _ = m["env"].([]any)
		w.Containers[i].EnvFrom, _ = m["envFrom"].([]any)
	}
	if !dryRun {
		w.ResourceVersion++
		w.Patches++
		all[ns+"/"+ref] = w
		writeWorkloads(dir, all)
	}
	return printObject(workloadObject(ns, w), "yaml")
}

// refusePatch answers as the API server does when a JSON patch does not apply,
// say because a test operation failed: it does not name the operation.
func refusePatch() int {
	fmt.Fprintln(os.Stderr, "The request is invalid: the server rejected our request due to an error in our request")
	return 1
}

// pointer follows a JSON pointer to the map holding its last part.
func pointer(obj map[string]any, parts []string) (map[string]any, string, error) {
	var cur any = obj
	for _, p := range parts[:len(parts)-1] {
		switch c := cur.(type) {
		case map[string]any:
			cur = c[p]
		case []any:
			i, err := strconv.Atoi(p)
			if err != nil || i < 0 || i >= len(c) {
				return nil, "", fmt.Errorf("no index %s", p)
			}
			cur = c[i]
		default:
			return nil, "", fmt.Errorf("no path %s", strings.Join(parts, "/"))
		}
	}
	m, ok := cur.(map[string]any)
	if !ok {
		return nil, "", fmt.Errorf("no object at %s", strings.Join(parts, "/"))
	}
	return m, parts[len(parts)-1], nil
}

func fakeRollout(dir, ns, verb, ref string) int {
	all := readWorkloads(dir)
	w, ok := all[ns+"/"+ref]
	if !ok {
		fmt.Fprintf(os.Stderr, "Error from server (NotFound): %s not found\n", ref)
		return 1
	}
	switch verb {
	case "restart":
		w.Restarts++
		all[ns+"/"+ref] = w
		writeWorkloads(dir, all)
		fmt.Printf("%s restarted\n", ref)
		return 0
	case "status":
		if w.FailRollout {
			fmt.Fprintln(os.Stderr, "error: timed out waiting for the condition")
			return 1
		}
		fmt.Printf("%s successfully rolled out\n", ref)
		return 0
	}
	fmt.Fprintln(os.Stderr, "fake kubectl: unsupported rollout verb", verb)
	return 1
}

// ---- fake objects of the generic edit: get, list, JSON patch ----

// objectPlurals maps the resources kubectl lists to their singular kind names.
var objectPlurals = map[string]string{
	"services":                             "service",
	"ingresses.networking.k8s.io":          "ingress",
	"networkpolicies.networking.k8s.io":    "networkpolicy",
	"horizontalpodautoscalers.autoscaling": "horizontalpodautoscaler",
	"poddisruptionbudgets.policy":          "poddisruptionbudget",
	"cronjobs.batch":                       "cronjob",
}

// objectKind is the singular kind of a ref like ingress.networking.k8s.io/api.
func objectKind(ref string) (kind, name string) {
	k, name, _ := strings.Cut(ref, "/")
	kind, _, _ = strings.Cut(k, ".")
	return kind, name
}

func isObjectRef(ref string) bool {
	kind, name := objectKind(ref)
	if name == "" {
		return false
	}
	for _, k := range objectPlurals {
		if k == kind {
			return true
		}
	}
	return false
}

func objectPath(dir, ns, kind, name string) string {
	return filepath.Join(dir, "objects", ns, kind, name+".json")
}

// SeedObject stores an object (with its kind and metadata.name) for the
// generic edit, in namespace ns.
func SeedObject(t *testing.T, dir, ns string, obj map[string]any) {
	t.Helper()
	b, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	var norm map[string]any
	_ = json.Unmarshal(b, &norm)
	kind := strings.ToLower(norm["kind"].(string))
	name := norm["metadata"].(map[string]any)["name"].(string)
	writeObject(dir, ns, kind, name, norm)
}

// ReadObject returns a stored object, like service/api.
func ReadObject(t *testing.T, dir, ns, ref string) map[string]any {
	t.Helper()
	kind, name := objectKind(ref)
	obj, ok := readObject(dir, ns, kind, name)
	if !ok {
		t.Fatalf("no fake object %s/%s", ns, ref)
	}
	return obj
}

func readObject(dir, ns, kind, name string) (map[string]any, bool) {
	b, err := os.ReadFile(objectPath(dir, ns, kind, name))
	if err != nil {
		return nil, false
	}
	var obj map[string]any
	return obj, json.Unmarshal(b, &obj) == nil
}

func writeObject(dir, ns, kind, name string, obj map[string]any) {
	p := objectPath(dir, ns, kind, name)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	b, _ := json.Marshal(obj)
	_ = os.WriteFile(p, b, 0o600)
}

func fakeObjectGet(dir, ns, ref, output string) int {
	kind, name := objectKind(ref)
	obj, ok := readObject(dir, ns, kind, name)
	if !ok {
		fmt.Fprintf(os.Stderr, "Error from server (NotFound): %s %q not found\n", kind, name)
		return 1
	}
	return printObject(obj, output)
}

func fakeObjectList(dir, ns, resource string) int {
	if _, err := os.Stat(filepath.Join(dir, "forbid-"+resource)); err == nil {
		fmt.Fprintf(os.Stderr, "Error from server (Forbidden): %s is forbidden: User \"me\" cannot list resource %q\n", resource, resource)
		return 1
	}
	kind := objectPlurals[resource]
	files, _ := filepath.Glob(filepath.Join(dir, "objects", ns, kind, "*.json"))
	sort.Strings(files)
	items := []any{}
	for _, f := range files {
		b, _ := os.ReadFile(f)
		var obj map[string]any
		if json.Unmarshal(b, &obj) == nil {
			items = append(items, obj)
		}
	}
	return printObject(map[string]any{"kind": "List", "items": items}, "json")
}

// fakeObjectPatch applies a JSON patch to a stored object, then the defaults
// the API server would add (a Service port's protocol), as a dry run or for
// real. A real patch bumps resourceVersion and, if the spec changed,
// generation; a Service turned LoadBalancer gets an address.
func fakeObjectPatch(dir, ns, ref, patchFile string, dryRun bool) int {
	kind, name := objectKind(ref)
	obj, ok := readObject(dir, ns, kind, name)
	if !ok {
		fmt.Fprintf(os.Stderr, "Error from server (NotFound): %s %q not found\n", kind, name)
		return 1
	}
	before, _ := json.Marshal(obj["spec"])
	pb, err := os.ReadFile(patchFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var ops []struct {
		Op    string `json:"op"`
		Path  string `json:"path"`
		Value any    `json:"value"`
	}
	if err := json.Unmarshal(pb, &ops); err != nil {
		fmt.Fprintln(os.Stderr, "fake kubectl: not a JSON patch:", err)
		return 1
	}
	for _, op := range ops {
		parts := strings.Split(strings.TrimPrefix(op.Path, "/"), "/")
		for i, p := range parts {
			parts[i] = strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
		}
		parent, last, err := pointer(obj, parts)
		if err != nil {
			return refusePatch()
		}
		switch op.Op {
		case "test":
			// As the API server does, a missing path is null.
			if !reflect.DeepEqual(parent[last], op.Value) {
				return refusePatch()
			}
		case "add":
			parent[last] = op.Value
		case "replace", "remove":
			if _, ok := parent[last]; !ok {
				return refusePatch()
			}
			if op.Op == "remove" {
				delete(parent, last)
			} else {
				parent[last] = op.Value
			}
		default:
			fmt.Fprintln(os.Stderr, "fake kubectl: unsupported patch op", op.Op)
			return 1
		}
	}
	spec, _ := obj["spec"].(map[string]any)
	if kind == "service" {
		ports, _ := spec["ports"].([]any)
		for _, p := range ports {
			if m, ok := p.(map[string]any); ok && m["protocol"] == nil {
				m["protocol"] = "TCP"
			}
		}
	}
	if !dryRun {
		meta := obj["metadata"].(map[string]any)
		rv, _ := strconv.Atoi(fmt.Sprint(meta["resourceVersion"]))
		meta["resourceVersion"] = strconv.Itoa(rv + 1)
		if after, _ := json.Marshal(spec); string(after) != string(before) {
			gen, _ := meta["generation"].(float64)
			meta["generation"] = gen + 1
		}
		if kind == "service" && spec["type"] == "LoadBalancer" {
			obj["status"] = map[string]any{"loadBalancer": map[string]any{"ingress": []any{map[string]any{"ip": "203.0.113.10"}}}}
		}
		// The controllers of these kinds read the new spec at once.
		if kind == "horizontalpodautoscaler" || kind == "poddisruptionbudget" {
			st, _ := obj["status"].(map[string]any)
			if st == nil {
				st = map[string]any{}
				obj["status"] = st
			}
			st["observedGeneration"] = meta["generation"]
		}
		if kind == "ingress" && spec["ingressClassName"] != nil {
			obj["status"] = map[string]any{"loadBalancer": map[string]any{"ingress": []any{map[string]any{"hostname": fmt.Sprint(spec["ingressClassName"]) + ".lb.example"}}}}
		}
		writeObject(dir, ns, kind, name, obj)
	}
	return printObject(obj, "yaml")
}

// SeedSecret stores a Secret's key names; the fake never holds values.
func SeedSecret(t *testing.T, dir, ns, name string, keys ...string) {
	t.Helper()
	p := filepath.Join(dir, "secrets", ns, name)
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, []byte(strings.Join(keys, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fakeSecretKeys answers `get secret NAME -o go-template=...` with the key
// names, one per line.
func fakeSecretKeys(dir, ns, name string) int {
	b, err := os.ReadFile(filepath.Join(dir, "secrets", ns, name))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error from server (NotFound): secrets %q not found\n", name)
		return 1
	}
	if len(b) > 0 {
		fmt.Println(string(b))
	}
	return 0
}

// ---- kubeconfig contexts ----

// SeedContexts sets the contexts the fake kubeconfig lists. A context in
// unreachable fails the reachability check, as an expired login would.
func SeedContexts(t *testing.T, dir string, contexts []string, unreachable ...string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "contexts"), []byte(strings.Join(contexts, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range unreachable {
		if err := os.WriteFile(filepath.Join(dir, "unreachable-"+c), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func fakeContexts(dir string) int {
	b, err := os.ReadFile(filepath.Join(dir, "contexts"))
	if err != nil {
		fmt.Println("fake-ctx")
		return 0
	}
	fmt.Println(string(b))
	return 0
}

func fakeVersion(dir, kubeContext string) int {
	if _, err := os.Stat(filepath.Join(dir, "unreachable-"+kubeContext)); err == nil {
		fmt.Fprintf(os.Stderr, "error: You must be logged in to the server (the server has asked for the client to provide credentials)\n")
		return 1
	}
	fmt.Println(`{"major":"1","minor":"31","gitVersion":"v1.31.0"}`)
	return 0
}
