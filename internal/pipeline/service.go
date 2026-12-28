package pipeline

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/felipeatsix/dexter/internal/content"
	"github.com/felipeatsix/dexter/internal/objects"
)

// selectorChecks says which pods a Service gets when its selector changes:
// the API server accepts any valid selector, so a typo would leave the Service
// without endpoints. It only warns, never blocks: a Service may be changed
// before its pods exist. An ExternalName Service has no endpoints, and without
// a selector Kubernetes does not manage them: neither is checked.
func (r *run) selectorChecks(ctx context.Context, orig, updated string) []content.Check {
	if r.t.kindName() != "service" || !touches(orig, updated, "spec.selector") ||
		objects.Value(updated, "spec.type") == "ExternalName" {
		return nil
	}
	before, after := selectorOf(orig), selectorOf(updated)
	if len(after) == 0 {
		return nil
	}
	pods, err := r.servicePods(ctx)
	if err != nil {
		return []content.Check{{OK: true, Warn: true, Msg: "could not check which pods the new selector matches: " + firstLine(err.Error())}}
	}
	was := "before: no selector"
	if len(before) > 0 {
		n, ready := countPods(pods, before)
		was = fmt.Sprintf("before: %s, %d ready", podCount(n), ready)
	}
	n, ready := countPods(pods, after)
	switch {
	case n == 0:
		return []content.Check{{OK: true, Warn: true, Msg: fmt.Sprintf(
			"no pod matches the new selector %s: the Service will have no endpoints (%s)", selectorText(after), was)}}
	case ready == 0 && objects.Value(updated, "spec.publishNotReadyAddresses") != true:
		return []content.Check{{OK: true, Warn: true, Msg: fmt.Sprintf(
			"the new selector matches %s, none ready: the Service will have no ready endpoints until one is (%s)", podCount(n), was)}}
	}
	return []content.Check{{OK: true, Msg: fmt.Sprintf("the new selector matches %s, %d ready (%s)", podCount(n), ready, was)}}
}

// servicePod is what a Service looks at in a pod.
type servicePod struct {
	labels map[string]string
	ready  bool
}

// servicePods lists the pods of the namespace a Service can send traffic to:
// not those that finished or are being deleted.
func (r *run) servicePods(ctx context.Context) ([]servicePod, error) {
	raw, err := r.Kube.GetPodsJSON(ctx, r.Namespace)
	if err != nil {
		return nil, err
	}
	var list struct {
		Items []struct {
			Metadata struct {
				Labels            map[string]string `json:"labels"`
				DeletionTimestamp string            `json:"deletionTimestamp"`
			} `json:"metadata"`
			Status struct {
				Phase      string `json:"phase"`
				Conditions []struct {
					Type   string `json:"type"`
					Status string `json:"status"`
				} `json:"conditions"`
			} `json:"status"`
		} `json:"items"`
	}
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("parsing pods: %w", err)
	}
	var pods []servicePod
	for _, it := range list.Items {
		if it.Metadata.DeletionTimestamp != "" || it.Status.Phase == "Succeeded" || it.Status.Phase == "Failed" {
			continue
		}
		pod := servicePod{labels: it.Metadata.Labels}
		for _, c := range it.Status.Conditions {
			if c.Type == "Ready" && c.Status == "True" {
				pod.ready = true
			}
		}
		pods = append(pods, pod)
	}
	return pods, nil
}

// countPods counts the pods with every label of selector, and the ready ones.
func countPods(pods []servicePod, selector map[string]string) (matching, ready int) {
	for _, p := range pods {
		match := true
		for k, v := range selector {
			if got, ok := p.labels[k]; !ok || got != v {
				match = false
				break
			}
		}
		if match {
			matching++
			if p.ready {
				ready++
			}
		}
	}
	return matching, ready
}

// selectorOf reads spec.selector of a Service's text.
func selectorOf(text string) map[string]string {
	m, _ := objects.Value(text, "spec.selector").(map[string]any)
	sel := make(map[string]string, len(m))
	for k, v := range m {
		sel[k] = fmt.Sprint(v)
	}
	return sel
}

// selectorText writes a selector as kubectl's -l takes it: app=api,tier=web.
func selectorText(selector map[string]string) string {
	var kv []string
	for k, v := range selector {
		kv = append(kv, k+"="+v)
	}
	slices.Sort(kv)
	return strings.Join(kv, ",")
}

func podCount(n int) string {
	if n == 1 {
		return "1 pod"
	}
	return fmt.Sprintf("%d pods", n)
}
