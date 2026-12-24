package promcfg

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func loadTargets(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/targets.yml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTargetsWithHints(t *testing.T) {
	got, err := Targets(loadTargets(t))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, ti := range got {
		lines = append(lines, ti.String()+" "+strings.Join(ti.Labels, ","))
	}
	want := []string{
		"dns-node-exporter › 198.51.100.40:9100 hostname=site-a-soa01",
		"dns-node-exporter › 198.51.100.41:9100 hostname=site-a-dns01",
		"dns-node-exporter › 192.0.2.41:9100 hostname=site-b-dns01",
		"dns-bind-exporter › 198.51.100.40:9119 hostname=site-a-soa01",
		"pods › 10.0.0.1:8080 hostname=static-pod",
	}
	if !reflect.DeepEqual(lines, want) {
		t.Fatalf("got\n%s", strings.Join(lines, "\n"))
	}
}

func TestTargetsSkipCatchAllRules(t *testing.T) {
	cfg := `scrape_configs:
  - job_name: probe
    static_configs:
      - targets: ["https://example.com/alive"]
    relabel_configs:
      - source_labels: [__address__]
        regex: .*
        target_label: function
        replacement: runtime
      - source_labels: [__address__]
        regex: (.+)
        target_label: team
        replacement: core
      - source_labels: [__address__]
        target_label: env
        replacement: staging
      - source_labels: [__address__]
        regex: https://example\.com/alive
        target_label: hostname
        replacement: example
`
	got, err := Targets(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !reflect.DeepEqual(got[0].Labels, []string{"hostname=example"}) {
		t.Fatalf("got %+v, want only hostname=example", got)
	}
}

func TestRemoveTargetsRemovesHostRulesOnly(t *testing.T) {
	orig := loadTargets(t)
	sel := []JobTarget{{"dns-node-exporter", "198.51.100.41:9100"}, {"dns-node-exporter", "192.0.2.41:9100"}}
	out, rep, err := RemoveTargets(orig, sel)
	if err != nil {
		t.Fatal(err)
	}
	fp, _ := Fingerprint(out)
	if !reflect.DeepEqual(fp["dns-node-exporter"], []string{"198.51.100.40:9100"}) {
		t.Fatalf("targets left: %v", fp["dns-node-exporter"])
	}
	// The escaped regex (198\.51\.100\.41) is recognised as host-specific too.
	if len(rep.RemovedRules) != 2 || !strings.Contains(rep.RemovedRules[0].Desc, "site-a-dns01") || !strings.Contains(rep.RemovedRules[1].Desc, "site-b-dns01") {
		t.Fatalf("removed rules: %+v", rep.RemovedRules)
	}
	// The emptied second entry goes, with its labels; .* and the remaining
	// host's rule stay.
	if rep.RemovedEntries != 1 || strings.Contains(out, "site: b") {
		t.Fatalf("entries removed %d:\n%s", rep.RemovedEntries, out)
	}
	for _, keep := range []string{"replacement: compute", "replacement: site-a-soa01"} {
		if !strings.Contains(out, keep) {
			t.Fatalf("lost %q:\n%s", keep, out)
		}
	}
	v, err := VerifyTargets(orig, out, sel)
	if err != nil {
		t.Fatal(err)
	}
	if !v.OK() || v.TargetsBefore != 5 || v.TargetsAfter != 3 {
		t.Fatalf("verification: %+v", v)
	}
}

func TestRemoveLastTargetOfJob(t *testing.T) {
	orig := loadTargets(t)
	sel := []JobTarget{{"dns-bind-exporter", "198.51.100.40:9119"}}
	out, rep, err := RemoveTargets(orig, sel)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rep.EmptyJobs, []string{"dns-bind-exporter"}) || len(rep.RemovedRules) != 1 {
		t.Fatalf("report: %+v", rep)
	}
	if v, _ := VerifyTargets(orig, out, sel); !v.OK() {
		t.Fatalf("verification: %+v", v)
	}
}

func TestServiceDiscoveryJobKeepsRules(t *testing.T) {
	orig := loadTargets(t)
	sel := []JobTarget{{"pods", "10.0.0.1:8080"}}
	out, rep, err := RemoveTargets(orig, sel)
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.RemovedRules) != 0 || !reflect.DeepEqual(rep.SDJobs, []string{"pods"}) || len(rep.EmptyJobs) != 0 {
		t.Fatalf("report: %+v", rep)
	}
	if !strings.Contains(out, "static-pod") {
		t.Fatal("rule of a service-discovery job was removed")
	}
	if v, _ := VerifyTargets(orig, out, sel); !v.OK() {
		t.Fatalf("verification: %+v", v)
	}
}

func TestRemoveTargetsMissing(t *testing.T) {
	_, _, err := RemoveTargets(loadTargets(t), []JobTarget{{"dns-bind-exporter", "1.2.3.4:1"}})
	if err == nil || !strings.Contains(err.Error(), "1.2.3.4:1") {
		t.Fatalf("got %v", err)
	}
}

func TestVerifyTargetsCatchesTampering(t *testing.T) {
	orig := loadTargets(t)
	sel := []JobTarget{{"dns-node-exporter", "198.51.100.41:9100"}}
	out, _, err := RemoveTargets(orig, sel)
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"other job changed":  strings.Replace(out, "198.51.100.40:9119\n", "198.51.100.40:9120\n", 1),
		"kept rule changed":  strings.Replace(out, "replacement: compute", "replacement: storage", 1),
		"kept target gone":   strings.Replace(out, "          - 198.51.100.40:9100\n", "", 1),
		"job setting change": strings.Replace(out, "scrape_interval: 15s", "scrape_interval: 20s", 1),
		"global changed":     strings.Replace(out, "scrape_interval: 30s", "scrape_interval: 60s", 1),
		"generic rule gone":  strings.Replace(out, "        target_label: function\n        regex: .*\n", "        target_label: function\n        regex: nope\n", 1),
	}
	for name, tampered := range cases {
		if tampered == out {
			t.Fatalf("%s: tampering did not apply", name)
		}
		v, err := VerifyTargets(orig, tampered, sel)
		if err != nil {
			t.Fatal(err)
		}
		if v.OK() {
			t.Errorf("%s: passed verification", name)
		}
	}
}

func TestFingerprintDiff(t *testing.T) {
	a := map[string][]string{"x": {"1", "2"}, "gone": nil}
	b := map[string][]string{"x": {"2", "3"}, "new": {"9"}}
	got := strings.Join(FingerprintDiff(a, b), "\n")
	want := "- job gone\n+ job new\n+ x › 3\n- x › 1"
	if got != want {
		t.Fatalf("got\n%s", got)
	}
}
