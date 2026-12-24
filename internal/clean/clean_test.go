package clean

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/felipeatsix/dexter/internal/pipeline"
)

// setup makes a base folder with an applied, a pending and an aborted run, a
// stray folder, a loose file and a symlink to a folder outside.
func setup(t *testing.T) (base, outside string) {
	t.Helper()
	base = filepath.Join(t.TempDir(), "dexter")
	run := func(name string, status pipeline.Status) {
		dir := filepath.Join(base, name)
		os.MkdirAll(dir, 0o700)
		b, _ := json.Marshal(pipeline.RunMeta{Version: 1, Feature: "remove-jobs", Context: "production", Namespace: "compute", ConfigMap: "prometheus-config", Key: "prometheus.yml", Items: []string{"remove job a"}, Status: status})
		os.WriteFile(filepath.Join(dir, "run.json"), b, 0o600)
		os.WriteFile(filepath.Join(dir, "cm-backup.yaml"), bytes.Repeat([]byte("x"), 2048), 0o600)
	}
	run("16-12-2026_09-00-00", pipeline.StatusApplied)
	run("16-12-2026_10-00-00", pipeline.StatusPending)
	run("16-12-2026_11-00-00", pipeline.StatusAborted)
	os.MkdirAll(filepath.Join(base, "notes", "deeper"), 0o700)
	os.WriteFile(filepath.Join(base, "README.txt"), []byte("keep me"), 0o600)
	outside = filepath.Join(t.TempDir(), "outside")
	os.MkdirAll(outside, 0o700)
	os.WriteFile(filepath.Join(outside, "precious"), []byte("x"), 0o600)
	os.Symlink(outside, filepath.Join(base, "link"))
	return base, outside
}

func names(t *testing.T, dir string) string {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	return strings.Join(left, ",")
}

func TestCleanDeletesOnlyAbortedRuns(t *testing.T) {
	base, _ := setup(t)
	out := &bytes.Buffer{}
	if err := Run(base, out); err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	if got := names(t, base); got != "16-12-2026_09-00-00,16-12-2026_10-00-00,README.txt,link,notes" {
		t.Fatalf("left: %s", got)
	}
	text := out.String()
	for _, s := range []string{
		"deleted 16-12-2026_11-00-00  production  compute/prometheus-config",
		"remove job a · aborted",
		"deleted 1 aborted run(s)",
		"1 pending run(s) kept",
		"1 applied run(s) kept",
		"`dexter clean --all` deletes every folder",
	} {
		if !strings.Contains(text, s) {
			t.Errorf("output lacks %q", s)
		}
	}
	if strings.Contains(text, "[yes/NO]") {
		t.Error("plain clean must not ask")
	}
	if t.Failed() {
		t.Log(text)
	}
	// A second clean has nothing to do.
	out.Reset()
	if err := Run(base, out); err != nil || !strings.Contains(out.String(), "no aborted runs under "+base+": nothing to clean") {
		t.Fatalf("second clean: %v\n%s", err, out)
	}
}

func TestCleanAllDeletesFoldersOnYes(t *testing.T) {
	base, outside := setup(t)
	out := &bytes.Buffer{}
	if err := RunAll(context.Background(), base, strings.NewReader("YES\n"), out); err != nil {
		t.Fatalf("Run: %v\n%s", err, out)
	}
	if got := names(t, base); got != "README.txt,link" {
		t.Fatalf("left: %s", got)
	}
	if _, err := os.Stat(filepath.Join(outside, "precious")); err != nil {
		t.Fatal("followed a symlink out of the base folder")
	}
	text := out.String()
	for _, s := range []string{
		"4 folder(s) under " + base + " will be deleted",
		"production  compute/prometheus-config",
		"remove job a · applied",
		"remove job a · pending",
		"remove job a · aborted",
		"not a dexter run",
		"1 of them are applied runs",
		"1 of them are pending runs",
		"2 other entr(ies)",
		"Delete these 4 folder(s) [yes/NO]?",
		"cleaned " + base,
	} {
		if !strings.Contains(text, s) {
			t.Errorf("output lacks %q", s)
		}
	}
	if t.Failed() {
		t.Log(text)
	}
}

func TestCleanNeedsExactYes(t *testing.T) {
	for _, answer := range []string{"", "\n", "y\n", "no\n", " yes\n", "yes \n"} {
		base, _ := setup(t)
		err := RunAll(context.Background(), base, strings.NewReader(answer), &bytes.Buffer{})
		if !errors.Is(err, ErrAborted) {
			t.Fatalf("answer %q: got %v", answer, err)
		}
		if entries, _ := os.ReadDir(base); len(entries) != 6 {
			t.Fatalf("answer %q deleted something: %d entries left", answer, len(entries))
		}
	}
}

func TestCleanCtrlCCancels(t *testing.T) {
	base, _ := setup(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, w, _ := os.Pipe() // stdin that never answers
	defer w.Close()
	if err := RunAll(ctx, base, r, &bytes.Buffer{}); !errors.Is(err, ErrAborted) {
		t.Fatalf("got %v", err)
	}
	if entries, _ := os.ReadDir(base); len(entries) != 6 {
		t.Fatal("deleted after Ctrl+C")
	}
}

func TestNothingToClean(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "nope")
	out := &bytes.Buffer{}
	if err := RunAll(context.Background(), missing, strings.NewReader(""), out); err != nil || !strings.Contains(out.String(), "nothing to clean") {
		t.Fatalf("missing dir: %v %s", err, out)
	}
	out.Reset()
	if err := Run(missing, out); err != nil || !strings.Contains(out.String(), "no aborted runs") {
		t.Fatalf("missing dir, plain clean: %v %s", err, out)
	}
	empty := t.TempDir()
	os.WriteFile(filepath.Join(empty, "file"), nil, 0o600)
	out.Reset()
	if err := RunAll(context.Background(), empty, strings.NewReader("yes\n"), out); err != nil || !strings.Contains(out.String(), "no folders") {
		t.Fatalf("empty dir: %v %s", err, out)
	}
}

func TestRefusesHomeAndRoot(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.MkdirAll(filepath.Join(home, "Documents"), 0o700)
	for _, dir := range []string{home, home + "/", "/"} {
		err := RunAll(context.Background(), dir, strings.NewReader("yes\n"), &bytes.Buffer{})
		if err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Fatalf("%s: got %v", dir, err)
		}
		if err := Run(dir, &bytes.Buffer{}); err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Fatalf("%s, plain clean: got %v", dir, err)
		}
	}
	if _, err := os.Stat(filepath.Join(home, "Documents")); err != nil {
		t.Fatal("home folder was touched")
	}
}
