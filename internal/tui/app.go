// Package tui is dexter's interactive front end: the welcome menu, the
// namespace, ConfigMap and workload prompts, the job, target and container
// pickers, and the list of previous runs.
package tui

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/felipeatsix/dexter/internal/content"
	"github.com/felipeatsix/dexter/internal/editor"
	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/objects"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/promcfg"
	"github.com/felipeatsix/dexter/internal/ui"
	"github.com/felipeatsix/dexter/internal/workload"
)

// Feature identifies a menu entry.
type Feature int

const (
	RemoveJobs Feature = iota
	RemoveTargets
	EditKey
	EditContainer
	EditObject
	Restore
	Resume
	// Exit leaves dexter; Ctrl+C does too.
	Exit
)

// Result is what the user chose. A nil Result means they picked Exit or
// pressed Ctrl+C.
type Result struct {
	Feature   Feature
	Namespace string
	ConfigMap string
	Key       string
	// Workload, like deployment/api, Container and the Sections picked
	// (image, env, envFrom, resources): EditContainer.
	Workload  string
	Container string
	Sections  []string
	// Resource, like service/api: EditObject.
	Resource string
	Jobs     []string            // RemoveJobs
	Targets  []promcfg.JobTarget // RemoveTargets
	Run      pipeline.RunMeta    // Restore, Resume
	// RawYAML is the ConfigMap (or workload) exactly as fetched when the
	// choice was made; it becomes the backup, and the patch is guarded
	// against changes made since.
	RawYAML []byte
	CM      *kube.ConfigMap // nil for a workload
	// Kube is the client of the context the home screen showed: the one
	// dexter started with, or the one the user switched to.
	Kube *kube.Client
	// Editor is the editor files open in, as picked on the home screen.
	Editor editor.Editor
}

type feature struct {
	id          Feature
	title, desc string
}

// editKeyTitle names the "edit a key" feature, which the Prometheus features
// point to for a broken Prometheus config.
const editKeyTitle = "ConfigMap · edit a key"

var features = []feature{
	{EditObject, "Object · edit spec",
		"The spec, labels and annotations of a Service, Ingress, NetworkPolicy, HorizontalPodAutoscaler, PodDisruptionBudget or CronJob, in your editor; the server dry run checks it, then a guarded patch and a rollback."},
	{EditKey, editKeyTitle,
		"Open one key of any ConfigMap in your editor as a normal file; then validate, diff, dry run and patch, with a rollback."},
	{RemoveJobs, "Prometheus ConfigMap · remove scrape jobs",
		"Backup, remove the jobs you pick, check, dry run, patch, reload Prometheus, and get a rollback."},
	{RemoveTargets, "Prometheus ConfigMap · remove targets",
		"Remove static targets from jobs, with the relabel rules that applied only to them."},
	{EditContainer, "Workload · edit a container",
		"The image, env, envFrom or resources of one container of a Deployment, StatefulSet or DaemonSet, in your editor; what you pick lands in one patch and one rollout, with a rollback."},
	{Resume, "Resume a pending run",
		"Continue a run stopped before its patch, from its saved work, through the same checks, dry run and confirmation."},
	{Restore, "Rollback a previous run",
		"Put back what a previous dexter run replaced, for any feature, through the same checks and dry run."},
	{Exit, "Exit", "Leave dexter."},
}

var banner = []string{
	`     _           _            `,
	`  __| | _____  _| |_ ___ _ __ `,
	" / _` |/ _ \\ \\/ / __/ _ \\ '__|",
	`| (_| |  __/>  <| ||  __/ |   `,
	` \__,_|\___/_/\_\\__\___|_|   `,
}

type phase int

const (
	phaseMenu phase = iota
	phaseNamespace
	phaseConfigMap
	phaseLoading
	phaseKey
	phasePick
	phaseRuns
	phaseKind
	phaseContexts
	phaseConfirmContext
	phaseEditors
)

type loadedMsg struct {
	raw  []byte
	cm   *kube.ConfigMap
	keys []string
}

type loadErrMsg struct{ err error }

type runsMsg struct {
	runs []pipeline.RunMeta
	err  error
}

type nsListMsg struct {
	names []string
	err   error
}

type cmListMsg struct {
	cms []kube.ConfigMap
	err error
}

type wlListMsg struct {
	ws  []kube.Workload
	err error
}

type objListMsg struct {
	items []map[string]any
	err   error
}

type objLoadedMsg struct{ raw []byte }

type wlLoadedMsg struct {
	raw []byte
	obj *workload.Object
}

