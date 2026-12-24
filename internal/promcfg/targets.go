package promcfg

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// JobTarget is one static target of one scrape job.
type JobTarget struct {
	Job    string `json:"job"`
	Target string `json:"target"`
}

func (t JobTarget) String() string { return t.Job + " › " + t.Target }

// TargetInfo is a static target with the labels that relabel rules set for
// that target alone, such as hostname=site-a-soa01. Rules whose regex matches
// any address, like .*, are left out: they label the whole job, even when the
// job has a single target.
type TargetInfo struct {
	JobTarget
	Labels []string
}

// Targets lists every static target of every job, in file order.
func Targets(content string) ([]TargetInfo, error) {
	jobs, err := parseJobs(content)
	if err != nil {
		return nil, err
	}
	var out []TargetInfo
	for _, job := range jobs {
		name := nameOf(job)
		all := staticTargets(job)
		for _, t := range all {
			info := TargetInfo{JobTarget: JobTarget{Job: name, Target: t}}
			for _, rule := range listOf(asMap(job)["relabel_configs"]) {
				re, ok := addressRule(rule)
				if !ok || catchAll(re) || !re.MatchString(t) || matchesOther(re, all, t) {
					continue
				}
				m := asMap(rule)
				label, _ := m["target_label"].(string)
				repl, hasRepl := m["replacement"].(string)
				action, _ := m["action"].(string)
				if label != "" && hasRepl && (action == "" || action == "replace") && !strings.Contains(repl, "$") {
					info.Labels = append(info.Labels, label+"="+repl)
				}
			}
			out = append(out, info)
		}
	}
	return out, nil
}

// RemovedRule describes a relabel rule removed with its target.
type RemovedRule struct {
	Job  string
	Desc string
}

// TargetRemoval reports what RemoveTargets did besides removing targets.
type TargetRemoval struct {
	// RemovedRules are relabel rules that applied only to removed targets.
	RemovedRules []RemovedRule
	// RemovedEntries counts static_configs entries left without targets,
	// which are removed together with their labels.
	RemovedEntries int
	// EmptyJobs are jobs left with no static targets and no service discovery.
	EmptyJobs []string
	// SDJobs are jobs that also use service discovery; their relabel rules are
	// kept, as they may still apply to discovered targets.
	SDJobs []string
}

// RemoveTargets removes the selected static targets. It also removes relabel
// rules that select on __address__ alone and match only removed targets of
// their job (for example a per-host hostname rule); rules matching any target
// that remains, like regex .*, are kept. Every selected target must exist.
func RemoveTargets(content string, sel []JobTarget) (string, *TargetRemoval, error) {
	if len(sel) == 0 {
		return "", nil, errors.New("no targets to remove")
	}
	doc, err := parseDoc(content)
	if err != nil {
		return "", nil, err
	}
	seq, err := scrapeConfigs(doc)
	if err != nil {
		return "", nil, err
	}
	byJob := map[string]map[string]bool{}
	for _, t := range sel {
		if byJob[t.Job] == nil {
			byJob[t.Job] = map[string]bool{}
		}
		byJob[t.Job][t.Target] = true
	}
	found := map[JobTarget]bool{}
	rep := &TargetRemoval{}

	for _, item := range seq.Content {
		name := jobName(item)
		remove := byJob[name]
		if len(remove) == 0 {
			continue
		}
		var removed, remaining []string
		if sc := mapGet(item, "static_configs"); sc != nil && sc.Kind == yaml.SequenceNode {
			kept := sc.Content[:0:0]
			for _, entry := range sc.Content {
				tg := mapGet(entry, "targets")
				if tg == nil || tg.Kind != yaml.SequenceNode {
					kept = append(kept, entry)
					continue
				}
				keptT := tg.Content[:0:0]
				removedHere := 0
				for _, t := range tg.Content {
					if remove[t.Value] {
						found[JobTarget{name, t.Value}] = true
						removed = append(removed, t.Value)
						removedHere++
						continue
					}
					keptT = append(keptT, t)
					remaining = append(remaining, t.Value)
				}
				tg.Content = keptT
				// Drop an entry only if this removal emptied it.
				if len(keptT) == 0 && removedHere > 0 {
					rep.RemovedEntries++
					continue
				}
				kept = append(kept, entry)
			}
			sc.Content = kept
		}

		hasSD := usesServiceDiscovery(item)
		if hasSD {
			rep.SDJobs = append(rep.SDJobs, name)
		} else if len(remaining) == 0 {
			rep.EmptyJobs = append(rep.EmptyJobs, name)
		}
		rc := mapGet(item, "relabel_configs")
		if hasSD || rc == nil || rc.Kind != yaml.SequenceNode || len(removed) == 0 {
			continue
		}
		keptR := rc.Content[:0:0]
		for _, rule := range rc.Content {
			var decoded any
			if err := rule.Decode(&decoded); err == nil {
				if re, ok := addressRule(decoded); ok && matchesAny(re, removed) && !matchesAny(re, remaining) {
					rep.RemovedRules = append(rep.RemovedRules, RemovedRule{Job: name, Desc: describeRule(decoded)})
					continue
				}
			}
			keptR = append(keptR, rule)
		}
		rc.Content = keptR
	}

	var missing []string
	for _, t := range sel {
		if !found[t] {
			missing = append(missing, t.String())
		}
	}
	if len(missing) > 0 {
		return "", nil, fmt.Errorf("target(s) not found: %s", strings.Join(missing, ", "))
	}
	out, err := encodeDoc(doc)
	if err != nil {
		return "", nil, err
	}
	return out, rep, nil
}

