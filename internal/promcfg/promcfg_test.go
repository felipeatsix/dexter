package promcfg

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func load(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/prometheus.yml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestJobNames(t *testing.T) {
	got, err := JobNames(load(t))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"prometheus", "dns-pub-node-exporter-old", "dns-tech-bind-exporter", "dns-pub-node-exporter", "kubernetes-pods"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestRemoveJobs(t *testing.T) {
	orig := load(t)
	remove := []string{"dns-tech-bind-exporter", "dns-pub-node-exporter"}
	out, err := RemoveJobs(orig, remove)
	if err != nil {
		t.Fatal(err)
	}
	names, _ := JobNames(out)
	want := []string{"prometheus", "dns-pub-node-exporter-old", "kubernetes-pods"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("jobs after removal = %v, want %v", names, want)
	}
	if n := TrailingWhitespaceLines(out); n != 0 {
		t.Fatalf("%d lines still have trailing whitespace", n)
	}
	if !strings.Contains(out, "# kubernetes pods") {
		t.Fatal("comment was lost")
	}
	if !strings.Contains(out, "scrape_configs:\n  - job_name: prometheus") {
		t.Fatalf("sequence indentation changed:\n%s", out)
	}

	v, err := Verify(orig, out, remove)
	if err != nil {
		t.Fatal(err)
	}
	if !v.OK() {
		t.Fatalf("verification failed: %+v", v)
	}
	if !reflect.DeepEqual(v.Removed, remove) {
		t.Fatalf("removed = %v", v.Removed)
	}
}

func TestRemoveJobsMissing(t *testing.T) {
	_, err := RemoveJobs(load(t), []string{"prometheus", "nope"})
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("expected error naming the missing job, got %v", err)
	}
}

func TestRemoveAllJobs(t *testing.T) {
	orig := load(t)
	all, _ := JobNames(orig)
	out, err := RemoveJobs(orig, all)
	if err != nil {
		t.Fatal(err)
	}
	v, err := Verify(orig, out, all)
	if err != nil {
		t.Fatal(err)
	}
	if !v.OK() || len(v.AfterJobs) != 0 {
		t.Fatalf("unexpected verification %+v\n%s", v, out)
	}
}

func TestVerifyCatchesUnexpectedChanges(t *testing.T) {
	orig := load(t)
	remove := []string{"dns-tech-bind-exporter"}
	out, err := RemoveJobs(orig, remove)
	if err != nil {
		t.Fatal(err)
	}

	tampered := strings.Replace(out, "localhost:9090", "localhost:9091", 1)
	tampered = strings.Replace(tampered, "scrape_interval: 30s", "scrape_interval: 60s", 1)
	v, err := Verify(orig, tampered, remove)
	if err != nil {
		t.Fatal(err)
	}
	if v.OK() {
		t.Fatal("tampered config passed verification")
	}
	if !reflect.DeepEqual(v.ChangedJobs, []string{"prometheus"}) || !reflect.DeepEqual(v.ChangedKeys, []string{"global"}) {
		t.Fatalf("changed jobs %v, keys %v", v.ChangedJobs, v.ChangedKeys)
	}

	// An extra job removed that was not requested.
	v, err = Verify(orig, out, nil)
	if err != nil {
		t.Fatal(err)
	}
	if v.JobsOK() || !reflect.DeepEqual(v.Unrequested, remove) {
		t.Fatalf("unrequested removal not flagged: %+v", v)
	}
}

func TestHasScrapeConfigs(t *testing.T) {
	if !HasScrapeConfigs(load(t)) {
		t.Fatal("expected true for a Prometheus config")
	}
	for _, s := range []string{"", "groups: []\n", "a: [", "- 1\n"} {
		if HasScrapeConfigs(s) {
			t.Fatalf("expected false for %q", s)
		}
	}
}

func TestCleanWhitespace(t *testing.T) {
	got := CleanWhitespace("a: 1  \nb:\t\n  - c \r\n\n\n")
	if got != "a: 1\nb:\n  - c\n" {
		t.Fatalf("got %q", got)
	}
}
