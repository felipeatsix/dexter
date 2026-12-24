// Package promcfg reads and edits the scrape_configs of a Prometheus config.
//
// Edits go through yaml.v3's node API (the same library yq uses), so key
// order, comments and scalar styles survive the round trip. Verify then
// re-parses both versions and compares them semantically, so a formatting
// change can never hide a change in meaning.
package promcfg

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const scrapeConfigsKey = "scrape_configs"

// ErrNoScrapeConfigs is returned when the document has no scrape_configs key.
var ErrNoScrapeConfigs = errors.New("no scrape_configs found")

func parseDoc(content string) (*yaml.Node, error) {
	dec := yaml.NewDecoder(strings.NewReader(content))
	var doc yaml.Node
	if err := dec.Decode(&doc); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("config is empty")
		}
		return nil, fmt.Errorf("parsing config: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err == nil {
		return nil, errors.New("config has more than one YAML document; not supported")
	} else if !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("parsing config: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errors.New("config top level is not a YAML mapping")
	}
	return &doc, nil
}

func scrapeConfigs(doc *yaml.Node) (*yaml.Node, error) {
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != scrapeConfigsKey {
			continue
		}
		seq := root.Content[i+1]
		if seq.Kind != yaml.SequenceNode {
			return nil, fmt.Errorf("%s is not a list", scrapeConfigsKey)
		}
		return seq, nil
	}
	return nil, ErrNoScrapeConfigs
}

func jobName(item *yaml.Node) string {
	if item.Kind != yaml.MappingNode {
		return ""
	}
	for i := 0; i+1 < len(item.Content); i += 2 {
		if item.Content[i].Value == "job_name" {
			return item.Content[i+1].Value
		}
	}
	return ""
}

// HasScrapeConfigs reports whether content parses as a Prometheus config with
// a scrape_configs list.
func HasScrapeConfigs(content string) bool {
	doc, err := parseDoc(content)
	if err != nil {
		return false
	}
	_, err = scrapeConfigs(doc)
	return err == nil
}

// JobNames returns the job_name of every scrape config, in file order.
func JobNames(content string) ([]string, error) {
	doc, err := parseDoc(content)
	if err != nil {
		return nil, err
	}
	seq, err := scrapeConfigs(doc)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(seq.Content))
	for _, item := range seq.Content {
		names = append(names, jobName(item))
	}
	return names, nil
}

// RemoveJobs deletes every scrape config whose job_name is in jobs, then
// re-encodes the document and strips trailing whitespace. Every requested job
// must exist.
func RemoveJobs(content string, jobs []string) (string, error) {
	if len(jobs) == 0 {
		return "", errors.New("no jobs to remove")
	}
	doc, err := parseDoc(content)
	if err != nil {
		return "", err
	}
	seq, err := scrapeConfigs(doc)
	if err != nil {
		return "", err
	}
	remove := make(map[string]bool, len(jobs))
	for _, j := range jobs {
		remove[j] = true
	}
	found := map[string]bool{}
	kept := make([]*yaml.Node, 0, len(seq.Content))
	for _, item := range seq.Content {
		if name := jobName(item); remove[name] {
			found[name] = true
			continue
		}
		kept = append(kept, item)
	}
	var missing []string
	for _, j := range jobs {
		if !found[j] {
			missing = append(missing, j)
		}
	}
	if len(missing) > 0 {
		return "", fmt.Errorf("job(s) not found in scrape_configs: %s", strings.Join(missing, ", "))
	}
	seq.Content = kept
	return encodeDoc(doc)
}

// encodeDoc re-encodes a document with 2-space indentation and strips
// trailing whitespace.
func encodeDoc(doc *yaml.Node) (string, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return "", fmt.Errorf("encoding config: %w", err)
	}
	if err := enc.Close(); err != nil {
		return "", fmt.Errorf("encoding config: %w", err)
	}
	return CleanWhitespace(buf.String()), nil
}

// CleanWhitespace strips trailing spaces and tabs from every line and ends the
// text with exactly one newline. Trailing whitespace is what makes the API
// server serialise a ConfigMap value as one double-quoted string full of \n,
// instead of a readable | block.
func CleanWhitespace(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	return strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"
}

// TrailingWhitespaceLines counts lines that end in a space, tab or CR.
func TrailingWhitespaceLines(s string) int {
	n := 0
	for _, l := range strings.Split(s, "\n") {
		if l != strings.TrimRight(l, " \t\r") {
			n++
		}
	}
	return n
}

// TabLines counts lines that contain a tab character.
func TabLines(s string) int {
	n := 0
	for _, l := range strings.Split(s, "\n") {
		if strings.Contains(l, "\t") {
			n++
		}
	}
	return n
}

