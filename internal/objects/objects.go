// Package objects is the generic edit: the spec, labels and annotations of an
// object of an allowlisted kind (Service, Ingress, ...), edited as YAML.
//
// The edited text holds only what users own: metadata.labels,
// metadata.annotations (without the annotations tools manage) and spec. The
// patch is a JSON patch computed from the edit, path by path: each changed
// path is tested for its old value, so a change to a path you edit makes the
// patch fail, while a change elsewhere does not. Lists are compared and
// replaced whole, since an index is not a stable name for an item.
package objects

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// Kind is an allowlisted kind.
type Kind struct {
	// Name is the singular kubectl name, used in refs like service/api.
	Name string
	// Group is the API group, "" for the core group.
	Group string
	// Kind is the kind as the API server writes it.
	Kind string
	// Resource is the plural resource kubectl lists, with its group.
	Resource string
	// Title names the kind in lists.
	Title string
	// Hint describes one object of the kind in a list.
	Hint func(obj map[string]any) string
}

// Kinds is the allowlist of the generic edit. A kind that a dedicated feature
// covers leaves this list (see the dexter-add-feat skill).
var Kinds = []Kind{
	{Name: "service", Kind: "Service", Resource: "services", Title: "Service", Hint: serviceHint},
	{Name: "ingress", Group: "networking.k8s.io", Kind: "Ingress", Resource: "ingresses.networking.k8s.io", Title: "Ingress", Hint: ingressHint},
	{Name: "networkpolicy", Group: "networking.k8s.io", Kind: "NetworkPolicy", Resource: "networkpolicies.networking.k8s.io", Title: "NetworkPolicy", Hint: networkPolicyHint},
	{Name: "horizontalpodautoscaler", Group: "autoscaling", Kind: "HorizontalPodAutoscaler", Resource: "horizontalpodautoscalers.autoscaling", Title: "HorizontalPodAutoscaler", Hint: hpaHint},
	{Name: "poddisruptionbudget", Group: "policy", Kind: "PodDisruptionBudget", Resource: "poddisruptionbudgets.policy", Title: "PodDisruptionBudget", Hint: pdbHint},
	{Name: "cronjob", Group: "batch", Kind: "CronJob", Resource: "cronjobs.batch", Title: "CronJob", Hint: cronJobHint},
}

// KindNamed returns the allowlisted kind with the singular name.
func KindNamed(name string) (Kind, bool) {
	for _, k := range Kinds {
		if k.Name == name {
			return k, true
		}
	}
	return Kind{}, false
}

// KindOf returns the allowlisted kind of a ref like service/api.
func KindOf(ref string) (Kind, string, bool) {
	kind, name, ok := strings.Cut(ref, "/")
	if !ok || name == "" {
		return Kind{}, "", false
	}
	k, found := KindNamed(kind)
	return k, name, found
}

// KubectlRef is the ref kubectl is given: the kind with its group, so a
// custom resource with the same name never answers instead.
func (k Kind) KubectlRef(name string) string {
	if k.Group == "" {
		return k.Name + "/" + name
	}
	return k.Name + "." + k.Group + "/" + name
}

func serviceHint(obj map[string]any) string {
	spec, _ := obj["spec"].(map[string]any)
	typ, _ := spec["type"].(string)
	if typ == "" {
		typ = "ClusterIP"
	}
	var ports []string
	list, _ := spec["ports"].([]any)
	for _, p := range list {
		if m, ok := p.(map[string]any); ok {
			ports = append(ports, fmt.Sprint(m["port"]))
		}
	}
	if len(ports) == 0 {
		return typ
	}
	return typ + " · ports " + strings.Join(ports, ", ")
}

func specOf(obj map[string]any) map[string]any {
	spec, _ := obj["spec"].(map[string]any)
	return spec
}

func ingressHint(obj map[string]any) string {
	spec := specOf(obj)
	var hosts []string
	rules, _ := spec["rules"].([]any)
	for _, r := range rules {
		if m, ok := r.(map[string]any); ok {
			if h, _ := m["host"].(string); h != "" {
				hosts = append(hosts, h)
			}
		}
	}
	hint := "no host"
	if len(hosts) > 0 {
		hint = strings.Join(hosts, ", ")
	}
	if c, _ := spec["ingressClassName"].(string); c != "" {
		hint = c + " · " + hint
	}
	return hint
}

