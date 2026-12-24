// Package kube is a thin wrapper around the kubectl binary.
//
// dexter shells out to kubectl instead of linking client-go so that it uses
// exactly the same kubeconfig, contexts and auth plugins as the user's own
// terminal. Every call is pinned to one context, resolved once at start-up,
// so switching context in another terminal mid-run cannot redirect a patch.
package kube

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Client runs kubectl against a single, fixed context.
type Client struct {
	bin     string
	context string
}

// New finds kubectl in PATH and pins the client to kubeContext, or to the
// current context when kubeContext is empty.
func New(ctx context.Context, kubeContext string) (*Client, error) {
	bin, err := exec.LookPath("kubectl")
	if err != nil {
		return nil, errors.New("kubectl not found in PATH")
	}
	if kubeContext == "" {
		out, err := run(ctx, bin, "config", "current-context")
		if err != nil {
			return nil, fmt.Errorf("resolving current kube context: %w", err)
		}
		kubeContext = strings.TrimSpace(string(out))
	}
	if kubeContext == "" {
		return nil, errors.New("no kube context set; pass --context")
	}
	return &Client{bin: bin, context: kubeContext}, nil
}

// NewWithBinary builds a client around a specific kubectl binary (used by tests).
func NewWithBinary(bin, kubeContext string) *Client {
	return &Client{bin: bin, context: kubeContext}
}

// Context returns the kube context every call is pinned to.
func (c *Client) Context() string { return c.context }

// WithContext returns a client pinned to another context, with the same
// kubectl. It does not change kubectl's current context.
func (c *Client) WithContext(name string) *Client { return &Client{bin: c.bin, context: name} }

// ListContexts returns the contexts of the kubeconfig, sorted.
func (c *Client) ListContexts(ctx context.Context) ([]string, error) {
	out, err := run(ctx, c.bin, "config", "get-contexts", "-o", "name")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			names = append(names, l)
		}
	}
	sort.Strings(names)
	return names, nil
}

// Reachable checks that the API server of the client's context answers with
// the credentials kubectl has for it: a login that expired, or a cluster that
// cannot be reached, fails here.
func (c *Client) Reachable(ctx context.Context) error {
	_, err := c.run(ctx, "get", "--raw", "/version", "--request-timeout=10s")
	return err
}

// GetConfigMapYAML returns the ConfigMap exactly as `kubectl get -o yaml` prints it.
func (c *Client) GetConfigMapYAML(ctx context.Context, namespace, name string) ([]byte, error) {
	return c.GetYAML(ctx, namespace, "configmap/"+name)
}

// GetYAML returns an object, such as configmap/settings or deployment/api,
// exactly as `kubectl get -o yaml` prints it.
func (c *Client) GetYAML(ctx context.Context, namespace, ref string) ([]byte, error) {
	return c.run(ctx, "-n", namespace, "get", ref, "-o", "yaml")
}

// PatchConfigMap applies a JSON merge patch read from patchFile and returns the
// resulting object as YAML. With dryRun the API server validates and computes
// the result without persisting it.
func (c *Client) PatchConfigMap(ctx context.Context, namespace, name, patchFile string, dryRun bool) ([]byte, error) {
	return c.Patch(ctx, namespace, "configmap/"+name, "merge", patchFile, dryRun)
}

// Patch applies a patch of patchType (merge or json) read from patchFile to
// an object such as deployment/api, and returns the result as YAML. With
// dryRun the API server validates and computes the result without
// persisting it.
func (c *Client) Patch(ctx context.Context, namespace, ref, patchType, patchFile string, dryRun bool) ([]byte, error) {
	args := []string{"-n", namespace, "patch", ref, "--type", patchType, "--patch-file", patchFile, "-o", "yaml"}
	if dryRun {
		args = append(args, "--dry-run=server")
	}
	return c.run(ctx, args...)
}

// PatchCommand returns a copy-pasteable shell command equivalent to a real
// (non dry-run) Patch call.
func (c *Client) PatchCommand(namespace, ref, patchType, patchFile string) string {
	return c.Command("-n", namespace, "patch", ref, "--type", patchType, "--patch-file", patchFile)
}

