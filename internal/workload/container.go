package workload

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/felipeatsix/dexter/internal/content"
)

// Sections are the parts of a container that "edit a container" edits, in
// the order the edited file holds them.
var Sections = []string{"image", "env", "envFrom", "resources"}

// FileName names a container's edited text in the run folder.
func FileName(container string) string { return container + ".yaml" }

// Edit is a parsed container text: the sections it holds, as JSON values
// (an empty list or object, which the API server drops, is nil), and the
// resources parsed for their checks.
type Edit struct {
	Values    map[string]any
	Resources Resources
}

// Has reports whether the text holds a section.
func (e Edit) Has(section string) bool {
	_, ok := e.Values[section]
	return ok
}

// value returns a section of the container as stored, nil if absent or empty.
func (c Container) value(section string) any {
	v := c.Raw[section]
	if empty(v) {
		return nil
	}
	return v
}

// Text is the container's sections, the ones given, as dexter edits them.
// An absent env or envFrom is written [], an absent image "".
func (c Container) Text(sections []string) string {
	root := &yaml.Node{Kind: yaml.MappingNode}
	for _, s := range Sections {
		if !slices.Contains(sections, s) {
			continue
		}
		var val *yaml.Node
		switch s {
		case "resources":
			val = resourcesNode(c.Resources())
		case "image":
			img, _ := c.Raw["image"].(string)
			val = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: img}
		default:
			val = &yaml.Node{}
			v := c.value(s)
			if v == nil {
				v = []any{}
			}
			if err := val.Encode(v); err != nil {
				continue
			}
			if v, ok := v.([]any); ok && len(v) == 0 {
				val.Style = yaml.FlowStyle
			}
		}
		root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: s}, val)
	}
	return encode(root)
}

// Hint describes a section of the container in a few words, for the list of
// sections.
func (c Container) Hint(section string) string {
	switch section {
	case "image":
		img, _ := c.Raw["image"].(string)
		return img
	case "env":
		list, _ := c.Raw["env"].([]any)
		return plural(len(list), "variable")
	case "envFrom":
		list, _ := c.Raw["envFrom"].([]any)
		return plural(len(list), "source")
	case "resources":
		return resourcesSummary(c.Resources())
	}
	return ""
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// ParseText reads a container text: only the sections of Sections, each in
// its shape. Every problem found is returned.
func ParseText(text string) (Edit, []string) {
	e := Edit{Values: map[string]any{}, Resources: emptyResources()}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return e, []string{"not valid YAML: " + err.Error()}
	}
	if len(doc.Content) == 0 {
		return e, nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return e, []string{"expected sections such as image: and env: at the top"}
	}
	var problems []string
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, val := root.Content[i], root.Content[i+1]
		var p []string
		switch key.Value {
		case "image":
			p = imageProblems(val)
			if len(p) == 0 {
				e.Values["image"] = val.Value
			}
		case "env":
			p = envProblems(val)
		case "envFrom":
			p = envFromProblems(val)
		case "resources":
			e.Resources, p = parseResourcesNode(val)
			if len(p) == 0 {
				e.Values["resources"] = resourcesValue(e.Resources)
			}
		default:
			p = []string{fmt.Sprintf("line %d: %q cannot be edited here: only %s", key.Line, key.Value, strings.Join(Sections, ", "))}
		}
		if (key.Value == "env" || key.Value == "envFrom") && len(p) == 0 {
			var v any
			if err := val.Decode(&v); err == nil {
				if jv, err := jsonValue(v); err == nil {
					if empty(jv) {
						jv = nil
					}
					e.Values[key.Value] = jv
				}
			}
		}
		problems = append(problems, p...)
	}
	return e, problems
}

// resourcesValue is resources as the JSON the API server stores, nil when
// empty.
func resourcesValue(r Resources) any {
	v := map[string]any{}
	for k, o := range r.Other {
		v[k] = o
	}
	for name, m := range map[string]map[string]string{"requests": r.Requests, "limits": r.Limits} {
		if len(m) > 0 {
			sec := map[string]any{}
			for k, q := range m {
				sec[k] = q
			}
			v[name] = sec
		}
	}
	if len(v) == 0 {
		return nil
	}
	return v
}

// imageRE is an image reference: [registry[:port]/]path[:tag][@digest].
var imageRE = regexp.MustCompile(`^(?:[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?(?:\.[a-zA-Z0-9](?:[a-zA-Z0-9-]*[a-zA-Z0-9])?)*(?::[0-9]+)?/)?[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*(?::[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(?:@sha256:[a-f0-9]{64})?$`)