type model struct {
	kube    *kube.Client
	version string
	baseDir string
	phase   phase
	width   int
	height  int
	err     string

	menuCursor int
	feature    Feature
	spinner    spinner.Model
	loading    string // what the spinner waits for
	notice     string // a non-blocking warning, such as a fallback to typing

	// Namespace and object (a ConfigMap, or a workload for EditContainer)
	// are chosen from lists; if listing fails (for example RBAC forbids
	// listing namespaces) the user types the name. The chosen names are kept
	// in the inputs either way.
	nsPicker  picker
	objPicker picker
	// cmHidden counts the ConfigMaps left out of the list because they hold
	// no valid Prometheus config (Prometheus features only).
	cmHidden int
	nsTyped  bool
	objTyped bool
	nsInput  textinput.Model
	objInput textinput.Model

	raw        []byte
	cm         *kube.ConfigMap
	keys       []string
	keyCursor  int
	key        string
	picker     picker
	targets    []promcfg.JobTarget // picker rows, for RemoveTargets
	wl         *workload.Object    // EditContainer: the workload; keys are its containers
	kindCursor int
	objKind    objects.Kind // EditObject: the kind picked

	runs      []pipeline.RunMeta
	runCursor int

	result *Result

	// Switching contexts from the home screen (contexts.go).
	prod        *regexp.Regexp // context names that look like production
	ctxPicker   picker
	pending     *kube.Client // a production context waiting for yes
	prodWarning string       // the headline of the yes screen, picked at random
	// The editor files open in, picked with e (editors.go).
	editor       editor.Editor
	installed    map[string]bool // known editors installed, by ID
	settingsPath string          // where the editor picked is remembered
	edPicker     picker

	// pendingRuns and rollbackRuns are counted when the home screen opens,
	// for its runs panel.
	pendingRuns, rollbackRuns int

	// unconfirmed: dexter started on a production context that has not had
	// its yes yet; the home screen is not shown until it has.
	unconfirmed bool
	confirm     textinput.Model
	done        string // what just happened, shown on the home screen
	doneWarn    bool   // done calls for care: shown with ⚠, not ✔
}

// Options are the home screen's settings.
type Options struct {
	// Production matches the context names that look like production; nil
	// means DefaultProduction.
	Production *regexp.Regexp
	// ConfirmStart, when the context looks like production, opens on the
	// [yes] screen before the home screen: dexter sets it for its first home
	// screen only.
	ConfirmStart bool
	// Editor is the editor files open in; SettingsPath is where a new pick
	// is remembered.
	Editor       editor.Editor
	SettingsPath string
}

// Run shows the TUI and returns the user's choices, or nil if they left. The
// Result carries the context the home screen showed in Kube: the user may
// have switched.
func Run(k *kube.Client, version, baseDir string, o Options) (*Result, error) {
	m := newModel(k, version, baseDir)
	if o.Production != nil {
		m.prod = o.Production
	}
	if o.Editor.Name != "" {
		m.editor = o.Editor
	}
	m.settingsPath = o.SettingsPath
	if o.ConfirmStart && m.isProduction(k.Context()) {
		m.confirmStart()
	}
	// The input is /dev/tty, not stdin: on macOS only a /dev/tty read stops
	// when the program quits. A read left on stdin would swallow the next line
	// typed after the menu (an answer to the run, or the next menu's keys).
	final, err := tea.NewProgram(m, tea.WithAltScreen(), tea.WithInputTTY()).Run()
	if err != nil {
		return nil, err
	}
	fm := final.(*model)
	if fm.result != nil {
		fm.result.Kube, fm.result.Editor = fm.kube, fm.editor
	}
	return fm.result, nil
}

func newModel(k *kube.Client, version, baseDir string) *model {
	ns := textinput.New()
	ns.Prompt = "namespace › "
	ns.Placeholder = "e.g. compute"
	ns.PromptStyle = ui.Accent
	ns.CharLimit = 253

	cm := textinput.New()
	cm.Prompt = "configmap › "
	cm.Placeholder = "e.g. prometheus-config"
	cm.PromptStyle = ui.Accent
	cm.CharLimit = 253

	sp := spinner.New(spinner.WithSpinner(spinner.Dot), spinner.WithStyle(ui.Accent))
	m := &model{kube: k, version: version, baseDir: baseDir, nsInput: ns, objInput: cm, spinner: sp, width: 80, height: 24, prod: DefaultProduction,
		editor: editor.Default()}
	m.refreshInstalled()
	m.countRuns()
	return m
}

func (m *model) Init() tea.Cmd { return nil }

// listHeight is a new picker's height, until fitPicker measures its screen.
func (m *model) listHeight() int { return max(m.height-14, 3) }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	next, cmd := m.update(msg)
	m.fitPicker()
	return next, cmd
}

func (m *model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			m.result = nil
			return m, tea.Quit
		}
	case spinner.TickMsg:
		if m.phase != phaseLoading {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd
	case loadedMsg:
		m.raw, m.cm, m.keys = msg.raw, msg.cm, msg.keys
		if len(m.keys) == 1 {
			return m.selectKey(m.keys[0])
		}
		m.keyCursor = 0
		m.phase = phaseKey
		return m, nil
	case loadErrMsg:
		m.err = msg.err.Error()
		return m.toConfigMaps()
	case nsListMsg:
		return m.onNamespaces(msg)
	case cmListMsg:
		return m.onConfigMaps(msg)
	case wlListMsg:
		return m.onWorkloads(msg)
	case objListMsg:
		return m.onObjects(msg)
	case ctxListMsg:
		return m.onContexts(msg)
	case ctxCheckedMsg:
		return m.onChecked(msg)
	case objLoadedMsg:
		m.result = &Result{
			Feature:   EditObject,
			Namespace: m.nsInput.Value(),
			Resource:  m.objKind.Name + "/" + m.objInput.Value(),
			RawYAML:   msg.raw,
		}
		return m, tea.Quit
	case wlLoadedMsg:
		m.raw, m.cm, m.wl, m.keys = msg.raw, nil, msg.obj, msg.obj.ContainerNames()
		if len(m.keys) == 1 {
			return m.selectKey(m.keys[0])
		}
		m.keyCursor = 0
		m.phase = phaseKey
		return m, nil
	case runsMsg:
		m.phase = phaseRuns
		m.runs, m.runCursor = nil, 0
		if msg.err != nil {
			m.err = msg.err.Error()
			return m, nil
		}
		for _, r := range msg.runs {
			if (m.feature == Restore && r.Restorable()) || (m.feature == Resume && r.Status == pipeline.StatusPending) {
				m.runs = append(m.runs, r)
			}
		}
		return m, nil
	}

	switch m.phase {
	case phaseMenu:
		return m.updateMenu(msg)
	case phaseNamespace:
		return m.updateNamespace(msg)
	case phaseConfigMap:
		return m.updateConfigMap(msg)
	case phaseKey:
		return m.updateKey(msg)
	case phasePick:
		return m.updatePick(msg)
	case phaseRuns:
		return m.updateRuns(msg)
	case phaseKind:
		return m.updateKind(msg)
	case phaseContexts:
		return m.updateContexts(msg)
	case phaseConfirmContext:
		return m.updateConfirmContext(msg)
	case phaseEditors:
		return m.updateEditors(msg)
	}
	return m, nil
}

