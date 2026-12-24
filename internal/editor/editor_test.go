package editor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/felipeatsix/dexter/internal/content"
)

// onPath makes only the given programs installed.
func onPath(t *testing.T, bins ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, b := range bins {
		if err := os.WriteFile(filepath.Join(dir, b), []byte("#!/bin/sh\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

func args(e Editor, k content.Kind) string {
	return strings.Join(e.Command("/run/edit.x", k).Args, " ")
}

func TestCommands(t *testing.T) {
	micro, _ := ByID("micro")
	vim, _ := ByID("vim")
	vi, _ := ByID("vi")
	code, _ := ByID("vscode")
	for _, c := range []struct {
		e    Editor
		k    content.Kind
		want string
	}{
		{micro, content.YAML, "micro -filetype yaml -tabsize 2 -tabstospaces true /run/edit.x"},
		{micro, content.Prometheus, "micro -filetype yaml -tabsize 2 -tabstospaces true /run/edit.x"},
		{micro, content.JSON, "micro -filetype json -tabsize 2 -tabstospaces true /run/edit.x"},
		{micro, content.Text, "micro /run/edit.x"},
		{vim, content.YAML, "vim -c syntax on -c setlocal filetype=yaml tabstop=2 shiftwidth=2 softtabstop=2 expandtab /run/edit.x"},
		{vim, content.Text, "vim /run/edit.x"},
		{vi, content.YAML, "vi /run/edit.x"},
		{code, content.YAML, "code --wait /run/edit.x"},
	} {
		if got := args(c.e, c.k); got != c.want {
			t.Fatalf("%s %v:\n%s\nwant\n%s", c.e.Name, c.k, got, c.want)
		}
	}
}

func TestDefaultAndResolve(t *testing.T) {
	onPath(t, "vim", "vi", "code")
	if d := Default(); d.ID != "vim" {
		t.Fatalf("default %s, want vim (micro missing)", d.ID)
	}
	if r := Resolve("vscode"); r.ID != "vscode" {
		t.Fatalf("resolve vscode: %s", r.ID)
	}
	if r := Resolve("micro"); r.ID != "vim" {
		t.Fatalf("a chosen editor no longer installed falls back: %s", r.ID)
	}
	onPath(t, "micro", "vim")
	if d := Default(); d.ID != "micro" {
		t.Fatalf("default %s, want micro", d.ID)
	}
	onPath(t)
	if d := Default(); d.ID != "vi" {
		t.Fatalf("nothing installed: %s", d.ID)
	}
}

func TestChoiceIsRemembered(t *testing.T) {
	path := filepath.Join(t.TempDir(), "dexter", "settings.json")
	if LoadChoice(path) != "" {
		t.Fatal("no file: no choice")
	}
	if err := SaveChoice(path, "vscode"); err != nil {
		t.Fatal(err)
	}
	if got := LoadChoice(path); got != "vscode" {
		t.Fatalf("loaded %q", got)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}
