package workload

import (
	"strings"
	"testing"

	"github.com/felipeatsix/dexter/internal/content"
)

func TestParseQuantity(t *testing.T) {
	for in, want := range map[string]string{
		"250m":  "1/4",
		"1":     "1",
		"0.5":   "1/2",
		"1500m": "3/2",
		"1Ki":   "1024",
		"512Mi": "536870912",
		"1Gi":   "1073741824",
		"2G":    "2000000000",
		"1e3":   "1000",
		"100k":  "100000",
	} {
		q, err := ParseQuantity(in)
		if err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if q.RatString() != want {
			t.Fatalf("%s = %s, want %s", in, q.RatString(), want)
		}
	}
	for _, bad := range []string{"", "abc", "1.5.2", "10MB", "-1", "1 Gi", "m"} {
		if _, err := ParseQuantity(bad); err == nil {
			t.Fatalf("%q parsed", bad)
		}
	}
}

const deployment = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
  namespace: apps
  resourceVersion: "42"
  labels:
    app.kubernetes.io/managed-by: Helm
spec:
  replicas: 3
  template:
    spec:
      containers:
      - name: istio-proxy
        resources: {}
      - name: api
        resources:
          requests:
            cpu: 250m
            memory: 256Mi
          limits:
            cpu: "1"
            memory: 512Mi
          claims:
          - name: gpu
`

func TestParseAndText(t *testing.T) {
	obj, err := Parse([]byte(deployment))
	if err != nil {
		t.Fatal(err)
	}
	if obj.Ref() != "deployment/api" || strings.Join(obj.ContainerNames(), ",") != "istio-proxy,api" {
		t.Fatalf("ref %s containers %v", obj.Ref(), obj.ContainerNames())
	}
	if hints := obj.ManagedBy(); len(hints) != 1 || !strings.Contains(hints[0], "managed-by=Helm") {
		t.Fatalf("managed by %v", hints)
	}
	c, _ := obj.Container("api")
	want := "requests:\n  cpu: 250m\n  memory: 256Mi\nlimits:\n  cpu: \"1\"\n  memory: 512Mi\nclaims:\n  - name: gpu\n"
	if Render(c.Resources()) != want {
		t.Fatalf("text:\n%s", Render(c.Resources()))
	}
	empty, _ := obj.Container("istio-proxy")
	if Render(empty.Resources()) != "requests: {}\nlimits: {}\n" {
		t.Fatalf("empty text:\n%q", Render(empty.Resources()))
	}
	if _, err := Parse([]byte("kind: ConfigMap\n")); err == nil {
		t.Fatal("a ConfigMap parsed as a workload")
	}
}

func TestValidateResources(t *testing.T) {
	ok := ValidateResources("requests:\n  cpu: 500m\nlimits:\n  cpu: 1\n  memory: 1Gi\n")
	if !allOK(ok) || !strings.Contains(msgs(ok), "requests.memory is not set") {
		t.Fatalf("checks: %s", msgs(ok))
	}
	for text, want := range map[string]string{
		"requests:\n  cpu: 2\nlimits:\n  cpu: 1500m\n": "requests.cpu (2) is above limits.cpu (1500m)",
		"requests:\n  memory: lots\n":                  `"lots" is not a quantity`,
		"requests:\n  cpu:\n":                          "requests.cpu needs a quantity",
		"claims: gpu\n":                                "claims must be a list",
		"claims:\n  - request: x\n":                    "each claim needs a name",
		"claims:\n  - name: a\n  - name: a\n":          `claim "a" is listed twice`,
		"requests: 1\n":                                "requests must list resources",
		"- cpu\n":                                      "expected fields such as requests:",
	} {
		checks := ValidateResources(text)
		if allOK(checks) || !strings.Contains(msgs(checks), want) {
			t.Fatalf("%q: want a failure with %q, got %s", text, want, msgs(checks))
		}
	}
	if checks := ValidateResources(""); !allOK(checks) {
		t.Fatalf("an empty text unsets everything: %s", msgs(checks))
	}
	if checks := ValidateResources("requests: {}\nfuture:\n  x: 1\n"); !allOK(checks) || !strings.Contains(msgs(checks), `"future" is not a field dexter knows`) {
		t.Fatalf("an unknown field is a warning: %s", msgs(checks))
	}
}

func TestSameAndChanges(t *testing.T) {
	a := "requests:\n  cpu: 1000m\n  memory: 1Gi\nlimits: {}\n"
	b := "requests:\n  memory: 1024Mi\n  cpu: \"1\"\n"
	if !SameResources(a, b) {
		t.Fatal("1000m and 1, 1Gi and 1024Mi are the same")
	}
	if SameResources(a, "requests:\n  cpu: 1\n") {
		t.Fatal("a missing memory request is a change")
	}
	if !SameResources(a, a+"claims: []\n") || SameResources(a, a+"claims:\n  - name: gpu\n") {
		t.Fatal("an empty claims list is unset; a claim is a change")
	}
	got := strings.Join(ResourcesChanges("requests:\n  cpu: 250m\n  memory: 256Mi\nlimits:\n  cpu: \"1\"\n",
		"requests:\n  cpu: 0.25\n  memory: 512Mi\nlimits:\n  memory: 1Gi\n"), "\n")
	want := "~ requests.memory  256Mi → 512Mi\n− limits.cpu\n+ limits.memory  1Gi"
	if got != want {
		t.Fatalf("changes:\n%s\nwant:\n%s", got, want)
	}
	got = strings.Join(ResourcesChanges("claims:\n  - name: gpu\n", "claims:\n  - name: gpu\n  - name: fpga\n"), "\n")
	want = "~ claims  gpu → gpu, fpga"
	if got != want {
		t.Fatalf("changes:\n%s\nwant:\n%s", got, want)
	}
}

func allOK(checks []content.Check) bool {
	for _, c := range checks {
		if !c.OK {
			return false
		}
	}
	return true
}

func msgs(checks []content.Check) string {
	var s []string
	for _, c := range checks {
		s = append(s, c.Msg)
	}
	return strings.Join(s, "; ")
}
