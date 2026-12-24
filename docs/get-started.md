# Get started

## What you need { #requirements }

- **`kubectl`**, configured for your cluster. dexter runs it for every call, so
  your contexts and login plugins work as usual.
- **Permission to list** what you pick from: namespaces, ConfigMaps or
  workloads. Without it, you type the names instead. Each feature's other needs
  are in [Requirements](reference/requirements.md#requirements).
- **An editor** for the features that open one: micro, vim, vi or VS Code.
  dexter uses the first of micro, vim and vi that is installed; press ++e++ on
  the home screen to pick another.
- **Optional:** `promtool`, for the Prometheus syntax check
  (`brew install prometheus`).

dexter runs on macOS and Linux.

## Install { #install }

=== "Homebrew"

    ```sh
    brew install --cask felipeatsix/tap/dexter
    ```

    `brew upgrade` updates it.

=== "Release archive"

    Download the archive for your system from the
    [releases](https://github.com/felipeatsix/dexter/releases) (`darwin` for
    macOS, `linux`; `arm64` for Apple silicon and ARM, `amd64` for Intel), then:

    ```sh
    tar -xzf dexter_*_darwin_arm64.tar.gz dexter
    sudo mv dexter /usr/local/bin/
    ```

    If macOS refuses to open it, run
    `xattr -d com.apple.quarantine /usr/local/bin/dexter` once.

=== "Go"

    ```sh
    go install github.com/felipeatsix/dexter/cmd/dexter@latest
    ```

## First run

```sh
dexter
```

The home screen shows the context every change goes to, the editor in use,
how many of your runs can be resumed or rolled back, and the features.

| Key                      | Does                                       |
| ------------------------ | ------------------------------------------ |
| ++arrow-up++ ++arrow-down++ | move                                    |
| ++enter++                | select                                     |
| ++slash++                | search a list                              |
| ++space++                | pick items in a list, such as jobs to remove |
| ++c++                    | switch context, for this dexter session    |
| ++e++                    | pick an editor                             |
| ++esc++                  | go back                                    |
| ++ctrl+c++               | leave; during a run, abort it first        |

When a run ends, press ++enter++ to go back to the home screen.

!!! tip "Try it on a local cluster first"

    Start a throwaway cluster with [kind](https://kind.sigs.k8s.io/) or
    [minikube](https://minikube.sigs.k8s.io/), give it something to change, and
    run dexter on it:

    ```sh
    kind create cluster --name dexter-demo
    kubectl create deployment api --image=nginx:1.27 --replicas=2
    dexter
    ```

    Pick "Workload · edit a container", the `default` namespace and
    `deployment/api`, then change the image to `nginx:1.28`. When it's done,
    roll it back with "Rollback a previous run".

## Useful flags

| Flag                      | Does                                                                     |
| ------------------------- | ------------------------------------------------------------------------ |
| `--context NAME`          | start on this context, not `kubectl`'s current one                       |
| `--prod-contexts REGEX`   | the names of production contexts, which ask for `yes` (default `prod|prd`) |
| `--dir PATH`              | where runs are kept (default `~/dexter`)                                 |
| `--no-restart`            | never restart workloads; print the commands instead                      |
| `--restart-timeout 5m`    | how long to wait for rollouts                                            |

`dexter --help` and [Flags](reference/requirements.md#flags) list them all.

## Tidy up

```sh
dexter clean        # delete the aborted runs: nothing was changed by them
dexter clean --all  # delete every run, after listing them and asking
```

Applied runs can no longer be rolled back once deleted, so `dexter clean`
keeps them.
