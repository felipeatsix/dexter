---
name: dexter-add-feat
description: Add a dedicated feature to dexter (a new entry of its home menu that changes something in Kubernetes through dexter's pipeline), and remove from the generic edit ("Object · edit spec") any kind the new feature covers. Use when asked to add a dexter feature, a menu entry, or support for a kind or a chore in dexter.
---

# Add a dexter feature

dexter's generic edit, "Object · edit spec", makes dexter useful for most situations. Dedicated features are the
goal: they know what they change, so they check more and say more. **When a dedicated feature covers a kind, that
kind leaves the generic edit.** This skill adds a feature and applies that rule.

## 1. Understand the request

- Read `docs/reference/features.md` (the pipeline, the features in menu order), "Adding a feature" in
  `CONTRIBUTING.md`, and the code the feature is closest to. Ask the user only what the code cannot answer: what the feature changes, which kinds, what it checks,
  what step 9 should wait for or show.
- Say which kinds of `objects.Kinds` (`internal/objects/objects.go`) the feature covers, if any. A feature covers a
  kind when it lets users do on that kind what they would otherwise do with the generic edit, even if only part of
  its spec. If unsure, ask the user, naming the kind and what the generic edit would still be needed for.

## 2. Build it on the shared pipeline

Every feature runs through `pipeline.Run` (`internal/pipeline/pipeline.go`): backup, change, checks, server dry run,
`[yes/NO/save]`, guarded patch, verify, follow-up, run.json, rollback and resume. Reuse it; never write a second
pipeline.

- **What it changes** is a target (`internal/pipeline/target.go`): a ConfigMap data key, sections of a workload
  container (`internal/workload`), or an object's spec (`internal/objects`). Reuse one when it fits; otherwise add a
  target, with a guard that tests what the patch changes (a field-level JSON patch `test`), not the
  `resourceVersion` of an object whose status changes often.
- **The edit** is a `pipeline.Change`: an editor edit reuses `internal/editkey` (see `editkey.Container`,
  `editkey.Object`); a computed change gets its own package (see `internal/jobremoval`). If the change needs more
  than its feature to be redone (jobs picked, sections picked), implement `pipeline.Selector` and rebuild it in
  `internal/resume`.
- **Step 7 notes and step 9** go next to the target's (`internal/pipeline/rollout.go` for workloads,
  `internal/pipeline/objects.go` for objects).
- **Rollback and resume**: `internal/restore` and `internal/resume` must handle the new feature id; a resume must
  refuse when what the run edits changed since it started.
- **Menu**: an entry in `features` (`internal/tui/app.go`), where the user wants it; Exit stays last. Wire it in
  `runChoice` (`cmd/dexter/main.go`).

## 3. Apply the overlap rule

For each kind the new feature covers:

- Remove it from `objects.Kinds`, with its hint function.
- Remove its rows in `objectNotes` and `objectFollowUp` (`internal/pipeline/objects.go`) and any helper only it used.
- Remove its tests (`internal/objects/*_test.go`, `internal/pipeline/objects_test.go`, `internal/tui/app_test.go`)
  and its entry in the fake's `objectPlurals` (`internal/kube/kubetest/fake.go`) if nothing else uses it.
- Update the generic edit's menu description in `features`, its sections ("Object · edit spec") in
  `docs/reference/features.md` and `docs/features.md`, its card on `docs/index.md` and its row in the README's
  feature table, which list the kinds.
- Old runs of the generic edit on that kind keep working: `objects.KindOf` no longer finds the kind, so check that
  rollback says so clearly instead of failing obscurely, or keep a read-only mapping if the user wants such runs
  rolled back.

If the generic edit is left with no kind, ask the user whether to remove the feature.

## 4. Look like the rest of dexter

- **Lists of changes**: every line that says what changes is printed with `ui.Printer.Change` and starts with `+ `
  (added, green), `− ` (removed, red) or `~ ` (changed, yellow): `+ env FEATURE_X  "on"`, `− spec.externalName`,
  `~ requests.cpu  250m → 500m`. Text diffs use `ui.Printer.Diff`. Never color a change by hand.
- **Pickers**: a multi-select picker of what the feature removes is `newRemovePicker` (red, struck through); any
  other is `newPicker` (green).
- **Context tags** stay yellow; production is guarded by the `yes` prompt, not by color.
- **Text colors**: informative text and controls hints are magenta (`ui.Accent`, `p.Info`); cautions are yellow
  (`ui.Warning`, `p.Warn`), production included; failures red (`p.Fail`); successes green (`p.OK`); data
  (descriptions, hints, counts, paths) dim (`ui.Dim`).

## 5. Test and document

- Tests: unit tests of the new package; pipeline tests with the fake kubectl (`internal/kube/kubetest`): the change
  applies, the guard refuses a concurrent change to what it edits, a rollback restores it, a resume works and
  refuses a stale run; TUI tests reach menu entries with `openFeature`, never by counting down presses.
- Run `gofmt -l .`, `go vet ./...` and `go test ./...`.
- Docs: a section for the feature in menu order in `docs/reference/features.md` and a shorter one in
  `docs/features.md`, a card on `docs/index.md`, a row in the README's feature table, the RBAC it needs in
  `docs/reference/requirements.md`, its package under "Layout" in `CONTRIBUTING.md`, and the generic edit's
  sections updated per step 3. Run `make docs-build`: it fails on a broken link.

## 6. Report

Say what the feature does, which kinds left the generic edit (or that none did), what was tested and what was not
(the tests never run against a real cluster). Ask the user to try the feature by hand in the sandbox ("Sandbox" in
`CONTRIBUTING.md`): a pull request requires it. If the sandbox has nothing to try it on, add that to `dev/shop.yaml`.
Do not commit unless asked.
