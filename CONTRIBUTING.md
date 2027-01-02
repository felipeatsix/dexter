# Contributing to dexter

Thanks for wanting to help. dexter is an interactive terminal app for changing
resources in a live Kubernetes cluster carefully: each change is backed up,
checked, dry-run on the server, confirmed, applied with a guard, verified, and
can be rolled back. Contributions that keep it that way are
welcome: bug reports, ideas for chores dexter should handle, fixes, new
features and clearer docs.

Everyone taking part follows the [code of conduct](CODE_OF_CONDUCT.md). To
report a security problem, don't open an issue: see [SECURITY.md](SECURITY.md).

## Before you start

- **Small fixes** (a bug, a typo, a clearer message): open a pull request
  directly.
- **New features and changes in behavior**: open an issue first, so we agree on
  what dexter should do before you write the code. Say which chore it handles,
  which kinds it changes, what it should check, and what it should wait for or
  show after the patch.
- Before you start on an issue, comment on it, so two people don't do the same
  work. Issues labeled `good first issue` are a good place to begin.

## Set up

You need git, Go at the version in `go.mod` (Go 1.21 or later downloads that
version for you), and Docker with Compose for the [sandbox](#sandbox), where you
try your change. You need neither a cluster of your own nor `kubectl`: the
sandbox has both, and the tests run against a fake `kubectl`.

1. Fork the repository on GitHub and clone your fork.
2. Create a branch from `main`, for example `git switch -c fix-resume-message`.
3. Build and check:

```sh
make build   # builds ./bin/dexter
make install # puts dexter in $(go env GOPATH)/bin, which should be on PATH
make check   # gofmt, go vet and go test: what CI runs on your pull request
make fmt     # formats every Go file, when make check says some are not
```

Try your change by hand in the [sandbox](#sandbox) before you open a pull
request: [Making a change](#making-a-change) says how. You can also run
`./bin/dexter` against a local cluster of your own (kind, minikube or k3d), but
never try an unreleased dexter on a production cluster.

### Sandbox

`compose.yaml` starts a throwaway Kubernetes cluster and a container with Go,
`kubectl` and the editors, which builds dexter from your checkout. You only need
Docker with Compose:

```sh
docker compose up -d --wait           # start it; the first time takes a few minutes
docker exec -it dexter-dev dexter     # run dexter in it
docker exec dexter-dev make install   # rebuild dexter after a code change
docker compose down                   # stop it; the cluster and dexter's runs are kept
docker compose down -v                # delete everything, for a fresh start
```

The `shop` namespace has an Ingress, a Service, two Deployments and a ConfigMap
to edit, and `monitoring` has a Prometheus. No Ingress controller runs, so the
Ingress can be edited but serves nothing. In the sandbox dexter sees only this
cluster: your own kubeconfig is never read, and your checkout is mounted
read-only. The cluster's container runs privileged, as Kubernetes needs.

#### VS Code in the sandbox

The sandbox comes with micro and vim. To have dexter open files in VS Code, we
recommend its
[Dev Containers](https://marketplace.visualstudio.com/items?itemName=ms-vscode-remote.remote-containers)
extension, rather than installing VS Code in the image: the container has no
display to open it on.

1. Start the sandbox, and install the extension in VS Code on your machine.
2. From the Command Palette, run **Dev Containers: Attach to Running
   Container...** and pick `dexter-dev`.
3. In the window that opens, open a terminal and run `dexter`.
4. On the home screen, press `e` and pick VS Code.

Files open as tabs in that window; save and close the tab to go on in dexter.
VS Code puts its `code` command on PATH only in that window's terminals: in a
`docker exec` session, dexter shows VS Code as uninstalled and uses micro or vim.

## Layout

What each package does:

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
overrides               the site's template override: the social preview tags
demo                    the demo recordings: VHS tapes, a throwaway cluster; see demo/README.md
compose.yaml, dev       the sandbox to try a change in; see Sandbox above
```

## Making a change

- Keep a pull request to one change; unrelated fixes go in their own.
- Follow the code around you. [Layout](#layout) says what each package does.
- **Tests**: add or update tests for what you change. Code that talks to a
  cluster is tested with the fake kubectl in `internal/kube/kubetest`. TUI tests
  reach menu entries with `openFeature`, never by counting key presses.
- **Hand testing**: required for every change to what dexter does. Rebuild dexter
  in the [sandbox](#sandbox), then use what you changed as a user would, up to
  the end of the run. Try a case that should warn or be refused too. If the
  sandbox has nothing to try your change on, add it to `dev/shop.yaml` and create
  it with `docker exec dexter-dev kubectl apply -f dev/shop.yaml`. Only a change
  that cannot affect dexter, such as docs, tests or CI, can skip this.
- **Docs**: the [documentation site](https://felipeatsix.github.io/dexter/),
  built from `docs/`, is the users' reference; the README only introduces
  dexter. When you change what users see or need (a feature, a flag, the RBAC
  dexter needs), update the page that says it: `docs/reference/` has every
  detail, the other pages a short version. `make docs` previews the site (it
  needs [uv](https://docs.astral.sh/uv/)). A new package goes in
  [Layout](#layout).
  If a change shows in a demo recording, record it again: see
  [`demo/README.md`](demo/README.md).
- **No real data**: tests, examples, issues and pull requests use placeholders,
  never data from a real environment. Use IP addresses from the documentation
  ranges (`192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`), `example.com`
  hostnames and generic names for contexts, namespaces and jobs. When you paste
  dexter's output, redact your context names, hostnames and IP addresses.

### Adding a feature

Every feature runs through one shared pipeline, `pipeline.Run`: backup, change,
checks, server dry run, confirmation, guarded patch, verify, follow-up, and the
run file that makes rollback and resume possible. A new feature reuses it and
never builds its own:

- Pick or add a target (`internal/pipeline/target.go`): a ConfigMap key,
  sections of a container, an object's spec.
- Implement `pipeline.Change`: an editor edit reuses `internal/editkey`; a
  computed change gets its own package (see `jobremoval`).
- Add an entry to `features` in `internal/tui/app.go`, and wire it in
  `cmd/dexter/main.go`.
- If the change needs more than its feature to be redone (like the jobs
  picked), implement `pipeline.Selector` too, and rebuild it in
  `internal/resume`.

The generic edit ("Object · edit spec") covers the kinds in `objects.Kinds`
until a feature of their own does: a feature that covers a kind removes it from
that list, with its notes, follow-up, tests and docs.

Document the feature on the site: a section in `docs/reference/features.md`, in
the order of the home menu; a shorter one in `docs/features.md`; a card on the
home page (`docs/index.md`); the RBAC it needs in
`docs/reference/requirements.md`; and a row in the README's feature table.

The full checklist is in
[`.claude/skills/dexter-add-feat/SKILL.md`](.claude/skills/dexter-add-feat/SKILL.md).
It includes the rule that a dedicated feature takes the kinds it covers out of
the generic edit ("Object · edit spec"). It is written for Claude Code, where
`/dexter-add-feat` walks through it, but works as a checklist for anyone.

### Look and feel

Every feature's output follows the same rules:

- A line that says what changes starts with `+ ` (added, green), `− ` (removed,
  red) or `~ ` (changed, yellow) and is printed with `ui.Printer.Change`. Text
  diffs use `ui.Printer.Diff`. Never color a change by hand.
- Informative text is magenta, cautions yellow, failures red, successes green,
  and data (descriptions, counts, paths) dim. Use the helpers in `internal/ui`
  (`Info`, `Warn`, `Fail`, `OK`, `Dim`), not raw colors.

## Commit messages and pull request titles

dexter uses [Conventional Commits](https://www.conventionalcommits.org/):
`type(scope): summary`, where the summary says in plain words what changed and
why.

```
feat(tui): show each run's context in the run list
fix(resume): refuse a run whose ConfigMap changed since it started
docs: list the RBAC the follow-up step needs
```

The usual types are `feat` (a new feature or behavior), `fix` (a bug fix),
`docs`, `test`, `refactor` (no change in behavior), `ci` and `chore`. The
scope is optional; it is usually the package.

Pull requests are squash-merged: all of a pull request's commits become one
commit on `main`, and the **pull request's title** becomes that commit's
message. The title must follow the format; the commits on your branch can say
whatever helps you.

## Opening a pull request

1. Push your branch to your fork and open a pull request against `main`.
   Open it as a draft if you want early feedback on unfinished work.
2. Fill in the template: what changes and why, the issue it closes
   (`Closes #123`), and how you tested it, with what you tried in the sandbox
   and what dexter said. The checklist asks you to confirm the sandbox test: a
   pull request that needs it is not merged without it.
3. CI runs `make check`. On your first pull request, a maintainer may have to
   approve the run before it starts.

## Review

A maintainer reviews every pull request. Answer review comments by pushing more
commits to the same branch; you don't need to squash or force-push, since the
merge squashes anyway. Once the pull request is approved and CI passes, the
maintainer merges it, and it ships in the next release.

## Releasing

For maintainers. To release, push a tag: `git tag -a v0.1.1 -m "dexter v0.1.1" && git push origin v0.1.1`.
The release workflow (`.github/workflows/release.yml`) runs the tests, then
GoReleaser (`.goreleaser.yaml`) builds dexter for macOS and Linux and publishes
the archives and their checksums as a GitHub release, then commits the updated
cask to [felipeatsix/homebrew-tap](https://github.com/felipeatsix/homebrew-tap).
That needs the repository secret `HOMEBREW_TAP_GITHUB_TOKEN`: a fine-grained
token with Contents read and write on homebrew-tap only. When it expires, the
release is still published but the workflow fails at the Homebrew step.

## License

dexter is licensed under the [Apache License 2.0](LICENSE). As section 5 of the
license says, what you submit for inclusion is licensed under the same terms,
unless you say otherwise. There is no contributor agreement to sign.
