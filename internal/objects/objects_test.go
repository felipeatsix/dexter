package objects

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const service = `apiVersion: v1
kind: Service
metadata:
  name: api
  namespace: apps
  resourceVersion: "77"
  uid: 1234
  creationTimestamp: "2026-12-01T00:00:00Z"
  managedFields:
  - manager: kubectl
  labels:
    app: api
  annotations:
    kubectl.kubernetes.io/last-applied-configuration: '{"big":"blob"}'
    team: core
spec:
  type: ClusterIP
  selector:
    app: api
  ports:
  - name: http
    port: 80
    targetPort: 8080
    protocol: TCP
status:
  loadBalancer: {}
`

func TestExtract(t *testing.T) {
	text, err := Extract([]byte(service))
	if err != nil {
		t.Fatal(err)
	}
	want := `metadata:
  labels:
    app: api
  annotations:
    team: core
spec:
  type: ClusterIP
  selector:
    app: api
  ports:
    - name: http
      port: 80
      targetPort: 8080
      protocol: TCP
`
	if text != want {
		t.Fatalf("extract:\n%s", text)
	}
	// Only hidden annotations: the map is shown empty, so new keys go in it.
	only := strings.Replace(service, "    team: core\n", "", 1)
	text, _ = Extract([]byte(only))
	if !strings.Contains(text, "annotations: {}") {
		t.Fatalf("extract:\n%s", text)
	}
}

func TestValidate(t *testing.T) {
	if p := Validate("metadata:\n  labels:\n    a: b\nspec:\n  type: ClusterIP\n"); len(p) != 0 {
		t.Fatalf("problems: %v", p)
	}
	for text, want := range map[string]string{
		"spec: 1\n":                                      "spec must be a mapping",
		"status: {}\nspec: {}\n":                         `"status" cannot be edited here`,
		"metadata:\n  name: x\nspec: {}\n":               "metadata.name cannot be edited here",
		"metadata:\n  labels:\n    on: true\nspec: {}\n": `label "on" needs a string value`,
		"metadata: {}\n":                                 "spec is missing",
		"spec: [\n":                                      "not valid YAML",
	} {
		if p := strings.Join(Validate(text), "; "); !strings.Contains(p, want) {
			t.Fatalf("%q: want %q, got %q", text, want, p)
		}
	}
}

func ops(t *testing.T, before, after string, guarded bool) string {
	t.Helper()
	b, err := Patch(before, after, guarded)
	if err != nil {
		t.Fatal(err)
	}
	var o []Op
	_ = json.Unmarshal(b, &o)
	var s []string
	for _, op := range o {
		v, _ := json.Marshal(op.Value)
		s = append(s, op.Op+" "+op.Path+" "+string(v))
	}
	return strings.Join(s, "\n")
}

func TestDiff(t *testing.T) {
	before, _ := Extract([]byte(service))

	// A changed scalar: tested, then replaced.
	after := strings.Replace(before, "type: ClusterIP", "type: LoadBalancer", 1)
	if got := ops(t, before, after, true); got != "test /spec/type \"ClusterIP\"\nreplace /spec/type \"LoadBalancer\"" {
		t.Fatalf("scalar:\n%s", got)
	}
	// A list item changed: the whole list is tested and replaced.
	after = strings.Replace(before, "port: 80", "port: 8080", 1)
	got := ops(t, before, after, true)
	if !strings.HasPrefix(got, "test /spec/ports [") || !strings.Contains(got, "\nreplace /spec/ports [") {
		t.Fatalf("list:\n%s", got)
	}
	// Keys with a slash are escaped; a new key is tested for being absent and added, a deleted one tested and removed.
	after = strings.Replace(before, "    team: core\n", "    app.kubernetes.io/part-of: shop\n", 1)
	got = ops(t, before, after, true)
	want := "test /metadata/annotations/app.kubernetes.io~1part-of null\nadd /metadata/annotations/app.kubernetes.io~1part-of \"shop\"\ntest /metadata/annotations/team \"core\"\nremove /metadata/annotations/team null"
	if got != want {
		t.Fatalf("annotations:\n%s\nwant:\n%s", got, want)
	}
	// Deleting annotations: removes the keys shown, never the map (hidden ones stay).
	after = strings.Replace(before, "  annotations:\n    team: core\n", "", 1)
	if got := ops(t, before, after, false); got != "remove /metadata/annotations/team null" {
		t.Fatalf("annotations deleted:\n%s", got)
	}
	// No metadata in the text: adding labels descends into metadata, never replaces it.
	bare := "spec:\n  type: ClusterIP\n"
	if got := ops(t, bare, "metadata:\n  labels:\n    a: b\n"+bare, true); got != "test /metadata/labels null\nadd /metadata/labels {\"a\":\"b\"}" {
		t.Fatalf("labels added:\n%s", got)
	}
	// The null of an absent path is written out: a test needs a value.
	b, _ := Patch(bare, "metadata:\n  labels:\n    a: b\n"+bare, true)
	if !strings.Contains(string(b), `"value": null`) {
		t.Fatalf("no null in the test of an absent path:\n%s", b)
	}
	// Unguarded (a rollback patch): no tests.
	if got := ops(t, bare, "metadata:\n  labels:\n    a: b\n"+bare, false); got != `add /metadata/labels {"a":"b"}` {
		t.Fatalf("labels added, unguarded:\n%s", got)
	}
	if got := ops(t, before, before, true); got != "" {
		t.Fatalf("no change:\n%s", got)
	}
}

func TestChanges(t *testing.T) {
	before, _ := Extract([]byte(service))
	after := strings.Replace(before, "type: ClusterIP", "type: LoadBalancer", 1)
	after = strings.Replace(after, "    team: core\n", "    team: core\n    owner: sre\n", 1)
	got := strings.Join(Changes(before, after), "\n")
	want := "+ metadata.annotations.owner  sre\n~ spec.type  ClusterIP → LoadBalancer"
	if got != want {
		t.Fatalf("changes:\n%s\nwant:\n%s", got, want)
	}
	if !Same(before, strings.Replace(before, "port: 80", "port: 80 # http", 1)) {
		t.Fatal("a comment is no change")
	}
}

func TestKinds(t *testing.T) {
	k, name, ok := KindOf("service/api")
	if !ok || name != "api" || k.KubectlRef(name) != "service/api" {
		t.Fatalf("%+v %q %v", k, name, ok)
	}
	if _, _, ok := KindOf("deployment/api"); ok {
		t.Fatal("deployments are not in the generic edit")
	}
}

func TestCronJob(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 5, 0, 0, time.UTC)
	next, err := NextRun("30 2 * * *", "Europe/Lisbon", now)
	if err != nil || next.Format("2006-01-02 15:04 MST") != "2026-12-17 02:30 WET" {
		t.Fatalf("next %v err %v", next, err)
	}
	if next, _ := NextRun("@hourly", "", now); next.Format("15:04") != "10:00" {
		t.Fatalf("hourly: %v", next)
	}
	for _, bad := range []string{"61 * * * *", "CRON_TZ=UTC 0 * * * *", "nope"} {
		if _, err := NextRun(bad, "", now); err == nil {
			t.Fatalf("%q parsed", bad)
		}
	}
	if p := ValidateKind("cronjob", "spec:\n  schedule: \"0 3 * * *\"\n  timeZone: Mars/Base\n"); len(p) != 1 || !strings.Contains(p[0], "Mars/Base") {
		t.Fatalf("problems: %v", p)
	}
	if p := ValidateKind("service", "spec:\n  schedule: nope\n"); p != nil {
		t.Fatalf("a Service has no schedule: %v", p)
	}
}
