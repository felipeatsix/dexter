package editkey

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/felipeatsix/dexter/internal/content"
	"github.com/felipeatsix/dexter/internal/editor"
)

func TestRunEditorWithArguments(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "edit.app.yaml")
	os.WriteFile(file, []byte("a: 1\n"), 0o600)
	// Like "code --wait": a command with its own arguments, the file last.
	script := filepath.Join(dir, "fake editor.sh") // a space in the path, too
	os.WriteFile(script, []byte("#!/bin/sh\n[ \"$1\" = --wait ] || exit 3\nprintf 'a: 2\\n' > \"$2\"\n"), 0o700)

	if err := runEditor(editor.Custom("'"+script+"' --wait").Command(file, content.YAML)); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(file); string(b) != "a: 2\n" {
		t.Fatalf("file = %q", b)
	}
}

func TestRunEditorFailure(t *testing.T) {
	err := runEditor(editor.Custom("false").Command(filepath.Join(t.TempDir(), "x"), content.Text))
	if err == nil || !strings.Contains(err.Error(), "exited with status 1") {
		t.Fatalf("got %v", err)
	}
}

func TestEditFile(t *testing.T) {
	for _, c := range []struct {
		key  string
		kind content.Kind
		want string
	}{
		{"config", content.YAML, "edit.config.yaml"},
		{"settings.yml", content.YAML, "edit.settings.yml"},
		{"prometheus.yml", content.Prometheus, "edit.prometheus.yml"},
		{"flags", content.JSON, "edit.flags.json"},
		{"app.json", content.JSON, "edit.app.json"},
		{"motd", content.Text, "edit.motd"},
	} {
		if got := EditFile(c.key, c.kind); got != c.want {
			t.Fatalf("%s: %s, want %s", c.key, got, c.want)
		}
	}
}
