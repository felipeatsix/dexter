package pipeline

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/felipeatsix/dexter/internal/content"
	"github.com/felipeatsix/dexter/internal/objects"
)

// useAnnotation is the port name that tells the AWS load balancer controller to
// read the backend from an annotation: no Service is behind it.
const useAnnotation = "use-annotation"

// backendChecks says whether the Services and ports an Ingress routes to exist
// when its routing changes: the API server does not check them. It only warns,
// never blocks: an Ingress may be changed before its Service exists. Every
// backend is checked, and a problem that was there before the edit is said to
// be so.
func (r *run) backendChecks(ctx context.Context, orig, updated string) []content.Check {
	if r.t.kindName() != "ingress" || !touches(orig, updated, "spec.rules") && !touches(orig, updated, "spec.defaultBackend") {
		return nil
	}
	backends := ingressBackends(updated)
	if len(backends) == 0 {
		return nil
	}
	services, err := r.Kube.ListObjects(ctx, r.Namespace, "services")
	if err != nil {
		return []content.Check{{OK: true, Warn: true, Msg: "could not check that the backends' Services exist: " + firstLine(err.Error())}}
	}
	// Paths with the same problem share a line. Backends are compared with their
	// path: one that now goes to a Service already missing for another path is
	// broken by this edit.
	before := ingressBackends(orig)
	var problems []string
	paths := map[string][]string{}
	for _, b := range backends {
		problem := b.problem(services, r.Namespace)
		if problem == "" {
			continue
		}
		if slices.Contains(before, b) {
			problem += " (already so before this edit)"
		}
		if len(paths[problem]) == 0 {
			problems = append(problems, problem)
		}
		paths[problem] = append(paths[problem], b.path)
	}
	if len(problems) == 0 {
		count := "1 backend"
		if len(backends) > 1 {
			count = fmt.Sprintf("%d backends", len(backends))
		}
		return []content.Check{{OK: true, Msg: fmt.Sprintf("every backend's Service and port exist (%s)", count)}}
	}
	var checks []content.Check
	for _, problem := range problems {
		checks = append(checks, content.Check{OK: true, Warn: true, Msg: strings.Join(paths[problem], ", ") + ": " + problem})
	}
	return checks
}

// ingressBackend is a Service an Ingress routes to.
type ingressBackend struct {
	path    string // like shop.example/api, or "default backend"
	service string
	port    string // a number or a name
}

// ingressBackends reads the Services an Ingress's text routes to. Backends that
// are not a Service are left out, and so are malformed ones, which the server
// dry run refuses.
func ingressBackends(text string) []ingressBackend {
	var backends []ingressBackend
	add := func(path string, backend any) {
		service := child(backend, "service")
		name, _ := child(service, "name").(string)
		port, _ := child(service, "port", "name").(string)
		if number := child(service, "port", "number"); port == "" && number != nil {
			port = fmt.Sprint(number)
		}
		if name != "" && port != "" && port != useAnnotation {
			backends = append(backends, ingressBackend{path: path, service: name, port: port})
		}
	}
	add("default backend", objects.Value(text, "spec.defaultBackend"))
	rules, _ := objects.Value(text, "spec.rules").([]any)
	for _, rule := range rules {
		host, _ := child(rule, "host").(string)
		if host == "" {
			host = "*" // any host, as kubectl describe writes it
		}
		paths, _ := child(rule, "http", "paths").([]any)
		for _, p := range paths {
			path, _ := child(p, "path").(string)
			add(host+path, child(p, "backend"))
		}
	}
	return backends
}

// problem says what is missing behind a backend, "" if nothing is. An
// ExternalName Service only has to exist: it may list no ports.
func (b ingressBackend) problem(services []map[string]any, namespace string) string {
	i := slices.IndexFunc(services, func(s map[string]any) bool { return child(s, "metadata", "name") == b.service })
	if i < 0 {
		return fmt.Sprintf("no Service %s in %s", b.service, namespace)
	}
	if child(services[i], "spec", "type") == "ExternalName" {
		return ""
	}
	var has []string
	ports, _ := child(services[i], "spec", "ports").([]any)
	for _, p := range ports {
		port := fmt.Sprint(child(p, "port"))
		name, _ := child(p, "name").(string)
		if b.port == port || b.port == name {
			return ""
		}
		if name != "" {
			port += " (" + name + ")"
		}
		has = append(has, port)
	}
	if len(has) == 0 {
		return fmt.Sprintf("Service %s has no port %s: it lists none", b.service, b.port)
	}
	return fmt.Sprintf("Service %s has no port %s, only %s", b.service, b.port, strings.Join(has, ", "))
}

// child returns the value under nested keys, nil if there is none.
func child(v any, keys ...string) any {
	for _, k := range keys {
		m, _ := v.(map[string]any)
		v = m[k]
	}
	return v
}
