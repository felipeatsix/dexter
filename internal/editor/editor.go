// Package editor is the editor dexter opens files in: micro, vim, vi or VS
// Code. dexter does not read $VISUAL or $EDITOR: it gives every user the same
// editing experience, passing micro and vim its own settings for what the
// file holds (YAML or JSON: highlighting, 2-space indentation, spaces for
// tabs). The editor is picked on the home screen and remembered in dexter's
// settings file.
package editor

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/felipeatsix/dexter/internal/content"
)

// Editor is an editor dexter can open a file in.
type Editor struct {
	// ID is stored in the settings file: micro, vim, vi or vscode; "" for a
	// custom command (tests).
	ID string
	// Name is shown: micro, vim, vi, VS Code.
	Name string
	// Bin is the program, looked up in PATH.
	Bin string
	// pre are arguments before the file, such as --wait.
	pre []string
	// tuned: dexter passes its settings for the file's kind.
	tuned bool
	// custom runs Bin through sh, as a command line (tests).
	custom bool
}

// Known are the editors dexter offers, in the order it picks a default:
// micro, vim, vi. VS Code is never a default: it is picked.
var Known = []Editor{
	{ID: "micro", Name: "micro", Bin: "micro", tuned: true},
	{ID: "vim", Name: "vim", Bin: "vim", tuned: true},
	{ID: "vi", Name: "vi", Bin: "vi"},
	{ID: "vscode", Name: "VS Code", Bin: "code", pre: []string{"--wait"}},
}

// defaults is the order dexter picks an editor in, without a choice.
var defaults = []string{"micro", "vim", "vi"}

// ByID returns a known editor.
func ByID(id string) (Editor, bool) {
	for _, e := range Known {
		if e.ID == id {
			return e, true
		}
	}
	return Editor{}, false
}

// Custom is an editor run as a shell command line, such as a test script.
func Custom(cmd string) Editor { return Editor{Name: cmd, Bin: cmd, custom: true} }

// Installed reports whether the editor's program is in PATH.
func (e Editor) Installed() bool {
	if e.custom {
		return true
	}
	_, err := exec.LookPath(e.Bin)
	return err == nil
}

// Default is the first installed of micro, vim and vi; vi if none is.
func Default() Editor {
	for _, id := range defaults {
		if e, _ := ByID(id); e.Installed() {
			return e
		}
	}
	e, _ := ByID("vi")
	return e
}

// Resolve is the editor chosen (an ID from the settings file) if it is
// installed, else Default.
func Resolve(id string) Editor {
	if e, ok := ByID(id); ok && e.Installed() {
		return e
	}
	return Default()
}

// Extension is the file extension that tells an editor what a file holds:
// .yaml or .json, "" for plain text.
func Extension(k content.Kind) string {
	switch k {
	case content.YAML, content.Prometheus:
		return ".yaml"
	case content.JSON:
		return ".json"
	}
	return ""
}

// settings are dexter's settings for micro and vim, by what the file holds.
func (e Editor) settings(k content.Kind) []string {
	filetype := strings.TrimPrefix(Extension(k), ".")
	if !e.tuned || filetype == "" {
		return nil // plain text: the editor's own settings, tabs kept
	}
	switch e.ID {
	case "micro":
		return []string{"-filetype", filetype, "-tabsize", "2", "-tabstospaces", "true"}
	case "vim":
		return []string{"-c", "syntax on", "-c", "setlocal filetype=" + filetype + " tabstop=2 shiftwidth=2 softtabstop=2 expandtab"}
	}
	return nil
}

// Command returns the command that opens path, which holds a k, in the
// editor.
func (e Editor) Command(path string, k content.Kind) *exec.Cmd {
	if e.custom {
		// Through sh, so that a command line with arguments works.
		return exec.Command("sh", "-c", e.Bin+` "$1"`, "dexter-editor", path)
	}
	args := append(append(append([]string{}, e.pre...), e.settings(k)...), path)
	return exec.Command(e.Bin, args...)
}

// SettingsPath is dexter's settings file, in the user's config folder
// (~/Library/Application Support/dexter on macOS, ~/.config/dexter on Linux).
func SettingsPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "dexter", "settings.json"), nil
}

type settingsFile struct {
	Editor string `json:"editor,omitempty"`
}

// LoadChoice reads the editor chosen on the home screen; "" if none was, or
// the file cannot be read.
func LoadChoice(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var s settingsFile
	_ = json.Unmarshal(b, &s)
	return s.Editor
}

// SaveChoice remembers the editor chosen on the home screen.
func SaveChoice(path, id string) error {
	if path == "" {
		return errors.New("no settings file")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(settingsFile{Editor: id}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(b, '\n'), 0o600)
}
