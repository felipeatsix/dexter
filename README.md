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

<p align="center">
  <img src="docs/assets/demo/remove-jobs.gif" width="900"
    alt="dexter removes two scrape jobs from a Prometheus ConfigMap, checks that nothing else changed, applies after yes, reloads Prometheus and confirms it runs the new config">
</p>

Ideally every change to a Kubernetes cluster goes through Git, but engineers
still change live clusters by hand, often during an incident at 3 AM. `kubectl
edit`, k9s and similar tools apply as soon as you save, and the careful steps (a
backup, `kubectl diff`, `--dry-run=server`, a way back) are all manual: nobody
runs them all under pressure. dexter runs them every time: a backup, checks, a
server dry run, a `yes` before it applies, a guarded patch, verification and a
one-step rollback.

**Documentation: [felipeatsix.github.io/dexter](https://felipeatsix.github.io/dexter/)**:
what dexter does, how it works, and the full reference.

## What it does

Every feature runs the same steps: a backup, your change, checks and the diff,
a dry run on the API server, your `yes`, a patch of only what you changed,
verification, and the follow-up the change needs, such as reloading Prometheus,
restarting pods or waiting for a rollout. Every run is kept in its own folder,
so you can resume it or roll it back later.

| Feature                                   | What it changes                                                                                                   |
| ----------------------------------------- | ----------------------------------------------------------------------------------------------------------------- |
| Object · edit spec                        | the spec, labels and annotations of a Service, Ingress, NetworkPolicy, HorizontalPodAutoscaler, PodDisruptionBudget or CronJob |
| ConfigMap · edit a key                    | one key of any ConfigMap, validated as YAML, JSON or Prometheus config                                            |
| Prometheus ConfigMap · remove scrape jobs | the scrape jobs you pick; then Prometheus is reloaded and checked                                                 |
| Prometheus ConfigMap · remove targets     | the static targets you pick, with the relabel rules that applied only to them                                     |
| Workload · edit a container               | the image, env, envFrom or resources of a Deployment, StatefulSet or DaemonSet container, in one patch and one rollout |
| Resume a pending run                      | continues a run you saved before its patch                                                                        |
| Rollback a previous run                   | puts back what an applied run replaced, for any feature                                                           |

[How it works](https://felipeatsix.github.io/dexter/how-it-works/) shows a whole
run, step by step;
[Features in detail](https://felipeatsix.github.io/dexter/reference/features/)
has every check and follow-up.

## Install

```sh
brew install --cask felipeatsix/tap/dexter
```

Or download an archive from the
[releases](https://github.com/felipeatsix/dexter/releases), or run
`go install github.com/felipeatsix/dexter/cmd/dexter@latest`:
[Get started](https://felipeatsix.github.io/dexter/get-started/) has the
details.

dexter needs `kubectl`, configured for your cluster: it runs `kubectl` for every
call, so your contexts and login plugins work as usual. The permissions each
feature needs are in
[Requirements](https://felipeatsix.github.io/dexter/reference/requirements/).

## Contributing

Contributions are welcome: bug reports, ideas for chores dexter should handle,
fixes and new features. [CONTRIBUTING.md](CONTRIBUTING.md) explains how to set
up (only Go is needed: the tests use a fake kubectl), what to check, and how
pull requests are reviewed and merged. Everyone taking part follows the
[code of conduct](CODE_OF_CONDUCT.md). Report security problems privately, as
[SECURITY.md](SECURITY.md) says.

## License

dexter is licensed under the [Apache License 2.0](LICENSE).
