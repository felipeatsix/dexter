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

You need git and Go, at the version in `go.mod` (Go 1.21 or later downloads
that version for you). Nothing else: the tests run against a fake `kubectl`, so
you need neither a cluster nor `kubectl` to work on dexter.

1. Fork the repository on GitHub and clone your fork.
2. Create a branch from `main`, for example `git switch -c fix-resume-message`.
3. Build and check:

```sh
make build   # builds ./bin/dexter
make check   # gofmt, go vet and go test: what CI runs on your pull request
make fmt     # formats every Go file, when make check says some are not
```

To try a change for real, run `./bin/dexter` against a local cluster (kind,
minikube or k3d). Never try an unreleased dexter on a production cluster.

## Making a change

- Keep a pull request to one change; unrelated fixes go in their own.
- Follow the code around you. The README's [Layout](README.md#layout) section
  says what each package does.
- **Tests**: add or update tests for what you change. Code that talks to a
  cluster is tested with the fake kubectl in `internal/kube/kubetest`. TUI tests
  reach menu entries with `openFeature`, never by counting key presses.
- **README and docs**: update the README when you change what users see or
  need: a feature, a flag, the RBAC dexter needs, or the package layout. If
  the change shows on the [documentation site](https://felipeatsix.github.io/dexter/),
  update its page in `docs/` too; `make docs` previews the site (it needs
  [uv](https://docs.astral.sh/uv/)).
- **No real data**: tests, examples, issues and pull requests use placeholders,
  never data from a real environment. Use IP addresses from the documentation
  ranges (`192.0.2.0/24`, `198.51.100.0/24`, `203.0.113.0/24`), `example.com`
  hostnames and generic names for contexts, namespaces and jobs. When you paste
  dexter's output, redact your context names, hostnames and IP addresses.

### Adding a feature

Every feature runs through one shared pipeline, `pipeline.Run`: backup, change,
checks, server dry run, confirmation, guarded patch, verify, follow-up, and the
run file that makes rollback and resume possible. A new feature reuses it and
never builds its own. The README's [Adding a feature](README.md#adding-a-feature)
section names the pieces.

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
   (`Closes #123`), and how you tested it.
3. CI runs `make check`. On your first pull request, a maintainer may have to
   approve the run before it starts.

## Review

A maintainer reviews every pull request. Answer review comments by pushing more
commits to the same branch; you don't need to squash or force-push, since the
merge squashes anyway. Once the pull request is approved and CI passes, the
maintainer merges it, and it ships in the next release.

## License

dexter is licensed under the [Apache License 2.0](LICENSE). As section 5 of the
license says, what you submit for inclusion is licensed under the same terms,
unless you say otherwise. There is no contributor agreement to sign.
