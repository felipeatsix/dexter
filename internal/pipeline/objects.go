package pipeline

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/felipeatsix/dexter/internal/objects"
)

// objectNotes says, before the apply question, what applying a generic edit
// does, by kind: most changes take effect at once.
func (r *run) objectNotes(orig, updated string) {
	p := r.p
	changed := objects.ChangedPaths(orig, updated)
	changes := func(prefix string) bool { return touches(orig, updated, prefix) }
	switch r.t.kindName() {
	case "service":
		if changes("spec.selector") {
			p.Warn("the selector changes which pods get the traffic, at once")
		}
		if changes("spec.ports") {
			p.Warn("clients of a port you change or remove lose it at once")
		}
		if changes("spec.type") {
			from, to := objects.Value(orig, "spec.type"), objects.Value(updated, "spec.type")
			p.Warn("the type changes from %v to %v at once", orDefault(from, "ClusterIP"), orDefault(to, "ClusterIP"))
			if from == "LoadBalancer" || to == "LoadBalancer" {
				p.Info("a load balancer address is allocated or released: a rollback may not get the same address back")
			}
		}
	case "ingress":
		if changes("spec.rules") || changes("spec.tls") || changes("spec.defaultBackend") {
			p.Warn("routing changes at once for the hosts and paths you changed")
		}
		if changes("spec.ingressClassName") {
			p.Warn("another Ingress controller serves it: its address may change")
		}
	case "networkpolicy":
		if changes("spec") {
			p.Warn("the policy applies to traffic at once: connections it no longer allows are dropped")
		}
	case "horizontalpodautoscaler":
		if changes("spec.scaleTargetRef") {
			p.Warn("the HPA scales another workload from now on")
		} else if changes("spec") {
			p.Info("the HPA may scale %s at once", objects.Value(updated, "spec.scaleTargetRef.name"))
		}
	case "poddisruptionbudget":
		if changes("spec") {
			p.Info("it applies from the next voluntary disruption (a node drain, an eviction)")
		}
	case "cronjob":
		if changes("spec.suspend") {
			if objects.Value(updated, "spec.suspend") == true {
				p.Warn("no new job starts until suspend is false again; jobs already running go on")
			} else {
				p.Info("jobs start again from the next scheduled time; missed ones may start at once, as startingDeadlineSeconds allows")
			}
		}
		if changes("spec.schedule") || changes("spec.timeZone") {
			r.printNextRun(updated)
		}
		if changes("spec.jobTemplate") {
			p.Info("only jobs started from now on use the new template; running jobs keep theirs")
		}
	}
	if len(changed) > 0 && !slices.ContainsFunc(changed, func(c string) bool { return strings.HasPrefix(c, "spec.") }) {
		p.Info("only labels and annotations change: nothing that runs is affected, unless a tool reads them")
	}
}

func orDefault(v any, d string) any {
	if v == nil {
		return d
	}
	return v
}

// objectFollowUp is step 9 of a generic edit, by kind.
func (r *run) objectFollowUp(ctx context.Context, orig, updated string) error {
	p := r.p
	switch r.t.kindName() {
	case "service":
		if objects.Value(updated, "spec.type") != "LoadBalancer" {
			p.OK("a Service change applies at once: nothing to wait for")
			return nil
		}
		return r.waitFor(ctx, "a load balancer address", func(raw []byte) (string, bool) {
			return loadBalancerAddress(raw)
		})
	case "ingress":
		if touches(orig, updated, "spec.ingressClassName") {
			return r.waitFor(ctx, "an address", loadBalancerAddress)
		}
		r.showLive(ctx, "address", loadBalancerAddress, "no address yet: the Ingress controller sets one")
		return nil
	case "cronjob":
		r.printNextRun(updated)
		r.showLive(ctx, "last scheduled", lastSchedule, "it has not run yet")
		return nil
	case "horizontalpodautoscaler", "poddisruptionbudget":
		return r.waitFor(ctx, "the controller to read the new spec", func(raw []byte) (string, bool) {
			return observed(raw, r.t.kindName())
		})
	}
	p.OK("nothing to wait for: it applies at once")
	return nil
}

// touches reports whether a dotted path, or one below it, changed.
func touches(orig, updated, prefix string) bool {
	return slices.ContainsFunc(objects.ChangedPaths(orig, updated), func(c string) bool {
		return c == prefix || strings.HasPrefix(c, prefix+".")
	})
}

// showLive re-reads the object once and prints what get finds, or none.
func (r *run) showLive(ctx context.Context, what string, get func([]byte) (string, bool), none string) {
	raw, err := r.Kube.GetYAML(ctx, r.Namespace, r.t.ref())
	if err != nil {
		r.p.Warn("could not re-read %s: %v", r.t.ref(), err)
		return
	}
	if v, ok := get(raw); ok {
		r.p.OK("%s: %s", what, v)
		return
	}
	r.p.Info("%s", none)
}

