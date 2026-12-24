# How it works

Every dexter feature runs the same pipeline. Whatever you change, dexter takes
the same careful steps, prints each result, and keeps every file of the run.

```mermaid
flowchart LR
    before["Backup<br>Change<br>Checks<br>Dry run"] --> ask{"yes / NO / save"}
    ask -- yes --> after["Guarded patch<br>Verify<br>Follow-up"] --> applied(["Applied: roll back any time"])
    ask -- NO --> aborted(["Aborted: nothing changed"])
    ask -- save --> pending(["Pending: resume later"])
```

## The steps

<div class="grid cards" markdown>

-   :lucide-database-backup:{ .lg .middle } __1 · Backup__

    ---

    The object as it was, saved before anything else happens.

-   :lucide-file-pen-line:{ .lg .middle } __2 · Change__

    ---

    Your edit, in your editor, or the change the feature makes for you, such as
    removing the scrape jobs you picked.

-   :lucide-list-checks:{ .lg .middle } __3 · Checks__

    ---

    Validation of what you changed, the diff, and a warning if Helm, Argo CD or
    Flux own the object: they would undo the change.

-   :lucide-flask-conical:{ .lg .middle } __4 · Dry run__

    ---

    The API server checks the patch as if it applied it: the schema, fields
    that cannot change, admission webhooks.

-   :lucide-message-circle-question:{ .lg .middle } __5 · Your answer__

    ---

    `[yes/NO/save]`: only `yes` applies. `save` keeps the run to resume later.
    Anything else stops it, with nothing changed.

-   :lucide-shield-check:{ .lg .middle } __6 · Guarded patch__

    ---

    Only what you changed, and refused if someone else changed it since dexter
    read it.

-   :lucide-scan-eye:{ .lg .middle } __7 · Verify__

    ---

    dexter reads the live object back and checks that it holds your change.

-   :lucide-activity:{ .lg .middle } __8 · Follow-up__

    ---

    What the change needs next: reloading Prometheus, restarting the pods that
    only see it after a restart, or waiting for a rollout.

-   :lucide-undo-2:{ .lg .middle } __Later · Rollback__

    ---

    "Rollback a previous run" puts back what the run replaced, through the same
    steps. A rollback is a run too, so it can be rolled back.

</div>

## Only what you changed

dexter never sends the whole object back. Its patch holds only what you
changed, and the API server refuses it if someone else changed that since
dexter read it, so nobody's change is silently overwritten. For workloads and
the generic edit, the guard is per field: a change elsewhere in the object
doesn't block yours. For a ConfigMap, any change to it does.

!!! example "A deploy during your edit"

    You are raising a container's memory limit while CI deploys a new image of
    the same workload. dexter's patch still applies, and the new image stays.
    Had the deploy changed the resources too, the API server would refuse
    dexter's patch, and you would start again from what is live.

## Safe around production

- **One cluster per run.** Every `kubectl` call is pinned to the context shown
  on the home screen. Press `c` to switch: it lasts for this dexter session,
  and your kubeconfig and other terminals don't change.
- **Production asks first.** A context whose name looks like production (`prod`
  or `prd`, or your own pattern with `--prod-contexts`) asks you to type `yes`
  before dexter uses it.
- **Runs keep their cluster.** Resuming or rolling back a run always uses that
  run's context, whatever the home screen shows.

## Everything is kept

Each run writes its files to its own folder, `~/dexter/<date>_<time>/`, which
only you can read: what dexter fetches may contain credentials.

