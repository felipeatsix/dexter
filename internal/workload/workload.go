// Package workload reads and changes one container of a Deployment,
// StatefulSet or DaemonSet: its image, env, envFrom and resources, the
// sections you pick (see container.go).
//
// The sections are edited as a short YAML text. The text is what a run backs
// up, diffs and validates; the patch built from it is a JSON patch that tests
// the container's name and, when guarded, the old value of each section it
// changes, so it fails instead of overwriting a change made since dexter read
// the workload, while a change to another section (a CI image deploy during a
// resources edit) does not block it. The resourceVersion is not used: a
// workload's status changes it all the time (pods becoming ready).
package workload

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/felipeatsix/dexter/internal/content"
	"github.com/felipeatsix/dexter/internal/kube"
)

// Kinds are the workload kinds whose containers can be edited, as kubectl
// names them.
var Kinds = []string{"deployment", "statefulset", "daemonset"}

// Object is a fetched workload.
type Object struct {
	Kind       string // Deployment, StatefulSet or DaemonSet
	Metadata   kube.Metadata
	Owners     []string // ownerReferences, like Rollout/api
	Containers []Container
}

// Container is one container of the pod template.
type Container struct {
	Name  string
	Index int // in spec.template.spec.containers
	// Raw is the container exactly as stored, decoded as JSON: a guarded
	// patch tests the sections it changes against it.
	Raw map[string]any
}

