# dexter

<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/logo-wide-dark.svg">
    <img src="docs/assets/logo-wide.svg" alt="dexter logo" width="200">
  </picture>
</p>

dexter is an interactive terminal app for changing resources in a live
Kubernetes cluster carefully: a ConfigMap key, a container's image, env or
resources, a Service, an Ingress or an autoscaler, a Prometheus scrape config.
Run `dexter`, pick a feature, answer the prompts.

Ideally every change to a Kubernetes cluster goes through Git, but engineers
still change live clusters by hand, often during an incident at 3 AM. `kubectl
edit`, k9s and similar tools apply as soon as you save, and the careful steps (a
backup, `kubectl diff`, `--dry-run=server`, a way back) are all manual: nobody
runs them all under pressure. dexter runs them every time: a backup, checks, a
server dry run, a `yes` before it applies, a guarded patch, verification and a
one-step rollback.

**New to dexter?** The [documentation site](https://felipeatsix.github.io/dexter/)
shows what it does and how, in a few pages. This README is the full reference.

Each run starts on a clean screen. When it ends (applied, saved, aborted or
failed), press Enter to go back to the home screen and pick the next one. Only
"Exit" on the home screen and Ctrl+C leave dexter; Ctrl+C during a run aborts
it first, unless its patch is already applied. Leaving from the home screen runs
`clear` (the terminal is left as clean as `clear` leaves it there) and says a
random goodbye, now and then in the words of Dexter's Laboratory, which dexter is
named after; leaving during a run keeps its output on screen.

## Editing files

"Object · edit spec", "ConfigMap · edit a key" and "Workload · edit a container"
open a file in an editor. dexter picks it, not `$VISUAL` or `$EDITOR`, so every
user gets the same experience. The home screen shows, top right, the editors
dexter can use, installed or uninstalled (dim), and the one in use (green);
press `e` to pick another installed one. The choice is remembered in dexter's settings file
(`~/Library/Application Support/dexter/settings.json` on macOS,
`~/.config/dexter/settings.json` on Linux), which `dexter clean` never touches.

| Editor  | Opens YAML and JSON with                                                    |
| ------- | --------------------------------------------------------------------------- |
| micro   | highlighting, 2-space indent, spaces for tabs (dexter's settings); Ctrl+S saves, Ctrl+Q quits |
| vim     | the same settings, passed by dexter                                         |
| vi      | its own settings, as is (on some systems it is a minimal vi)                |
| VS Code | its own YAML and JSON settings (`code --wait`; the `code` command must be on PATH) |

Without a choice, or if the editor chosen is no longer installed, dexter uses
the first installed of micro, vim and vi. Plain text opens with the editor's own
settings, tabs kept.

## Colors

Informative text (what is happening, what a screen is for, the controls at the
bottom of a screen) is magenta, the color of the banner. Cautions (`⚠`, a
production context) are yellow; failures (`✖`) red; successes (`✔`) green.
Data (descriptions, hints, counts, paths) is dim.

Wherever dexter lists changes (the text diff of step 5, what the API server adds
at the dry run, what changes at the apply step, what a rollback brings back),
additions are green and start with `+`, and removals are red and start with `−`,
as `git diff` and `diff` color them. The text diff of step 5 is a real diff: a
changed line shows as the old line in red, then the new one in green. The lists
of steps 6 and 7 show a changed value on one line instead, in yellow, starting
with `~`: `~ requests.cpu  250m → 500m`.

## Switching context

The home screen shows the context every action runs against. Press `c` to pick
another one from your kubeconfig. dexter first checks that it answers with your
credentials (an expired login or an unreachable cluster is said there, with the
command to log in); a context whose name looks like production (`--prod-contexts`,
by default `prod` or `prd`) asks you to type `yes` first. So does starting dexter
on one: the first home screen waits for your `yes`, and anything else lets you
pick another context.
The switch lasts for this dexter session: your kubeconfig, and the context of
your other terminals, do not change. "Rollback a previous run" and "Resume a
pending run" always use the context of the run, whatever the home screen shows.

## Features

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
(`[yes/NO]`; `--no-restart` only prints the commands).

**Reloading Prometheus**: dexter finds the Prometheus pods that mount the
ConfigMap and waits until each one runs the new config, read back from
`/api/v1/status/config`, and its `prometheus_config_last_reload_successful` is
1. Pods with a config-reloader sidecar are only watched. Pods with
`--web.enable-lifecycle` get `POST /-/reload` after a `[yes/NO]`, repeated until
the kubelet has updated the mounted file. Pods with neither get a restart
command to run. Prometheus is reached through the API server's pod proxy, so no
port-forward is needed.

Each run writes its files to `~/dexter/dd-mm-yyyy_hh-mm-ss/` (mode 0700, as
what dexter reads may contain credentials), including `run.json`, the record dexter
reads back, and `summary.txt`, a readable record of the run for logging
purposes. It ends with the raw `kubectl patch` command that applies
`rollback-patch.json`: that command skips every check and overwrites later
changes, so dexter never offers it.

### Run status

`run.json` records each run's `status`. The home screen counts them, top right
under "dexter's runs": the pending runs you can resume, and the applied runs you
can roll back.

- `pending`: the run is under way, or you answered `save` to a question
  before the patch (reopening the editor, or applying). "Resume a pending run"
  continues it.
- `applied`: the patch is live. "Rollback a previous run" can undo it.
- `aborted`: the run stopped before its patch: you answered NO, pressed
  Ctrl+C, or a step failed (checks, dry run, a conflict). Nothing was changed.
  The folder stays, so its files show what happened, until `dexter clean`
  deletes it. A failed run is not kept to resume: resuming redoes the same
  change, which would fail again.

Questions after the patch (reload, restart) stay `[yes/NO]`: the run is
applied by then.

A run whose key already holds the new content deletes its folder: it would
only hold a copy of the ConfigMap.

### Object · edit spec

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
  for a CronJob that the schedule and time zone parse. The server dry run checks
  the rest: the schema, fields that cannot change, admission webhooks.
- **Patch**: a JSON patch of the paths you changed only, each tested for the
  value dexter read: a change to a path you edit makes the patch fail, a change
  elsewhere (a label someone else added) does not, and stays. A list is tested
  and replaced whole, as an index does not name an item.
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

### ConfigMap · edit a key

Any key of any ConfigMap. Pick the namespace, the ConfigMap and the key (the
key list shows what each key holds and its size), and it opens in your editor
(see "Editing files") as a normal file, `edit.<key>` in the run folder, with
`.yaml` or `.json` added when the key's name has no such extension. Save and
close to continue.
If the result does not validate, dexter shows why and offers to reopen the
editor on your edit, so nothing is lost. That prompt is `[YES/no/save]`:
Enter reopens the editor, `no` aborts the run (your edit stays in the run
folder until `dexter clean`), and `save` keeps the run so that "Resume a
pending run" reopens the editor on your edit. Ctrl+C belongs to the editor while it is open; it does not cancel
dexter.

### Prometheus ConfigMap · remove scrape jobs

Both Prometheus features list only the ConfigMaps with a key that parses as a
Prometheus config; fix a broken one with "ConfigMap · edit a key".

Pick jobs (`space` selects, the name turns red and struck through; `/`
searches; `enter` confirms). Checks that exactly those jobs are gone and every
other job and setting is unchanged.

### Prometheus ConfigMap · remove targets

Lists every `job › target` with the labels its per-target relabel rules set
(like `hostname=site-a-soa01`); search matches those too. Removes the
selected static targets, static_configs entries left empty, and relabel rules
that select on `__address__` alone and match only removed targets of their job.
Rules matching a remaining target (like `regex: .*`) stay, and jobs that also
use service discovery keep all their rules. A job left with no targets is
reported; remove it with "remove scrape jobs".

### Workload · edit a container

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
  the stored value of each section it changes: if anyone changed one of them
  since dexter read it, the API server rejects the patch, while a change to
  another section (a CI deploy changing the image during a resources edit)
  does not block it, and stays. The `resourceVersion` is not used, as a
  workload's status changes it all the time. The API server fills in defaults
  (an env `fieldRef`'s `apiVersion`): the dry run shows them, and step 8
  verifies the result with them.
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

### Resume a pending run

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

### Rollback a previous run

Lists applied runs from `~/dexter/` and puts back the content the chosen run
replaced, in that run's context and ConfigMap (or workload container), through
the same pipeline. Works for every feature, edits included. It says whether the
key (or the container's resources) changed after that run (rolling back then
also undoes those later changes). A rollback is itself a run, so it can be
rolled back too.

## Requirements

- `kubectl`, configured for the target cluster. dexter shells out to it, so your
  contexts and auth plugins work as usual. Every call is pinned to the context
  shown on the welcome screen.
- To pick from lists: RBAC to list `namespaces` (cluster-wide) and
  `configmaps`, or `deployments`, `statefulsets` and `daemonsets` for "edit
  resources"; without it you type the names.
- For the follow-up step: RBAC to list `pods` in the ConfigMap's namespace, and
  for Prometheus also `pods/proxy`. Without it dexter says so and leaves the
  rest to you. To restart from dexter: `get` and `patch` on the
  `deployments`, `statefulsets` or `daemonsets` to restart.
- For "edit a container": `get` and `patch` on the workload, and to check
  references, `get` on the ConfigMaps and Secrets its env reads.
- For "Object · edit spec": `list`, `get` and `patch` on the kind you edit.
- Optional: `promtool` (`brew install prometheus`) for the syntax check.

## Build and install

With Homebrew:

```sh
brew install --cask felipeatsix/tap/dexter
```

`brew upgrade` updates it to the latest release.

Or download the archive for your system from the
[releases](https://github.com/felipeatsix/dexter/releases) (`darwin` for macOS,
`linux`; `amd64` for Intel, `arm64` for Apple silicon and other ARM), unpack it
and put `dexter` on your PATH:

```sh
tar -xzf dexter_*_darwin_arm64.tar.gz dexter
sudo mv dexter /usr/local/bin/
```

If macOS refuses to open it because it cannot verify the developer (it was
downloaded with a browser), run `xattr -d com.apple.quarantine /usr/local/bin/dexter` once.

With Go installed:

```sh
go install github.com/felipeatsix/dexter/cmd/dexter@latest
```

Or from a clone:

```sh
make install   # puts dexter in $(go env GOPATH)/bin, which should be on PATH
make build     # or just build ./bin/dexter
make test
```

## Cleaning up

```
dexter clean [--dir PATH]
dexter clean --all [--dir PATH]
```

`dexter clean` deletes the aborted runs under `~/dexter` (or `--dir`), without
asking: nothing was changed by them. Pending and applied runs, and anything
else, are kept; it says how many.

`dexter clean --all` deletes every folder under `~/dexter` (or `--dir`): run
folders, whatever their status, and anything else. It first lists them, with
each run's context, ConfigMap, change and status, and warns that applied runs
can no longer be rolled back and pending runs no longer resumed once deleted;
then it asks `[yes/NO]`, and only `yes` (any case) deletes.

Both leave files directly in the folder and symlinks alone, and refuse to
clean your home folder or `/`.

## Version

```
dexter version     # or: dexter --version
```

Prints the version: for a release binary, its tag; for `make build` or
`make install`, the git tag or commit dexter was built from
(`git describe --tags --always --dirty`, so `-dirty` means it had uncommitted
changes); `dev` for a plain `go build` or `go install`.

To release, push a tag: `git tag -a v0.1.1 -m "dexter v0.1.1" && git push origin v0.1.1`.
The release workflow (`.github/workflows/release.yml`) runs the tests, then
GoReleaser (`.goreleaser.yaml`) builds dexter for macOS and Linux and publishes
the archives and their checksums as a GitHub release, then commits the updated
cask to [felipeatsix/homebrew-tap](https://github.com/felipeatsix/homebrew-tap).
That needs the repository secret `HOMEBREW_TAP_GITHUB_TOKEN`: a fine-grained
token with Contents read and write on homebrew-tap only. When it expires, the
release is still published but the workflow fails at the Homebrew step.

## Flags

```
dexter [--context NAME] [--dir PATH] [--no-reload] [--reload-timeout 3m]
       [--no-restart] [--restart-timeout 5m] [--prod-contexts prod|prd] [--version]
  --context          kube context to start with (default: kubectl's current
                     context); press c on the home screen to switch
  --prod-contexts    a regular expression (case ignored) for the names of
                     production contexts: switching to one asks for yes
                     (default: prod|prd)
  --dir              folder for run files (default: ~/dexter)
  --no-reload        do not reload or check Prometheus after patching
  --reload-timeout   how long to wait for Prometheus to load the new config
  --no-restart       do not offer to restart workloads; only print the commands
  --restart-timeout  how long to wait for each restarted workload to roll out,
                     for the rollout after "edit a container", and for what
                     "Object · edit spec" waits for
```

## Layout

```
cmd/dexter              entry point
internal/tui            welcome menu, prompts, pickers, run list (Bubble Tea)
internal/pipeline       backup → change → checks → dry run → patch → verify → follow-up; run.json;
                        its targets: a ConfigMap data key, a workload container's sections, or an object's spec
internal/jobremoval     the "remove scrape jobs" change
internal/targetremoval  the "remove targets" change
internal/editkey        the "edit a key", "edit a container" and "edit spec" changes
internal/editor         the editors files open in (micro, vim, vi, VS Code), their settings, the choice remembered
internal/workload       a workload container's sections (image, env, envFrom, resources): the text edited, checks, the JSON patch
internal/objects        the generic edit: its allowlist of kinds, the text edited, the per-path JSON patch
internal/restore        the "rollback a previous run" change
internal/resume         "resume a pending run": checks the ConfigMap is unchanged, rebuilds the change
internal/content        what a key holds: detection, validation, summaries
internal/consumers      which pods use a key, whether they need a restart, and their workloads
internal/clean          dexter clean: aborted runs, or everything with --all
internal/confirm        the [yes/NO], [yes/NO/save] and [YES/no/save] questions
internal/interrupt      Ctrl+C handling that leaves Ctrl+C to an open editor
internal/promreload     find Prometheus pods, reload, read back the loaded config
internal/promcfg        read/edit scrape_configs (yaml.v3) and semantic verification
internal/kube           kubectl wrapper; kubetest is a fake kubectl (and Prometheus) for tests
internal/ui             shared styles and the step printer
docs                    the documentation site (Zensical, zensical.toml); make docs previews it
```

## Adding a feature

In Claude Code, `/dexter-add-feat` walks through it
(`.claude/skills/dexter-add-feat/SKILL.md`). By hand: every feature runs through
`pipeline.Run`. Pick or add a target (`internal/pipeline/target.go`: a
ConfigMap key, sections of a container, an object's spec), implement
`pipeline.Change` (an editor edit reuses `internal/editkey`; a computed change
gets its own package, see `jobremoval`), add an entry to `features` in
`internal/tui/app.go` and wire it in `cmd/dexter/main.go`. If the change needs
more than its feature to be redone (like the jobs picked), implement
`pipeline.Selector` too, and rebuild it in `internal/resume`.

The generic edit ("Object · edit spec") covers the kinds in `objects.Kinds`
until a feature of their own does: a feature that covers a kind removes it from
that list, with its notes, follow-up, tests and README mention.

## Contributing

Contributions are welcome: bug reports, ideas for chores dexter should handle,
fixes and new features. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to set
up (only Go is needed: the tests use a fake kubectl), what to check, and how
pull requests are reviewed and merged. Everyone taking part follows the
[code of conduct](CODE_OF_CONDUCT.md). Report security problems privately, as
[SECURITY.md](SECURITY.md) says.

## License

dexter is licensed under the [Apache License 2.0](LICENSE).
