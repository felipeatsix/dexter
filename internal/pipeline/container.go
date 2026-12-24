package pipeline

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/felipeatsix/dexter/internal/content"
	"github.com/felipeatsix/dexter/internal/workload"
)

// envRefChecks checks that the ConfigMaps and Secrets the container's env and
// envFrom read exist, with their keys. A reference the edit adds must
// resolve; one that was already there and does not only warns, as does an
// optional one, or one dexter may not read (RBAC). Secret values are never
// printed or saved: only their key names are read.
func (r *run) envRefChecks(ctx context.Context, orig, updated string) []content.Check {
	refs := workload.Refs(updated)
	if len(refs) == 0 {
		return nil
	}
	before := workload.Refs(orig)
	keys := map[string][]string{} // kind/name -> keys, nil if missing
	errs := map[string]error{}
	var checks []content.Check
	for _, ref := range refs {
		id := ref.Kind + "/" + ref.Name
		if _, done := keys[id]; !done && errs[id] == nil {
			var ks []string
			var err error
			if ref.Kind == "configmap" {
				ks, err = r.Kube.ConfigMapKeys(ctx, r.Namespace, ref.Name)
			} else {
				ks, err = r.Kube.SecretKeys(ctx, r.Namespace, ref.Name)
			}
			if err != nil {
				errs[id] = err
			} else {
				keys[id] = ks
			}
		}
		what := id
		if ref.Key != "" {
			what += " key " + ref.Key
		}
		var problem string
		switch err := errs[id]; {
		case err != nil && strings.Contains(strings.ToLower(err.Error()), "notfound"):
			problem = id + " does not exist"
		case err != nil:
			checks = append(checks, content.Check{OK: true, Warn: true, Msg: fmt.Sprintf("could not check %s: %s", what, firstLine(err.Error()))})
			continue
		case ref.Key != "" && !slices.Contains(keys[id], ref.Key):
			problem = id + " has no key " + ref.Key
		default:
			continue
		}
		switch {
		case ref.Optional:
			checks = append(checks, content.Check{OK: true, Warn: true, Msg: problem + " (optional: the variable is just not set)"})
		case slices.Contains(before, ref):
			checks = append(checks, content.Check{OK: true, Warn: true, Msg: problem + ": already so before this edit; new pods will fail to start"})
		default:
			checks = append(checks, content.Check{Msg: problem + ": new pods would fail to start"})
		}
	}
	if len(checks) == 0 {
		checks = append(checks, content.Check{OK: true, Msg: fmt.Sprintf("the %d ConfigMap/Secret reference(s) of env and envFrom resolve", len(refs))})
	}
	return checks
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}
