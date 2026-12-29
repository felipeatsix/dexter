package pipeline

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/felipeatsix/dexter/internal/consumers"
)

// Results of a restart, stored in run.json.
const (
	RestartRolledOut = "rolled-out" // restarted, and the rollout completed
	RestartFailed    = "failed"     // restarted, but the rollout did not complete
	RestartDeclined  = "declined"   // you answered NO
	RestartPrinted   = "printed"    // not offered (--no-restart, or an earlier rollout failed): command printed
	RestartManual    = "manual"     // OnDelete strategy: pods must be deleted by hand
)

// consumers lists the pods that use the key and says which of them only see
// the change after a restart. For each workload to restart it shows its size
// and update strategy and asks [yes/NO]; a yes runs `kubectl rollout restart`
// and waits for the rollout. Nothing is restarted without a yes, and after a
// failed rollout the remaining restarts are only printed.
func (r *run) consumers(ctx context.Context) error {
	p := r.p
	uses, err := consumers.Find(ctx, r.Kube, r.Namespace, r.ConfigMap, r.Key)
	if err != nil {
		p.Warn("could not list pods in %s: %v", r.Namespace, err)
		p.Info("pods that read %s through env vars, a subPath mount or an init container only see the change after a restart", r.Key)
		return nil
	}
	if len(uses) == 0 {
		p.Info("no running pod in %s uses %s", r.Namespace, r.Key)
		return nil
	}
	for _, u := range uses {
		state := "sees the change after a restart"
		if u.Live {
			state = "file updated by the kubelet within a minute or two; the app must re-read it"
		}
		p.KV(u.Pod+"/"+u.Container, u.How+" · "+state)
	}
	owners, orphans := consumers.RestartTargets(uses)
	if len(owners)+len(orphans) == 0 {
		p.OK("every pod reads the key from a mounted file: no restart needed for the file to change")
		return nil
	}

	p.Warn("some pods only see the change after a restart")
	offer := !r.Restart.Skip
	if !offer {
		p.Info("not offering to restart (--no-restart); when you are ready:")
	}
	var failed []string
	for _, o := range owners {
		cmd := r.Kube.Command("-n", r.Namespace, "rollout", "restart", o)
		w, derr := consumers.Describe(ctx, r.Kube, r.Namespace, o)
		if derr == nil && (!offer || w.Strategy == "OnDelete") {
			p.KV(o, w.String()) // the question below says it otherwise
		}
		if derr == nil && w.Strategy == "OnDelete" {
			p.Warn("%s uses the OnDelete update strategy: a rollout restart does not replace its pods", o)
			p.Info("delete its pods when you are ready; they are recreated with the new content:")
			p.Command(r.Kube.Command(append([]string{"-n", r.Namespace, "delete", "pod"}, consumers.PodsOf(uses, o)...)...))
			r.recordRestart(o, RestartManual)
			continue
		}
		if !offer {
			p.Command(cmd)
			r.recordRestart(o, RestartPrinted)
			continue
		}
		if derr == nil && w.Strategy == "Recreate" {
			p.Warn("%s uses the Recreate strategy: all its pods stop before new ones start", o)
		}
		q := "Restart " + o + " now"
		if derr == nil {
			q += " (" + w.String() + ")"
		}
		if !r.ask(ctx, q) {
			p.Info("not restarting; when you are ready:")
			p.Command(cmd)
			r.recordRestart(o, RestartDeclined)
			continue
		}
		if err := r.restart(ctx, o); err != nil {
			p.Fail("%v", err)
			failed = append(failed, o)
			r.recordRestart(o, RestartFailed)
			offer = false
			p.Info("if the new content is the cause, run dexter and pick \"Rollback a previous run\", then restart %s again", o)
			p.Info("not offering the other restarts after a failed rollout; when you are ready:")
			continue
		}
		r.recordRestart(o, RestartRolledOut)
	}
	for _, pod := range orphans {
		p.Info("pod %s has no Deployment, StatefulSet or DaemonSet to restart; recreate it yourself", pod)
	}
	if err := r.writeMeta(); err != nil {
		p.Warn("%v", err)
	}
	if len(failed) > 0 {
		return fmt.Errorf("the configmap is patched, but %s did not finish restarting", strings.Join(failed, ", "))
	}
	return nil
}

// restart runs `kubectl rollout restart` on a workload and waits for the
// rollout to complete.
func (r *run) restart(ctx context.Context, owner string) error {
	p := r.p
	if _, err := r.Kube.RolloutRestart(ctx, r.Namespace, owner); err != nil {
		return fmt.Errorf("could not restart %s: %v", owner, err)
	}
	p.OK("%s restarted; waiting up to %s for the rollout", owner, r.Restart.Timeout)
	if _, err := r.Kube.RolloutStatus(ctx, r.Namespace, owner, r.Restart.Timeout); err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return fmt.Errorf("stopped waiting for %s; its rollout goes on in the cluster", owner)
		}
		return fmt.Errorf("%s did not roll out: %v", owner, err)
	}
	p.OK("%s rolled out: its pods run with the new content", owner)
	return nil
}

func (r *run) recordRestart(owner, result string) {
	r.meta.Restarts = append(r.meta.Restarts, Restart{Workload: owner, Result: result})
}
