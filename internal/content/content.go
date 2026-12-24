// Package content decides what a ConfigMap data key holds (a Prometheus
// config, YAML, JSON or plain text) and how to summarise, clean and validate
// it, so the pipeline can handle any ConfigMap.
package content

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/felipeatsix/dexter/internal/promcfg"
)

// Kind is what a data key holds.
type Kind int

const (
	Text Kind = iota
	YAML
	JSON
	Prometheus
)

func (k Kind) String() string {
	switch k {
	case YAML:
		return "YAML"
	case JSON:
		return "JSON"
	case Prometheus:
		return "Prometheus config"
	}
	return "plain text"
}

// Detect guesses the kind from the key's extension and the content.
func Detect(key, text string) Kind {
	if promcfg.HasScrapeConfigs(text) {
		return Prometheus
	}
	ext := strings.ToLower(path.Ext(key))
	trimmed := strings.TrimSpace(text)
	switch {
	case ext == ".json":
		return JSON
	case ext == ".yml" || ext == ".yaml":
		return YAML
	case (strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[")) && json.Valid([]byte(trimmed)):
		return JSON
	}
	// Other text counts as YAML only if its top level is a block-style mapping
	// or list: almost any text parses as a YAML string, and an INI section
	// header like [main] parses as a flow list.
	var n yaml.Node
	if yaml.Unmarshal([]byte(text), &n) == nil && len(n.Content) > 0 {
		root := n.Content[0]
		if (root.Kind == yaml.MappingNode || root.Kind == yaml.SequenceNode) && root.Style&yaml.FlowStyle == 0 {
			return YAML
		}
	}
	return Text
}

// Summary describes the content in a few words.
func (k Kind) Summary(text string) string {
	lines := LineCount(text)
	if k == Prometheus {
		if fp, err := promcfg.Fingerprint(text); err == nil {
			targets := 0
			for _, t := range fp {
				targets += len(t)
			}
			return fmt.Sprintf("%d lines, %d scrape jobs, %d static targets", lines, len(fp), targets)
		}
	}
	return fmt.Sprintf("%d lines", lines)
}

// Clean strips trailing whitespace from structured content, which is what
// makes the API server show a value as one quoted string full of \n. Plain
// text is left alone: trailing spaces can be meaningful there.
func (k Kind) Clean(text string) string {
	if k == Text {
		return text
	}
	return promcfg.CleanWhitespace(text)
}

// Check is one validation result.
type Check struct {
	OK     bool
	Warn   bool // passed, but with a caveat
	Msg    string
	Detail string // extra output, such as promtool's
}

// Validate checks text, saved at file, for its kind. promtool is the promtool
// binary: "" looks it up in PATH, "-" skips it.
func (k Kind) Validate(ctx context.Context, promtool, file, text string) []Check {
	switch k {
	case Prometheus:
		if _, err := promcfg.JobNames(text); err != nil {
			return []Check{{Msg: "not a valid Prometheus config: " + err.Error()}}
		}
		return []Check{{OK: true, Msg: "parses as a Prometheus config"}, runPromtool(ctx, promtool, file)}
	case YAML:
		if err := validYAML(text); err != nil {
			return []Check{{Msg: "not valid YAML: " + err.Error()}}
		}
		return []Check{{OK: true, Msg: "valid YAML"}}
	case JSON:
		if err := validJSON(text); err != nil {
			return []Check{{Msg: "not valid JSON: " + err.Error()}}
		}
		return []Check{{OK: true, Msg: "valid JSON"}}
	}
	return []Check{{OK: true, Msg: "plain text: no syntax to check"}}
}

// AllOK reports whether every check passed.
func AllOK(checks []Check) bool {
	for _, c := range checks {
		if !c.OK {
			return false
		}
	}
	return true
}

func runPromtool(ctx context.Context, bin, file string) Check {
	if bin == "-" {
		return Check{OK: true, Warn: true, Msg: "promtool check skipped"}
	}
	if bin == "" {
		var err error
		if bin, err = exec.LookPath("promtool"); err != nil {
			return Check{OK: true, Warn: true, Msg: "promtool not found; skipping syntax check (brew install prometheus)"}
		}
	}
	// --syntax-only: rule files, TLS and credential files referenced by the
	// config only exist inside the pod.
	out, err := exec.CommandContext(ctx, bin, "check", "config", "--syntax-only", file).CombinedOutput()
	if err != nil {
		return Check{Msg: "promtool check config --syntax-only failed", Detail: string(out)}
	}
	return Check{OK: true, Msg: "promtool check config --syntax-only passed"}
}

// validYAML decodes every document, so errors anywhere are found, including
// duplicate keys.
func validYAML(text string) error {
	dec := yaml.NewDecoder(strings.NewReader(text))
	for {
		// Decoding into a value (not a yaml.Node) also rejects duplicate keys.
		var v any
		err := dec.Decode(&v)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// validJSON reports syntax errors with their line and column.
func validJSON(text string) error {
	var v any
	err := json.Unmarshal([]byte(text), &v)
	var syn *json.SyntaxError
	if errors.As(err, &syn) {
		line, col := 1, 1
		for _, c := range text[:min(int(syn.Offset), len(text))] {
			if c == '\n' {
				line, col = line+1, 1
			} else {
				col++
			}
		}
		return fmt.Errorf("line %d, column %d: %v", line, col, syn)
	}
	return err
}

// LineCount counts lines, ignoring a final newline.
func LineCount(s string) int {
	if s == "" {
		return 0
	}
	return strings.Count(strings.TrimRight(s, "\n"), "\n") + 1
}