func networkPolicyHint(obj map[string]any) string {
	spec := specOf(obj)
	var types []string
	list, _ := spec["policyTypes"].([]any)
	for _, t := range list {
		types = append(types, fmt.Sprint(t))
	}
	sel, _ := spec["podSelector"].(map[string]any)
	labels, _ := sel["matchLabels"].(map[string]any)
	pods := "every pod"
	if len(labels) > 0 {
		var kv []string
		for k, v := range labels {
			kv = append(kv, fmt.Sprintf("%s=%v", k, v))
		}
		sort.Strings(kv)
		pods = strings.Join(kv, ",")
	}
	if len(types) == 0 {
		return pods
	}
	return strings.Join(types, "+") + " · " + pods
}

func hpaHint(obj map[string]any) string {
	spec := specOf(obj)
	ref, _ := spec["scaleTargetRef"].(map[string]any)
	return fmt.Sprintf("%s/%v · %v–%v replicas", strings.ToLower(fmt.Sprint(ref["kind"])), ref["name"], orOne(spec["minReplicas"]), spec["maxReplicas"])
}

func orOne(v any) any {
	if v == nil {
		return 1
	}
	return v
}

func pdbHint(obj map[string]any) string {
	spec := specOf(obj)
	if v, ok := spec["minAvailable"]; ok {
		return fmt.Sprintf("minAvailable %v", v)
	}
	if v, ok := spec["maxUnavailable"]; ok {
		return fmt.Sprintf("maxUnavailable %v", v)
	}
	return ""
}

// hiddenAnnotations are managed by tools: never shown, never patched.
var hiddenAnnotations = map[string]bool{
	"kubectl.kubernetes.io/last-applied-configuration": true,
	"deployment.kubernetes.io/revision":                true,
}

// Extract returns the editable text of an object, as `kubectl get -o yaml`
// prints it: metadata.labels and metadata.annotations (each only if the
// object has it), then spec, in the server's key order.
func Extract(raw []byte) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return "", fmt.Errorf("parsing the object: %w", err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return "", fmt.Errorf("parsing the object: not a mapping")
	}
	root := doc.Content[0]
	meta := &yaml.Node{Kind: yaml.MappingNode}
	if md := get(root, "metadata"); md != nil {
		if l := get(md, "labels"); l != nil {
			meta.Content = append(meta.Content, scalar("labels"), l)
		}
		if a := get(md, "annotations"); a != nil {
			shown := &yaml.Node{Kind: yaml.MappingNode, Style: a.Style}
			for i := 0; i+1 < len(a.Content); i += 2 {
				if !hiddenAnnotations[a.Content[i].Value] {
					shown.Content = append(shown.Content, a.Content[i], a.Content[i+1])
				}
			}
			if len(shown.Content) == 0 {
				shown.Style = yaml.FlowStyle
			}
			meta.Content = append(meta.Content, scalar("annotations"), shown)
		}
	}
	out := &yaml.Node{Kind: yaml.MappingNode}
	if len(meta.Content) > 0 {
		out.Content = append(out.Content, scalar("metadata"), meta)
	}
	spec := get(root, "spec")
	if spec == nil {
		return "", fmt.Errorf("the object has no spec")
	}
	out.Content = append(out.Content, scalar("spec"), spec)
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(out); err != nil {
		return "", err
	}
	_ = enc.Close()
	return b.String(), nil
}

func get(m *yaml.Node, key string) *yaml.Node {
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

func scalar(v string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: v} }

// Validate checks an edited text: only metadata (labels and annotations,
// with string values) and spec, which must be a mapping. The rest (the
// schema, immutable fields, admission webhooks) is the server dry run's.
func Validate(text string) []string {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil {
		return []string{"not valid YAML: " + err.Error()}
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return []string{"expected metadata: and spec: at the top"}
	}
	root := doc.Content[0]
	var problems []string
	for i := 0; i+1 < len(root.Content); i += 2 {
		k, v := root.Content[i], root.Content[i+1]
		switch k.Value {
		case "spec":
			if v.Kind != yaml.MappingNode {
				problems = append(problems, fmt.Sprintf("line %d: spec must be a mapping", v.Line))
			}
		case "metadata":
			problems = append(problems, metadataProblems(v)...)
		default:
			problems = append(problems, fmt.Sprintf("line %d: %q cannot be edited here: only metadata (labels, annotations) and spec", k.Line, k.Value))
		}
	}
	if get(root, "spec") == nil {
		problems = append(problems, "spec is missing: keep it, the object needs it")
	}
	return problems
}