// TargetVerification compares a config before and after RemoveTargets,
// re-deriving every expectation from the parsed YAML.
type TargetVerification struct {
	// JobsChanged is set when jobs were added, removed or reordered.
	JobsChanged bool
	// NotRemoved lists selected targets still present (expected: none).
	NotRemoved []string
	// ChangedJobs lists jobs changed beyond the allowed removals, with why.
	ChangedJobs []string
	// ChangedKeys lists other top-level settings that changed (expected: none).
	ChangedKeys []string
	// TargetsBefore and TargetsAfter count static targets.
	TargetsBefore, TargetsAfter int
}

// OK reports whether every check passed.
func (v *TargetVerification) OK() bool {
	return !v.JobsChanged && len(v.NotRemoved) == 0 && len(v.ChangedJobs) == 0 && len(v.ChangedKeys) == 0
}

// VerifyTargets checks that after is before minus exactly the selected
// targets, minus empty static_configs entries and relabel rules that applied
// only to removed targets.
func VerifyTargets(before, after string, sel []JobTarget) (*TargetVerification, error) {
	var b, a map[string]any
	if err := yaml.Unmarshal([]byte(before), &b); err != nil {
		return nil, fmt.Errorf("parsing original config: %w", err)
	}
	if err := yaml.Unmarshal([]byte(after), &a); err != nil {
		return nil, fmt.Errorf("parsing updated config: %w", err)
	}
	bJobs, aJobs := listOf(b[scrapeConfigsKey]), listOf(a[scrapeConfigsKey])
	v := &TargetVerification{}
	for _, j := range bJobs {
		v.TargetsBefore += len(staticTargets(j))
	}
	for _, j := range aJobs {
		v.TargetsAfter += len(staticTargets(j))
	}
	if !reflect.DeepEqual(namesOf(bJobs), namesOf(aJobs)) {
		v.JobsChanged = true
		return v, nil
	}

	sel2 := map[string]map[string]bool{}
	for _, t := range sel {
		if sel2[t.Job] == nil {
			sel2[t.Job] = map[string]bool{}
		}
		sel2[t.Job][t.Target] = true
	}

	for i := range bJobs {
		name := nameOf(bJobs[i])
		bj, aj := asMap(bJobs[i]), asMap(aJobs[i])
		remove := sel2[name]
		if len(remove) == 0 {
			if !reflect.DeepEqual(bj, aj) {
				v.ChangedJobs = append(v.ChangedJobs, name+": changed but none of its targets was selected")
			}
			continue
		}
		for t := range remove {
			for _, at := range staticTargets(aj) {
				if at == t {
					v.NotRemoved = append(v.NotRemoved, JobTarget{name, t}.String())
				}
			}
		}
		// Everything but static_configs and relabel_configs is untouched.
		for _, k := range unionKeys(bj, aj) {
			if k != "static_configs" && k != "relabel_configs" && !reflect.DeepEqual(bj[k], aj[k]) {
				v.ChangedJobs = append(v.ChangedJobs, name+": "+k+" changed")
			}
		}
		// static_configs: same entries and labels, minus removed targets and
		// entries left empty.
		var want []any
		var remaining, removed []string
		for _, e := range listOf(bj["static_configs"]) {
			em := asMap(e)
			ts, ok := em["targets"].([]any)
			if !ok {
				want = append(want, e)
				continue
			}
			keep := []any{}
			removedHere := 0
			for _, t := range ts {
				if s, _ := t.(string); remove[s] {
					removed = append(removed, s)
					removedHere++
					continue
				}
				keep = append(keep, t)
				remaining = append(remaining, fmt.Sprint(t))
			}
			if len(keep) == 0 && removedHere > 0 {
				continue
			}
			ne := map[string]any{}
			for k, val := range em {
				ne[k] = val
			}
			ne["targets"] = keep
			want = append(want, ne)
		}
		if !reflect.DeepEqual(want, nonNil(listOf(aj["static_configs"]))) && !(len(want) == 0 && len(listOf(aj["static_configs"])) == 0) {
			v.ChangedJobs = append(v.ChangedJobs, name+": static_configs differ from the original minus the selected targets")
		}
		// relabel_configs: only deletions, and each deleted rule applied only
		// to removed targets.
		bRules, aRules := listOf(bj["relabel_configs"]), listOf(aj["relabel_configs"])
		ai := 0
		for _, r := range bRules {
			if ai < len(aRules) && reflect.DeepEqual(r, aRules[ai]) {
				ai++
				continue
			}
			re, ok := addressRule(r)
			if usesSDMap(bj) || !ok || !matchesAny(re, removed) || matchesAny(re, remaining) {
				v.ChangedJobs = append(v.ChangedJobs, name+": removed a relabel rule that does not apply only to removed targets ("+describeRule(r)+")")
			}
		}
		if ai != len(aRules) {
			v.ChangedJobs = append(v.ChangedJobs, name+": relabel_configs changed beyond removing rules")
		}
	}
	for _, k := range unionKeys(b, a) {
		if k != scrapeConfigsKey && !reflect.DeepEqual(b[k], a[k]) {
			v.ChangedKeys = append(v.ChangedKeys, k)
		}
	}
	sort.Strings(v.NotRemoved)
	return v, nil
}

