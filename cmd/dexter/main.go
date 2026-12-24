// Command dexter is an interactive terminal app for changing resources in a
// live Kubernetes cluster carefully.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"time"

	"github.com/felipeatsix/dexter/internal/clean"
	"github.com/felipeatsix/dexter/internal/confirm"
	"github.com/felipeatsix/dexter/internal/editkey"
	"github.com/felipeatsix/dexter/internal/editor"
	"github.com/felipeatsix/dexter/internal/interrupt"
	"github.com/felipeatsix/dexter/internal/jobremoval"
	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/restore"
	"github.com/felipeatsix/dexter/internal/resume"
	"github.com/felipeatsix/dexter/internal/targetremoval"
	"github.com/felipeatsix/dexter/internal/tui"
	"github.com/felipeatsix/dexter/internal/ui"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(run())
}

func run() int {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "clean":
			return runClean(os.Args[2:])
		case "version":
			if len(os.Args) > 2 {
				return fail(fmt.Errorf("unexpected argument %q; usage: dexter version", os.Args[2]))
			}
			fmt.Println("dexter", version)
			return 0
		}
	}
	flag.Usage = usage
	kubeContext := flag.String("context", "", "kube context to use (default: kubectl's current context)")
	baseDir := flag.String("dir", "", "folder for run files (default: ~/dexter)")
	noReload := flag.Bool("no-reload", false, "do not reload or check Prometheus after patching")
	reloadTimeout := flag.Duration("reload-timeout", 3*time.Minute, "how long to wait for Prometheus to load the new config")
	noRestart := flag.Bool("no-restart", false, "do not offer to restart workloads after patching; only print the commands")
	restartTimeout := flag.Duration("restart-timeout", 5*time.Minute, "how long to wait for each restarted workload to roll out, for the rollout after \"edit a container\", and for what \"edit spec\" waits for")
	prodContexts := flag.String("prod-contexts", "prod|prd", "a regular expression (case ignored) for the names of production contexts: switching to one asks for yes")
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("dexter", version)
		return 0
	}

	// Ctrl+C aborts a run before its patch and exits dexter, except while the
	// editor is open (it belongs to the editor then).
	ctx, stop := interrupt.Context(context.Background())
	defer stop()

	if *baseDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fail(fmt.Errorf("cannot find your home folder: %w", err))
		}
		*baseDir = filepath.Join(home, "dexter")
	}

	prod, err := regexp.Compile("(?i)" + *prodContexts)
	if err != nil {
		return fail(fmt.Errorf("--prod-contexts: %w", err))
	}

	k, err := kube.New(ctx, *kubeContext)
	if err != nil {
		return fail(err)
	}

	// The editor files open in: the one picked on the home screen, if it is
	// still installed, else micro, vim or vi.
	settingsPath, _ := editor.SettingsPath()
	ed := editor.Resolve(editor.LoadChoice(settingsPath))

	cfg := settings{
		baseDir: *baseDir,
		reload:  pipeline.ReloadOptions{Skip: *noReload, Timeout: *reloadTimeout},
		restart: pipeline.RestartOptions{Skip: *noRestart, Timeout: *restartTimeout},
	}
	// Each run ends back on the home screen; only Exit and Ctrl+C leave. The
	// first home screen asks for yes if the context looks like production.
	for first := true; ; first = false {
		choice, err := tui.Run(k, version, *baseDir, tui.Options{Production: prod, ConfirmStart: first, Editor: ed, SettingsPath: settingsPath})
		if err != nil {
			return fail(err)
		}
		if choice == nil {
			// Exit (or Ctrl+C) on the home screen: leave a clean terminal,
			// as the clear command does, and say a random goodbye.
			runClear()
			sayBye()
			return 0
		}
		// The home screen may have switched contexts: the run and the next
		// home screen use the one it showed.
		if choice.Kube != nil {
			k = choice.Kube
		}
		if choice.Editor.Name != "" {
			ed = choice.Editor
		}
		// Each run starts on a clean screen, not under the previous run's
		// output and prompts; its record stays in its run folder.
		clearScreen()
		runChoice(ctx, k, ed, choice, cfg)
		if ctx.Err() != nil {
			return interrupted
		}
		p := ui.NewPrinter(os.Stdout)
		p.Blank()
		if !confirm.PressEnter(ctx, bufio.NewReader(os.Stdin), p, "Press Enter to go back to the home screen (Ctrl+C exits)") {
			if ctx.Err() != nil {
				return interrupted
			}
			return 0 // end of input: there is no one to show the home screen to
		}
	}
}

// clearScreen clears the terminal, when stdout is one.
func clearScreen() {
	if fi, err := os.Stdout.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		fmt.Print("\033[H\033[2J")
	}
}

// runClear runs the terminal's own clear command, so leaving dexter does what
// typing clear does in that terminal (whether the scrollback goes too is the
// terminal's choice). Without clear, it clears the screen itself.
func runClear() {
	if fi, err := os.Stdout.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return // not a terminal: nothing to clear
	}
	cmd := exec.Command("clear")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if cmd.Run() != nil {
		fmt.Print("\033[H\033[2J")
	}
}

// interrupted is the exit code after Ctrl+C, as a shell reports for SIGINT.
const interrupted = 130

// settings are the command-line settings every run uses.
type settings struct {
	baseDir string
	reload  pipeline.ReloadOptions
	restart pipeline.RestartOptions
}