func metadataProblems(md *yaml.Node) []string {
	if md.Kind != yaml.MappingNode {
		return []string{fmt.Sprintf("line %d: metadata must hold labels: and annotations:", md.Line)}
	}
	var problems []string
	for i := 0; i+1 < len(md.Content); i += 2 {
		k, v := md.Content[i], md.Content[i+1]
		if k.Value != "labels" && k.Value != "annotations" {
			problems = append(problems, fmt.Sprintf("line %d: metadata.%s cannot be edited here: only labels and annotations", k.Line, k.Value))
			continue
		}
		if v.Tag == "!!null" {
			continue
		}
		if v.Kind != yaml.MappingNode {
			problems = append(problems, fmt.Sprintf("line %d: %s must map names to values", v.Line, k.Value))
			continue
		}
		for j := 0; j+1 < len(v.Content); j += 2 {
			name, val := v.Content[j], v.Content[j+1]
			if val.Kind != yaml.ScalarNode || val.Tag != "!!str" {
				problems = append(problems, fmt.Sprintf("line %d: %s %q needs a string value: quote it, like %q", val.Line, strings.TrimSuffix(k.Value, "s"), name.Value, val.Value))
			}
		}
	}
	return problems
}

// tree decodes a text as JSON decodes it, so values compare alike.
func tree(text string) (map[string]any, error) {
	var v any
	if err := yaml.Unmarshal([]byte(text), &v); err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]any{}
	}
	return m, nil
}

// Same reports whether two texts hold the same values.
func Same(a, b string) bool {
	ta, err1 := tree(a)
	tb, err2 := tree(b)
	if err1 != nil || err2 != nil {
		return a == b
	}
	return reflect.DeepEqual(ta, tb)
}

// Op is one JSON patch operation.
type Op struct {
	Op    string `json:"op"`
	Path  string `json:"path"`
	Value any    `json:"value,omitempty"`
}

// absent is the value a test operation gives a path that must not exist: the
// API server takes a missing path as null. It is written out, as omitempty
// would drop a nil.
var absent = json.RawMessage("null")

// Diff returns the JSON patch that turns before into after, path by path.
// With guarded, each changed or removed path is first tested for its value in
// before, and each added path for being absent: add alone would replace what
// someone else added there meanwhile. Removing labels: or annotations:
// removes the keys shown, never the hidden annotations.
func Diff(before, after string, guarded bool) ([]Op, error) {
	b, err := tree(before)
	if err != nil {
		return nil, fmt.Errorf("before: %w", err)
	}
	a, err := tree(after)
	if err != nil {
		return nil, fmt.Errorf("after: %w", err)
	}
	// metadata always exists on the object, even when the text shows none:
	// the patch must descend into it, never add or remove it whole (that
	// would replace the object's name and namespace).
	bm, _ := b["metadata"].(map[string]any)
	if bm == nil {
		bm = map[string]any{}
		b["metadata"] = bm
	}
	am, _ := a["metadata"].(map[string]any)
	if am == nil {
		am = map[string]any{}
		a["metadata"] = am
	}
	// A labels: or annotations: deleted from the text means none of the keys
	// shown, not the whole map (which may hold hidden annotations).
	for _, k := range []string{"labels", "annotations"} {
		if _, had := bm[k]; had {
			if v, has := am[k]; !has || v == nil {
				am[k] = map[string]any{}
			}
		}
	}
	var ops []Op
	diff("", b, a, guarded, &ops)
	return ops, nil
}

