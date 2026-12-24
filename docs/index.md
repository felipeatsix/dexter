---
title: Kubernetes chores, done carefully
hide:
  - navigation
  - toc
---

<div class="dx-hero" markdown>

![dexter](assets/logo-wide.svg#only-light){ .dx-hero-logo }
![dexter](assets/logo-wide-dark.svg#only-dark){ .dx-hero-logo }

# Kubernetes chores, <span class="dx-accent">done carefully</span>

dexter is a terminal app for the changes you still make by hand to a live
Kubernetes cluster, often at 3 AM and under pressure. Pick what to change, such
as a ConfigMap key, a container's image or a Prometheus scrape job: dexter backs
up, checks, dry-runs, asks before applying, and keeps a one-step rollback.

[Get started](get-started.md){ .md-button .md-button--primary }
[How it works](how-it-works.md){ .md-button }

</div>

## Why dexter

**Ideally, every change to a Kubernetes cluster goes through Git**: reviewed, versioned,
and applied by Argo CD or Flux. In practice, engineers still change live
clusters by hand, during an incident at 3 AM or on a cluster that isn't under
GitOps yet. Those changes are made under the most pressure, often by one tired
person, and a typo then turns a small incident into a long one.

**The tools for them apply the change as soon as you save.** `kubectl edit`,
the edit mode of k9s or sofka, the YAML editors of Lens and other dashboards:
open the live object, edit it, save, and it's live. One-liners such as
`kubectl patch`, `kubectl set image` or `kubectl apply` act as soon as you
press Enter.

**The careful steps exist, but they're all manual**: `kubectl get -o yaml` for
a backup, `kubectl diff`, `--dry-run=server`, checking what manages the object,
`kubectl rollout status`, noting the old value to put it back. Nobody runs all
of them at 3 AM.

**dexter runs all of them, every time**, so a mistake costs a one-step
rollback, not a longer outage.

| Around each change                                                                 | Live edits: `kubectl edit`, k9s, sofka, Lens… | dexter                                   |
| ---------------------------------------------------------------------------------- | --------------------------------------------- | ---------------------------------------- |
| A backup of the object, as it was                                                  | by hand                                       | :lucide-check:{ .dx-yes } always         |
| The diff, before anything is applied                                               | by hand                                       | :lucide-check:{ .dx-yes }                |
| Checks the API server doesn't make: Prometheus config, image tags, missing ConfigMap or Secret keys | :lucide-minus:{ .dx-no }     | :lucide-check:{ .dx-yes }                |
| A dry run on the API server                                                        | by hand, if you remember                      | :lucide-check:{ .dx-yes }                |
| A warning when Helm, Argo CD or Flux own the object, and would undo the change     | :lucide-minus:{ .dx-no }                      | :lucide-check:{ .dx-yes }                |
| Applies only when you say `yes`                                                    | saving, or Enter, applies                     | :lucide-check:{ .dx-yes }                |
| The follow-up: reload Prometheus, restart the pods that need it, wait for a rollout | by hand                                      | :lucide-check:{ .dx-yes }                |
| Undo                                                                               | by hand, if you noted the old value           | :lucide-check:{ .dx-yes } one menu entry |

!!! info "dexter and GitOps"

    dexter doesn't replace Git. When Helm, Argo CD or Flux manage an object,
    dexter warns you before applying, because they would undo your change at
    their next sync: make it in Git too, or pause the sync while you fix the
    incident. Each run's folder keeps the before, the after and the diff, ready
    to bring the fix back into Git.

## See it run

The end of a real run of "Workload · edit a container": a new image and a new
variable, applied together, after the checks and the dry run.

<div class="dx-term" data-title="dexter · dev-cluster">
<pre>
<span class="t">━━ [7/9] Apply</span>
    <span class="d">context:</span> dev-cluster
    <span class="d">deployment:</span> apps/api (container api)
    <span class="d">before:</span> image registry.example/shop/api:1.4.1 · env 2 variables
    <span class="d">after:</span> image registry.example/shop/api:1.5.0 · env 3 variables
    <span class="c">~ image  registry.example/shop/api:1.4.1 → registry.example/shop/api:1.5.0</span>
    <span class="a">+ env FEATURE_X  from configmap flags/FEATURE_X</span>
  <span class="i">• applying replaces the pods of deployment/api with a rolling update (2 pods · RollingUpdate)</span>

Apply this patch to apps/deployment/api in context dev-cluster [yes/NO/save]? yes
  <span class="a">✔</span> deployment patched

<span class="t">━━ [8/9] Verify</span>
  <span class="a">✔</span> live deployment holds the new content (image registry.example/shop/api:1.5.0 · env 3 variables)

<span class="t">━━ [9/9] Rollout of deployment/api</span>
  <span class="i">• waiting up to 5m0s for the rollout</span>
  <span class="a">✔</span> deployment/api rolled out: its pods run with the change
</pre>
</div>

[:lucide-arrow-right: The whole run, step by step](how-it-works.md#a-real-run)

## What it can do

<div class="grid cards" markdown>

-   :lucide-layers:{ .lg .middle } __Object · edit spec__

    ---

    The spec, labels and annotations of a Service, Ingress, NetworkPolicy,
    HorizontalPodAutoscaler, PodDisruptionBudget or CronJob.

    [:lucide-arrow-right: More](features.md#object-edit-spec)

-   :lucide-file-pen-line:{ .lg .middle } __ConfigMap · edit a key__

    ---

    One key of any ConfigMap, opened in your editor as a normal file and
    validated as YAML, JSON or Prometheus config.

    [:lucide-arrow-right: More](features.md#configmap-edit-a-key)

-   :lucide-trash-2:{ .lg .middle } __Prometheus · remove scrape jobs__

    ---

    Pick the jobs to remove. dexter checks that nothing else changed, then
    reloads Prometheus and waits until it runs the new config.

    [:lucide-arrow-right: More](features.md#prometheus-remove-scrape-jobs)

-   :lucide-crosshair:{ .lg .middle } __Prometheus · remove targets__

    ---

    Remove static targets from their jobs, with the relabel rules that applied
    only to them.

    [:lucide-arrow-right: More](features.md#prometheus-remove-targets)

-   :lucide-container:{ .lg .middle } __Workload · edit a container__

    ---

    The image, env, envFrom or resources of a Deployment, StatefulSet or
    DaemonSet container, in one patch and one rollout.

    [:lucide-arrow-right: More](features.md#workload-edit-a-container)

-   :lucide-play-circle:{ .lg .middle } __Resume a pending run__

    ---

    Saved a run before applying it? Continue it later, through the same
    checks, dry run and confirmation.

    [:lucide-arrow-right: More](features.md#resume-a-pending-run)

-   :lucide-undo-2:{ .lg .middle } __Rollback a previous run__

    ---

    Put back what any earlier run replaced, for every feature, through the
    same pipeline.

    [:lucide-arrow-right: More](features.md#rollback-a-previous-run)

-   :lucide-hand-helping:{ .lg .middle } __Your chore next?__

    ---

    Missing a chore you do by hand? Suggest it, or build it: every feature
    reuses the same careful pipeline.

    [:lucide-arrow-right: Contribute](contribute.md)

</div>

## Install

```sh
brew install --cask felipeatsix/tap/dexter
```

Then run `dexter`. It uses your `kubectl` and its contexts, and shows which
cluster every change goes to. [Other ways to install](get-started.md#install).
