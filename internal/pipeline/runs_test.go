package pipeline

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestListRunsReadsRunJSON(t *testing.T) {
	base := t.TempDir()
	mkdir := func(name string) string {
		dir := filepath.Join(base, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	write := func(dir, name, data string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	dir := mkdir("15-12-2026_18-00-00")
	meta, err := json.Marshal(RunMeta{
		Version: 1, Feature: "remove-jobs", Context: "production", Namespace: "compute",
		ConfigMap: "prometheus-config", Key: "prometheus.yml", Items: []string{"remove job a", "remove job b"},
		Status: StatusApplied, BeforeFile: "before.prometheus.yml", AfterFile: "after.prometheus.yml",
	})
	if err != nil {
		t.Fatal(err)
	}
	write(dir, MetaFile, string(meta))
	write(dir, "rollback-patch.json", `{"data":{"prometheus.yml":"x"}}`)
	write(dir, "after.prometheus.yml", "y")
	// A run folder with summary.txt but no run.json: skipped.
	write(mkdir("15-12-2026_17-00-00"), "summary.txt", "context: production\n")
	// Not a run folder: skipped.
	mkdir("notes")

	runs, err := ListRuns(base)
	if err != nil || len(runs) != 1 {
		t.Fatalf("runs %+v err %v", runs, err)
	}
	r := runs[0]
	if r.Context != "production" || r.Namespace != "compute" || r.ConfigMap != "prometheus-config" || r.Key != "prometheus.yml" || len(r.Items) != 2 || !r.Restorable() {
		t.Fatalf("parsed %+v", r)
	}
	if r.Started.IsZero() {
		t.Fatal("Started was not taken from the folder name")
	}
	if c, err := RollbackContent(r); err != nil || c != "x" {
		t.Fatalf("rollback content %q %v", c, err)
	}
	if c, err := AppliedContent(r); err != nil || c != "y" {
		t.Fatalf("applied content %q %v", c, err)
	}
}

func TestMarkAbortedOnlyPending(t *testing.T) {
	dir := t.TempDir()
	m := RunMeta{Version: 1, Feature: "edit", Key: "a", Status: StatusPending, Dir: dir}
	if err := writeRun(m); err != nil {
		t.Fatal(err)
	}
	if err := MarkAborted(m); err != nil {
		t.Fatal(err)
	}
	got, err := ReadRun(dir)
	if err != nil || got.Status != StatusAborted {
		t.Fatalf("status %q, %v", got.Status, err)
	}
	// An applied run must stay restorable.
	m.Status = StatusApplied
	if err := MarkAborted(m); err == nil || !strings.Contains(err.Error(), "only a pending run") {
		t.Fatalf("aborting an applied run: %v", err)
	}
}

func TestAppliedContentWithoutAfterFile(t *testing.T) {
	if _, err := AppliedContent(RunMeta{Dir: t.TempDir()}); !os.IsNotExist(err) {
		t.Fatalf("want not exist, got %v", err)
	}
}
