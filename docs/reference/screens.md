# Screens, editors and contexts

## Runs and the home screen { #runs-and-the-home-screen }

Each run starts on a clean screen. When it ends (applied, saved, aborted or
failed), press Enter to go back to the home screen and pick the next one. Only
"Exit" on the home screen and Ctrl+C leave dexter; Ctrl+C during a run aborts
it first, unless its patch is already applied. Leaving from the home screen runs
`clear` (the terminal is left as clean as `clear` leaves it there) and says a
random goodbye, now and then in the words of Dexter's Laboratory, which dexter is
named after; leaving during a run keeps its output on screen.

Every screen adapts to the size of the terminal. When the home screen does not
fit, it first describes only the feature under the cursor, then replaces the
banner and the panels with a line each, then leaves the descriptions out. Lists
scroll, long rows end in `…`, and other long lines wrap.

## Editing files { #editing-files }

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

## Colors { #colors }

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

## Switching context { #switching-context }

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