| File                                          | What it holds                                     |
| --------------------------------------------- | ------------------------------------------------- |
| `deployment-backup.yaml` (or the object's kind) | the object as fetched, before anything changed  |
| `before.*`, `edit.*`, `after.*`               | what you edited, before and after                 |
| `changes.diff`                                | the diff you reviewed                             |
| `patch.json`, `rollback-patch.json`           | the patch, and the one that undoes it             |
| `patch-dry-run.yaml`                          | what the API server said it would store           |
| `run.json`                                    | the record dexter reads to resume or roll back    |
| `summary.txt`                                 | a readable record of the run, for your logs       |

A run is **pending** while under way or saved to resume, **applied** once its
patch is live (it can be rolled back), or **aborted** if it stopped before the
patch (nothing was changed). `dexter clean` deletes the aborted ones.

## Isn't dexter just a kubectl wrapper? { #isnt-dexter-just-a-kubectl-wrapper }

Partly, and on purpose. dexter runs `kubectl` for every call, so your contexts,
login plugins and permissions work as they always do, and dexter never handles
your credentials. kubectl is how dexter talks to the cluster. What dexter adds
is what kubectl doesn't know:

<div class="grid cards" markdown>

-   :lucide-brain:{ .lg .middle } __What your change means__

    ---

    dexter parses a Prometheus config and checks that exactly the jobs you
    picked are gone. It finds the relabel rules that applied only to the
    targets you remove. It compares quantities by value (`1000m` is `1`) and
    warns about `:latest`.

-   :lucide-network:{ .lg .middle } __What depends on it__

    ---

    Every ConfigMap and Secret key your env vars read must exist; dexter reads
    Secret key names, never values. It finds the pods that use a ConfigMap key
    and which of them need a restart, and warns when Helm, Argo CD, Flux or an
    operator would undo the change.

-   :lucide-shield-check:{ .lg .middle } __A guard per field__

    ---

    For workloads and the generic edit, the patch tests each field you changed:
    if someone changed one since dexter read it, the API server refuses the
    patch, while a change to another field doesn't block it, and stays.
    kubectl can send such a patch, but you'd write it by hand.

-   :lucide-scan-eye:{ .lg .middle } __Whether it worked__

    ---

    dexter reads the object back and verifies it, waits for the rollout and
    says why it failed: an image pull, a crash, pods that don't fit. For
    Prometheus, it reads the loaded config back from Prometheus itself.

-   :lucide-history:{ .lg .middle } __What happened__

    ---

    Every run has a folder and a status. A resume refuses if the object
    changed since; a rollback says what changed after your run. kubectl
    forgets everything when the command ends.

-   :lucide-server:{ .lg .middle } __Which cluster you're on__

    ---

    Every call is pinned to the context dexter shows, not to whatever your
    kubeconfig says at that moment. A production context asks for `yes`, and
    resuming or rolling back a run always uses that run's context.

</div>

To see the difference, try one run of "Workload · edit a container" with
kubectl alone:

1. `kubectl get -o yaml`, to keep a backup.
2. Copy the container's image and env out of it, and edit them.
3. `diff` the two.
4. `kubectl get` each ConfigMap and Secret the env vars read, and check the
   keys.
5. Look for Helm, Argo CD and Flux labels, and owner references.
6. Write a JSON patch, with a `test` for each value you change.
7. `kubectl patch --dry-run=server`.
8. `kubectl patch`.
9. `kubectl get`, to check the result.
10. `kubectl rollout status`.
11. Write the reverse patch, and keep it somewhere.

That's eleven steps, including a hand-written JSON patch, at 3 AM. dexter does
all of them, every time: [the whole run](#a-real-run) is below.

!!! note "Where the critics have a point"

    "Object · edit spec", the generic edit, is the closest dexter comes to a
    wrapper: it edits six kinds with only generic checks, and leaves the rest
    to the server's dry run. That's why each kind leaves it once a dedicated
    feature covers it. [Adding one](contribute.md) is a good way to help.

## A real run { #a-real-run }

The whole run of "Workload · edit a container" from the home page: a new image
and a new variable, edited together, checked, dry-run, applied in one patch and
one rollout.

<div class="dx-term" data-title="dexter · dev-cluster">
<pre>
<span class="t">━━ [1/9] Workspace</span>
  <span class="a">✔</span> run folder created (private: may contain credentials from the deployment)
    <span class="d">folder →</span> ~/dexter/24-12-2026_10-30-00
    <span class="d">context:</span> dev-cluster
    <span class="d">deployment:</span> apps/api
    <span class="d">container:</span> api

<span class="t">━━ [2/9] Backup</span>
  <span class="a">✔</span> full deployment saved, as fetched when you made your choice
    <span class="d">backup →</span> ~/dexter/24-12-2026_10-30-00/deployment-backup.yaml
    <span class="d">resourceVersion:</span> 4
    <span class="d">containers:</span> api

<span class="t">━━ [3/9] Extract the image and env of container api</span>
  <span class="a">✔</span> image registry.example/shop/api:1.4.1 · env 2 variables
    <span class="d">original →</span> ~/dexter/24-12-2026_10-30-00/before.api.yaml

<span class="t">━━ [4/9] Edit the image and env of container api</span>
  <span class="i">• image: a reference like registry/app:1.4.2; a tag or a digest, not latest</span>
  <span class="i">• env: name and value, or valueFrom a ConfigMap or Secret key; env: [] removes every variable</span>
  <span class="i">• applying replaces the pods, as the workload's update strategy says</span>
  <span class="i">• opening edit.api.yaml in micro: save and close the editor to continue</span>
  <span class="a">✔</span> edited: image registry.example/shop/api:1.4.1 · env 2 variables → image registry.example/shop/api:1.5.0 · env 3 variables
    <span class="d">edited file →</span> ~/dexter/24-12-2026_10-30-00/edit.api.yaml
    <span class="d">updated →</span> ~/dexter/24-12-2026_10-30-00/after.api.yaml

<span class="t">━━ [5/9] Checks</span>
  <span class="i">• edited by hand: review the diff below</span>
  <span class="a">✔</span> valid YAML
  <span class="a">✔</span> the 2 ConfigMap/Secret reference(s) of env and envFrom resolve
  <span class="a">✔</span> text diff: −1 +4 lines (whitespace-only lines included)
    <span class="d">diff →</span> ~/dexter/24-12-2026_10-30-00/changes.diff
    <span class="b">--- before.api.yaml</span>
    <span class="b">+++ after.api.yaml</span>
    <span class="j">@@ -1,5 +1,8 @@</span>
    <span class="r">-image: registry.example/shop/api:1.4.1</span>
    <span class="a">+image: registry.example/shop/api:1.5.0</span>
    <span class="d"> env:</span>
    <span class="a">+  - name: FEATURE_X</span>
    <span class="a">+    valueFrom:</span>
    <span class="a">+      configMapKeyRef: {name: flags, key: FEATURE_X}</span>
    <span class="d">   - name: LOG_LEVEL</span>
    <span class="d">     value: info</span>
    <span class="d">   - name: DB_PASSWORD</span>
  <span class="a">✔</span> no Helm / Argo CD / Flux ownership labels or annotations found

<span class="t">━━ [6/9] Server-side dry run</span>
    <span class="d">patch →</span> ~/dexter/24-12-2026_10-30-00/patch.json
    <span class="d">rollback patch →</span> ~/dexter/24-12-2026_10-30-00/rollback-patch.json
  <span class="a">✔</span> API server accepted the patch
    <span class="d">dry-run result →</span> ~/dexter/24-12-2026_10-30-00/patch-dry-run.yaml

<span class="t">━━ [7/9] Apply</span>
    <span class="d">context:</span> dev-cluster
    <span class="d">deployment:</span> apps/api (container api)
    <span class="d">before:</span> image registry.example/shop/api:1.4.1 · env 2 variables
    <span class="d">after:</span> image registry.example/shop/api:1.5.0 · env 3 variables
    <span class="c">~ image  registry.example/shop/api:1.4.1 → registry.example/shop/api:1.5.0</span>
    <span class="a">+ env FEATURE_X  from configmap flags/FEATURE_X</span>
  <span class="i">• your edit of the image and env of container api (see the diff in step 5)</span>
  <span class="i">• applying replaces the pods of deployment/api with a rolling update (2 pods · RollingUpdate)</span>

Apply this patch to apps/deployment/api in context dev-cluster [yes/NO/save]? yes
  <span class="a">✔</span> deployment patched

<span class="t">━━ [8/9] Verify</span>
  <span class="a">✔</span> live deployment holds the new content (image registry.example/shop/api:1.5.0 · env 3 variables)
    <span class="d">live deployment →</span> ~/dexter/24-12-2026_10-30-00/deployment-after.yaml

<span class="t">━━ [9/9] Rollout of deployment/api</span>
  <span class="i">• waiting up to 5m0s for the rollout</span>
  <span class="a">✔</span> deployment/api rolled out: its pods run with the change

If you need to roll back, run dexter, pick "Rollback a previous run" and choose run 24-12-2026_10-30-00
  <span class="i">• it puts back only the image and env of container api as it was before this run, through the same checks, dry run and confirmation</span>
  <span class="i">• everything from this run is in ~/dexter/24-12-2026_10-30-00</span>
</pre>
</div>
