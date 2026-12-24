// Package editkey is the "edit a key" change: it opens one data key of any
// ConfigMap in the user's editor as a normal file, then hands the result to
// the shared pipeline. "Edit a container" (sections of a workload's
// container) and "edit spec" (the generic edit of an object) are the same
// edit, of another target.
package editkey

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/felipeatsix/dexter/internal/confirm"
	"github.com/felipeatsix/dexter/internal/content"
	"github.com/felipeatsix/dexter/internal/editor"
	"github.com/felipeatsix/dexter/internal/interrupt"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/ui"
	"github.com/felipeatsix/dexter/internal/workload"
)

// Change edits a key in an editor.
type Change struct {
	// Key names the edited file, edit.<Key>, in the run folder.
	Key string
	// Name is what is edited, in messages; "" means Key.
	Name string
	// ID is the feature id stored in run.json; "" means "edit".
	ID string
	// Hints are printed before the editor opens.
	Hints []string
	// Sections, for "edit a container", are the parts of the container
	// edited; kept in run.json so a resume edits the same ones.
	Sections []string
	// Editor is the editor the file opens in: micro, vim, vi or VS Code,
	// picked on the home screen (see package editor).
	Editor editor.Editor
	// Open runs the editor, named editor, on path; nil means run Editor
	// attached to the terminal. Tests replace it.
	Open func(ctx context.Context, editor, path string) error
	// Saved, when resuming a run whose edit had already validated, is that
	// edit: it is used as is, without opening the editor.
	Saved *string
	// Draft, when resuming a run stopped in the editor, is the unfinished
	// edit: the editor opens on it instead of the key's content.
	Draft *string
}

var _ pipeline.Change = Change{}

// New returns the change that edits key with ed.
func New(key string, ed editor.Editor) Change { return Change{Key: key, Editor: ed} }

// EditFile names the file the editor opens: edit.<key>, with the extension
// of what it holds (.yaml or .json) when the key has none, so that every
// editor highlights it.
func EditFile(key string, k content.Kind) string {
	name := "edit." + key
	ext := editor.Extension(k)
	if ext == "" || strings.HasSuffix(key, ext) || (ext == ".yaml" && strings.HasSuffix(key, ".yml")) {
		return name
	}
	return name + ext
}

// EditFiles are the names EditFile may give a key's file, for a resume
// that does not know yet what the key holds.
func EditFiles(key string) []string {
	return []string{"edit." + key, "edit." + key + ".yaml", "edit." + key + ".json"}
}

// sectionHints explain each section of "edit a container" in the editor.
var sectionHints = map[string]string{
	"image":     "image: a reference like registry/app:1.4.2; a tag or a digest, not latest",
	"env":       "env: name and value, or valueFrom a ConfigMap or Secret key; env: [] removes every variable",
	"envFrom":   "envFrom: every key of a ConfigMap or Secret as variables, with an optional prefix",
	"resources": "resources: requests (reserved) and limits (the most it may use), like cpu 250m, memory 256Mi; claims (DRA)",
}

// Container returns the change that edits sections (image, env, envFrom,
// resources) of a workload's container with editor. The sections are its
// selection, kept in run.json for a resume.
func Container(container string, sections []string, ed editor.Editor) Change {
	c := Change{
		Key:      workload.FileName(container),
		Name:     pipeline.SectionsOf(sections, container),
		ID:       "edit-container",
		Editor:   ed,
		Sections: sections,
	}
	for _, s := range sections {
		c.Hints = append(c.Hints, sectionHints[s])
	}
	c.Hints = append(c.Hints, "applying replaces the pods, as the workload's update strategy says")
	return c
}

// Object returns the change that edits the spec, labels and annotations of
// an object such as service/api (the generic edit) with editor.
func Object(ref string, ed editor.Editor) Change {
	return Change{
		Key:    strings.ReplaceAll(ref, "/", "-") + ".yaml",
		Name:   "the spec, labels and annotations of " + ref,
		ID:     "edit-object",
		Editor: ed,
		Hints: []string{
			"only spec, labels and annotations are shown; status and what tools manage are not",
			"dexter checks the YAML; the server dry run checks the rest (the schema, fields that cannot change)",
		},
	}
}