// ListNamespaces returns the names of all namespaces, sorted.
func (c *Client) ListNamespaces(ctx context.Context) ([]string, error) {
	out, err := c.run(ctx, "get", "namespaces", "-o", "name")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if n := strings.TrimPrefix(strings.TrimSpace(l), "namespace/"); n != "" {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	return names, nil
}

// ListConfigMaps returns the ConfigMaps of a namespace, sorted by name.
func (c *Client) ListConfigMaps(ctx context.Context, namespace string) ([]ConfigMap, error) {
	out, err := c.run(ctx, "-n", namespace, "get", "configmaps", "-o", "json")
	if err != nil {
		return nil, err
	}
	// JSON is YAML, so the yaml tags on ConfigMap work here too.
	var list struct {
		Items []ConfigMap `yaml:"items"`
	}
	if err := yaml.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("parsing configmaps: %w", err)
	}
	sort.Slice(list.Items, func(i, j int) bool { return list.Items[i].Metadata.Name < list.Items[j].Metadata.Name })
	return list.Items, nil
}

// Workload is a Deployment, StatefulSet or DaemonSet, as listed.
type Workload struct {
	Ref        string // like deployment/api
	Replicas   int    // spec.replicas, or for a DaemonSet the nodes it is scheduled on
	Containers []string
}

// ListWorkloads returns the Deployments, StatefulSets and DaemonSets of a
// namespace, sorted by kind then name.
func (c *Client) ListWorkloads(ctx context.Context, namespace string) ([]Workload, error) {
	out, err := c.run(ctx, "-n", namespace, "get", "deployments,statefulsets,daemonsets", "-o", "json")
	if err != nil {
		return nil, err
	}
	var list struct {
		Items []struct {
			Kind     string   `yaml:"kind"`
			Metadata Metadata `yaml:"metadata"`
			Spec     struct {
				Replicas *int `yaml:"replicas"`
				Template struct {
					Spec struct {
						Containers []struct {
							Name string `yaml:"name"`
						} `yaml:"containers"`
					} `yaml:"spec"`
				} `yaml:"template"`
			} `yaml:"spec"`
			Status struct {
				DesiredNumberScheduled int `yaml:"desiredNumberScheduled"`
			} `yaml:"status"`
		} `yaml:"items"`
	}
	if err := yaml.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("parsing workloads: %w", err)
	}
	ws := make([]Workload, 0, len(list.Items))
	for _, it := range list.Items {
		w := Workload{Ref: strings.ToLower(it.Kind) + "/" + it.Metadata.Name, Replicas: 1}
		switch {
		case it.Kind == "DaemonSet":
			w.Replicas = it.Status.DesiredNumberScheduled
		case it.Spec.Replicas != nil:
			w.Replicas = *it.Spec.Replicas
		}
		for _, ct := range it.Spec.Template.Spec.Containers {
			w.Containers = append(w.Containers, ct.Name)
		}
		ws = append(ws, w)
	}
	order := map[string]int{"deployment": 0, "statefulset": 1, "daemonset": 2}
	sort.Slice(ws, func(i, j int) bool {
		ki, _, _ := strings.Cut(ws[i].Ref, "/")
		kj, _, _ := strings.Cut(ws[j].Ref, "/")
		if ki != kj {
			return order[ki] < order[kj]
		}
		return ws[i].Ref < ws[j].Ref
	})
	return ws, nil
}

// ListObjects returns the objects of a resource, such as services or
// ingresses.networking.k8s.io, in a namespace, as decoded JSON.
func (c *Client) ListObjects(ctx context.Context, namespace, resource string) ([]map[string]any, error) {
	out, err := c.run(ctx, "-n", namespace, "get", resource, "-o", "json")
	if err != nil {
		return nil, err
	}
	var list struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", resource, err)
	}
	return list.Items, nil
}

// ConfigMapKeys lists the data and binaryData keys of a ConfigMap.
func (c *Client) ConfigMapKeys(ctx context.Context, namespace, name string) ([]string, error) {
	raw, err := c.GetConfigMapYAML(ctx, namespace, name)
	if err != nil {
		return nil, err
	}
	cm, err := ParseConfigMap(raw)
	if err != nil {
		return nil, err
	}
	keys := cm.DataKeys()
	for k := range cm.BinaryData {
		keys = append(keys, k)
	}
	return keys, nil
}

// SecretKeys lists the keys of a Secret. Only the names are printed by
// kubectl, never the values.
func (c *Client) SecretKeys(ctx context.Context, namespace, name string) ([]string, error) {
	out, err := c.run(ctx, "-n", namespace, "get", "secret", name, "-o", `go-template={{range $k, $v := .data}}{{$k}}{{"\n"}}{{end}}`)
	if err != nil {
		return nil, err
	}
	var keys []string
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if l != "" {
			keys = append(keys, l)
		}
	}
	return keys, nil
}

// GetPodsJSON returns `kubectl get pods -o json` for a namespace.
func (c *Client) GetPodsJSON(ctx context.Context, namespace string) ([]byte, error) {
	return c.run(ctx, "-n", namespace, "get", "pods", "-o", "json")
}

