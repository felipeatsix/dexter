package workload

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const deploymentWithEnv = `apiVersion: apps/v1
kind: Deployment
metadata:
  name: api
spec:
  template:
    spec:
      containers:
      - name: api
        image: registry.example:5000/shop/api:1.4.1
        env:
        - name: LOG_LEVEL
          value: info
        - name: DB_PASSWORD
          valueFrom:
            secretKeyRef:
              name: db
              key: password
        envFrom:
        - configMapRef:
            name: api-config
        resources:
          requests:
            cpu: 250m
`

func apiContainer(t *testing.T) Container {
	t.Helper()
	obj, err := Parse([]byte(deploymentWithEnv))
	if err != nil {
		t.Fatal(err)
	}
	c, _ := obj.Container("api")
	return c
}

func TestContainerText(t *testing.T) {
	c := apiContainer(t)
	got := c.Text([]string{"resources", "env", "image"})
	want := `image: registry.example:5000/shop/api:1.4.1
env:
  - name: LOG_LEVEL
    value: info
  - name: DB_PASSWORD
    valueFrom:
      secretKeyRef:
        key: password
        name: db
resources:
  requests:
    cpu: 250m
  limits: {}
`
	if got != want {
		t.Fatalf("text:\n%s\nwant:\n%s", got, want)
	}
	for s, hint := range map[string]string{"image": "registry.example:5000/shop/api:1.4.1", "env": "2 variables", "envFrom": "1 source", "resources": "requests cpu 250m · limits none"} {
		if c.Hint(s) != hint {
			t.Fatalf("hint %s = %q", s, c.Hint(s))
		}
	}
	if got := Summary(c.Text([]string{"image", "envFrom"})); got != "image registry.example:5000/shop/api:1.4.1 · envFrom 1 source" {
		t.Fatalf("summary %q", got)
	}
}

func TestContainerValidate(t *testing.T) {
	ok := "image: api:1.5\nenv:\n  - name: A\n    value: \"1\"\n"
	if checks := Validate(ok, []string{"image", "env"}); !allOK(checks) {
		t.Fatalf("checks: %s", msgs(checks))
	}
	for text, want := range map[string]string{
		"image: api:1.5\n":                                                                "env is missing: keep it (write env: [] to empty it)",
		"image: \"Not An Image\"\nenv: []\n":                                              "is not an image reference",
		"image: api\nenv:\n  - name: A\n    value: 1\n":                                   `A needs a string value: quote it`,
		"image: api\nenv:\n  - name: A\n  - name: A\n":                                    "A is set twice",
		"image: api\nenv:\n  - name: A\n    value: x\n    valueFrom: {}\n":                "has both value and valueFrom",
		"image: api\nenv:\n  - name: A\n    valueFrom:\n      secretKeyRef: {name: db}\n": "secretKeyRef needs name: and key:",
		"image: api\nenv: []\nports: []\n":                                                `"ports" cannot be edited here`,
		"image: api\nenv: []\nresources:\n  requests: {cpu: 2}\n  limits: {cpu: 1}\n":     "requests.cpu (2) is above limits.cpu (1)",
	} {
		if checks := Validate(text, []string{"image", "env"}); allOK(checks) || !strings.Contains(msgs(checks), want) {
			t.Fatalf("%q: want %q, got %s", text, want, msgs(checks))
		}
	}
	if checks := Validate("envFrom:\n  - configMapRef: {name: a}\n    secretRef: {name: b}\n", nil); !strings.Contains(msgs(checks), "one configMapRef: or secretRef:") {
		t.Fatalf("envFrom: %s", msgs(checks))
	}
	w := Warnings("image: api:1.4@sha256:"+strings.Repeat("a", 64)+"\n", "image: api:latest\n")
	if len(w) != 2 || !strings.Contains(msgs(w), "latest tag") || !strings.Contains(msgs(w), "pinned by digest") {
		t.Fatalf("warnings: %s", msgs(w))
	}
}

