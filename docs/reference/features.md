# Features in detail

Every detail of every feature: the steps they share, then each feature in
the order of the home menu. [Features](../features.md) has the short version.

## The steps every feature runs { #the-steps }

Pick a feature, the namespace and what to change, from lists read from the
cluster (`/` searches, `enter` selects); if your account may not list
something, type its name. Every feature then runs the same steps, printing each
result and keeping every file in a run folder:

1. **Backup** of the object as fetched.
2. **Change**: your edit, or the feature's.
3. **Checks**: validation, the diff, and a warning if Helm, Argo CD or Flux own
      the object (they would undo the change).
4. **Dry run** on the API server, then `[yes/NO/save]`: only `yes` applies,
      `save` keeps the run to resume later.
5. **Patch** of what you changed only, refused if anyone changed it since
      dexter read it.
6. **Verify** the live object.
7. **Follow-up**: what the change needs next, such as reloading Prometheus,
      restarting the pods that only see it after a restart, or waiting for a
      rollout.
8. **Rollback**, any time later, with "Rollback a previous run".

Each feature's section below says what is particular to it.

What the text of a ConfigMap key holds is detected from the key's name and
content (the Kubernetes kinds dexter edits are in each feature's section):

| What the key holds | Validation                                                     |
| ------------------ | -------------------------------------------------------------- |
| Prometheus config  | parses, and `promtool check config --syntax-only` if installed |
| YAML               | every document parses, no duplicate keys                       |
| JSON               | parses (errors give line and column)                           |
| plain text         | none; trailing whitespace is kept                              |

For a ConfigMap key, structured content loses its trailing whitespace (it makes
editors show a value as one quoted string full of `\n`), and the patch carries
the ConfigMap's `resourceVersion`. After the patch, dexter lists the pods that
use the key: a mounted file follows within a minute or two, while a `subPath`
mount or an env var needs a restart, which dexter offers per workload
(`[yes/NO]`; `--no-restart` only prints the commands). An init container that
reads the key needs one too, even from a mounted file, as it runs only when the
pod starts; a sidecar (`restartPolicy: Always`) counts as any other container.

**Reloading Prometheus**: dexter finds the Prometheus pods that mount the
ConfigMap and waits until each one runs the new config, read back from
`/api/v1/status/config`, and its `prometheus_config_last_reload_successful`
is 1. Pods with a config-reloader sidecar are only watched. Pods with
`--web.enable-lifecycle` get `POST /-/reload` after a `[yes/NO]`, repeated until
the kubelet has updated the mounted file. Pods with neither get a restart
command to run. Prometheus is reached through the API server's pod proxy, so no
port-forward is needed.

## Object · edit spec { #object-edit-spec }

The generic edit, for the kinds that have no feature of their own yet: Service,
Ingress, NetworkPolicy, HorizontalPodAutoscaler, PodDisruptionBudget and
CronJob, all namespaced. Pick the namespace, the kind and the object (the list
shows a hint per kind: a Service's type and ports, an HPA's target and replicas,
a CronJob's schedule...). Its labels, annotations and spec open in your editor:

```yaml
metadata:
  labels:
    app: api
  annotations:
    team: core
spec:
  type: ClusterIP
  ...
```

Status, `managedFields`, `uid` and the annotations tools manage (such as
`kubectl.kubernetes.io/last-applied-configuration`) are not shown and never
patched. Secrets are not offered; Deployments, StatefulSets and DaemonSets have
their own features. A kind leaves this list once a feature of its own covers it.

The pipeline is the same, with these differences:

- **Checks**: dexter checks that the YAML holds only `metadata` (labels and
    annotations, with string values: `on: true` must be quoted) and `spec`, and
    for a CronJob that the schedule and time zone parse. When a Service's
    selector changes, dexter counts the pods that the old and the new one match,
    and how many are ready, without those that finished or are being deleted. It
    warns if no pod matches the new selector, or none is ready (unless
    `publishNotReadyAddresses` is set), but never blocks: you may change a Service
    before its pods exist. An `ExternalName` Service and a removed selector are
    not checked. When an Ingress's rules or default backend change, dexter checks
    that the Service of every backend exists and has the port, by number or by
    name. It warns about each one that does not, and says which were already so
    before your edit, but never blocks: you may change an Ingress before its
    Service exists. What visitors then get depends on the Ingress controller, and
    some also accept a Service's `targetPort`. For an `ExternalName` Service only
    its existence is checked; `resource` backends and the AWS load balancer
    controller's `use-annotation` port are not checked. The server dry run checks
    the rest: the schema, fields that cannot change, admission webhooks.
- **Patch**: a JSON patch of the paths you changed only, each tested for the
    value dexter read, or for still being absent if you add it: a change to a
    path you edit makes the patch fail, a change elsewhere (a label someone else
    added) does not, and stays. If the object had no labels at all, you add the
    whole map, so a label someone else added meanwhile makes the patch fail too;
    annotations work the same way. A list is tested and replaced whole, as an
    index does not name an item.
- **Defaults**: the API server fills in defaults (a port's `protocol: TCP`) and
    normalizes values, so the dry run shows what it will store, and step 8
    verifies that (also saved as `applied.<kind>-<name>.yaml`).
- **Apply** says what applying does, by kind: a Service selector or port change
    takes effect at once, a type change to or from `LoadBalancer` allocates or
    releases an address, a NetworkPolicy applies to traffic at once, an HPA may
    scale at once, a CronJob's next run is shown.
- **Follow-up**: a `LoadBalancer` Service waits for its address, an Ingress
    whose class changed waits for its new address (else shows it), an HPA or a PDB
    waits until its controller has read the new spec (`observedGeneration`) and
    shows its status, a CronJob shows its next and last run. Waits last up to
    `--restart-timeout`.
- **Files**: `<kind>-backup.yaml`, `before.<kind>-<name>.yaml`, and so on.

A rollback puts the spec back, not its side effects (a load balancer address
released, jobs already run). A pending run resumes only if the object's labels,
annotations and spec are unchanged since it started: its edit was made against
them, and applying it to a changed object would undo the other change.

## ConfigMap · edit a key { #configmap-edit-a-key }

Any key of any ConfigMap. Pick the namespace, the ConfigMap and the key (the
key list shows what each key holds and its size), and it opens in your editor
(see [Editing files](screens.md#editing-files)) as a normal file, `edit.<key>` in the run folder, with
`.yaml` or `.json` added when the key's name has no such extension. Save and
close to continue.
If the result does not validate, dexter shows why and offers to reopen the
editor on your edit, so nothing is lost. That prompt is `[YES/no/save]`:
Enter reopens the editor, `no` aborts the run (your edit stays in the run
folder until `dexter clean`), and `save` keeps the run so that "Resume a
pending run" reopens the editor on your edit. Ctrl+C belongs to the editor while it is open; it does not cancel
dexter.

## Prometheus ConfigMap · remove scrape jobs { #prometheus-remove-scrape-jobs }

Both Prometheus features list only the ConfigMaps with a key that parses as a
Prometheus config; fix a broken one with "ConfigMap · edit a key".

Pick jobs (`space` selects, the name turns red and struck through; `/`
searches; `enter` confirms). Checks that exactly those jobs are gone and every
other job and setting is unchanged.

## Prometheus ConfigMap · remove targets { #prometheus-remove-targets }

Lists every `job › target` with the labels its per-target relabel rules set
(like `hostname=site-a-soa01`); search matches those too. Removes the
selected static targets, static_configs entries left empty, and relabel rules
that select on `__address__` alone and match only removed targets of their job.
Rules matching a remaining target (like `regex: .*`) stay, and jobs that also
use service discovery keep all their rules. A job left with no targets is
reported; remove it with "remove scrape jobs".

## Workload · edit a container { #workload-edit-a-container }

The image, env, envFrom or resources of one container of a Deployment,
StatefulSet or DaemonSet. Pick the namespace, the workload (the list shows each
one's pods and containers), the container if it has several (the list shows its
image and how many variables it has), then what to edit: `space` selects one or
more sections (the name turns green), each listed with its current value. What you pick opens together
in your editor, as for "edit a key", and lands in one patch and one rollout: a
new image that needs a new variable never runs without it.

```yaml
image: registry.example/shop/api:1.4.2
env:
  - name: LOG_LEVEL
    value: info
  - name: DB_PASSWORD
    valueFrom:
      secretKeyRef: {name: db, key: password}
envFrom:
  - configMapRef: {name: api-config}
resources:
  requests:
    cpu: 250m
    memory: 256Mi
  limits:
    cpu: "1"
    memory: 512Mi
  claims:
    - name: gpu
```

A section you picked must stay in the file: `env: []` removes every variable,
while deleting `env:` is refused, as it would be unclear. A section you did not
pick is never touched; one you add in the editor anyway is checked and applied
like the others, and listed at the apply step. In `resources`, `requests` and
`limits` come first (written `{}` when empty), then `claims` and any other
field; a field you delete is removed. Init containers are not listed.

The pipeline is the same, with these differences:

- **Checks**, per section:
    - `image`: a valid reference; a warning without a tag, with `:latest`, or
        when a digest is replaced by a tag (a tag can move).
    - `env`: unique names; each with `value` (a string: quote `"true"`) or
        `valueFrom`, not both; a `configMapKeyRef` or `secretKeyRef` needs a name
        and a key.
    - `envFrom`: each entry one `configMapRef` or `secretRef` with a name.
    - The ConfigMaps and Secrets that `env` and `envFrom` read must exist, with
        the keys named: a reference the edit adds fails the checks, one already
        missing before, or `optional`, is a warning (new pods would not start).
        Only Secret key names are read, never values. Without the RBAC to read
        them, it is a warning.
    - `resources`: every quantity parses, and no request is above its limit
        (the API server refuses that); a limit without a request is a warning, as
        Kubernetes sets the request to the limit. `claims` must be a list of
        entries with unique names. Another field is a warning; the dry run tells.

    Quantities are compared by value (`1000m` is `1`), and an empty list or
    object counts as unset, as the API server drops it. The apply step lists
    exactly what changes (`~ image  api:1.4.1 → api:1.4.2`,
    `+ env FEATURE_X  from configmap flags/FEATURE_X`, `~ env LOG_LEVEL  "info" →
    "debug"`, `− envFrom secretRef db`, `~ requests.cpu  250m → 500m`); a Secret
    reference shows as the reference only. Owner references (an operator or an
    Argo Rollout) are reported next to Helm, Argo CD and Flux.

- **Patch**: a JSON patch of the container's sections you changed, and nothing
    else. It tests the container's name at its place in the pod template, and
    the stored value of each section it changes (or that the container still has
    none, for one you add): if anyone changed one of them since dexter read it,
    the API server rejects the patch, while a change to another section (a CI
    deploy changing the image during a resources edit) does not block it, and
    stays. The `resourceVersion` is not used, as a workload's status changes it
    all the time. The API server fills in defaults (an env `fieldRef`'s
    `apiVersion`): the dry run shows them, and step 8 verifies the result with
    them.
- **Apply** says what applying does to the pods: a rolling update (pods
    replaced a few at a time), `Recreate` (every pod stops before new ones
    start: a warning), or `OnDelete` (pods keep running unchanged until you
    delete them).
- **Follow-up**: dexter waits, up to `--restart-timeout`, for the rollout the
    patch started, and records it in `run.json`. If it does not finish (an image
    that cannot be pulled, a crash at start, pods that do not fit on a node or are
    killed for lack of memory), dexter says so and points you to "Rollback a
    previous run". With `OnDelete` there is no rollout to wait for.
- **Files**: the workload's backup is `<kind>-backup.yaml` (like
    `deployment-backup.yaml`), the sections `before.<container>.yaml` and
    `after.<container>.yaml`.

A rollback puts back only the sections the run changed. A pending run resumes
only if the sections it edits are still those it started from (another
section may have changed). Runs of "Workload · edit resources", which this
feature replaced, can still be rolled back and resumed.

## Resume a pending run { #resume-a-pending-run }

Lists the runs you saved and continues the chosen one in its own folder,
context and ConfigMap. It starts again at the change, with the work the run
saved: an edit saved at the apply question is reused as is, an edit saved in
the editor reopens there, and the other features redo their change from the
selection saved in `run.json`. Every check, the dry run and the apply question run again.

If the ConfigMap changed since the run started (its `resourceVersion` moved),
or for a workload the container's resources did, the run's backup and change
are out of date: dexter does not resume it, and
offers to mark it aborted so `dexter clean` deletes it. Start a new run
instead.

## Rollback a previous run { #rollback-a-previous-run }

Lists applied runs from `~/dexter/` and puts back the content the chosen run
replaced, in that run's context and ConfigMap (or workload container), through
the same pipeline. Works for every feature, edits included. It says whether the
key (or the container's resources) changed after that run (rolling back then
also undoes those later changes). A rollback is itself a run, so it can be
rolled back too.