func (m *model) updateMenu(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "up", "k":
		m.menuCursor = max(m.menuCursor-1, 0)
	case "down", "j":
		m.menuCursor = min(m.menuCursor+1, len(features)-1)
	case "c":
		return m.openContexts()
	case "e":
		return m.openEditors()
	case "enter":
		m.err, m.notice, m.done, m.doneWarn = "", "", "", false
		m.feature = features[m.menuCursor].id
		if m.feature == Exit {
			m.result = nil
			return m, tea.Quit
		}
		if m.feature == Restore || m.feature == Resume {
			m.phase, m.loading = phaseLoading, "reading previous runs…"
			return m, tea.Batch(m.spinner.Tick, runsCmd(m.baseDir))
		}
		m.phase, m.loading = phaseLoading, "listing namespaces…"
		return m, tea.Batch(m.spinner.Tick, nsListCmd(m.kube))
	}
	return m, nil
}

func (m *model) onNamespaces(msg nsListMsg) (tea.Model, tea.Cmd) {
	m.phase = phaseNamespace
	if msg.err != nil || len(msg.names) == 0 {
		m.nsTyped = true
		m.notice = "could not list namespaces, type the name instead"
		if msg.err != nil {
			m.notice += ": " + firstLine(msg.err.Error())
		}
		return m, m.nsInput.Focus()
	}
	m.nsTyped = false
	items := make([]pickItem, len(msg.names))
	for i, n := range msg.names {
		items[i] = pickItem{label: n}
	}
	m.nsPicker = newSinglePicker(items, m.listHeight())
	return m, nil
}

func (m *model) onConfigMaps(msg cmListMsg) (tea.Model, tea.Cmd) {
	m.phase = phaseConfigMap
	if msg.err != nil {
		m.objTyped = true
		m.notice = "could not list configmaps, type the name instead: " + firstLine(msg.err.Error())
		return m, m.objInput.Focus()
	}
	if len(msg.cms) == 0 {
		m.err = "no configmaps in " + m.nsInput.Value()
		return m.toNamespaces()
	}
	m.objTyped = false
	// The Prometheus features list only ConfigMaps they can work on: a broken
	// Prometheus config is fixed with "ConfigMap · edit a key" instead.
	promOnly := m.promOnly()
	var items []pickItem
	for _, cm := range msg.cms {
		if promOnly && !holdsPrometheusConfig(cm) {
			continue
		}
		hint := fmt.Sprintf("%d key(s)", len(cm.Data))
		if n := len(cm.BinaryData); n > 0 {
			hint += fmt.Sprintf(" + %d binary", n)
		}
		items = append(items, pickItem{label: cm.Metadata.Name, hint: hint})
	}
	m.cmHidden = len(msg.cms) - len(items)
	if len(items) == 0 {
		m.err = fmt.Sprintf("none of the %d configmap(s) in %s holds a valid Prometheus config; to fix a broken one, use %q",
			len(msg.cms), m.nsInput.Value(), editKeyTitle)
		return m.toNamespaces()
	}
	m.objPicker = newSinglePicker(items, m.listHeight())
	return m, nil
}

func (m *model) onWorkloads(msg wlListMsg) (tea.Model, tea.Cmd) {
	m.phase = phaseConfigMap
	if msg.err != nil {
		m.objTyped = true
		m.notice = "could not list workloads, type one instead, like deployment/api: " + firstLine(msg.err.Error())
		return m, m.objInput.Focus()
	}
	if len(msg.ws) == 0 {
		m.err = "no deployments, statefulsets or daemonsets in " + m.nsInput.Value()
		return m.toNamespaces()
	}
	m.objTyped = false
	items := make([]pickItem, len(msg.ws))
	for i, w := range msg.ws {
		items[i] = pickItem{label: w.Ref, hint: plural(w.Replicas, "pod") + " · " + plural(len(w.Containers), "container")}
	}
	m.cmHidden = 0
	m.objPicker = newSinglePicker(items, m.listHeight())
	return m, nil
}

func (m *model) onObjects(msg objListMsg) (tea.Model, tea.Cmd) {
	m.phase = phaseConfigMap
	if msg.err != nil {
		m.objTyped = true
		m.notice = fmt.Sprintf("could not list %ss, type the name instead: %s", m.objKind.Name, firstLine(msg.err.Error()))
		return m, m.objInput.Focus()
	}
	if len(msg.items) == 0 {
		m.err = fmt.Sprintf("no %s in %s", m.objKind.Title, m.nsInput.Value())
		m.phase = phaseKind
		return m, nil
	}
	m.objTyped = false
	items := make([]pickItem, 0, len(msg.items))
	for _, it := range msg.items {
		md, _ := it["metadata"].(map[string]any)
		name, _ := md["name"].(string)
		items = append(items, pickItem{label: name, hint: m.objKind.Hint(it)})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].label < items[j].label })
	m.cmHidden = 0
	m.objPicker = newSinglePicker(items, m.listHeight())
	return m, nil
}