// GetWorkloadJSON returns a workload, such as deployment/api, as JSON.
func (c *Client) GetWorkloadJSON(ctx context.Context, namespace, ref string) ([]byte, error) {
	return c.run(ctx, "-n", namespace, "get", ref, "-o", "json")
}

// RolloutRestart runs `kubectl rollout restart` on a workload such as
// deployment/api: its pods are replaced according to its update strategy.
func (c *Client) RolloutRestart(ctx context.Context, namespace, ref string) ([]byte, error) {
	return c.run(ctx, "-n", namespace, "rollout", "restart", ref)
}

// RolloutStatus waits, up to timeout, until a workload's rollout is complete.
func (c *Client) RolloutStatus(ctx context.Context, namespace, ref string, timeout time.Duration) ([]byte, error) {
	return c.run(ctx, "-n", namespace, "rollout", "status", ref, "--timeout="+timeout.String())
}

// GetRaw sends a GET to a raw API path, such as a pod proxy URL.
func (c *Client) GetRaw(ctx context.Context, path string) ([]byte, error) {
	return c.run(ctx, "get", "--raw", path)
}

// PostRaw sends a POST with an empty body to a raw API path.
func (c *Client) PostRaw(ctx context.Context, path string) ([]byte, error) {
	f, err := os.CreateTemp("", "dexter-empty-*")
	if err != nil {
		return nil, err
	}
	f.Close()
	defer os.Remove(f.Name())
	return c.run(ctx, "create", "--raw", path, "-f", f.Name())
}

// Command returns a copy-pasteable kubectl command pinned to the client's context.
func (c *Client) Command(args ...string) string {
	parts := append([]string{"kubectl", "--context", c.context}, args...)
	for i, p := range parts {
		parts[i] = shellQuote(p)
	}
	return strings.Join(parts, " ")
}

func (c *Client) run(ctx context.Context, args ...string) ([]byte, error) {
	return run(ctx, c.bin, append([]string{"--context", c.context}, args...)...)
}

func run(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("kubectl: %s", msg)
	}
	return stdout.Bytes(), nil
}

var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'"'"'`) + "'"
}

// ConfigMap holds the parts of a ConfigMap dexter needs.
type ConfigMap struct {
	Kind       string            `yaml:"kind"`
	Metadata   Metadata          `yaml:"metadata"`
	Data       map[string]string `yaml:"data"`
	BinaryData map[string]string `yaml:"binaryData"`
}

// Metadata is the subset of ObjectMeta dexter reads.
type Metadata struct {
	Name            string            `yaml:"name"`
	Namespace       string            `yaml:"namespace"`
	ResourceVersion string            `yaml:"resourceVersion"`
	Labels          map[string]string `yaml:"labels"`
	Annotations     map[string]string `yaml:"annotations"`
}

// ParseConfigMap parses `kubectl get configmap -o yaml` output.
func ParseConfigMap(raw []byte) (*ConfigMap, error) {
	var cm ConfigMap
	if err := yaml.Unmarshal(raw, &cm); err != nil {
		return nil, fmt.Errorf("parsing configmap: %w", err)
	}
	if cm.Kind != "ConfigMap" {
		return nil, fmt.Errorf("expected kind ConfigMap, got %q", cm.Kind)
	}
	return &cm, nil
}

// DataKeys returns the sorted keys of .data.
func (cm *ConfigMap) DataKeys() []string {
	keys := make([]string, 0, len(cm.Data))
	for k := range cm.Data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// ManagedBy lists signs that a GitOps or packaging tool owns this ConfigMap and
// may revert a manual change on its next sync.
func (cm *ConfigMap) ManagedBy() []string { return cm.Metadata.ManagedBy() }

// ManagedBy lists signs, in labels and annotations, that a GitOps or
// packaging tool owns an object and may revert a manual change on its next
// sync.
func (md Metadata) ManagedBy() []string {
	var hints []string
	if v := md.Labels["app.kubernetes.io/managed-by"]; v != "" {
		hints = append(hints, "label app.kubernetes.io/managed-by="+v)
	}
	prefixes := []string{"meta.helm.sh/", "argocd.argoproj.io/", "kustomize.toolkit.fluxcd.io/", "helm.toolkit.fluxcd.io/"}
	add := func(kind string, m map[string]string) {
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, p := range prefixes {
				if strings.HasPrefix(k, p) {
					hints = append(hints, fmt.Sprintf("%s %s=%s", kind, k, m[k]))
					break
				}
			}
		}
	}
	add("label", md.Labels)
	add("annotation", md.Annotations)
	return hints
}
