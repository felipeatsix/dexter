package pipeline

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/felipeatsix/dexter/internal/promcfg"
	"github.com/felipeatsix/dexter/internal/promreload"
	"github.com/felipeatsix/dexter/internal/ui"
)

// reload makes sure every Prometheus pod that mounts the ConfigMap runs the
// new config. Pods with a config-reloader sidecar are only watched; pods with
// --web.enable-lifecycle get POST /-/reload after a [yes/NO]; others must be
// restarted by hand. A pod counts as done when /api/v1/status/config has the
// new jobs and static targets and its last reload succeeded.
//
// The kubelet can take a minute or more to update a mounted ConfigMap, and a
// reload before that reloads the old file, so reloads are repeated on every
// poll until the new config shows up.
func (r *run) reload(ctx context.Context, updated string) error {
	p := r.p
	if r.Reload.Skip {
		p.Info("skipped (--no-reload); reload Prometheus yourself")
		return nil
	}
	want, err := promcfg.Fingerprint(updated)
	if err != nil {
		return err
	}
	insts, err := promreload.Find(ctx, r.Kube, r.Namespace, r.ConfigMap)
	if err != nil {
		p.Warn("could not list pods in %s: %v", r.Namespace, err)
		p.Info("reload Prometheus yourself: a config-reloader sidecar does it within a minute or two;")
		p.Info("otherwise POST /-/reload (needs --web.enable-lifecycle) or restart the Prometheus pod")
		return nil
	}
	if len(insts) == 0 {
		p.Warn("no running Prometheus pod in %s mounts this configmap", r.Namespace)
		p.Info("if Prometheus reads it some other way, reload it yourself")
		return nil
	}

	type state struct {
		inst     promreload.Instance
		post     bool // send POST /-/reload on each poll
		baseline *bool
		done     bool
	}
	var watch []*state
	var postable []*state
	for _, in := range insts {
		how := "no reloader sidecar, --web.enable-lifecycle off"
		switch {
		case in.Reloader != "":
			how = "reloader sidecar " + in.Reloader
		case in.Lifecycle:
			how = "no reloader sidecar, --web.enable-lifecycle on"
		}
		p.KV(in.Pod, fmt.Sprintf("container %s, port %d · %s", in.Container, in.Port, how))
		s := &state{inst: in}
		if ok, err := promreload.LastReloadOK(ctx, r.Kube, r.Namespace, in); err == nil {
			s.baseline = &ok
			if !ok {
				p.Warn("%s: its last config reload had already failed before this change", in.Pod)
			}
		}
		switch {
		case in.Reloader != "":
			watch = append(watch, s)
		case in.Lifecycle:
			s.post = true
			postable = append(postable, s)
		default:
			p.Warn("%s cannot reload by itself: restart it to load the new config, for example", in.Pod)
			p.Command(r.Kube.Command("-n", r.Namespace, "delete", "pod", in.Pod))
		}
	}
	if len(postable) > 0 {
		q := fmt.Sprintf("Reload the config of %d Prometheus pod(s) with POST /-/reload", len(postable))
		if r.ask(ctx, q) {
			watch = append(watch, postable...)
		} else {
			p.Info("not reloading; Prometheus keeps the old config until it is reloaded or restarted")
		}
	}
	if len(watch) == 0 {
		return nil
	}

	p.Info("waiting up to %s for Prometheus to load the new config (the kubelet can take a minute to update the mounted file)", r.Reload.Timeout)
	start := time.Now()
	deadline := start.Add(r.Reload.Timeout)
	lastNote := start
	var failures, unknown int
	for {
		pending := 0
		for _, s := range watch {
			if s.done {
				continue
			}
			if s.post {
				if err := promreload.Reload(ctx, r.Kube, r.Namespace, s.inst); err != nil && promreload.IsForbidden(err) {
					p.Warn("%s: no permission to POST through the pod proxy (pods/proxy): %v", s.inst.Pod, err)
					s.done = true
					unknown++
					continue
				}
			}
			loaded, err := promreload.LoadedConfig(ctx, r.Kube, r.Namespace, s.inst)
			if err != nil {
				if promreload.IsForbidden(err) {
					p.Warn("%s: no permission to read through the pod proxy (pods/proxy); check /targets yourself", s.inst.Pod)
					s.done = true
					unknown++
					continue
				}
				pending++ // the pod may be restarting; try again
				continue
			}
			fp, err := promcfg.Fingerprint(loaded)
			if err == nil && reflect.DeepEqual(fp, want) {
				s.done = true
				ok, err := promreload.LastReloadOK(ctx, r.Kube, r.Namespace, s.inst)
				switch {
				case err != nil:
					p.OK("%s runs the new config (could not read prometheus_config_last_reload_successful: %v)", s.inst.Pod, err)
				case !ok:
					p.Fail("%s runs the new jobs, but reports its last config reload failed; check its logs", s.inst.Pod)
					failures++
				default:
					p.OK("%s runs the new config and its last reload succeeded", s.inst.Pod)
				}
				continue
			}
			// Not the new config yet. If a reload has failed since we started
			// watching, Prometheus rejected the file: stop waiting.
			if s.baseline != nil && *s.baseline {
				if ok, err := promreload.LastReloadOK(ctx, r.Kube, r.Namespace, s.inst); err == nil && !ok {
					p.Fail("%s rejected the new config (prometheus_config_last_reload_successful is 0); check its logs and consider rolling back", s.inst.Pod)
					s.done = true
					failures++
					continue
				}
			}
			pending++
		}
		if pending == 0 {
			break
		}
		if time.Now().After(deadline) {
			for _, s := range watch {
				if !s.done {
					p.Fail("%s has not loaded the new config after %s", s.inst.Pod, r.Reload.Timeout)
					failures++
				}
			}
			break
		}
		if time.Since(lastNote) >= 30*time.Second {
			p.Info("still waiting… (%s)", time.Since(start).Round(time.Second))
			lastNote = time.Now()
		}
		select {
		case <-ctx.Done():
			p.Warn("stopped waiting; the configmap is patched, but Prometheus may still run the old config")
			return errors.New("interrupted while waiting for Prometheus")
		case <-time.After(r.Reload.Interval):
		}
	}
	if failures > 0 {
		return fmt.Errorf("the configmap is patched, but %d Prometheus pod(s) did not confirm the new config", failures)
	}
	if unknown > 0 {
		p.Info("%s", ui.Dim.Render("some pods could not be checked; look at their /targets page"))
	}
	return nil
}
