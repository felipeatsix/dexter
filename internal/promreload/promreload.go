// Package promreload finds the Prometheus pods that mount a ConfigMap and
// talks to them through the API server's pod proxy (kubectl get/create --raw),
// so no port-forward is needed. It needs RBAC on pods (list) and pods/proxy.
package promreload

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/felipeatsix/dexter/internal/kube"
)

// Instance is one Prometheus container that mounts the ConfigMap.
type Instance struct {
	Pod       string
	Container string
	Port      int
	Prefix    string // route prefix, "" or like "/prometheus"
	Reloader  string // name of a config-reloader sidecar, "" if none
	Lifecycle bool   // --web.enable-lifecycle: POST /-/reload is allowed
}

type podList struct {
	Items []struct {
		Metadata struct {
			Name              string  `json:"name"`
			DeletionTimestamp *string `json:"deletionTimestamp"`
		} `json:"metadata"`
		Spec struct {
			Volumes []struct {
				Name      string `json:"name"`
				ConfigMap *cmRef `json:"configMap"`
				Projected *struct {
					Sources []struct {
						ConfigMap *cmRef `json:"configMap"`
					} `json:"sources"`
				} `json:"projected"`
			} `json:"volumes"`
			Containers []container `json:"containers"`
		} `json:"spec"`
		Status struct {
			Phase string `json:"phase"`
		} `json:"status"`
	} `json:"items"`
}

type cmRef struct {
	Name string `json:"name"`
}

type container struct {
	Name    string   `json:"name"`
	Image   string   `json:"image"`
	Command []string `json:"command"`
	Args    []string `json:"args"`
	Ports   []struct {
		Name          string `json:"name"`
		ContainerPort int    `json:"containerPort"`
	} `json:"ports"`
	VolumeMounts []struct {
		Name string `json:"name"`
	} `json:"volumeMounts"`
}

func (c container) argv() []string { return append(append([]string{}, c.Command...), c.Args...) }

// Find returns the running Prometheus containers in namespace whose pod
// mounts configMap. A Prometheus container is one started with --config.file.
func Find(ctx context.Context, k *kube.Client, namespace, configMap string) ([]Instance, error) {
	raw, err := k.GetPodsJSON(ctx, namespace)
	if err != nil {
		return nil, err
	}
	var pods podList
	if err := json.Unmarshal(raw, &pods); err != nil {
		return nil, fmt.Errorf("parsing pods: %w", err)
	}
	var out []Instance
	for _, p := range pods.Items {
		if p.Status.Phase != "Running" || p.Metadata.DeletionTimestamp != nil {
			continue
		}
		vols := map[string]bool{}
		for _, v := range p.Spec.Volumes {
			if v.ConfigMap != nil && v.ConfigMap.Name == configMap {
				vols[v.Name] = true
			}
			if v.Projected != nil {
				for _, s := range v.Projected.Sources {
					if s.ConfigMap != nil && s.ConfigMap.Name == configMap {
						vols[v.Name] = true
					}
				}
			}
		}
		if len(vols) == 0 {
			continue
		}
		for _, c := range p.Spec.Containers {
			if _, ok := flagValue(c.argv(), "--config.file"); !ok {
				continue
			}
			inst := Instance{
				Pod:       p.Metadata.Name,
				Container: c.Name,
				Port:      port(c),
				Prefix:    prefix(c),
				Lifecycle: hasFlag(c.argv(), "--web.enable-lifecycle"),
			}
			for _, o := range p.Spec.Containers {
				if o.Name == c.Name || !mounts(o, vols) {
					continue
				}
				if strings.Contains(strings.ToLower(o.Name+" "+o.Image), "reload") {
					inst.Reloader = o.Name
				}
			}
			out = append(out, inst)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Pod < out[j].Pod })
	return out, nil
}

func mounts(c container, vols map[string]bool) bool {
	for _, m := range c.VolumeMounts {
		if vols[m.Name] {
			return true
		}
	}
	return false
}

// flagValue finds --name=value or --name value in argv.
func flagValue(argv []string, name string) (string, bool) {
	for i, a := range argv {
		if strings.HasPrefix(a, name+"=") {
			return strings.TrimPrefix(a, name+"="), true
		}
		if a == name && i+1 < len(argv) {
			return argv[i+1], true
		}
	}
	return "", false
}

func hasFlag(argv []string, name string) bool {
	for _, a := range argv {
		if a == name || a == name+"=true" {
			return true
		}
	}
	return false
}

func port(c container) int {
	if v, ok := flagValue(c.argv(), "--web.listen-address"); ok {
		if i := strings.LastIndex(v, ":"); i >= 0 {
			if p, err := strconv.Atoi(v[i+1:]); err == nil {
				return p
			}
		}
	}
	for _, p := range c.Ports {
		if p.Name == "web" || p.Name == "http" {
			return p.ContainerPort
		}
	}
	return 9090
}

func prefix(c container) string {
	v, ok := flagValue(c.argv(), "--web.route-prefix")
	if !ok {
		if ext, ok := flagValue(c.argv(), "--web.external-url"); ok {
			if u, err := url.Parse(ext); err == nil {
				v = u.Path
			}
		}
	}
	v = strings.TrimRight(v, "/")
	if v != "" && !strings.HasPrefix(v, "/") {
		v = "/" + v
	}
	return v
}

func (i Instance) proxy(namespace, path string) string {
	return fmt.Sprintf("/api/v1/namespaces/%s/pods/%s:%d/proxy%s%s", namespace, i.Pod, i.Port, i.Prefix, path)
}

// LoadedConfig returns the config Prometheus is running, from /api/v1/status/config.
func LoadedConfig(ctx context.Context, k *kube.Client, namespace string, i Instance) (string, error) {
	raw, err := k.GetRaw(ctx, i.proxy(namespace, "/api/v1/status/config"))
	if err != nil {
		return "", err
	}
	var resp struct {
		Status string `json:"status"`
		Data   struct {
			YAML string `json:"yaml"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return "", fmt.Errorf("parsing /api/v1/status/config: %w", err)
	}
	if resp.Status != "success" {
		return "", fmt.Errorf("/api/v1/status/config returned status %q", resp.Status)
	}
	return resp.Data.YAML, nil
}

// LastReloadOK reads prometheus_config_last_reload_successful.
func LastReloadOK(ctx context.Context, k *kube.Client, namespace string, i Instance) (bool, error) {
	q := url.Values{"query": {"prometheus_config_last_reload_successful"}}
	raw, err := k.GetRaw(ctx, i.proxy(namespace, "/api/v1/query?"+q.Encode()))
	if err != nil {
		return false, err
	}
	var resp struct {
		Status string `json:"status"`
		Data   struct {
			Result []struct {
				Value []any `json:"value"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return false, fmt.Errorf("parsing query result: %w", err)
	}
	if resp.Status != "success" || len(resp.Data.Result) == 0 || len(resp.Data.Result[0].Value) != 2 {
		return false, fmt.Errorf("prometheus_config_last_reload_successful not found")
	}
	return fmt.Sprint(resp.Data.Result[0].Value[1]) == "1", nil
}

// Reload asks Prometheus to reload its config (POST /-/reload).
func Reload(ctx context.Context, k *kube.Client, namespace string, i Instance) error {
	_, err := k.PostRaw(ctx, i.proxy(namespace, "/-/reload"))
	return err
}

// IsForbidden reports whether err is an RBAC denial from the API server.
func IsForbidden(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "forbidden")
}