func diff(path string, b, a any, guarded bool, ops *[]Op) {
	if reflect.DeepEqual(b, a) {
		return
	}
	bm, bok := b.(map[string]any)
	am, aok := a.(map[string]any)
	if bok && aok {
		for _, k := range unionKeys(bm, am) {
			p := path + "/" + escape(k)
			bv, had := bm[k]
			av, has := am[k]
			switch {
			case had && !has:
				if guarded {
					*ops = append(*ops, Op{Op: "test", Path: p, Value: bv})
				}
				*ops = append(*ops, Op{Op: "remove", Path: p})
			case !had && has:
				if guarded {
					*ops = append(*ops, Op{Op: "test", Path: p, Value: absent})
				}
				*ops = append(*ops, Op{Op: "add", Path: p, Value: av})
			default:
				diff(p, bv, av, guarded, ops)
			}
		}
		return
	}
	if guarded {
		*ops = append(*ops, Op{Op: "test", Path: path, Value: b})
	}
	*ops = append(*ops, Op{Op: "replace", Path: path, Value: a})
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

// escape writes a key as a JSON pointer part.
func escape(k string) string {
	return strings.ReplaceAll(strings.ReplaceAll(k, "~", "~0"), "/", "~1")
}

func unescape(p string) string {
	return strings.ReplaceAll(strings.ReplaceAll(p, "~1", "/"), "~0", "~")
}

// Patch returns the JSON patch document that turns before into after.
func Patch(before, after string, guarded bool) ([]byte, error) {
	ops, err := Diff(before, after, guarded)
	if err != nil {
		return nil, err
	}
	if ops == nil {
		ops = []Op{}
	}
	return json.MarshalIndent(ops, "", "  ")
}

// Changes lists what differs between two texts, one line per changed path,
// like "~ spec.type  ClusterIP → LoadBalancer", "+ metadata.labels.team  core"
// or "− spec.externalName". Unlike the patch, lists are compared item by item
// (spec.ports.0.port, + spec.ports.1), so a line says what changed.
func Changes(before, after string) []string {
	var out []string
	walk(before, after, func(kind, path string, from, to any) {
		switch kind {
		case "add":
			out = append(out, "+ "+path+"  "+short(to))
		case "remove":
			out = append(out, "− "+path)
		default:
			out = append(out, "~ "+path+"  "+short(from)+" → "+short(to))
		}
	})
	return out
}

// ChangedPaths lists the dotted paths two texts differ at, lists item by item
// as in Changes.
func ChangedPaths(before, after string) []string {
	var out []string
	walk(before, after, func(_, path string, _, _ any) { out = append(out, path) })
	return out
}

func walk(before, after string, emit func(kind, path string, from, to any)) {
	b, err1 := tree(before)
	a, err2 := tree(after)
	if err1 != nil || err2 != nil {
		return
	}
	var rec func(path string, b, a any)
	rec = func(path string, b, a any) {
		if reflect.DeepEqual(b, a) {
			return
		}
		join := func(k string) string {
			if path == "" {
				return k
			}
			return path + "." + k
		}
		if bm, ok := b.(map[string]any); ok {
			if am, ok := a.(map[string]any); ok {
				for _, k := range unionKeys(bm, am) {
					bv, had := bm[k]
					av, has := am[k]
					switch {
					case had && !has:
						emit("remove", join(k), bv, nil)
					case !had && has:
						emit("add", join(k), nil, av)
					default:
						rec(join(k), bv, av)
					}
				}
				return
			}
		}
		if bl, ok := b.([]any); ok {
			if al, ok := a.([]any); ok {
				for i := 0; i < max(len(bl), len(al)); i++ {
					switch {
					case i >= len(al):
						emit("remove", join(fmt.Sprint(i)), bl[i], nil)
					case i >= len(bl):
						emit("add", join(fmt.Sprint(i)), nil, al[i])
					default:
						rec(join(fmt.Sprint(i)), bl[i], al[i])
					}
				}
				return
			}
		}
		emit("replace", path, b, a)
	}
	rec("", b, a)
}

func dotted(path string) string {
	parts := strings.Split(strings.TrimPrefix(path, "/"), "/")
	for i, p := range parts {
		parts[i] = unescape(p)
	}
	return strings.Join(parts, ".")
}

// short writes a value on one line, cut at 60 characters.
func short(v any) string {
	var s string
	if str, ok := v.(string); ok {
		s = str
	} else {
		b, _ := json.Marshal(v)
		s = string(b)
	}
	if r := []rune(s); len(r) > 60 {
		s = string(r[:59]) + "…"
	}
	return s
}

// Value returns the value at a dotted path of a text, nil if absent.
func Value(text, dottedPath string) any {
	t, err := tree(text)
	if err != nil {
		return nil
	}
	var cur any = t
	for _, p := range strings.Split(dottedPath, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[p]
	}
	return cur
}
