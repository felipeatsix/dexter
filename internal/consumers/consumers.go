// Package consumers finds the pods that use a ConfigMap key and says whether
// they will see a change by themselves.
//
// A ConfigMap mounted as a volume is updated in the pod by the kubelet within
// a minute or two (the app must still re-read the file). A key mounted with
// subPath, or used through env or envFrom, only changes when the pod restarts.
// So does whatever an init container read: it runs once, when the pod starts,
// unless it is a sidecar (restartPolicy Always), which keeps running.
package consumers

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/felipeatsix/dexter/internal/kube"
)

// Use is one container using the key.
type Use struct {
	Pod       string
	Container string
	How       string // e.g. "mounted at /etc/app", "env APP_CONFIG"
	// Live is true when the pod sees changes without a restart.
	Live bool
	// Owner is the workload to restart, like "deployment/api"; "" if unknown.
	Owner string
}

type podList struct {
	Items []struct {
		Metadata struct {
			Name            string            `json:"name"`
			Labels          map[string]string `json:"labels"`
			OwnerReferences []struct {
				Kind string `json:"kind"`
				Name string `json:"name"`
			} `json:"ownerReferences"`
		} `json:"metadata"`
		Spec struct {
			Volumes []struct {
				Name      string `json:"name"`
				ConfigMap *cmVol `json:"configMap"`
				Projected *struct {
					Sources []struct {
						ConfigMap *cmVol `json:"configMap"`
					} `json:"sources"`
				} `json:"projected"`
			} `json:"volumes"`
			Containers     []container `json:"containers"`
			InitContainers []container `json:"initContainers"`
		} `json:"spec"`
		Status struct {
			Phase string `json:"phase"`
		} `json:"status"`
	} `json:"items"`
}

type container struct {
	Name         string `json:"name"`
	VolumeMounts []struct {
		Name      string `json:"name"`
		MountPath string `json:"mountPath"`
		SubPath   string `json:"subPath"`
	} `json:"volumeMounts"`
	Env []struct {
		Name      string `json:"name"`
		ValueFrom *struct {
			ConfigMapKeyRef *struct {
				Name string `json:"name"`
				Key  string `json:"key"`
			} `json:"configMapKeyRef"`
		} `json:"valueFrom"`
	} `json:"env"`
	EnvFrom []struct {
		ConfigMapRef *struct {
			Name string `json:"name"`
		} `json:"configMapRef"`
	} `json:"envFrom"`
	// RestartPolicy is Always for an init container that keeps running next
	// to the others: a sidecar.
	RestartPolicy string `json:"restartPolicy"`
}

type cmVol struct {
	Name  string `json:"name"`
	Items []struct {
		Key  string `json:"key"`
		Path string `json:"path"`
	} `json:"items"`
}

// includes reports whether the volume exposes key: all keys when no items
// are listed, otherwise only the listed ones.
func (v *cmVol) includes(configMap, key string) bool {
	if v == nil || v.Name != configMap {
		return false
	}
	if len(v.Items) == 0 {
		return true
	}
	for _, it := range v.Items {
		if it.Key == key {
			return true
		}
	}
	return false
}

