// Package clean is `dexter clean`: it deletes the aborted runs under dexter's
// base folder (~/dexter), and with --all every folder there after a [yes/NO]
// confirmation.
package clean

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"

	"github.com/felipeatsix/dexter/internal/confirm"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/ui"
)

// ErrAborted means the user declined. Nothing was deleted.
var ErrAborted = errors.New("aborted: nothing was deleted")

// Run deletes the aborted runs under baseDir, without asking: you aborted
// them, and nothing else is touched. Pending and applied runs, folders that
// are not runs and files are left alone.
func Run(baseDir string, out io.Writer) error {
	p := ui.NewPrinter(out)
	base, err := cleanBase(baseDir)
	if err != nil {
		return err
	}
	runs, err := pipeline.ListRuns(base)
	if err != nil {
		return err
	}
	kept := map[pipeline.Status]int{}
	var aborted []pipeline.RunMeta
	for _, r := range runs {
		if r.Status == pipeline.StatusAborted {
			aborted = append(aborted, r)
		} else {
			kept[r.Status]++
		}
	}
	var total int64
	var failed int
	for _, r := range aborted {
		size := dirSize(r.Dir)
		if err := os.RemoveAll(r.Dir); err != nil {
			p.Fail("%s: %v", r.Name(), err)
			failed++
			continue
		}
		total += size
		p.OK("deleted %s  %s", r.Name(), describe(r))
	}
	switch {
	case len(aborted) == 0:
		p.OK("no aborted runs under %s: nothing to clean", base)
	case failed == 0:
		p.OK("deleted %d aborted run(s) (%s freed)", len(aborted), humanSize(total))
	}
	if n := kept[pipeline.StatusPending]; n > 0 {
		p.Info("%d pending run(s) kept: continue them with \"Resume a pending run\"", n)
	}
	if n := kept[pipeline.StatusApplied]; n > 0 {
		p.Info("%d applied run(s) kept: \"Rollback a previous run\" needs them", n)
	}
	if n := kept[""]; n > 0 {
		p.Info("%d run(s) without a status kept (made by an older dexter)", n)
	}
	p.Info("`dexter clean --all` deletes every folder under %s, after asking", base)
	if failed > 0 {
		return fmt.Errorf("%d run folder(s) could not be deleted", failed)
	}
	return nil
}

// RunAll lists every folder under baseDir, asks for confirmation and deletes
// them, whatever their status. Files directly in baseDir are left alone.
func RunAll(ctx context.Context, baseDir string, in io.Reader, out io.Writer) error {
	p := ui.NewPrinter(out)
	base, err := cleanBase(baseDir)
	if err != nil {
		return err
	}

	entries, err := os.ReadDir(base)
	if errors.Is(err, fs.ErrNotExist) {
		p.OK("%s does not exist: nothing to clean", base)
		return nil
	}
	if err != nil {
		return err
	}
	var dirs []string
	files := 0
	for _, e := range entries {
		// Symlinks are not followed or deleted: only real folders.
		if e.IsDir() && e.Type()&fs.ModeSymlink == 0 {
			dirs = append(dirs, e.Name())
		} else {
			files++
		}
	}
	if len(dirs) == 0 {
		p.OK("no folders under %s: nothing to clean", base)
		return nil
	}
	sort.Strings(dirs)

	runs := map[string]pipeline.RunMeta{}
	if list, err := pipeline.ListRuns(base); err == nil {
		for _, r := range list {
			runs[r.Name()] = r
		}
	}

	p.Line(ui.Title.Render(fmt.Sprintf("%d folder(s) under %s will be deleted:", len(dirs), base)))
	var total int64
	applied, pending := 0, 0
	for _, d := range dirs {
		size := dirSize(filepath.Join(base, d))
		total += size
		desc := ui.Dim.Render("not a dexter run")
		if r, ok := runs[d]; ok {
			switch r.Status {
			case pipeline.StatusApplied:
				applied++
			case pipeline.StatusPending:
				pending++
			}
			desc = describe(r)
		}
		p.Line(fmt.Sprintf("  %s  %s  %s", ui.Danger.Render(d), ui.Dim.Render(humanSize(size)), desc))
	}
	p.Blank()
	p.KV("total", humanSize(total))
	if applied > 0 {
		p.Warn("%d of them are applied runs: their backups and rollback patches go too, so \"Rollback a previous run\" can no longer undo them", applied)
	}
	if pending > 0 {
		p.Warn("%d of them are pending runs: \"Resume a pending run\" can no longer continue them", pending)
	}
	if files > 0 {
		p.Info("%d other entr(ies) directly in %s (files, links) are left alone", files, base)
	}
	p.Blank()

	if !confirm.Ask(ctx, bufio.NewReader(in), p, fmt.Sprintf("Delete these %d folder(s)", len(dirs))) {
		p.Warn("%v", ErrAborted)
		return ErrAborted
	}
	var failed []error
	for _, d := range dirs {
		if err := os.RemoveAll(filepath.Join(base, d)); err != nil {
			p.Fail("%s: %v", d, err)
			failed = append(failed, err)
			continue
		}
		p.OK("deleted %s", d)
	}
	if len(failed) > 0 {
		return fmt.Errorf("%d folder(s) could not be deleted", len(failed))
	}
	p.OK("cleaned %s (%s freed)", base, humanSize(total))
	return nil
}

// describe is one run for a list: context, ConfigMap, feature, what it
// changes and its status.
func describe(r pipeline.RunMeta) string {
	what := fmt.Sprintf("%d change(s)", len(r.Items))
	if len(r.Items) == 1 {
		what = r.Items[0]
	}
	status := string(r.Status)
	if status == "" {
		status = "no status"
	}
	return fmt.Sprintf("%s  %s  %s", ui.Warning.Render(r.Context), r.Object(),
		ui.Dim.Render(r.Feature+" · "+what+" · "+status))
}

// cleanBase is baseDir made absolute, unless it is a folder clean must never
// empty.
func cleanBase(baseDir string) (string, error) {
	base, err := filepath.Abs(baseDir)
	if err != nil {
		return "", err
	}
	return base, refuseDangerous(base)
}

// refuseDangerous stops a mistyped --dir from emptying the home folder or
// the filesystem root.
func refuseDangerous(base string) error {
	if base == string(filepath.Separator) || filepath.Dir(base) == base {
		return fmt.Errorf("refusing to clean %s", base)
	}
	if home, err := os.UserHomeDir(); err == nil {
		if h, err := filepath.Abs(home); err == nil && filepath.Clean(h) == filepath.Clean(base) {
			return fmt.Errorf("refusing to clean your home folder %s: dexter cleans the folder holding its runs, ~/dexter by default", base)
		}
	}
	return nil
}

func dirSize(dir string) int64 {
	var n int64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, err := d.Info(); err == nil {
				n += info.Size()
			}
		}
		return nil
	})
	return n
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