func imageProblems(val *yaml.Node) []string {
	if val.Kind != yaml.ScalarNode || val.Value == "" {
		return []string{fmt.Sprintf("line %d: image needs a reference, like registry/app:1.4.2", val.Line)}
	}
	if !imageRE.MatchString(val.Value) {
		return []string{fmt.Sprintf("line %d: %q is not an image reference, like registry/app:1.4.2", val.Line, val.Value)}
	}
	return nil
}

// imageWarnings are the risks of an image change.
func imageWarnings(before, after string) []string {
	var w []string
	ref := after
	if i := strings.LastIndex(ref, "/"); i >= 0 {
		ref = ref[i+1:]
	}
	switch {
	case strings.Contains(after, "@"):
	case !strings.Contains(ref, ":"):
		w = append(w, "image "+after+" has no tag: it pulls latest, whatever latest is when a pod starts")
	case strings.HasSuffix(ref, ":latest"):
		w = append(w, "image "+after+" uses the latest tag: each new pod may run another version")
	}
	if strings.Contains(before, "@") && !strings.Contains(after, "@") {
		w = append(w, "the image was pinned by digest; now only by tag, which can move")
	}
	return w
}

func envProblems(val *yaml.Node) []string {
	if val.Tag == "!!null" {
		return nil
	}
	if val.Kind != yaml.SequenceNode {
		return []string{fmt.Sprintf("line %d: env must be a list, like - name: LOG_LEVEL", val.Line)}
	}
	var problems []string
	seen := map[string]bool{}
	for _, item := range val.Content {
		if item.Kind != yaml.MappingNode {
			problems = append(problems, fmt.Sprintf("line %d: each env entry needs name: and value: (or valueFrom:)", item.Line))
			continue
		}
		name := mapValue(item, "name")
		switch {
		case name == nil || name.Value == "":
			problems = append(problems, fmt.Sprintf("line %d: each env entry needs a name", item.Line))
			continue
		case strings.Contains(name.Value, "="):
			problems = append(problems, fmt.Sprintf("line %d: env name %q cannot contain =", name.Line, name.Value))
		case seen[name.Value]:
			problems = append(problems, fmt.Sprintf("line %d: %s is set twice", name.Line, name.Value))
		}
		seen[name.Value] = true
		v, from := mapValue(item, "value"), mapValue(item, "valueFrom")
		switch {
		case v != nil && from != nil:
			problems = append(problems, fmt.Sprintf("line %d: %s has both value and valueFrom: keep one", item.Line, name.Value))
		case v != nil && (v.Kind != yaml.ScalarNode || (v.Tag != "!!str" && v.Tag != "!!null")):
			problems = append(problems, fmt.Sprintf("line %d: %s needs a string value: quote it, like %q", v.Line, name.Value, v.Value))
		case from != nil:
			problems = append(problems, valueFromProblems(name.Value, from)...)
		}
		for j := 0; j+1 < len(item.Content); j += 2 {
			if k := item.Content[j].Value; k != "name" && k != "value" && k != "valueFrom" {
				problems = append(problems, fmt.Sprintf("line %d: %s: unknown field %q", item.Content[j].Line, name.Value, k))
			}
		}
	}
	return problems
}

var valueFromKinds = []string{"configMapKeyRef", "secretKeyRef", "fieldRef", "resourceFieldRef"}

func valueFromProblems(name string, from *yaml.Node) []string {
	if from.Kind != yaml.MappingNode || len(from.Content) != 2 || !slices.Contains(valueFromKinds, from.Content[0].Value) {
		return []string{fmt.Sprintf("line %d: %s: valueFrom needs exactly one of %s", from.Line, name, strings.Join(valueFromKinds, ", "))}
	}
	ref := from.Content[1]
	switch from.Content[0].Value {
	case "configMapKeyRef", "secretKeyRef":
		if n, k := mapValue(ref, "name"), mapValue(ref, "key"); n == nil || n.Value == "" || k == nil || k.Value == "" {
			return []string{fmt.Sprintf("line %d: %s: %s needs name: and key:", ref.Line, name, from.Content[0].Value)}
		}
	}
	return nil
}