func TestContainerChanges(t *testing.T) {
	c := apiContainer(t)
	before := c.Text([]string{"image", "env", "envFrom"})
	after := strings.Replace(before, "api:1.4.1", "api:1.4.2", 1)
	after = strings.Replace(after, "value: info", "value: debug", 1)
	after = strings.Replace(after, "envFrom:\n  - configMapRef:\n      name: api-config\n", "envFrom:\n  - secretRef:\n      name: api-secrets\n", 1)
	after = strings.Replace(after, "env:\n", "env:\n  - name: FEATURE_X\n    value: \"on\"\n", 1)
	got := strings.Join(Changes(before, after), "\n")
	want := `~ image  registry.example:5000/shop/api:1.4.1 → registry.example:5000/shop/api:1.4.2
+ env FEATURE_X  "on"
~ env LOG_LEVEL  "info" → "debug"
− envFrom configMapRef api-config
+ envFrom secretRef api-secrets`
	if got != want {
		t.Fatalf("changes:\n%s\nwant:\n%s", got, want)
	}
	if !Same(before, before+"\n") || Same(before, after) {
		t.Fatal("Same")
	}
	refs := Refs(before)
	if len(refs) != 2 || refs[0] != (EnvRef{Kind: "configmap", Name: "api-config"}) || refs[1] != (EnvRef{Kind: "secret", Name: "db", Key: "password"}) {
		t.Fatalf("refs %+v", refs)
	}
}

func opsOf(t *testing.T, b []byte) []string {
	t.Helper()
	var ops []map[string]any
	if err := json.Unmarshal(b, &ops); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, op := range ops {
		out = append(out, op["op"].(string)+" "+op["path"].(string))
	}
	return out
}

func TestContainerPatch(t *testing.T) {
	c := apiContainer(t)
	before := c.Text([]string{"image", "env", "resources"})
	// Only the image changes: only the image is tested and set.
	after := strings.Replace(before, "api:1.4.1", "api:1.4.2", 1)
	b, err := Patch(c, after, true)
	if err != nil {
		t.Fatal(err)
	}
	p := "/spec/template/spec/containers/0"
	if got := strings.Join(opsOf(t, b), ","); got != "test "+p+"/name,test "+p+"/image,add "+p+"/image" {
		t.Fatalf("ops %s", got)
	}
	// env: [] removes every variable; the old list is tested first.
	after = strings.Replace(before, before[strings.Index(before, "env:"):strings.Index(before, "resources:")], "env: []\n", 1)
	b, _ = Patch(c, after, true)
	if got := strings.Join(opsOf(t, b), ","); got != "test "+p+"/name,test "+p+"/env,remove "+p+"/env" {
		t.Fatalf("ops %s", got)
	}
	// A section the container lacks is tested for being absent, an empty one
	// for the empty value stored.
	bare := Container{Name: "api", Raw: map[string]any{"name": "api", "resources": map[string]any{}}}
	b, err = Patch(bare, "env:\n  - name: A\n    value: b\nresources:\n  limits:\n    cpu: 1\n", true)
	if err != nil {
		t.Fatal(err)
	}
	var added []map[string]any
	_ = json.Unmarshal(b, &added)
	tested := map[any]any{}
	for _, op := range added {
		if op["op"] == "test" {
			tested[op["path"]] = op["value"]
		}
	}
	want := map[any]any{p + "/name": "api", p + "/env": nil, p + "/resources": map[string]any{}}
	if !reflect.DeepEqual(tested, want) {
		t.Fatalf("tested %v, want %v", tested, want)
	}
	// The rollback puts back only what changed, without tests.
	b, _ = RollbackPatch(c, before, after)
	if got := strings.Join(opsOf(t, b), ","); got != "test "+p+"/name,add "+p+"/env" {
		t.Fatalf("rollback ops %s", got)
	}
	// Nothing changed: only the name test.
	b, _ = Patch(c, before, true)
	if got := strings.Join(opsOf(t, b), ","); got != "test "+p+"/name" {
		t.Fatalf("no change: %s", got)
	}
}

func TestFromResourcesText(t *testing.T) {
	old := "requests:\n  cpu: 250m\nlimits: {}\n"
	got := FromResourcesText(old)
	if got != "resources:\n  requests:\n    cpu: 250m\n  limits: {}\n" || len(SectionsOf(got)) != 1 {
		t.Fatalf("%q", got)
	}
}
