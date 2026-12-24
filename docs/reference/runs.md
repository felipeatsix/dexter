# Runs and their files

Each run writes its files to `~/dexter/dd-mm-yyyy_hh-mm-ss/` (mode 0700, as
what dexter reads may contain credentials), including `run.json`, the record dexter
reads back, and `summary.txt`, a readable record of the run for logging
purposes. It ends with the raw `kubectl patch` command that applies
`rollback-patch.json`: that command skips every check and overwrites later
changes, so dexter never offers it.

## Run status { #run-status }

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

## Cleaning up { #cleaning-up }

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