// Parse reads a workload as `kubectl get -o yaml` prints it.
func Parse(raw []byte) (*Object, error) {
	var obj struct {
		Kind     string `yaml:"kind"`
		Metadata struct {
			kube.Metadata   `yaml:",inline"`
			OwnerReferences []struct {
				Kind string `yaml:"kind"`
				Name string `yaml:"name"`
			} `yaml:"ownerReferences"`
		} `yaml:"metadata"`
		Spec struct {
			Template struct {
				Spec struct {
					Containers []map[string]any `yaml:"containers"`
				} `yaml:"spec"`
			} `yaml:"template"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("parsing workload: %w", err)
	}
	switch obj.Kind {
	case "Deployment", "StatefulSet", "DaemonSet":
	default:
		return nil, fmt.Errorf("expected a Deployment, StatefulSet or DaemonSet, got kind %q", obj.Kind)
	}
	o := &Object{Kind: obj.Kind, Metadata: obj.Metadata.Metadata}
	for _, r := range obj.Metadata.OwnerReferences {
		o.Owners = append(o.Owners, r.Kind+"/"+r.Name)
	}
	for i, c := range obj.Spec.Template.Spec.Containers {
		jv, err := jsonValue(c)
		if err != nil {
			return nil, fmt.Errorf("parsing container %v: %w", c["name"], err)
		}
		raw, _ := jv.(map[string]any)
		if res, ok := raw["resources"].(map[string]any); ok {
			normalize(res)
		}
		name, _ := raw["name"].(string)
		o.Containers = append(o.Containers, Container{Name: name, Index: i, Raw: raw})
	}
	return o, nil
}

// normalize turns the quantities of requests and limits into strings, as the
// API server stores them, whatever YAML made of them.
func normalize(raw map[string]any) {
	for _, section := range []string{"requests", "limits"} {
		if m, ok := raw[section].(map[string]any); ok {
			for k, v := range m {
				m[k] = fmt.Sprint(v)
			}
		}
	}
}

// Ref is the workload as kubectl names it, like deployment/api.
func (o *Object) Ref() string { return strings.ToLower(o.Kind) + "/" + o.Metadata.Name }

// Container returns the named container.
func (o *Object) Container(name string) (Container, bool) {
	for _, c := range o.Containers {
		if c.Name == name {
			return c, true
		}
	}
	return Container{}, false
}

// ContainerNames lists the containers in the pod template's order.
func (o *Object) ContainerNames() []string {
	names := make([]string, len(o.Containers))
	for i, c := range o.Containers {
		names[i] = c.Name
	}
	return names
}

// ManagedBy lists signs that a tool owns the workload and may undo a change:
// Helm, Argo CD or Flux labels and annotations, and owner references (an
// operator or an Argo Rollout).
func (o *Object) ManagedBy() []string {
	hints := o.Metadata.ManagedBy()
	for _, ow := range o.Owners {
		hints = append(hints, "owned by "+ow)
	}
	return hints
}

// Resources is what dexter edits: a container's whole resources object.
type Resources struct {
	// Requests and Limits map resource names to quantities.
	Requests map[string]string
	Limits   map[string]string
	// Other holds every other field, such as claims, as decoded JSON.
	Other map[string]any
}

// Resources returns the container's resources.
func (c Container) Resources() Resources {
	raw, _ := c.Raw["resources"].(map[string]any)
	return resourcesOf(raw)
}

// resourcesOf reads a resources object, as decoded JSON.
func resourcesOf(raw map[string]any) Resources {
	section := func(name string) map[string]string {
		m, _ := raw[name].(map[string]any)
		out := map[string]string{}
		for k, v := range m {
			out[k] = fmt.Sprint(v)
		}
		return out
	}
	r := Resources{Requests: section("requests"), Limits: section("limits"), Other: map[string]any{}}
	for k, v := range raw {
		if k != "requests" && k != "limits" {
			if jv, err := jsonValue(v); err == nil && !empty(jv) {
				r.Other[k] = jv
			}
		}
	}
	return r
}

// jsonValue is v as JSON decodes it, so values compare alike whether they
// came from YAML or JSON.
func jsonValue(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out any
	err = json.Unmarshal(b, &out)
	return out, err
}

// empty reports whether a field is unset as the API server sees it: null,
// or an empty list or object, which it drops.
func empty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

// otherNames sorts the other fields: claims first, then by name.
func otherNames(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if (keys[i] == "claims") != (keys[j] == "claims") {
			return keys[i] == "claims"
		}
		return keys[i] < keys[j]
	})
	return keys
}

// Render writes resources as YAML: requests, then limits, each with cpu and
// memory first, then claims and any other field. An empty requests or limits
// is written {} so it is there to fill in.
func Render(r Resources) string {
	return encode(resourcesNode(r))
}

// encode writes a YAML node with an indent of 2.
func encode(n *yaml.Node) string {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	_ = enc.Encode(n)
	_ = enc.Close()
	return b.String()
}

// resourcesNode is resources as a YAML mapping, in Render's order.
func resourcesNode(r Resources) *yaml.Node {
	root := &yaml.Node{Kind: yaml.MappingNode}
	for _, s := range []struct {
		name string
		m    map[string]string
	}{{"requests", r.Requests}, {"limits", r.Limits}} {
		sec := &yaml.Node{Kind: yaml.MappingNode}
		if len(s.m) == 0 {
			sec.Style = yaml.FlowStyle
		}
		for _, k := range names(s.m) {
			sec.Content = append(sec.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Value: k},
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: s.m[k]})
		}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: s.name}, sec)
	}
	for _, k := range otherNames(r.Other) {
		val := &yaml.Node{}
		if err := val.Encode(r.Other[k]); err != nil {
			continue
		}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: k}, val)
	}
	return root
}

// names sorts resource names: cpu, memory and ephemeral-storage first.
func names(m map[string]string) []string {
	rank := map[string]int{"cpu": 0, "memory": 1, "ephemeral-storage": 2}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, oki := rank[keys[i]]
		rj, okj := rank[keys[j]]
		switch {
		case oki && okj:
			return ri < rj
		case oki != okj:
			return oki
		}
		return keys[i] < keys[j]
	})
	return keys
}

// ParseResources reads resources written as Render writes them. requests and
// limits map resource names to quantities; claims list the pod's resource
// claims by name; any other field is kept as written, for the API server to
// judge. Every problem found is returned.
func ParseResources(text string) (Resources, []string) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return emptyResources(), []string{"not valid YAML: " + err.Error()}
	}
	if len(doc.Content) == 0 {
		return emptyResources(), nil // empty: no requests, no limits
	}
	return parseResourcesNode(doc.Content[0])
}

func emptyResources() Resources {
	return Resources{Requests: map[string]string{}, Limits: map[string]string{}, Other: map[string]any{}}
}

// parseResourcesNode reads a resources mapping; see ParseResources.
func parseResourcesNode(root *yaml.Node) (Resources, []string) {
	r := emptyResources()
	if root.Tag == "!!null" {
		return r, nil
	}
	if root.Kind != yaml.MappingNode {
		return r, []string{fmt.Sprintf("line %d: expected fields such as requests: and limits:", root.Line)}
	}
	var problems []string
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, val := root.Content[i].Value, root.Content[i+1]
		var dst map[string]string
		switch key {
		case "requests":
			dst = r.Requests
		case "limits":
			dst = r.Limits
		default:
			var v any
			if err := val.Decode(&v); err != nil {
				problems = append(problems, fmt.Sprintf("line %d: %s: %v", val.Line, key, err))
				continue
			}
			jv, err := jsonValue(v)
			if err != nil {
				problems = append(problems, fmt.Sprintf("line %d: %s cannot be sent as JSON: %v", val.Line, key, err))
				continue
			}
			if key == "claims" {
				problems = append(problems, claimProblems(val)...)
			}
			if !empty(jv) {
				r.Other[key] = jv
			}
			continue
		}
		if val.Tag == "!!null" {
			continue
		}
		if val.Kind != yaml.MappingNode {
			problems = append(problems, fmt.Sprintf("line %d: %s must list resources, like cpu: 250m", val.Line, key))
			continue
		}
		for j := 0; j+1 < len(val.Content); j += 2 {
			name, q := val.Content[j].Value, val.Content[j+1]
			if q.Kind != yaml.ScalarNode || q.Tag == "!!null" {
				problems = append(problems, fmt.Sprintf("line %d: %s.%s needs a quantity, like 250m or 512Mi; delete the line to unset it", q.Line, key, name))
				continue
			}
			if _, err := ParseQuantity(q.Value); err != nil {
				problems = append(problems, fmt.Sprintf("line %d: %s.%s: %v", q.Line, key, name, err))
				continue
			}
			dst[name] = q.Value
		}
	}
	return r, problems
}

// claimProblems checks claims: a list of entries, each with a unique name.
func claimProblems(val *yaml.Node) []string {
	if val.Tag == "!!null" {
		return nil
	}
	if val.Kind != yaml.SequenceNode {
		return []string{fmt.Sprintf("line %d: claims must be a list, like - name: gpu", val.Line)}
	}
	var problems []string
	seen := map[string]bool{}
	for _, item := range val.Content {
		var c struct {
			Name string `yaml:"name"`
		}
		if item.Kind != yaml.MappingNode || item.Decode(&c) != nil || c.Name == "" {
			problems = append(problems, fmt.Sprintf("line %d: each claim needs a name, like - name: gpu", item.Line))
			continue
		}
		if seen[c.Name] {
			problems = append(problems, fmt.Sprintf("line %d: claim %q is listed twice", item.Line, c.Name))
		}
		seen[c.Name] = true
	}
	return problems
}

// knownFields are the fields of a container's resources the API server
// knows today; others get a warning.
var knownFields = map[string]bool{"requests": true, "limits": true, "claims": true}

// ValidateResources checks a resources text: it parses, and no request is
// above its limit (the API server would refuse it). A limit without a request
// is allowed, with a warning: Kubernetes sets the request to the limit. So is
// a field the API server may not know: the dry run tells.
func ValidateResources(text string) []content.Check {
	r, problems := ParseResources(text)
	return resourcesChecks(r, problems)
}

func resourcesChecks(r Resources, problems []string) []content.Check {
	var checks []content.Check
	for _, p := range problems {
		checks = append(checks, content.Check{Msg: p})
	}
	if len(problems) > 0 {
		return checks
	}
	ok := true
	for _, name := range names(r.Requests) {
		lim, has := r.Limits[name]
		if !has {
			continue
		}
		req, _ := ParseQuantity(r.Requests[name])
		l, _ := ParseQuantity(lim)
		if req.Cmp(l) > 0 {
			ok = false
			checks = append(checks, content.Check{Msg: fmt.Sprintf(
				"requests.%s (%s) is above limits.%s (%s): the API server refuses that", name, r.Requests[name], name, lim)})
		}
	}
	if ok {
		checks = append(checks, content.Check{OK: true, Msg: "every request is within its limit"})
	}
	for _, name := range names(r.Limits) {
		if _, has := r.Requests[name]; !has {
			checks = append(checks, content.Check{OK: true, Warn: true, Msg: fmt.Sprintf(
				"requests.%s is not set: Kubernetes sets it to the limit (%s)", name, r.Limits[name])})
		}
	}
	for _, k := range otherNames(r.Other) {
		if !knownFields[k] {
			checks = append(checks, content.Check{OK: true, Warn: true, Msg: fmt.Sprintf(
				"%q is not a field dexter knows (requests, limits, claims): the dry run tells whether the API server accepts it", k)})
		}
	}
	return checks
}

// SameResources reports whether two resources texts set the same resources.
// Quantities are compared by value, such as 1000m and 1: the API server
// stores them in its own notation.
func SameResources(a, b string) bool {
	ra, pa := ParseResources(a)
	rb, pb := ParseResources(b)
	if len(pa) > 0 || len(pb) > 0 {
		return a == b
	}
	return sameResources(ra, rb)
}

func sameResources(ra, rb Resources) bool {
	return sameMap(ra.Requests, rb.Requests) && sameMap(ra.Limits, rb.Limits) && reflect.DeepEqual(ra.Other, rb.Other)
}

func sameMap(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || !sameQuantity(va, vb) {
			return false
		}
	}
	return true
}

func sameQuantity(a, b string) bool {
	qa, err1 := ParseQuantity(a)
	qb, err2 := ParseQuantity(b)
	if err1 != nil || err2 != nil {
		return a == b
	}
	return qa.Cmp(qb) == 0
}

// ResourcesSummary describes a resources text in one line.
func ResourcesSummary(text string) string {
	r, problems := ParseResources(text)
	if len(problems) > 0 {
		return "not valid"
	}
	return resourcesSummary(r)
}

func resourcesSummary(r Resources) string {
	side := func(m map[string]string) string {
		if len(m) == 0 {
			return "none"
		}
		parts := make([]string, 0, len(m))
		for _, k := range names(m) {
			parts = append(parts, k+" "+m[k])
		}
		return strings.Join(parts, ", ")
	}
	s := "requests " + side(r.Requests) + " · limits " + side(r.Limits)
	for _, k := range otherNames(r.Other) {
		s += " · " + k + " " + otherSummary(k, r.Other[k])
	}
	return s
}

// otherSummary describes another field: claims by name, the rest as JSON.
func otherSummary(key string, v any) string {
	if list, ok := v.([]any); ok && key == "claims" {
		var names []string
		for _, it := range list {
			if m, ok := it.(map[string]any); ok {
				names = append(names, fmt.Sprint(m["name"]))
			}
		}
		if len(names) == 0 {
			return "none"
		}
		return strings.Join(names, ", ")
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// ResourcesChanges lists what differs between two resources texts, one line
// each, like "~ limits.cpu  1 → 2", "+ limits.memory  1Gi" or
// "− requests.memory".
func ResourcesChanges(before, after string) []string {
	b, _ := ParseResources(before)
	a, _ := ParseResources(after)
	return resourcesChanges(b, a)
}

func resourcesChanges(b, a Resources) []string {
	var out []string
	for _, s := range []struct {
		name   string
		before map[string]string
		after  map[string]string
	}{{"requests", b.Requests, a.Requests}, {"limits", b.Limits, a.Limits}} {
		all := map[string]string{}
		for k := range s.before {
			all[k] = ""
		}
		for k := range s.after {
			all[k] = ""
		}
		for _, k := range names(all) {
			from, hadFrom := s.before[k]
			to, hasTo := s.after[k]
			if hadFrom && hasTo && sameQuantity(from, to) {
				continue
			}
			out = append(out, changeLine(s.name+"."+k, from, to, hadFrom, hasTo))
		}
	}
	all := map[string]any{}
	for k := range b.Other {
		all[k] = nil
	}
	for k := range a.Other {
		all[k] = nil
	}
	for _, k := range otherNames(all) {
		from, hadFrom := b.Other[k]
		to, hasTo := a.Other[k]
		if hadFrom && hasTo && reflect.DeepEqual(from, to) {
			continue
		}
		var f, t string
		if hadFrom {
			f = otherSummary(k, from)
		}
		if hasTo {
			t = otherSummary(k, to)
		}
		out = append(out, changeLine(k, f, t, hadFrom, hasTo))
	}
	return out
}

// changeLine writes one change as every list of changes in dexter does, so
// ui.Printer.Change colors it: "+ what  value" (added), "− what" (removed),
// "~ what  old → new" (changed).
func changeLine(what, from, to string, hadFrom, hasTo bool) string {
	switch {
	case !hadFrom:
		return "+ " + what + "  " + to
	case !hasTo:
		return "− " + what
	}
	return "~ " + what + "  " + from + " → " + to
}