// observed reports whether an HPA's or a PDB's controller has read its
// latest spec (status.observedGeneration), and its status in a few words.
func observed(raw []byte, kind string) (string, bool) {
	var obj struct {
		Metadata struct {
			Generation int64 `yaml:"generation"`
		} `yaml:"metadata"`
		Status struct {
			ObservedGeneration int64 `yaml:"observedGeneration"`
			CurrentReplicas    int   `yaml:"currentReplicas"`
			DesiredReplicas    int   `yaml:"desiredReplicas"`
			DisruptionsAllowed int   `yaml:"disruptionsAllowed"`
			CurrentHealthy     int   `yaml:"currentHealthy"`
			DesiredHealthy     int   `yaml:"desiredHealthy"`
		} `yaml:"status"`
	}
	if yaml.Unmarshal(raw, &obj) != nil || obj.Status.ObservedGeneration < obj.Metadata.Generation {
		return "", false
	}
	st := obj.Status
	if kind == "horizontalpodautoscaler" {
		return fmt.Sprintf("%d replicas now, %d wanted", st.CurrentReplicas, st.DesiredReplicas), true
	}
	return fmt.Sprintf("%d disruption(s) allowed · %d pods healthy, %d needed", st.DisruptionsAllowed, st.CurrentHealthy, st.DesiredHealthy), true
}

// waitFor re-reads the object every interval until done reports what it
// waited for, up to the restart timeout.
func (r *run) waitFor(ctx context.Context, what string, done func(raw []byte) (string, bool)) error {
	p, ref := r.p, r.t.ref()
	p.Info("waiting up to %s for %s", r.Restart.Timeout, what)
	deadline := time.Now().Add(r.Restart.Timeout)
	for {
		raw, err := r.Kube.GetYAML(ctx, r.Namespace, ref)
		if err == nil {
			if got, ok := done(raw); ok {
				p.OK("%s: %s", what, got)
				return nil
			}
		}
		if time.Now().After(deadline) {
			p.Warn("no %s after %s: check the events of %s", what, r.Restart.Timeout, ref)
			p.Command(r.Kube.Command("-n", r.Namespace, "describe", ref))
			return fmt.Errorf("the %s is patched, but %s did not show up", r.t.kindName(), what)
		}
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.Canceled) {
				p.Warn("stopped waiting for %s", what)
			}
			return fmt.Errorf("the %s is patched; dexter stopped waiting for %s", r.t.kindName(), what)
		case <-time.After(r.Restart.Interval):
		}
	}
}

// loadBalancerAddress reads status.loadBalancer.ingress of a Service or an
// Ingress.
func loadBalancerAddress(raw []byte) (string, bool) {
	var obj struct {
		Status struct {
			LoadBalancer struct {
				Ingress []struct {
					IP       string `yaml:"ip"`
					Hostname string `yaml:"hostname"`
				} `yaml:"ingress"`
			} `yaml:"loadBalancer"`
		} `yaml:"status"`
	}
	if yaml.Unmarshal(raw, &obj) != nil {
		return "", false
	}
	var addrs []string
	for _, in := range obj.Status.LoadBalancer.Ingress {
		if in.IP != "" {
			addrs = append(addrs, in.IP)
		}
		if in.Hostname != "" {
			addrs = append(addrs, in.Hostname)
		}
	}
	return strings.Join(addrs, ", "), len(addrs) > 0
}

// printNextRun says when a CronJob next starts a job, from its text.
func (r *run) printNextRun(text string) {
	if objects.Value(text, "spec.suspend") == true {
		r.p.Info("suspended: no job starts until suspend is false")
		return
	}
	schedule, _ := objects.Value(text, "spec.schedule").(string)
	tz, _ := objects.Value(text, "spec.timeZone").(string)
	next, err := objects.NextRun(schedule, tz, time.Now())
	if err != nil {
		r.p.Warn("%v", err)
		return
	}
	zone := tz
	if zone == "" {
		zone = "the controller's time zone, UTC assumed"
	}
	r.p.OK("schedule %q (%s): next job at %s", schedule, zone, next.Format("Mon 02 Jan 2006 15:04 MST"))
}

// lastSchedule reads a CronJob's status.lastScheduleTime.
func lastSchedule(raw []byte) (string, bool) {
	var obj struct {
		Status struct {
			LastScheduleTime string `yaml:"lastScheduleTime"`
		} `yaml:"status"`
	}
	if yaml.Unmarshal(raw, &obj) != nil || obj.Status.LastScheduleTime == "" {
		return "", false
	}
	return obj.Status.LastScheduleTime, true
}