func (m *model) updateKind(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "up", "k":
		m.kindCursor = max(m.kindCursor-1, 0)
	case "down", "j":
		m.kindCursor = min(m.kindCursor+1, len(objects.Kinds)-1)
	case "enter":
		m.err, m.notice = "", ""
		m.objKind = objects.Kinds[m.kindCursor]
		m.objInput.SetValue("")
		m.objInput.Prompt, m.objInput.Placeholder = m.objKind.Name+" › ", "the name"
		m.phase, m.loading = phaseLoading, "listing "+m.objKind.Resource+" in "+m.nsInput.Value()+"…"
		return m, tea.Batch(m.spinner.Tick, objListCmd(m.kube, m.nsInput.Value(), m.objKind.Resource))
	case "esc":
		m.err, m.notice = "", ""
		return m.toNamespaces()
	}
	return m, nil
}

// backFromObjects leaves the object list: to the kinds for EditObject, to
// the namespaces otherwise.
func (m *model) backFromObjects() (tea.Model, tea.Cmd) {
	if m.feature == EditObject {
		m.phase = phaseKind
		return m, nil
	}
	return m.toNamespaces()
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// promOnly reports whether the feature works only on Prometheus configs.
func (m *model) promOnly() bool { return m.feature == RemoveJobs || m.feature == RemoveTargets }

// holdsPrometheusConfig reports whether a data key of cm parses as a
// Prometheus config with scrape_configs.
func holdsPrometheusConfig(cm kube.ConfigMap) bool {
	for _, k := range cm.DataKeys() {
		if promcfg.HasScrapeConfigs(cm.Data[k]) {
			return true
		}
	}
	return false
}

// toNamespaces goes back to choosing the namespace.
func (m *model) toNamespaces() (tea.Model, tea.Cmd) {
	m.phase = phaseNamespace
	if m.nsTyped {
		return m, m.nsInput.Focus()
	}
	return m, nil
}

// toConfigMaps goes back to choosing the ConfigMap.
func (m *model) toConfigMaps() (tea.Model, tea.Cmd) {
	m.phase = phaseConfigMap
	if m.objTyped {
		return m, m.objInput.Focus()
	}
	return m, nil
}

func (m *model) chooseNamespace(ns string) (tea.Model, tea.Cmd) {
	m.nsInput.SetValue(ns)
	m.nsInput.Blur()
	m.err, m.notice = "", ""
	if m.feature == EditObject {
		m.phase = phaseKind
		return m, nil
	}
	if m.feature == EditContainer {
		m.objInput.Prompt, m.objInput.Placeholder = "workload › ", "e.g. deployment/api"
		m.phase, m.loading = phaseLoading, "listing workloads in "+ns+"…"
		return m, tea.Batch(m.spinner.Tick, wlListCmd(m.kube, ns))
	}
	m.objInput.Prompt, m.objInput.Placeholder = "configmap › ", "e.g. prometheus-config"
	m.phase, m.loading = phaseLoading, "listing configmaps in "+ns+"…"
	return m, tea.Batch(m.spinner.Tick, cmListCmd(m.kube, ns))
}

func (m *model) chooseConfigMap(name string) (tea.Model, tea.Cmd) {
	if m.feature == EditContainer {
		kind, _, _ := strings.Cut(name, "/")
		if !slices.Contains(workload.Kinds, kind) || !strings.Contains(name, "/") {
			m.err = "type the workload as deployment/NAME, statefulset/NAME or daemonset/NAME"
			return m, nil
		}
	}
	if m.feature == EditObject && strings.Contains(name, "/") {
		m.err = "type only the " + m.objKind.Name + "'s name"
		return m, nil
	}
	m.objInput.SetValue(name)
	m.objInput.Blur()
	m.err, m.notice = "", ""
	if m.feature == EditObject {
		m.phase, m.loading = phaseLoading, "fetching "+m.objKind.Name+"/"+name+"…"
		return m, tea.Batch(m.spinner.Tick, loadObjectCmd(m.kube, m.nsInput.Value(), m.objKind, name))
	}
	if m.feature == EditContainer {
		m.phase, m.loading = phaseLoading, "fetching "+name+"…"
		return m, tea.Batch(m.spinner.Tick, loadWorkloadCmd(m.kube, m.nsInput.Value(), name))
	}
	m.phase, m.loading = phaseLoading, "fetching configmap "+name+"…"
	return m, tea.Batch(m.spinner.Tick, loadCmd(m.kube, m.nsInput.Value(), name, m.promOnly()))
}

func (m *model) updateNamespace(msg tea.Msg) (tea.Model, tea.Cmd) {
	if !m.nsTyped {
		action, cmd := m.nsPicker.update(msg)
		switch action {
		case actConfirm:
			i, _ := m.nsPicker.current()
			return m.chooseNamespace(m.nsPicker.items[i].label)
		case actBack:
			m.err, m.notice = "", ""
			m.phase = phaseMenu
			return m, nil
		}
		return m, cmd
	}
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "enter":
			v := strings.TrimSpace(m.nsInput.Value())
			if v == "" {
				m.err = "namespace is required"
				return m, nil
			}
			return m.chooseNamespace(v)
		case "esc":
			m.nsInput.Blur()
			m.err, m.notice = "", ""
			m.phase = phaseMenu
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.nsInput, cmd = m.nsInput.Update(msg)
	return m, cmd
}

func (m *model) updateConfigMap(msg tea.Msg) (tea.Model, tea.Cmd) {
	if !m.objTyped {
		action, cmd := m.objPicker.update(msg)
		switch action {
		case actConfirm:
			i, _ := m.objPicker.current()
			return m.chooseConfigMap(m.objPicker.items[i].label)
		case actBack:
			m.err, m.notice = "", ""
			return m.backFromObjects()
		}
		return m, cmd
	}
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "enter":
			v := strings.TrimSpace(m.objInput.Value())
			if v == "" {
				m.err = "a name is required"
				return m, nil
			}
			return m.chooseConfigMap(v)
		case "esc":
			m.objInput.Blur()
			m.err, m.notice = "", ""
			return m.backFromObjects()
		}
	}
	var cmd tea.Cmd
	m.objInput, cmd = m.objInput.Update(msg)
	return m, cmd
}

