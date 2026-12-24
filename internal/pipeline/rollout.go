package pipeline

import (
	"context"
	"errors"
	"fmt"

	"github.com/felipeatsix/dexter/internal/consumers"
)

// rolloutNotes says, before the apply question, what applying does to the
// workload's pods: a change to the pod template replaces them, as the update
// strategy says.
func (r *run) rolloutNotes(ctx context.Context) {
	p, ref := r.p, r.t.ref()
	w, err := consumers.Describe(ctx, r.Kube, r.Namespace, ref)
	if err != nil {
		p.Warn("could not read the update strategy of %s: %v", ref, err)
		p.Info("applying changes its pod template: its pods are replaced as its update strategy says")
		return
	}
	r.strategy = w.Strategy
	switch w.Strategy {
	case "OnDelete":
		p.Warn("%s uses the OnDelete update strategy: its pods keep running unchanged until you delete them", ref)
	case "Recreate":
		p.Warn("applying stops every pod of %s before new ones start (%s)", ref, w)
	default:
		p.Info("applying replaces the pods of %s with a rolling update (%s)", ref, w)
	}
}

// rollout waits for the rollout the patch started, and records how it went.
// After a failed rollout it points to "Rollback a previous run".
func (r *run) rollout(ctx context.Context) error {
	p, ref := r.p, r.t.ref()
	defer func() {
		if err := r.writeMeta(); err != nil {
			p.Warn("%v", err)
		}
	}()
	if r.strategy == "OnDelete" {
		p.Info("%s uses the OnDelete update strategy: delete its pods when you are ready; they are recreated with the change", ref)
		r.recordRestart(ref, RestartManual)
		return nil
	}
	p.Info("waiting up to %s for the rollout", r.Restart.Timeout)
	if _, err := r.Kube.RolloutStatus(ctx, r.Namespace, ref, r.Restart.Timeout); err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			p.Warn("stopped waiting for %s; its rollout goes on in the cluster", ref)
			p.Command(r.Kube.Command("-n", r.Namespace, "rollout", "status", ref))
			return fmt.Errorf("the %s is patched; its rollout was not followed to the end", r.t.kindName())
		}
		r.recordRestart(ref, RestartFailed)
		p.Fail("%s did not roll out: %v", ref, err)
		p.Info("new pods may fail to pull the image, crash at start (a missing variable), not fit on a node (requests too high) or be killed (memory limit too low): check its pods and events")
		p.Info("to put the container back as it was, run dexter and pick \"Rollback a previous run\"")
		return fmt.Errorf("the %s is patched, but %s did not finish rolling out", r.t.kindName(), ref)
	}
	p.OK("%s rolled out: its pods run with the change", ref)
	r.recordRestart(ref, RestartRolledOut)
	return nil
}