// Fingerprint maps every job to its sorted static targets. Two configs with
// the same fingerprint scrape the same jobs and static targets; it is used to
// recognise a config in the form Prometheus reports it back.
func Fingerprint(content string) (map[string][]string, error) {
	jobs, err := parseJobs(content)
	if err != nil {
		return nil, err
	}
	fp := make(map[string][]string, len(jobs))
	for _, j := range jobs {
		t := append([]string{}, staticTargets(j)...)
		sort.Strings(t)
		fp[nameOf(j)] = t
	}
	return fp, nil
}

// FingerprintDiff lists what differs between two fingerprints, as lines like
// "+ job" / "- job" / "+ job › target" / "- job › target".
func FingerprintDiff(from, to map[string][]string) []string {
	var out []string
	names := map[string]bool{}
	for n := range from {
		names[n] = true
	}
	for n := range to {
		names[n] = true
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, n := range sorted {
		f, inFrom := from[n]
		t, inTo := to[n]
		switch {
		case !inFrom:
			out = append(out, "+ job "+n)
			continue
		case !inTo:
			out = append(out, "- job "+n)
			continue
		}
		fs, ts := toSet(f), toSet(t)
		for _, x := range t {
			if !fs[x] {
				out = append(out, "+ "+JobTarget{n, x}.String())
			}
		}
		for _, x := range f {
			if !ts[x] {
				out = append(out, "- "+JobTarget{n, x}.String())
			}
		}
	}
	return out
}

// ---- helpers ----

func parseJobs(content string) ([]any, error) {
	var m map[string]any
	if err := yaml.Unmarshal([]byte(content), &m); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}
	if m == nil {
		return nil, errors.New("config is empty")
	}
	if _, ok := m[scrapeConfigsKey]; !ok {
		return nil, ErrNoScrapeConfigs
	}
	return listOf(m[scrapeConfigsKey]), nil
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func listOf(v any) []any {
	l, _ := v.([]any)
	return l
}

func nonNil(l []any) []any {
	if l == nil {
		return []any{}
	}
	return l
}

func staticTargets(job any) []string {
	var out []string
	for _, e := range listOf(asMap(job)["static_configs"]) {
		for _, t := range listOf(asMap(e)["targets"]) {
			out = append(out, fmt.Sprint(t))
		}
	}
	return out
}

func unionKeys(a, b map[string]any) []string {
	seen := map[string]bool{}
	var keys []string
	for _, m := range []map[string]any{a, b} {
		for k := range m {
			if !seen[k] {
				seen[k] = true
				keys = append(keys, k)
			}
		}
	}
	sort.Strings(keys)
	return keys
}

// addressRule returns the anchored regexp of a relabel rule whose only
// source label is __address__. Prometheus anchors relabel regexes and uses
// RE2, the same engine as Go's regexp package.
func addressRule(rule any) (*regexp.Regexp, bool) {
	m := asMap(rule)
	src := listOf(m["source_labels"])
	if len(src) != 1 || src[0] != "__address__" {
		return nil, false
	}
	expr := "(.*)"
	if r, ok := m["regex"]; ok {
		expr = fmt.Sprint(r)
	}
	re, err := regexp.Compile("^(?:" + expr + ")$")
	if err != nil {
		return nil, false
	}
	return re, true
}

// catchAll reports whether a relabel regex matches any address, like .* or
// (.+): it matches two probes that no real target looks like.
func catchAll(re *regexp.Regexp) bool {
	return re.MatchString("dexter-catch-all-probe") && re.MatchString("203.0.113.254:1/x?y")
}

func matchesAny(re *regexp.Regexp, targets []string) bool {
	for _, t := range targets {
		if re.MatchString(t) {
			return true
		}
	}
	return false
}

func matchesOther(re *regexp.Regexp, targets []string, self string) bool {
	for _, t := range targets {
		if t != self && re.MatchString(t) {
			return true
		}
	}
	return false
}

func describeRule(rule any) string {
	m := asMap(rule)
	action, _ := m["action"].(string)
	if action == "" {
		action = "replace"
	}
	var parts []string
	if label, ok := m["target_label"].(string); ok {
		if repl, ok := m["replacement"]; ok {
			parts = append(parts, fmt.Sprintf("%s=%v", label, repl))
		} else {
			parts = append(parts, label)
		}
	}
	if action != "replace" {
		parts = append(parts, "action "+action)
	}
	if r, ok := m["regex"]; ok {
		parts = append(parts, fmt.Sprintf("regex %v", r))
	}
	return strings.Join(parts, " · ")
}

// usesServiceDiscovery reports whether a job node has any *_sd_configs.
func usesServiceDiscovery(job *yaml.Node) bool {
	for i := 0; i+1 < len(job.Content); i += 2 {
		if strings.HasSuffix(job.Content[i].Value, "_sd_configs") {
			return true
		}
	}
	return false
}

func usesSDMap(job map[string]any) bool {
	for k := range job {
		if strings.HasSuffix(k, "_sd_configs") {
			return true
		}
	}
	return false
}

func mapGet(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}