func (m *model) updateKey(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "up", "k":
		m.keyCursor = max(m.keyCursor-1, 0)
	case "down", "j":
		m.keyCursor = min(m.keyCursor+1, len(m.keys)-1)
	case "enter":
		return m.selectKey(m.keys[m.keyCursor])
	case "esc":
		return m.toConfigMaps()
	}
	return m, nil
}

func (m *model) selectKey(key string) (tea.Model, tea.Cmd) {
	if m.feature == EditContainer {
		c, _ := m.wl.Container(key)
		items := make([]pickItem, len(workload.Sections))
		for i, s := range workload.Sections {
			items[i] = pickItem{label: s, hint: c.Hint(s)}
		}
		m.key, m.err = key, ""
		m.picker = newPicker(items, m.listHeight())
		m.phase = phasePick
		return m, nil
	}
	if m.feature == EditKey {
		m.result = &Result{
			Feature:   EditKey,
			Namespace: m.nsInput.Value(),
			ConfigMap: m.objInput.Value(),
			Key:       key,
			RawYAML:   m.raw,
			CM:        m.cm,
		}
		return m, tea.Quit
	}
	var items []pickItem
	var err error
	switch m.feature {
	case RemoveTargets:
		var infos []promcfg.TargetInfo
		infos, err = promcfg.Targets(m.cm.Data[key])
		m.targets = nil
		for _, ti := range infos {
			m.targets = append(m.targets, ti.JobTarget)
			items = append(items, pickItem{label: ti.Job, detail: ti.Target, hint: strings.Join(ti.Labels, " ")})
		}
		if err == nil && len(items) == 0 {
			err = fmt.Errorf("%s has no static targets", key)
		}
	default:
		var names []string
		names, err = promcfg.JobNames(m.cm.Data[key])
		for _, n := range names {
			items = append(items, pickItem{label: n})
		}
		if err == nil && len(items) == 0 {
			err = fmt.Errorf("%s has no scrape jobs", key)
		}
	}
	if err != nil {
		m.err = err.Error()
		return m.toConfigMaps()
	}
	m.key = key
	m.err = ""
	m.picker = newRemovePicker(items, m.listHeight())
	m.phase = phasePick
	return m, nil
}

func (m *model) updatePick(msg tea.Msg) (tea.Model, tea.Cmd) {
	action, cmd := m.picker.update(msg)
	switch action {
	case actConfirm:
		if m.feature == EditContainer {
			res := &Result{Feature: EditContainer, Namespace: m.nsInput.Value(), Workload: m.wl.Ref(), Container: m.key, RawYAML: m.raw}
			for _, i := range m.picker.selectedIndexes() {
				res.Sections = append(res.Sections, m.picker.items[i].label)
			}
			// In the order of the edited file, whatever the order picked.
			slices.SortFunc(res.Sections, func(a, b string) int {
				return slices.Index(workload.Sections, a) - slices.Index(workload.Sections, b)
			})
			m.result = res
			return m, tea.Quit
		}
		res := &Result{
			Feature:   m.feature,
			Namespace: m.nsInput.Value(),
			ConfigMap: m.objInput.Value(),
			Key:       m.key,
			RawYAML:   m.raw,
			CM:        m.cm,
		}
		for _, i := range m.picker.selectedIndexes() {
			if m.feature == RemoveTargets {
				res.Targets = append(res.Targets, m.targets[i])
			} else {
				res.Jobs = append(res.Jobs, m.picker.items[i].label)
			}
		}
		m.result = res
		return m, tea.Quit
	case actBack:
		if m.feature == EditContainer && len(m.keys) > 1 {
			m.phase = phaseKey
			return m, nil
		}
		return m.toConfigMaps()
	}
	return m, cmd
}

func (m *model) updateRuns(msg tea.Msg) (tea.Model, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	switch key.String() {
	case "up", "k":
		m.runCursor = max(m.runCursor-1, 0)
	case "down", "j":
		m.runCursor = min(m.runCursor+1, max(len(m.runs)-1, 0))
	case "enter":
		if len(m.runs) == 0 {
			return m, nil
		}
		run := m.runs[m.runCursor]
		m.result = &Result{Feature: m.feature, Run: run, Namespace: run.Namespace, ConfigMap: run.ConfigMap, Key: run.Key,
			Workload: run.Workload, Container: run.Container, Resource: run.Resource}
		return m, tea.Quit
	case "esc":
		m.err = ""
		m.phase = phaseMenu
	}
	return m, nil
}