// Selection is the sections of "edit a container"; nil for the other edits.
func (c Change) Selection() any {
	if len(c.Sections) == 0 {
		return nil
	}
	return c.Sections
}

func (c Change) Feature() string {
	if c.ID != "" {
		return c.ID
	}
	return "edit"
}

func (c Change) name() string {
	if c.Name != "" {
		return c.Name
	}
	return c.Key
}

func (c Change) Title() string   { return "Edit " + c.name() }
func (c Change) Items() []string { return []string{"edit " + c.name()} }

// Apply writes the key to a file in the run folder, opens the editor, and
// validates the result for the key's kind. If it does not validate, it offers
// to reopen the editor on the same file, so no edit is lost.
func (c Change) Apply(ctx context.Context, env *pipeline.Env, orig string) (string, error) {
	p := env.P
	if c.Saved != nil {
		p.OK("using the edit you saved (%s)", summary(env, *c.Saved))
		return *c.Saved, nil
	}
	file := filepath.Join(env.Dir, EditFile(c.Key, env.Kind))
	start := orig
	if c.Draft != nil {
		start = *c.Draft
		p.Info("reopening the edit you saved")
	}
	if err := os.WriteFile(file, []byte(start), 0o600); err != nil {
		return "", err
	}
	open := c.Open
	if open == nil {
		open = func(_ context.Context, _, path string) error {
			return runEditor(c.Editor.Command(path, env.Kind))
		}
	}
	for _, h := range c.Hints {
		p.Info("%s", h)
	}
	for {
		p.Info("opening %s in %s: save and close the editor to continue", filepath.Base(file), ui.Bold.Render(c.Editor.Name))
		if err := open(ctx, c.Editor.Name, file); err != nil {
			return "", fmt.Errorf("editor %s: %w", c.Editor.Name, err)
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return "", err
		}
		edited := string(b)
		if edited == orig || (env.Same != nil && env.Same(edited, orig)) {
			return orig, nil
		}
		cleaned := env.Kind.Clean(edited)
		checks := env.Validate(ctx, file, cleaned)
		if content.AllOK(checks) {
			p.OK("edited: %s → %s", summary(env, orig), summary(env, cleaned))
			p.File("edited file", file)
			return cleaned, nil
		}
		for _, ch := range checks {
			if !ch.OK {
				p.Fail("%s", ch.Msg)
				if ch.Detail != "" {
					p.Indented(ch.Detail)
				}
			}
		}
		switch env.AskYesOrSave("Open the editor again to fix it") {
		case confirm.No:
			return "", fmt.Errorf("%s is not valid: %w", c.Key, pipeline.ErrAborted)
		case confirm.Save:
			p.Info("your edit is saved in %s: resuming the run reopens it", file)
			return "", fmt.Errorf("%s is not valid: %w", c.Key, pipeline.ErrSaved)
		}
	}
}

// summary describes text with the pipeline's summary, else its kind's.
func summary(env *pipeline.Env, text string) string {
	if env.Summary != nil {
		return env.Summary(text)
	}
	return env.Kind.Summary(text)
}

// Check has nothing to add: Apply already validated, and the pipeline
// validates again and shows the diff.
func (c Change) Check(env *pipeline.Env, orig, updated string) bool {
	env.P.Info("edited by hand: review the diff below")
	return true
}

func (c Change) Summarize(p *ui.Printer) {
	p.Info("your edit of %s (see the diff in step 5)", c.name())
}

// runEditor runs the editor attached to the terminal. Ctrl+C belongs to the
// editor while it runs, so it does not cancel dexter.
func runEditor(cmd *exec.Cmd) error {
	return interrupt.Paused(func() error {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		err := cmd.Run()
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("exited with status %d", exitErr.ExitCode())
		}
		return err
	})
}