// Verification compares a config before and after RemoveJobs.
type Verification struct {
	BeforeJobs []string
	AfterJobs  []string
	// Removed is every job present before and missing after.
	Removed []string
	// Added is every job present after and missing before (expected: none).
	Added []string
	// NotRemoved lists requested jobs still present after (expected: none).
	NotRemoved []string
	// Unrequested lists removed jobs nobody asked to remove (expected: none).
	Unrequested []string
	// ChangedJobs lists kept jobs whose parsed content differs (expected: none).
	ChangedJobs []string
	// OrderChanged is set when the kept jobs are no longer in their original order.
	OrderChanged bool
	// ChangedKeys lists top-level keys other than scrape_configs whose parsed
	// content differs (expected: none).
	ChangedKeys []string
}

// JobsOK reports whether exactly the requested jobs were removed.
func (v *Verification) JobsOK() bool {
	return len(v.Added) == 0 && len(v.NotRemoved) == 0 && len(v.Unrequested) == 0
}

// RestUnchanged reports whether everything except the removed jobs is
// semantically identical.
func (v *Verification) RestUnchanged() bool {
	return len(v.ChangedJobs) == 0 && !v.OrderChanged && len(v.ChangedKeys) == 0
}

// OK reports whether every check passed.
func (v *Verification) OK() bool { return v.JobsOK() && v.RestUnchanged() }

// Verify checks that after is before minus exactly the requested jobs.
func Verify(before, after string, requested []string) (*Verification, error) {
	var b, a map[string]any
	if err := yaml.Unmarshal([]byte(before), &b); err != nil {
		return nil, fmt.Errorf("parsing original config: %w", err)
	}
	if err := yaml.Unmarshal([]byte(after), &a); err != nil {
		return nil, fmt.Errorf("parsing updated config: %w", err)
	}
	bJobs, err := asList(b[scrapeConfigsKey])
	if err != nil {
		return nil, fmt.Errorf("original config: %w", err)
	}
	aJobs, err := asList(a[scrapeConfigsKey])
	if err != nil {
		return nil, fmt.Errorf("updated config: %w", err)
	}

	v := &Verification{BeforeJobs: namesOf(bJobs), AfterJobs: namesOf(aJobs)}
	req := toSet(requested)
	beforeSet, afterSet := toSet(v.BeforeJobs), toSet(v.AfterJobs)
	for _, n := range v.BeforeJobs {
		if !afterSet[n] {
			v.Removed = append(v.Removed, n)
			if !req[n] {
				v.Unrequested = append(v.Unrequested, n)
			}
		}
	}
	for _, n := range v.AfterJobs {
		if !beforeSet[n] {
			v.Added = append(v.Added, n)
		}
	}
	for _, n := range requested {
		if afterSet[n] {
			v.NotRemoved = append(v.NotRemoved, n)
		}
	}

	// Every kept job must be identical, and in the same order.
	var keptBefore []any
	for _, j := range bJobs {
		if !req[nameOf(j)] {
			keptBefore = append(keptBefore, j)
		}
	}
	afterByName := map[string]any{}
	for _, j := range aJobs {
		afterByName[nameOf(j)] = j
	}
	for _, j := range keptBefore {
		n := nameOf(j)
		if aj, ok := afterByName[n]; ok && !reflect.DeepEqual(j, aj) {
			v.ChangedJobs = append(v.ChangedJobs, n)
		}
	}
	if !reflect.DeepEqual(namesOf(keptBefore), v.AfterJobs) {
		v.OrderChanged = len(v.Added) == 0 && len(v.NotRemoved) == 0 && len(v.Unrequested) == 0
	}

	keys := map[string]bool{}
	for k := range b {
		keys[k] = true
	}
	for k := range a {
		keys[k] = true
	}
	for k := range keys {
		if k == scrapeConfigsKey {
			continue
		}
		if !reflect.DeepEqual(b[k], a[k]) {
			v.ChangedKeys = append(v.ChangedKeys, k)
		}
	}
	sort.Strings(v.ChangedKeys)
	return v, nil
}

func asList(v any) ([]any, error) {
	if v == nil {
		return nil, nil
	}
	l, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf("%s is not a list", scrapeConfigsKey)
	}
	return l, nil
}

func nameOf(job any) string {
	m, ok := job.(map[string]any)
	if !ok {
		return ""
	}
	s, _ := m["job_name"].(string)
	return s
}

func namesOf(jobs []any) []string {
	names := make([]string, 0, len(jobs))
	for _, j := range jobs {
		names = append(names, nameOf(j))
	}
	return names
}

func toSet(s []string) map[string]bool {
	m := make(map[string]bool, len(s))
	for _, v := range s {
		m[v] = true
	}
	return m
}