// loadCmd fetches the ConfigMap. With promOnly, only keys holding a
// Prometheus config are offered; otherwise every data key is.
func loadCmd(k *kube.Client, namespace, name string, promOnly bool) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		raw, err := k.GetConfigMapYAML(ctx, namespace, name)
		if err != nil {
			return loadErrMsg{err}
		}
		cm, err := kube.ParseConfigMap(raw)
		if err != nil {
			return loadErrMsg{err}
		}
		var keys []string
		for _, key := range cm.DataKeys() {
			if !promOnly || promcfg.HasScrapeConfigs(cm.Data[key]) {
				keys = append(keys, key)
			}
		}
		sort.Strings(keys)
		if len(keys) == 0 && !promOnly {
			msg := fmt.Sprintf("configmap %s/%s has no data keys", namespace, name)
			if n := len(cm.BinaryData); n > 0 {
				msg += fmt.Sprintf(" (%d binaryData key(s), which dexter does not edit)", n)
			}
			return loadErrMsg{errors.New(msg)}
		}
		if len(keys) == 0 {
			found := strings.Join(cm.DataKeys(), ", ")
			if found == "" {
				found = "none"
			}
			return loadErrMsg{fmt.Errorf("no data key in %s/%s holds a valid Prometheus config with scrape_configs (data keys: %s); to fix a broken one, use %q", namespace, name, found, editKeyTitle)}
		}
		return loadedMsg{raw: raw, cm: cm, keys: keys}
	}
}

// loadWorkloadCmd fetches a workload and its containers.
func loadWorkloadCmd(k *kube.Client, namespace, ref string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		raw, err := k.GetYAML(ctx, namespace, ref)
		if err != nil {
			return loadErrMsg{err}
		}
		obj, err := workload.Parse(raw)
		if err != nil {
			return loadErrMsg{err}
		}
		if len(obj.Containers) == 0 {
			return loadErrMsg{fmt.Errorf("%s/%s has no containers", namespace, ref)}
		}
		return wlLoadedMsg{raw: raw, obj: obj}
	}
}

func objListCmd(k *kube.Client, namespace, resource string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		items, err := k.ListObjects(ctx, namespace, resource)
		return objListMsg{items: items, err: err}
	}
}

// loadObjectCmd fetches an object for the generic edit, and checks that it
// has a spec to edit.
func loadObjectCmd(k *kube.Client, namespace string, kind objects.Kind, name string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		raw, err := k.GetYAML(ctx, namespace, kind.KubectlRef(name))
		if err != nil {
			return loadErrMsg{err}
		}
		if _, err := objects.Extract(raw); err != nil {
			return loadErrMsg{fmt.Errorf("%s/%s: %w", kind.Name, name, err)}
		}
		return objLoadedMsg{raw: raw}
	}
}

func wlListCmd(k *kube.Client, namespace string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		ws, err := k.ListWorkloads(ctx, namespace)
		return wlListMsg{ws: ws, err: err}
	}
}

func nsListCmd(k *kube.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		names, err := k.ListNamespaces(ctx)
		return nsListMsg{names: names, err: err}
	}
}

func cmListCmd(k *kube.Client, namespace string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		cms, err := k.ListConfigMaps(ctx, namespace)
		return cmListMsg{cms: cms, err: err}
	}
}

func firstLine(s string) string {
	l, _, _ := strings.Cut(s, "\n")
	return l
}

func runsCmd(baseDir string) tea.Cmd {
	return func() tea.Msg {
		runs, err := pipeline.ListRuns(baseDir)
		return runsMsg{runs: runs, err: err}
	}
}

// ---- views ----

func (m *model) View() string {
	body := m.content()
	pad := lipgloss.NewStyle().Padding(padY/2, padX/2)
	if lipgloss.Height(body) > m.innerHeight() {
		body = fitHeight(body, max(m.height, 1))
		pad = pad.Padding(0, padX/2)
	}
	return pad.Render(body)
}

// content is the screen at the terminal's width, before it is cut to its
// height.
func (m *model) content() string {
	var body string
	switch m.phase {
	case phaseMenu:
		body = m.viewMenu()
	case phaseNamespace:
		body = m.viewNamespace()
	case phaseConfigMap:
		body = m.viewConfigMap()
	case phaseLoading:
		body = m.viewLoading()
	case phaseKey:
		body = m.viewKey()
	case phasePick:
		body = m.viewPick()
	case phaseRuns:
		body = m.viewRuns()
	case phaseKind:
		body = m.viewKind()
	case phaseContexts:
		body = m.viewContexts()
	case phaseConfirmContext:
		body = m.viewConfirmContext()
	case phaseEditors:
		body = m.viewEditors()
	}
	return fitWidth(body+m.messages(), m.innerWidth())
}

// messages are what a screen shows under it: what just happened, a warning, an
// error.
func (m *model) messages() string {
	var s string
	if m.done != "" && m.phase == phaseMenu {
		if m.doneWarn {
			s += "\n\n" + ui.Warning.Render("⚠ "+m.done)
		} else {
			s += "\n\n" + ui.Success.Render("✔ "+m.done)
		}
	}
	if m.notice != "" {
		s += "\n\n" + ui.Warning.Render("⚠ "+m.notice)
	}
	if m.err != "" {
		s += "\n\n" + ui.Danger.Render("✖ "+m.err)
	}
	return s
}

func (m *model) contextLine() string {
	return ui.ContextTag.Render("kube context: "+m.kube.Context()) + " " +
		ui.Accent.Render("every action runs against this context")
}

