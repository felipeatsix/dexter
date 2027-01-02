# Features

Each feature is an entry of dexter's home menu, and each runs the
[same pipeline](how-it-works.md). Here is what is particular to each one;
[Features in detail](reference/features.md) has everything.

## Object · edit spec { #object-edit-spec }

**For:** the spec, labels and annotations of a Service, Ingress,
NetworkPolicy, HorizontalPodAutoscaler, PodDisruptionBudget or CronJob: the
kinds that don't have a feature of their own yet.

Pick the namespace, the kind and the object; the list shows a hint for each,
such as a Service's type and ports or a CronJob's schedule. Its labels,
annotations and spec open in your editor. Status and fields that tools manage
are left out, and Secrets are never offered.

- **Checks:** the file holds only labels, annotations and the spec, and a
  CronJob's schedule and time zone parse. For a Service's new selector, dexter
  says how many pods it matches, and warns if there are none. For an Ingress's
  new routing, it warns if a Service or port it points to does not exist. The dry
  run checks the rest: the schema, fields that cannot change, admission webhooks.
- **Apply:** dexter says what applying does for that kind: a Service's
  selector or port change takes effect at once, a switch to or from
  `LoadBalancer` allocates or releases an address, an HPA may scale at once, a
  CronJob's next run is shown.
- **Follow-up:** dexter waits for a load balancer's address, for an HPA or a
  PodDisruptionBudget to take in its new spec, and shows a CronJob's next and
  last run.

## ConfigMap · edit a key { #configmap-edit-a-key }

**For:** any key of any ConfigMap, opened in your editor as a normal file.

The key list shows what each key holds and its size. dexter detects the
content and validates it before going further:

| The key holds     | Validation                                                     |
| ----------------- | -------------------------------------------------------------- |
| Prometheus config | parses, and `promtool check config --syntax-only` if installed |
| YAML              | every document parses, no duplicate keys                       |
| JSON              | parses, with the line and column of any error                  |
| plain text        | none                                                           |

If your edit doesn't validate, dexter says why and offers to reopen the editor
on it, so nothing is lost.

- **Follow-up:** dexter lists the pods that use the key. A mounted file
  follows by itself within a minute or two; a `subPath` mount, an environment
  variable or an init container needs a restart, which dexter offers for each
  workload.
  A Prometheus config is reloaded, as below.

## Prometheus · remove scrape jobs { #prometheus-remove-scrape-jobs }

**For:** removing scrape jobs from a Prometheus config held in a ConfigMap.

<video class="dx-video" autoplay loop muted playsinline controls
  aria-label="dexter removes two scrape jobs from a Prometheus ConfigMap, checks that nothing else changed, applies, reloads Prometheus and confirms it runs the new config">
  <source src="assets/demo/remove-jobs.mp4" type="video/mp4">
</video>

dexter lists only the ConfigMaps with a key that parses as a Prometheus
config. Pick the jobs to remove: each one turns red and struck through.

- **Checks:** exactly the jobs you picked are gone, and every other job and
  setting is unchanged.
- **Follow-up:** dexter finds the Prometheus pods that mount the ConfigMap and
  waits until each one runs the new config, read back from Prometheus itself.
  Pods with a config-reloader sidecar are only watched; pods with
  `--web.enable-lifecycle` get a reload once you say `yes`. dexter reaches
  Prometheus through the API server, so you need no port-forward.

## Prometheus · remove targets { #prometheus-remove-targets }

**For:** removing static targets from their jobs.

dexter lists every target as `job › target`, with the labels its relabel rules
set, and search matches those labels too. It removes the targets you pick, the
`static_configs` entries they leave empty, and the relabel rules that matched
only those targets. Rules that still match a remaining target stay. A job left
with no targets is reported, so you can remove it with "remove scrape jobs".

## Workload · edit a container { #workload-edit-a-container }

**For:** the image, env, envFrom or resources of one container of a
Deployment, StatefulSet or DaemonSet.

<video class="dx-video" autoplay loop muted playsinline controls
  aria-label="dexter edits a container's image and env in micro, shows the checks, the diff and the dry run, applies after yes, and waits for the rollout">
  <source src="assets/demo/edit-container.mp4" type="video/mp4">
</video>

Pick the sections to edit; they open together in your editor and land in one
patch and one rollout, so a new image that needs a new variable never runs
without it.

```yaml
image: registry.example/shop/api:1.4.2
env:
  - name: LOG_LEVEL
    value: info
envFrom:
  - configMapRef: {name: api-config}
resources:
  requests:
    cpu: 250m
    memory: 256Mi
  limits:
    memory: 512Mi
```

- **Checks:** the image is a valid reference, with a warning for `:latest`, no
  tag, or a digest replaced by a tag. Every variable is well formed. The
  ConfigMaps and Secrets that env and envFrom read exist, with the keys named
  (dexter reads Secret key names, never values). Every quantity parses, and no
  request is above its limit.
- **Apply:** dexter lists exactly what changes, as below, and says how the
  pods will be replaced: a rolling update, `Recreate` (every pod stops first: a
  warning) or `OnDelete`.
- **Follow-up:** dexter waits for the rollout. If it doesn't finish, because
  the image can't be pulled, a container crashes at start, or pods don't fit
  on a node, dexter says so and points you to the rollback.

<div class="dx-term" data-title="dexter · the apply step">
<pre>
    <span class="c">~ image  api:1.4.1 → api:1.4.2</span>
    <span class="a">+ env FEATURE_X  from configmap flags/FEATURE_X</span>
    <span class="c">~ env LOG_LEVEL  "info" → "debug"</span>
    <span class="r">− envFrom secretRef db</span>
    <span class="c">~ requests.cpu  250m → 500m</span>
</pre>
</div>

## Resume a pending run { #resume-a-pending-run }

**For:** a run you saved with `save`, at the apply question or when an edit
didn't validate.

dexter continues it in its own folder and context, from the work it saved: an
edit is reused or reopened in your editor, and a feature's selection, such as
the jobs picked, is redone. Every check, the dry run and the apply question run
again. If what the run edits changed since it started, dexter refuses to resume
it: its backup would be out of date. Start a new run instead.

## Rollback a previous run { #rollback-a-previous-run }

**For:** undoing an applied run, from any feature.

<video class="dx-video" autoplay loop muted playsinline controls
  aria-label="dexter rolls back the container edit: it checks nothing changed since, shows the diff, applies after yes, and waits for the rollout">
  <source src="assets/demo/rollback.mp4" type="video/mp4">
</video>

dexter lists the applied runs and puts back what the chosen one replaced, in
that run's context, through the same checks, dry run and confirmation. It tells
you if what the run changed was changed again since, as rolling back would undo
that too. A rollback is itself a run, so it can be rolled back.

A rollback puts back the configuration, not its side effects: a released load
balancer address or a CronJob's past runs stay as they are.
