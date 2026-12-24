package content

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDetect(t *testing.T) {
	prom, err := os.ReadFile("../promcfg/testdata/prometheus.yml")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		key, text string
		want      Kind
	}{
		{"prometheus.yml", string(prom), Prometheus},
		{"anything", string(prom), Prometheus},
		{"settings.json", `{"a": 1}`, JSON},
		{"settings.json", `not json at all`, JSON}, // the key says JSON; validation will complain
		{"config", `{"a": [1, 2]}`, JSON},
		{"values.yaml", "a: 1\n", YAML},
		{"app.properties", "a: 1\nb: 2\n", YAML},
		{"list", "- a\n- b\n", YAML},
		{"nginx.conf", "server {\n  listen 80;\n}\n", Text},
		{"app.ini", "[main]\nkey=value\n", Text},
		{"motd", "hello there", Text},
	}
	for _, c := range cases {
		if got := Detect(c.key, c.text); got != c.want {
			t.Errorf("Detect(%q, %q) = %v, want %v", c.key, c.text, got, c.want)
		}
	}
}

func TestValidate(t *testing.T) {
	ctx := context.Background()
	file := filepath.Join(t.TempDir(), "f")
	cases := []struct {
		kind Kind
		text string
		ok   bool
		msg  string
	}{
		{YAML, "a: 1\nb: [1, 2]\n", true, "valid YAML"},
		{YAML, "a: 1\na: 2\n", false, "already defined"},
		{YAML, "a: [1, 2\n", false, "not valid YAML"},
		{YAML, "a: 1\n---\nb: : x\n", false, "not valid YAML"},
		{JSON, "{\"a\": 1}", true, "valid JSON"},
		{JSON, "{\n  \"a\": 1,\n}", false, "line 3"},
		{Text, "anything  \n", true, "plain text"},
		{Prometheus, "scrape_configs: [", false, "not a valid Prometheus config"},
	}
	for _, c := range cases {
		checks := c.kind.Validate(ctx, "-", file, c.text)
		var msgs []string
		for _, ch := range checks {
			msgs = append(msgs, ch.Msg)
		}
		all := strings.Join(msgs, " | ")
		if AllOK(checks) != c.ok || !strings.Contains(all, c.msg) {
			t.Errorf("%v %q: ok=%v %q", c.kind, c.text, AllOK(checks), all)
		}
	}
}

func TestCleanKeepsPlainText(t *testing.T) {
	if got := Text.Clean("a  \n"); got != "a  \n" {
		t.Fatalf("plain text changed: %q", got)
	}
	if got := YAML.Clean("a: 1  \n"); got != "a: 1\n" {
		t.Fatalf("yaml not cleaned: %q", got)
	}
}