// menuLayout is how much the home screen shows.
type menuLayout struct {
	banner bool // the banner and the panels, else a line for each
	descs  int  // the features described: descAll, descCursor or descNone
}

const (
	descAll = iota
	descCursor
	descNone
)

// menuLayouts go from the fullest to the smallest.
var menuLayouts = []menuLayout{{true, descAll}, {true, descCursor}, {false, descCursor}, {false, descNone}}

// viewMenu is the home screen in the fullest layout that fits the terminal.
func (m *model) viewMenu() string {
	for _, l := range menuLayouts {
		if m.menuFits(l) {
			return m.renderMenu(l, m.menuCursor)
		}
	}
	return m.renderMenu(menuLayouts[len(menuLayouts)-1], m.menuCursor)
}

// menuFits tries every cursor position, so that moving the cursor to a longer
// description never changes the layout.
func (m *model) menuFits(l menuLayout) bool {
	if l.banner && lipgloss.Width(m.menuHead(l)) > m.innerWidth() {
		return false
	}
	for i := range features {
		if lipgloss.Height(fitWidth(m.renderMenu(l, i)+m.messages(), m.innerWidth())) > m.innerHeight() {
			return false
		}
		if l.descs != descCursor {
			break // the same height at every position
		}
	}
	return true
}

func (m *model) menuHead(l menuLayout) string {
	about := ui.Dim.Render("Kubernetes chores, done carefully · " + m.version)
	if l.banner {
		return m.besidePanel(ui.Title.Render(strings.Join(banner, "\n")) + "\n" + about)
	}
	return ui.Title.Render("dexter") + " " + about + "\n" +
		ui.Dim.Render(fmt.Sprintf("editor: %s · runs: %d pending, %d to roll back", m.editor.Name, m.pendingRuns, m.rollbackRuns))
}

func (m *model) renderMenu(l menuLayout, at int) string {
	var b strings.Builder
	b.WriteString(m.menuHead(l) + "\n\n")
	b.WriteString(m.contextLine() + "\n\n")
	b.WriteString(ui.Bold.Render("What do you want to do?") + "\n\n")
	for i, f := range features {
		cursor, title := "  ", ui.Job.Render(f.title)
		if i == at {
			cursor, title = ui.Cursor.Render("❯ "), ui.Job.Bold(true).Render(f.title)
		}
		b.WriteString(cursor + title + "\n")
		if l.descs == descNone || l.descs == descCursor && i != at {
			continue
		}
		desc := ui.Dim.Width(max(m.width-10, 20)).Render(f.desc)
		b.WriteString(lipgloss.NewStyle().MarginLeft(4).Render(desc) + "\n")
	}
	b.WriteString("\n" + ui.Accent.Render("↑/↓ move · enter select · c switch context · e pick editor · ctrl+c exit"))
	return b.String()
}

func (m *model) featureTitle() string {
	switch m.feature {
	case RemoveTargets:
		return "Remove targets from a Prometheus ConfigMap"
	case EditKey:
		return "Edit a key of a ConfigMap"
	case EditContainer:
		return "Edit a container of a workload"
	case EditObject:
		return "Edit the spec, labels and annotations of an object"
	}
	return "Remove scrape jobs from a Prometheus ConfigMap"
}

func (m *model) viewLoading() string {
	if m.feature == Restore || m.feature == Resume {
		return m.spinner.View() + " " + m.loading
	}
	return ui.Title.Render(m.featureTitle()) + "\n\n" + m.contextLine() + "\n\n" + m.spinner.View() + " " + m.loading
}

func (m *model) viewNamespace() string {
	var b strings.Builder
	b.WriteString(ui.Title.Render(m.featureTitle()) + "\n\n")
	b.WriteString(m.contextLine() + "\n\n")
	b.WriteString(ui.Bold.Render("Namespace") + "\n\n")
	if m.nsTyped {
		b.WriteString(m.nsInput.View() + "\n\n")
		b.WriteString(ui.Accent.Render("enter continue · esc back · ctrl+c exit"))
	} else {
		b.WriteString(m.nsPicker.view())
	}
	return b.String()
}

func (m *model) viewConfigMap() string {
	var b strings.Builder
	b.WriteString(ui.Title.Render(m.featureTitle()) + "\n\n")
	b.WriteString(m.contextLine() + "\n\n")
	heading := "ConfigMap"
	switch m.feature {
	case EditContainer:
		heading = "Workload"
	case EditObject:
		heading = m.objKind.Title
	}
	b.WriteString(ui.Bold.Render(heading) + " " + ui.Dim.Render("in "+m.nsInput.Value()) + "\n\n")
	if m.objTyped {
		b.WriteString(m.objInput.View() + "\n\n")
		b.WriteString(ui.Accent.Render("enter fetch · esc back · ctrl+c exit"))
	} else {
		b.WriteString(m.objPicker.view())
		if m.cmHidden > 0 && m.promOnly() {
			b.WriteString("\n\n" + ui.Accent.Render(fmt.Sprintf(
				"%d other configmap(s) hold no valid Prometheus config and are not listed; to fix a broken one, use %q",
				m.cmHidden, editKeyTitle)))
		}
	}
	return b.String()
}