func envFromProblems(val *yaml.Node) []string {
	if val.Tag == "!!null" {
		return nil
	}
	if val.Kind != yaml.SequenceNode {
		return []string{fmt.Sprintf("line %d: envFrom must be a list, like - configMapRef: {name: api-config}", val.Line)}
	}
	var problems []string
	for _, item := range val.Content {
		cm, sec := mapValue(item, "configMapRef"), mapValue(item, "secretRef")
		if item.Kind != yaml.MappingNode || (cm == nil) == (sec == nil) {
			problems = append(problems, fmt.Sprintf("line %d: each envFrom entry needs one configMapRef: or secretRef:", item.Line))
			continue
		}
		ref := cm
		if ref == nil {
			ref = sec
		}
		if n := mapValue(ref, "name"); n == nil || n.Value == "" {
			problems = append(problems, fmt.Sprintf("line %d: envFrom needs the name of the ConfigMap or Secret", ref.Line))
		}
	}
	return problems
}

func mapValue(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// Validate checks a container text. Each section of required must be there
// (env: [] removes every variable; deleting env: is refused, as it would be
// unclear). Then each section's checks: the image reference, env and envFrom
// entries, resources' quantities and limits.
func Validate(text string, required []string) []content.Check {
	e, problems := ParseText(text)
	var checks []content.Check
	for _, s := range required {
		if !e.HasSection(text, s) {
			hint := s + ": []"
			if s == "resources" {
				hint = "resources: {}"
			} else if s == "image" {
				hint = "the image"
			}
			problems = append(problems, fmt.Sprintf("%s is missing: keep it (write %s to empty it)", s, hint))
		}
	}
	for _, p := range problems {
		checks = append(checks, content.Check{Msg: p})
	}
	if len(problems) > 0 {
		return checks
	}
	if e.HasSection(text, "resources") {
		checks = append(checks, resourcesChecks(e.Resources, nil)...)
	}
	return checks
}

// HasSection reports whether text holds the key of a section, even empty.
func (e Edit) HasSection(text, section string) bool {
	if e.Has(section) {
		return true
	}
	var doc yaml.Node
	if yaml.Unmarshal([]byte(text), &doc) != nil || len(doc.Content) == 0 {
		return false
	}
	return mapValue(doc.Content[0], section) != nil
}

// Warnings are the checks that pass with a caveat, comparing before and
// after: an image without a tag, or no longer pinned by digest.
func Warnings(before, after string) []content.Check {
	b, _ := ParseText(before)
	a, _ := ParseText(after)
	bi, _ := b.Values["image"].(string)
	ai, _ := a.Values["image"].(string)
	var checks []content.Check
	if ai != "" && ai != bi {
		for _, w := range imageWarnings(bi, ai) {
			checks = append(checks, content.Check{OK: true, Warn: true, Msg: w})
		}
	}
	return checks
}

// sameSection reports whether two values of a section mean the same.
func sameSection(section string, a, b any) bool {
	if section == "resources" {
		ra, _ := a.(map[string]any)
		rb, _ := b.(map[string]any)
		return sameResources(resourcesOf(ra), resourcesOf(rb))
	}
	if empty(a) && empty(b) {
		return true
	}
	return reflect.DeepEqual(a, b)
}

// Same reports whether two container texts set the same values: quantities by
// value, an empty list as no list.
func Same(a, b string) bool {
	ea, pa := ParseText(a)
	eb, pb := ParseText(b)
	if len(pa) > 0 || len(pb) > 0 {
		return a == b
	}
	for _, s := range Sections {
		if ea.HasSection(a, s) != eb.HasSection(b, s) || !sameSection(s, ea.Values[s], eb.Values[s]) {
			return false
		}
	}
	return true
}

// Summary describes a container text in one line.
func Summary(text string) string {
	e, problems := ParseText(text)
	if len(problems) > 0 {
		return "not valid"
	}
	var parts []string
	for _, s := range Sections {
		if !e.HasSection(text, s) {
			continue
		}
		switch s {
		case "image":
			parts = append(parts, "image "+fmt.Sprint(e.Values["image"]))
		case "env", "envFrom":
			list, _ := e.Values[s].([]any)
			what := "variable"
			if s == "envFrom" {
				what = "source"
			}
			parts = append(parts, s+" "+plural(len(list), what))
		case "resources":
			parts = append(parts, "resources "+resourcesSummary(e.Resources))
		}
	}
	return strings.Join(parts, " · ")
}

// Changes lists what differs between two container texts, one line each, in
// the form of every list of changes (see changeLine): "~ image  api:1.4.1 →
// api:1.4.2", "~ env LOG_LEVEL  "info" → "debug"", "+ env FEATURE_X  "on"",
// "− envFrom secretRef db", "~ requests.cpu  250m → 500m".
func Changes(before, after string) []string {
	b, _ := ParseText(before)
	a, _ := ParseText(after)
	var out []string
	if bi, ai := fmt.Sprint(b.Values["image"]), fmt.Sprint(a.Values["image"]); a.Has("image") && bi != ai {
		out = append(out, changeLine("image", bi, ai, true, true))
	}
	out = append(out, envChanges(b.Values["env"], a.Values["env"], a.HasSection(after, "env"))...)
	out = append(out, envFromChanges(b.Values["envFrom"], a.Values["envFrom"], a.HasSection(after, "envFrom"))...)
	if a.HasSection(after, "resources") {
		out = append(out, resourcesChanges(b.Resources, a.Resources)...)
	}
	return out
}

func envChanges(before, after any, present bool) []string {
	if !present {
		return nil
	}
	b := envByName(before)
	a := envByName(after)
	var out []string
	var names []string
	for n := range b {
		names = append(names, n)
	}
	for n := range a {
		if _, ok := b[n]; !ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		bv, had := b[n]
		av, has := a[n]
		switch {
		case had && !has:
			out = append(out, changeLine("env "+n, "", "", true, false))
		case !had && has:
			out = append(out, changeLine("env "+n, "", envShow(av), false, true))
		case !reflect.DeepEqual(bv, av):
			out = append(out, changeLine("env "+n, envShow(bv), envShow(av), true, true))
		}
	}
	if len(out) == 0 && !reflect.DeepEqual(envOrder(before), envOrder(after)) {
		out = append(out, "~ env  order changed (it matters for $(VAR) references)")
	}
	return out
}

func envByName(v any) map[string]map[string]any {
	out := map[string]map[string]any{}
	list, _ := v.([]any)
	for _, it := range list {
		if m, ok := it.(map[string]any); ok {
			out[fmt.Sprint(m["name"])] = m
		}
	}
	return out
}

func envOrder(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, it := range list {
		if m, ok := it.(map[string]any); ok {
			out = append(out, fmt.Sprint(m["name"]))
		}
	}
	return out
}

// envShow shows an env entry's value; a reference as the reference only.
func envShow(e map[string]any) string {
	if from, ok := e["valueFrom"].(map[string]any); ok {
		for _, k := range valueFromKinds {
			if ref, ok := from[k].(map[string]any); ok {
				switch k {
				case "configMapKeyRef":
					return fmt.Sprintf("from configmap %v/%v", ref["name"], ref["key"])
				case "secretKeyRef":
					return fmt.Sprintf("from secret %v/%v", ref["name"], ref["key"])
				}
				b, _ := json.Marshal(ref)
				return "from " + k + " " + string(b)
			}
		}
	}
	return fmt.Sprintf("%q", fmt.Sprint(orEmpty(e["value"])))
}

func orEmpty(v any) any {
	if v == nil {
		return ""
	}
	return v
}

func envFromChanges(before, after any, present bool) []string {
	if !present {
		return nil
	}
	show := func(v any) []string {
		var out []string
		list, _ := v.([]any)
		for _, it := range list {
			m, _ := it.(map[string]any)
			for _, k := range []string{"configMapRef", "secretRef"} {
				if ref, ok := m[k].(map[string]any); ok {
					s := k + " " + fmt.Sprint(ref["name"])
					if p, _ := m["prefix"].(string); p != "" {
						s += " (prefix " + p + ")"
					}
					out = append(out, s)
				}
			}
		}
		return out
	}
	b, a := show(before), show(after)
	var out []string
	for _, s := range b {
		if !slices.Contains(a, s) {
			out = append(out, "− envFrom "+s)
		}
	}
	for _, s := range a {
		if !slices.Contains(b, s) {
			out = append(out, "+ envFrom "+s)
		}
	}
	return out
}

// Patch returns the JSON patch that sets the sections text holds, as read in
// c. It tests the container's name at its index, so it never lands on
// another container; with guarded it also tests the stored value of each
// section it changes (null for a section the container does not have), so a
// change to that section since dexter read it makes the patch fail, while a
// change to another section does not. A section the text does not hold is
// never touched.
func Patch(c Container, text string, guarded bool) ([]byte, error) {
	e, problems := ParseText(text)
	if len(problems) > 0 {
		return nil, fmt.Errorf("container: %s", strings.Join(problems, "; "))
	}
	base := fmt.Sprintf("/spec/template/spec/containers/%d", c.Index)
	ops := []map[string]any{{"op": "test", "path": base + "/name", "value": c.Name}}
	for _, s := range Sections {
		if !e.HasSection(text, s) {
			continue
		}
		old, present := c.Raw[s]
		newV := e.Values[s]
		if sameSection(s, old, newV) {
			continue
		}
		if guarded {
			// As stored: an empty section, like resources: {}, is not null.
			ops = append(ops, map[string]any{"op": "test", "path": base + "/" + s, "value": old})
		}
		switch {
		case newV == nil && present:
			ops = append(ops, map[string]any{"op": "remove", "path": base + "/" + s})
		case newV != nil:
			ops = append(ops, map[string]any{"op": "add", "path": base + "/" + s, "value": newV})
		}
	}
	return json.MarshalIndent(ops, "", "  ")
}

// RollbackPatch returns the unguarded patch that puts the sections of orig
// back once updated is live: only the sections that differ.
func RollbackPatch(c Container, orig, updated string) ([]byte, error) {
	o, p1 := ParseText(orig)
	u, p2 := ParseText(updated)
	if len(p1)+len(p2) > 0 {
		return nil, fmt.Errorf("container: %s", strings.Join(append(p1, p2...), "; "))
	}
	base := fmt.Sprintf("/spec/template/spec/containers/%d", c.Index)
	ops := []map[string]any{{"op": "test", "path": base + "/name", "value": c.Name}}
	for _, s := range Sections {
		if !o.HasSection(orig, s) || sameSection(s, o.Values[s], u.Values[s]) {
			continue
		}
		switch {
		case o.Values[s] == nil && u.Values[s] != nil:
			ops = append(ops, map[string]any{"op": "remove", "path": base + "/" + s})
		case o.Values[s] != nil:
			ops = append(ops, map[string]any{"op": "add", "path": base + "/" + s, "value": o.Values[s]})
		}
	}
	return json.MarshalIndent(ops, "", "  ")
}

// SectionsOf lists the sections a text holds, in Sections' order.
func SectionsOf(text string) []string {
	e, _ := ParseText(text)
	var out []string
	for _, s := range Sections {
		if e.HasSection(text, s) {
			out = append(out, s)
		}
	}
	return out
}

// FromResourcesText turns the text of an "edit resources" run (requests,
// limits and claims at the top) into a container text with one section,
// resources, so those runs can still be rolled back and resumed.
func FromResourcesText(text string) string {
	if strings.TrimSpace(text) == "" {
		return "resources: {}\n"
	}
	var b strings.Builder
	b.WriteString("resources:\n")
	for _, l := range strings.SplitAfter(strings.TrimRight(text, "\n")+"\n", "\n") {
		if l != "" {
			b.WriteString("  " + l)
		}
	}
	return b.String()
}

// EnvRefs lists the ConfigMaps and Secrets a container text's env and envFrom
// read: kind ("configmap" or "secret"), name, key ("" for envFrom) and
// whether the reference is optional.
type EnvRef struct {
	Kind, Name, Key string
	Optional        bool
}

// Refs returns the references of a text's env and envFrom.
func Refs(text string) []EnvRef {
	e, _ := ParseText(text)
	var out []EnvRef
	list, _ := e.Values["env"].([]any)
	for _, it := range list {
		m, _ := it.(map[string]any)
		from, _ := m["valueFrom"].(map[string]any)
		for k, kind := range map[string]string{"configMapKeyRef": "configmap", "secretKeyRef": "secret"} {
			if ref, ok := from[k].(map[string]any); ok {
				opt, _ := ref["optional"].(bool)
				out = append(out, EnvRef{Kind: kind, Name: fmt.Sprint(ref["name"]), Key: fmt.Sprint(ref["key"]), Optional: opt})
			}
		}
	}
	list, _ = e.Values["envFrom"].([]any)
	for _, it := range list {
		m, _ := it.(map[string]any)
		for k, kind := range map[string]string{"configMapRef": "configmap", "secretRef": "secret"} {
			if ref, ok := m[k].(map[string]any); ok {
				opt, _ := ref["optional"].(bool)
				out = append(out, EnvRef{Kind: kind, Name: fmt.Sprint(ref["name"]), Optional: opt})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Kind+out[i].Name+out[i].Key < out[j].Kind+out[j].Name+out[j].Key
	})
	return out
}
