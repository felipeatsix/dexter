package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/bubbles/cursor"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/felipeatsix/dexter/internal/editor"
	"github.com/felipeatsix/dexter/internal/pipeline"
)

func TestPickEditor(t *testing.T) {
	// vim and VS Code installed; micro and vi not.
	bin := t.TempDir()
	for _, b := range []string{"vim", "code"} {
		os.WriteFile(filepath.Join(bin, b), []byte("#!/bin/sh\n"), 0o700)
	}
	t.Setenv("PATH", bin)
	m, _ := testModel(t)
	m.settingsPath = filepath.Join(t.TempDir(), "settings.json")
	m.editor = editor.Default()
	m.refreshInstalled()
	send(t, m, tea.WindowSizeMsg{Width: 140, Height: 40})

	view := m.View()
	for _, s := range []string{"dexter's editors", "micro    uninstalled", "vim      in use", "vi       uninstalled", "VS Code  installed", "e pick editor"} {
		if !strings.Contains(view, s) {
			t.Fatalf("home screen lacks %q:\n%s", s, view)
		}
	}
	if m.editor.ID != "vim" {
		t.Fatalf("default editor %s", m.editor.ID)
	}

	send(t, m, keys("e")...)
	if m.phase != phaseEditors {
		t.Fatalf("phase %v", m.phase)
	}
	for _, s := range []string{"uninstalled · fallback", "until you pick one, dexter uses micro, else vim, else vi"} {
		if !strings.Contains(m.View(), s) {
			t.Fatalf("editor list lacks %q:\n%s", s, m.View())
		}
	}
	m.edPicker.filter.Cursor.SetMode(cursor.CursorStatic)
	// micro is not installed: refused.
	send(t, m, keys("/micro")...)
	send(t, m, enter)
	if m.phase != phaseEditors || !strings.Contains(m.err, "micro is uninstalled") {
		t.Fatalf("phase %v err %q", m.phase, m.err)
	}
	send(t, m, esc, esc)
	send(t, m, keys("e")...)
	m.edPicker.filter.Cursor.SetMode(cursor.CursorStatic)
	send(t, m, keys("/VS")...)
	send(t, m, enter)
	if m.phase != phaseMenu || m.editor.ID != "vscode" || !strings.Contains(m.View(), "files open in VS Code from now on") {
		t.Fatalf("phase %v editor %s:\n%s", m.phase, m.editor.ID, m.View())
	}
	if got := editor.LoadChoice(m.settingsPath); got != "vscode" {
		t.Fatalf("remembered %q", got)
	}
}

func TestRunsPanel(t *testing.T) {
	m, _ := testModel(t)
	mk := func(name string, status pipeline.Status, rollback bool) {
		dir := filepath.Join(m.baseDir, name)
		os.MkdirAll(dir, 0o700)
		b, _ := json.Marshal(pipeline.RunMeta{Version: 1, Feature: "edit", Status: status})
		os.WriteFile(filepath.Join(dir, "run.json"), b, 0o600)
		if rollback {
			os.WriteFile(filepath.Join(dir, "rollback-patch.json"), []byte("{}"), 0o600)
		}
	}
	mk("16-12-2026_09-00-00", pipeline.StatusPending, false)
	mk("16-12-2026_10-00-00", pipeline.StatusPending, false)
	mk("16-12-2026_11-00-00", pipeline.StatusApplied, true)
	mk("16-12-2026_12-00-00", pipeline.StatusAborted, false)
	m.countRuns()
	send(t, m, tea.WindowSizeMsg{Width: 160, Height: 40})
	view := m.View()
	for _, s := range []string{"dexter's runs", "pending    2", "roll back  1"} {
		if !strings.Contains(view, s) {
			t.Fatalf("home screen lacks %q:\n%s", s, view)
		}
	}
}