func (m *model) viewKind() string {
	var b strings.Builder
	b.WriteString(ui.Title.Render(m.featureTitle()) + "\n\n")
	b.WriteString(m.contextLine() + "\n\n")
	b.WriteString(ui.Bold.Render("Kind") + " " + ui.Dim.Render("in "+m.nsInput.Value()) + "\n\n")
	for i, k := range objects.Kinds {
		cursor, name := "  ", ui.Job.Render(k.Title)
		if i == m.kindCursor {
			cursor, name = ui.Cursor.Render("❯ "), ui.Job.Bold(true).Render(k.Title)
		}
		b.WriteString(cursor + name + "  " + ui.Dim.Render(k.Resource) + "\n")
	}
	b.WriteString("\n" + ui.Accent.Render("only these kinds: the others have a feature of their own, or none yet") + "\n")
	b.WriteString("\n" + ui.Accent.Render("↑/↓ move · enter select · esc back · ctrl+c exit"))
	return b.String()
}

func (m *model) viewKey() string {
	var b strings.Builder
	title := "Several keys hold a Prometheus config"
	switch m.feature {
	case EditKey:
		title = "Which key do you want to edit?"
	case EditContainer:
		title = "Which container do you want to edit?"
	}
	b.WriteString(ui.Title.Render(title) + "\n\n")
	b.WriteString(m.breadcrumb() + "\n\n")
	for i, k := range m.keys {
		cursor, name := "  ", ui.Job.Render(k)
		if i == m.keyCursor {
			cursor, name = ui.Cursor.Render("❯ "), ui.Job.Bold(true).Render(k)
		}
		var info string
		if m.feature == EditContainer {
			c, _ := m.wl.Container(k)
			info = c.Hint("image") + " · " + c.Hint("env")
		} else {
			text := m.cm.Data[k]
			info = fmt.Sprintf("%s · %s", content.Detect(k, text), humanSize(len(text)))
		}
		b.WriteString(cursor + name + "  " + ui.Dim.Render(info) + "\n")
	}
	b.WriteString("\n" + ui.Accent.Render("↑/↓ move · enter select · esc back · ctrl+c exit"))
	return b.String()
}

func (m *model) viewPick() string {
	title := "Select the jobs to remove"
	switch m.feature {
	case RemoveTargets:
		title = "Select the targets to remove"
	case EditContainer:
		title = "What do you want to edit in container " + m.key + "?"
	}
	var b strings.Builder
	b.WriteString(ui.Title.Render(title) + "\n")
	b.WriteString(m.breadcrumb() + "\n\n")
	b.WriteString(m.picker.view())
	if m.feature == EditContainer {
		b.WriteString("\n\n" + ui.Accent.Render("what you pick opens together, and lands in one patch and one rollout"))
	}
	return b.String()
}

func (m *model) viewRuns() string {
	var b strings.Builder
	title, about, none, verb := "Rollback a previous run",
		"puts back what the run replaced, in the context the run used",
		"no applied runs to roll back yet", "roll back"
	if m.feature == Resume {
		title, about, none, verb = "Resume a pending run",
			"continues the run in its folder, context and object, from its saved work",
			"no pending runs to resume", "resume"
	}
	b.WriteString(ui.Title.Render(title) + "\n")
	about = ui.Dim.Render(about + " · runs from " + m.baseDir)
	help := ui.Accent.Render("↑/↓ move · enter " + verb + " · esc back · ctrl+c exit")
	b.WriteString(about + "\n\n")
	if len(m.runs) == 0 {
		b.WriteString(ui.Dim.Render(none) + "\n")
	}
	// The runs leave at least 5 lines, if there is room, to what the selected
	// one changed. The other 5 lines are the title, the label and blanks.
	room := m.innerHeight() - 5 - lipgloss.Height(fitWidth(about, m.innerWidth())) -
		lipgloss.Height(fitWidth(help+m.messages(), m.innerWidth()))
	visible := min(max(room-5, 3), len(m.runs))
	start := 0
	if m.runCursor >= visible {
		start = m.runCursor - visible + 1
	}
	for i := start; i < start+visible && i < len(m.runs); i++ {
		r := m.runs[i]
		cursor := "  "
		if i == m.runCursor {
			cursor = ui.Cursor.Render("❯ ")
		}
		what := fmt.Sprintf("%d change(s)", len(r.Items))
		if len(r.Items) == 1 {
			what = r.Items[0]
		}
		line := fmt.Sprintf("%s  %s  %s  %s",
			r.Started.Format("02-01-2006 15:04:05"),
			ui.Warning.Render(r.Context),
			r.Object(),
			ui.Dim.Render(r.Feature+" · "+what))
		if i == m.runCursor {
			line = ui.Bold.Render(line)
		}
		b.WriteString(cursor + line + "\n")
	}
	if len(m.runs) > 0 {
		sel := m.runs[m.runCursor]
		label := "this run changed:"
		if m.feature == Resume {
			label = "this run changes:"
		}
		b.WriteString("\n" + ui.Dim.Render(label) + "\n")
		items, more := sel.Items, 0
		if fit := max(room-visible, 1); len(items) > fit {
			items, more = items[:fit-1], len(items)-fit+1
		}
		for _, it := range items {
			b.WriteString("  " + ui.Dim.Render("• "+it) + "\n")
		}
		if more > 0 {
			b.WriteString("  " + ui.Dim.Render(fmt.Sprintf("… and %d more", more)) + "\n")
		}
	}
	b.WriteString("\n" + help)
	return b.String()
}

func (m *model) breadcrumb() string {
	path := m.kube.Context() + " ▸ " + m.nsInput.Value() + "/" + m.objInput.Value()
	if m.key != "" && m.phase == phasePick {
		path += " ▸ " + m.key
	}
	return ui.Dim.Render(path)
}

func humanSize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}
