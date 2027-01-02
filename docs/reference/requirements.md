# Requirements and flags

## Requirements { #requirements }

- `kubectl`, configured for the target cluster. dexter shells out to it, so your
    contexts and auth plugins work as usual. Every call is pinned to the context
    shown on the welcome screen.
- To pick from lists: RBAC to list `namespaces` (cluster-wide) and
    `configmaps`, or `deployments`, `statefulsets` and `daemonsets` for "Workload ·
    edit a container"; without it you type the names.
- For the follow-up step: RBAC to list `pods` in the ConfigMap's namespace, and
    for Prometheus also `pods/proxy`. Without it dexter says so and leaves the
    rest to you. To restart from dexter: `get` and `patch` on the
    `deployments`, `statefulsets` or `daemonsets` to restart.
- For "edit a container": `get` and `patch` on the workload, and to check
    references, `get` on the ConfigMaps and Secrets its env reads.
- For "Object · edit spec": `list`, `get` and `patch` on the kind you edit, and
    to check a Service's new selector, `list` on `pods`, or an Ingress's backends,
    `list` on `services`; without it dexter says so and goes on.
- Optional: `promtool` (`brew install prometheus`) for the syntax check.

## Flags { #flags }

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

## Version { #version }

```
dexter version     # or: dexter --version
```

Prints the version: for a release binary, its tag; for `make build` or
`make install`, the git tag or commit dexter was built from
(`git describe --tags --always --dirty`, so `-dirty` means it had uncommitted
changes); `dev` for a plain `go build` or `go install`.