// runChoice runs what the user picked on the home screen and prints how it
// ended. A failed run is printed, not returned: dexter goes back home.
func runChoice(ctx context.Context, k *kube.Client, ed editor.Editor, choice *tui.Result, s settings) {
	opts := pipeline.Options{
		Kube:      k,
		Namespace: choice.Namespace,
		ConfigMap: choice.ConfigMap,
		Key:       choice.Key,
		Workload:  choice.Workload,
		Container: choice.Container,
		Resource:  choice.Resource,
		Sections:  choice.Sections,
		RawYAML:   choice.RawYAML,
		CM:        choice.CM,
		BaseDir:   s.baseDir,
		Now:       time.Now(),
		In:        os.Stdin,
		Out:       os.Stdout,
		Reload:    s.reload,
		Restart:   s.restart,
	}
	switch choice.Feature {
	case tui.RemoveJobs:
		opts.Change = jobremoval.New(choice.Jobs)
	case tui.RemoveTargets:
		opts.Change = targetremoval.New(choice.Targets)
	case tui.EditKey:
		opts.Change = editkey.New(choice.Key, ed)
	case tui.EditContainer:
		opts.Change = editkey.Container(choice.Container, choice.Sections, ed)
	case tui.EditObject:
		opts.Change = editkey.Object(choice.Resource, ed)
	case tui.Restore:
		// A rollback always targets the context and object of the run.
		prep, err := restore.Prepare(ctx, choice.Run, kube.New)
		if err != nil {
			printErr(err)
			return
		}
		opts.Kube, opts.RawYAML, opts.CM, opts.Change = prep.Kube, prep.RawYAML, prep.CM, prep.Change
		opts.RestoredFrom = choice.Run.Name()
		opts.Sections = choice.Run.ContainerSections()
	case tui.Resume:
		// A resume continues the run in its own folder, context and object.
		prep, err := resume.Prepare(ctx, choice.Run, ed, kube.New)
		var cannot *resume.CannotResume
		if errors.As(err, &cannot) {
			offerAbort(ctx, choice.Run, cannot)
			return
		}
		if err != nil {
			printErr(err)
			return
		}
		run := choice.Run
		opts.Kube, opts.RawYAML, opts.CM, opts.Change = prep.Kube, prep.RawYAML, prep.CM, prep.Change
		opts.RestoredFrom = run.RestoredFrom
		opts.Sections = run.ContainerSections()
		opts.Resume = &run
	}

	err := pipeline.Run(ctx, opts)
	switch {
	case errors.Is(err, pipeline.ErrAborted), errors.Is(err, pipeline.ErrSaved):
		// The pipeline already said what happened to the run.
	case errors.Is(err, pipeline.ErrNoChange):
		fmt.Println("\n" + ui.Success.Render("✔ nothing to do"))
	case err != nil:
		printErr(err)
	default:
		fmt.Println("\n" + ui.Success.Render("✔ done"))
	}
}

// offerAbort explains why a pending run cannot be resumed and offers to mark
// it aborted, so plain `dexter clean` deletes it.
func offerAbort(ctx context.Context, run pipeline.RunMeta, why error) {
	p := ui.NewPrinter(os.Stdout)
	p.Fail("cannot resume run %s: %v", run.Name(), why)
	p.Info("start a new run instead; nothing was changed in the cluster")
	if !confirm.Ask(ctx, bufio.NewReader(os.Stdin), p, fmt.Sprintf("Mark run %s aborted, so `dexter clean` deletes it", run.Name())) {
		p.Info("run %s stays pending", run.Name())
		return
	}
	if err := pipeline.MarkAborted(run); err != nil {
		printErr(err)
		return
	}
	p.OK("run %s aborted: `dexter clean` deletes its folder", run.Name())
}

// runClean is `dexter clean`: delete the aborted runs, or with --all every
// folder under the run folder.
func runClean(args []string) int {
	fs := flag.NewFlagSet("clean", flag.ExitOnError)
	dir := fs.String("dir", "", "folder to clean (default: ~/dexter)")
	all := fs.Bool("all", false, "delete every folder, whatever its status (asks for yes first)")
	fs.Usage = usage
	_ = fs.Parse(args)
	if fs.NArg() > 0 {
		return fail(fmt.Errorf("unexpected argument %q; usage: dexter clean [--all] [--dir PATH]", fs.Arg(0)))
	}
	if *dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return fail(fmt.Errorf("cannot find your home folder: %w", err))
		}
		*dir = filepath.Join(home, "dexter")
	}
	if !*all {
		if err := clean.Run(*dir, os.Stdout); err != nil {
			return fail(err)
		}
		return 0
	}
	ctx, stop := interrupt.Context(context.Background())
	defer stop()
	err := clean.RunAll(ctx, *dir, os.Stdin, os.Stdout)
	switch {
	case errors.Is(err, clean.ErrAborted):
		return 2
	case err != nil:
		return fail(err)
	}
	return 0
}

func usage() {
	fmt.Fprint(os.Stderr, `Usage:
  dexter [flags]                 interactive menu
  dexter clean [--dir PATH]      delete the aborted runs under ~/dexter
  dexter clean --all [--dir PATH]
                                 delete every folder under ~/dexter (asks for yes first)
  dexter version                 print the version (same as --version)

Flags:
`)
	flag.PrintDefaults()
}

func fail(err error) int {
	printErr(err)
	return 1
}

func printErr(err error) {
	fmt.Fprintln(os.Stderr, "\n"+ui.Danger.Render("✖ "+err.Error()))
}