// Find lists the running pods in namespace that use key of configMap.
func Find(ctx context.Context, k *kube.Client, namespace, configMap, key string) ([]Use, error) {
	raw, err := k.GetPodsJSON(ctx, namespace)
	if err != nil {
		return nil, err
	}
	var pods podList
	if err := json.Unmarshal(raw, &pods); err != nil {
		return nil, fmt.Errorf("parsing pods: %w", err)
	}
	var uses []Use
	for _, p := range pods.Items {
		if p.Status.Phase != "Running" {
			continue
		}
		owner := ""
		if refs := p.Metadata.OwnerReferences; len(refs) > 0 {
			switch refs[0].Kind {
			case "ReplicaSet":
				// Deployment pods: the ReplicaSet is <deployment>-<pod-template-hash>.
				if h := p.Metadata.Labels["pod-template-hash"]; h != "" && strings.HasSuffix(refs[0].Name, "-"+h) {
					owner = "deployment/" + strings.TrimSuffix(refs[0].Name, "-"+h)
				}
			case "StatefulSet", "DaemonSet":
				owner = strings.ToLower(refs[0].Kind) + "/" + refs[0].Name
			}
		}
		vols := map[string]bool{}
		for _, v := range p.Spec.Volumes {
			if v.ConfigMap.includes(configMap, key) {
				vols[v.Name] = true
			}
			if v.Projected != nil {
				for _, s := range v.Projected.Sources {
					if s.ConfigMap.includes(configMap, key) {
						vols[v.Name] = true
					}
				}
			}
		}
		inits := len(p.Spec.InitContainers)
		for i, c := range append(p.Spec.InitContainers, p.Spec.Containers...) {
			finished := i < inits && c.RestartPolicy != "Always"
			add := func(how string, live bool) {
				if finished {
					how, live = "init container, "+how, false
				}
				uses = append(uses, Use{Pod: p.Metadata.Name, Container: c.Name, How: how, Live: live, Owner: owner})
			}
			for _, m := range c.VolumeMounts {
				if !vols[m.Name] {
					continue
				}
				if m.SubPath != "" {
					add("mounted with subPath at "+m.MountPath, false)
				} else {
					add("mounted at "+m.MountPath, true)
				}
			}
			for _, e := range c.Env {
				if r := e.ValueFrom; r != nil && r.ConfigMapKeyRef != nil && r.ConfigMapKeyRef.Name == configMap && r.ConfigMapKeyRef.Key == key {
					add("env "+e.Name, false)
				}
			}
			for _, e := range c.EnvFrom {
				if e.ConfigMapRef != nil && e.ConfigMapRef.Name == configMap {
					add("envFrom (all keys as env vars)", false)
				}
			}
		}
	}
	sort.SliceStable(uses, func(i, j int) bool { return uses[i].Pod < uses[j].Pod })
	return uses, nil
}

// RestartTargets returns the workloads whose pods only see the change after
// a restart, without duplicates.
func RestartTargets(uses []Use) (owners []string, orphans []string) {
	seen := map[string]bool{}
	for _, u := range uses {
		if u.Live {
			continue
		}
		name := u.Owner
		if name == "" {
			name = "pod/" + u.Pod
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		if u.Owner != "" {
			owners = append(owners, u.Owner)
		} else {
			orphans = append(orphans, u.Pod)
		}
	}
	return owners, orphans
}

// Workload is what a restart of a Deployment, StatefulSet or DaemonSet
// involves.
type Workload struct {
	// Replicas is the desired number of pods: spec.replicas, or for a
	// DaemonSet the number of nodes it is scheduled on.
	Replicas int
	// Strategy is the update strategy: RollingUpdate, Recreate (Deployments)
	// or OnDelete (StatefulSets and DaemonSets).
	Strategy string
}

// Describe reads a workload such as deployment/api.
func Describe(ctx context.Context, k *kube.Client, namespace, ref string) (Workload, error) {
	raw, err := k.GetWorkloadJSON(ctx, namespace, ref)
	if err != nil {
		return Workload{}, err
	}
	var obj struct {
		Spec struct {
			Replicas       *int                  `json:"replicas"`
			Strategy       struct{ Type string } `json:"strategy"`
			UpdateStrategy struct{ Type string } `json:"updateStrategy"`
		} `json:"spec"`
		Status struct {
			DesiredNumberScheduled int `json:"desiredNumberScheduled"`
		} `json:"status"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return Workload{}, fmt.Errorf("parsing %s: %w", ref, err)
	}
	w := Workload{Strategy: obj.Spec.Strategy.Type}
	if w.Strategy == "" {
		w.Strategy = obj.Spec.UpdateStrategy.Type
	}
	if w.Strategy == "" {
		w.Strategy = "RollingUpdate" // the API server's default for every kind
	}
	switch {
	case strings.HasPrefix(ref, "daemonset/"):
		w.Replicas = obj.Status.DesiredNumberScheduled
	case obj.Spec.Replicas != nil:
		w.Replicas = *obj.Spec.Replicas
	default:
		w.Replicas = 1 // the API server's default
	}
	return w, nil
}

// String describes the workload in a few words, for the restart question.
func (w Workload) String() string {
	pods := fmt.Sprintf("%d pods", w.Replicas)
	if w.Replicas == 1 {
		pods = "1 pod"
	}
	return pods + " · " + w.Strategy
}

// PodsOf returns the pods, without duplicates, whose uses need a restart and
// belong to owner.
func PodsOf(uses []Use, owner string) []string {
	var pods []string
	seen := map[string]bool{}
	for _, u := range uses {
		if u.Live || u.Owner != owner || seen[u.Pod] {
			continue
		}
		seen[u.Pod] = true
		pods = append(pods, u.Pod)
	}
	return pods
}
