package tui

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/felipeatsix/dexter/internal/kube/kubetest"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/promcfg"
)

func TestMain(m *testing.M) {
	kubetest.MaybeRunFake()
	filterCursor = cursor.CursorStatic
	os.Exit(m.Run())
}

// testModel returns a model whose text cursors don't blink, so no command
// blocks on a blink timer.
func testModel(t *testing.T) (*model, string) {
	t.Helper()
	client, state := kubetest.New(t)
	m := newModel(client, "test", t.TempDir())
	m.nsInput.Cursor.SetMode(cursor.CursorStatic)
	m.objInput.Cursor.SetMode(cursor.CursorStatic)
	return m, state
}

func keys(s string) []tea.Msg {
	var msgs []tea.Msg
	for _, r := range s {
		msgs = append(msgs, tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return msgs
}

var (
	enter = tea.KeyMsg{Type: tea.KeyEnter}
	esc   = tea.KeyMsg{Type: tea.KeyEsc}
	space = tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	down  = tea.KeyMsg{Type: tea.KeyDown}
)

// send feeds messages through Update, running returned commands synchronously
// (except ticks) so async loads complete. It reports whether tea.Quit was hit.
func send(t *testing.T, m *model, msgs ...tea.Msg) bool {
	t.Helper()
	for _, msg := range msgs {
		_, cmd := m.Update(msg)
		if drain(m, cmd) {
			return true
		}
	}
	return false
}

// runQuick runs cmd but gives up on ones that block (cursor blink, spinner
// ticks); the kubectl load returns well within the limit.
func runQuick(cmd tea.Cmd) tea.Msg {
	ch := make(chan tea.Msg, 1)
	go func() { ch <- cmd() }()
	select {
	case msg := <-ch:
		return msg
	case <-time.After(10 * time.Second):
		return nil
	}
}

func drain(m *model, cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	switch msg := runQuick(cmd).(type) {
	case tea.QuitMsg:
		return true
	case tea.BatchMsg:
		for _, c := range msg {
			if drain(m, c) {
				return true
			}
		}
	case loadedMsg, loadErrMsg, runsMsg, nsListMsg, cmListMsg, wlListMsg, wlLoadedMsg, objListMsg, objLoadedMsg, ctxListMsg, ctxCheckedMsg:
		_, next := m.Update(msg)
		return drain(m, next)
	}
	return false
}

func TestFlowSelectsJobs(t *testing.T) {
	b, err := os.ReadFile("../promcfg/testdata/prometheus.yml")
	if err != nil {
		t.Fatal(err)
	}
	m, state := testModel(t)
	kubetest.Seed(t, state, "compute", "prometheus-config", "prometheus.yml", string(b), "7")
	send(t, m, tea.WindowSizeMsg{Width: 100, Height: 40})
	if !strings.Contains(m.View(), "kube context: fake-ctx") {
		t.Fatal("welcome screen must show the kube context")
	}

	openFeature(t, m, RemoveJobs)
	choose(t, m, "compute", "prometheus-config")

	if m.phase != phasePick {
		t.Fatalf("phase = %v, err = %q", m.phase, m.err)
	}
	if len(m.picker.items) != 5 {
		t.Fatalf("items = %v", m.picker.items)
	}
	m.picker.filter.Cursor.SetMode(cursor.CursorStatic)

	// Search for "bind", select it, clear the search.
	send(t, m, keys("/bind")...)
	if len(m.picker.visible) != 1 {
		t.Fatalf("search should match one job, got %d", len(m.picker.visible))
	}
	send(t, m, enter, space, esc)
	if len(m.picker.visible) != 5 {
		t.Fatal("esc should clear the search")
	}
	if !strings.Contains(m.View(), "1 selected") {
		t.Fatal("selection count not shown")
	}

	// Move to "dns-pub-node-exporter" (4th) and select it.
	send(t, m, down, down, down, space)

	if !send(t, m, enter) {
		t.Fatal("enter with a selection should quit the TUI")
	}
	want := []string{"dns-tech-bind-exporter", "dns-pub-node-exporter"}
	if m.result == nil || !reflect.DeepEqual(m.result.Jobs, want) {
		t.Fatalf("result = %+v", m.result)
	}
	if m.result.Key != "prometheus.yml" || m.result.CM.Metadata.ResourceVersion != "7" {
		t.Fatalf("result key/rv = %q/%q", m.result.Key, m.result.CM.Metadata.ResourceVersion)
	}
}

// openFeature moves the home screen's cursor to feature and picks it.
func openFeature(t *testing.T, m *model, f Feature) {
	t.Helper()
	if m.phase != phaseMenu {
		t.Fatalf("not on the home screen: phase %v", m.phase)
	}
	for m.menuCursor > 0 {
		send(t, m, tea.KeyMsg{Type: tea.KeyUp})
	}
	for _, ft := range features {
		if ft.id == f {
			send(t, m, enter)
			return
		}
		send(t, m, down)
	}
	t.Fatalf("feature %v is not on the home screen", f)
}

// choose picks ns and then cm from the lists, using search.
func choose(t *testing.T, m *model, ns, cm string) {
	t.Helper()
	if m.phase != phaseNamespace || m.nsTyped {
		t.Fatalf("expected the namespace list, phase %v typed %v notice %q", m.phase, m.nsTyped, m.notice)
	}
	send(t, m, keys("/"+ns)...)
	send(t, m, enter) // enter in the search picks the highlighted namespace
	if m.phase != phaseConfigMap || m.objTyped {
		t.Fatalf("expected the configmap list, phase %v typed %v err %q notice %q", m.phase, m.objTyped, m.err, m.notice)
	}
	send(t, m, keys("/"+cm)...)
	send(t, m, enter)
}

func TestNamespaceAndConfigMapLists(t *testing.T) {
	m, state := testModel(t)
	kubetest.Seed(t, state, "compute", "prometheus-config", "prometheus.yml", "scrape_configs: []\n", "1")
	kubetest.SeedData(t, state, "compute", "app-settings", map[string]string{"a": "1", "b": "2"}, "1")
	kubetest.Seed(t, state, "monitoring", "other", "x", "y", "1")
	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	openFeature(t, m, RemoveJobs)

	view := m.View()
	for _, ns := range []string{"compute", "default", "kube-system", "monitoring"} {
		if !strings.Contains(view, ns) {
			t.Fatalf("namespace %s not listed:\n%s", ns, view)
		}
	}
	// Move with the arrows and pick with enter, without searching.
	send(t, m, enter) // first namespace: compute
	if m.nsInput.Value() != "compute" || m.phase != phaseConfigMap {
		t.Fatalf("namespace %q phase %v", m.nsInput.Value(), m.phase)
	}
	// A Prometheus feature lists only ConfigMaps holding a Prometheus config,
	// and says how many it left out.
	view = m.View()
	if !strings.Contains(view, "prometheus-config") || strings.Contains(view, "app-settings") {
		t.Fatalf("configmap list wrong:\n%s", view)
	}
	if !strings.Contains(view, "1 other configmap(s) hold no valid Prometheus config") || !strings.Contains(view, editKeyTitle) {
		t.Fatalf("hidden configmaps not explained:\n%s", view)
	}
	// esc goes back to the namespace list, keeping it.
	send(t, m, esc)
	if m.phase != phaseNamespace || m.nsTyped {
		t.Fatalf("esc: phase %v", m.phase)
	}
}

func TestBrokenPrometheusConfigIsNotListed(t *testing.T) {
	m, state := testModel(t)
	kubetest.Seed(t, state, "compute", "prometheus-config", "prometheus.yml", "scrape_configs: []\n", "1")
	// Broken YAML: it cannot be parsed as a Prometheus config.
	kubetest.Seed(t, state, "compute", "prometheus-broken", "prometheus.yml", "scrape_configs:\n  - job_name: [a\n", "1")
	send(t, m, tea.WindowSizeMsg{Width: 160, Height: 40})
	openFeature(t, m, RemoveJobs)
	send(t, m, enter) // the first namespace: compute
	m.objPicker.filter.Cursor.SetMode(cursor.CursorStatic)
	if view := m.View(); strings.Contains(view, "prometheus-broken") {
		t.Fatalf("a broken Prometheus config is listed:\n%s", view)
	}
	// Not even a search finds it.
	send(t, m, keys("/broken")...)
	if len(m.objPicker.visible) != 0 {
		t.Fatalf("search found %d hidden configmap(s)", len(m.objPicker.visible))
	}
}

func TestNoPrometheusConfigInNamespace(t *testing.T) {
	m, state := testModel(t)
	kubetest.Seed(t, state, "apps", "app-settings", "a", "1", "1")
	send(t, m, tea.WindowSizeMsg{Width: 160, Height: 40})
	openFeature(t, m, RemoveJobs)
	send(t, m, keys("/apps")...)
	send(t, m, enter)
	if m.phase != phaseNamespace || !strings.Contains(m.err, "none of the 1 configmap(s) in apps holds a valid Prometheus config") || !strings.Contains(m.err, editKeyTitle) {
		t.Fatalf("phase %v err %q", m.phase, m.err)
	}
}

func TestEditKeyListsEveryConfigMap(t *testing.T) {
	m, state := testModel(t)
	kubetest.Seed(t, state, "compute", "prometheus-config", "prometheus.yml", "scrape_configs: []\n", "1")
	kubetest.Seed(t, state, "compute", "prometheus-broken", "prometheus.yml", "scrape_configs:\n  - job_name: [a\n", "1")
	kubetest.SeedData(t, state, "compute", "app-settings", map[string]string{"a": "1"}, "1")
	send(t, m, tea.WindowSizeMsg{Width: 160, Height: 40})
	openFeature(t, m, EditKey)
	send(t, m, enter) // the first namespace: compute
	view := m.View()
	for _, cm := range []string{"app-settings", "prometheus-broken", "prometheus-config"} {
		if !strings.Contains(view, cm) {
			t.Fatalf("edit a key must list %s:\n%s", cm, view)
		}
	}
	if strings.Contains(view, "not listed") {
		t.Fatalf("edit a key hides configmaps:\n%s", view)
	}
}

func TestFallsBackToTypingWhenListingIsForbidden(t *testing.T) {
	m, state := testModel(t)
	kubetest.ForbidList(t, state, "namespaces")
	kubetest.ForbidList(t, state, "configmaps")
	openFeature(t, m, RemoveJobs)
	if m.phase != phaseNamespace || !m.nsTyped || !strings.Contains(m.notice, "Forbidden") {
		t.Fatalf("phase %v typed %v notice %q", m.phase, m.nsTyped, m.notice)
	}
	send(t, m, keys("compute")...)
	send(t, m, enter)
	if m.phase != phaseConfigMap || !m.objTyped {
		t.Fatalf("phase %v typed %v", m.phase, m.objTyped)
	}
	send(t, m, keys("nope")...)
	send(t, m, enter)
	if m.phase != phaseConfigMap || !strings.Contains(m.err, "not found") {
		t.Fatalf("phase %v err %q", m.phase, m.err)
	}
}

func TestEnterWithoutSelectionIsRefused(t *testing.T) {
	p := newPicker([]pickItem{{label: "a"}, {label: "b"}}, 10)
	if act, _ := p.update(enter); act != actNone || p.notice == "" {
		t.Fatalf("act %v notice %q", act, p.notice)
	}
}

func TestPickerScrollsWithCursor(t *testing.T) {
	items := make([]pickItem, 50)
	for i := range items {
		items[i] = pickItem{label: strings.Repeat("x", i+1)}
	}
	p := newPicker(items, 5)
	for range 20 {
		p.update(down)
	}
	if p.cursor != 20 || p.offset != 16 {
		t.Fatalf("cursor %d offset %d", p.cursor, p.offset)
	}
}

func TestFlowSelectsTargetsByHostname(t *testing.T) {
	b, err := os.ReadFile("../promcfg/testdata/targets.yml")
	if err != nil {
		t.Fatal(err)
	}
	m, state := testModel(t)
	kubetest.Seed(t, state, "compute", "prometheus-config", "prometheus.yml", string(b), "7")
	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})

	openFeature(t, m, RemoveTargets)
	choose(t, m, "compute", "prometheus-config")
	if m.phase != phasePick || len(m.picker.items) != 5 {
		t.Fatalf("phase %v items %d err %q", m.phase, len(m.picker.items), m.err)
	}
	m.picker.filter.Cursor.SetMode(cursor.CursorStatic)
	if !strings.Contains(m.View(), "hostname=site-a-dns01") {
		t.Fatal("hostname hint not shown")
	}
	// Search by the hostname hint, not the address.
	send(t, m, keys("/site-a-soa01")...)
	if len(m.picker.visible) != 2 {
		t.Fatalf("search should match both targets of site-a-soa01, got %d", len(m.picker.visible))
	}
	send(t, m, enter, space, down, space)
	if !send(t, m, enter) {
		t.Fatal("enter with a selection should quit the TUI")
	}
	want := []promcfg.JobTarget{{Job: "dns-node-exporter", Target: "198.51.100.40:9100"}, {Job: "dns-bind-exporter", Target: "198.51.100.40:9119"}}
	if m.result == nil || m.result.Feature != RemoveTargets || !reflect.DeepEqual(m.result.Targets, want) {
		t.Fatalf("result = %+v", m.result)
	}
}

func TestRestoreListsOnlyAppliedRuns(t *testing.T) {
	m, _ := testModel(t)
	mk := func(name string, status pipeline.Status) {
		dir := m.baseDir + "/" + name
		os.MkdirAll(dir, 0o700)
		meta := pipeline.RunMeta{Version: 1, Feature: "remove-jobs", Context: "staging", Namespace: "compute", ConfigMap: "prometheus-config", Key: "prometheus.yml", Items: []string{"remove job a"}, Status: status}
		b, _ := json.Marshal(meta)
		os.WriteFile(dir+"/run.json", b, 0o600)
		os.WriteFile(dir+"/rollback-patch.json", []byte(`{"data":{"prometheus.yml":"x"}}`), 0o600)
	}
	mk("16-12-2026_09-00-00", pipeline.StatusApplied)
	mk("16-12-2026_10-00-00", pipeline.StatusPending) // not applied: not restorable
	mk("16-12-2026_11-00-00", pipeline.StatusApplied)
	mk("16-12-2026_12-00-00", pipeline.StatusAborted)
	mk("16-12-2026_13-00-00", "") // an older dexter's run: no status

	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	openFeature(t, m, Restore)
	if m.phase != phaseRuns || len(m.runs) != 2 {
		t.Fatalf("phase %v runs %d err %q", m.phase, len(m.runs), m.err)
	}
	if !strings.Contains(m.View(), "remove job a") || !strings.Contains(m.View(), "staging") {
		t.Fatalf("run details missing:\n%s", m.View())
	}
	if !send(t, m, down, enter) {
		t.Fatal("enter should pick the run")
	}
	if m.result == nil || m.result.Feature != Restore || m.result.Run.Name() != "16-12-2026_09-00-00" {
		t.Fatalf("result = %+v", m.result)
	}
}

func TestResumeListsOnlyPendingRuns(t *testing.T) {
	m, _ := testModel(t)
	mk := func(name string, status pipeline.Status, item string) {
		dir := m.baseDir + "/" + name
		os.MkdirAll(dir, 0o700)
		meta := pipeline.RunMeta{Version: 1, Feature: "edit", Context: "staging", Namespace: "apps", ConfigMap: "api-config", Key: "settings.yaml", Items: []string{item}, Status: status}
		b, _ := json.Marshal(meta)
		os.WriteFile(dir+"/run.json", b, 0o600)
	}
	mk("16-12-2026_09-00-00", pipeline.StatusPending, "edit first")
	mk("16-12-2026_10-00-00", pipeline.StatusApplied, "edit applied")
	mk("16-12-2026_11-00-00", pipeline.StatusAborted, "edit aborted")
	mk("16-12-2026_12-00-00", pipeline.StatusPending, "edit second")

	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	openFeature(t, m, Resume)
	if m.phase != phaseRuns || len(m.runs) != 2 {
		t.Fatalf("phase %v runs %d err %q", m.phase, len(m.runs), m.err)
	}
	view := m.View()
	for _, s := range []string{"Resume a pending run", "edit second", "enter resume"} {
		if !strings.Contains(view, s) {
			t.Fatalf("view lacks %q:\n%s", s, view)
		}
	}
	if !send(t, m, down, enter) {
		t.Fatal("enter should pick the run")
	}
	if m.result == nil || m.result.Feature != Resume || m.result.Run.Name() != "16-12-2026_09-00-00" {
		t.Fatalf("result = %+v", m.result)
	}
}

func TestFlowEditKeyListsEveryKey(t *testing.T) {
	m, state := testModel(t)
	kubetest.SeedData(t, state, "apps", "api-config", map[string]string{
		"settings.json":  "{\"a\": 1}\n",
		"prometheus.yml": "scrape_configs: []\n",
	}, "3")

	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	openFeature(t, m, EditKey)
	choose(t, m, "apps", "api-config")
	if m.phase != phaseKey || len(m.keys) != 2 {
		t.Fatalf("phase %v keys %v err %q", m.phase, m.keys, m.err)
	}
	view := m.View()
	for _, s := range []string{"Which key do you want to edit?", "JSON · 9 B", "Prometheus config"} {
		if !strings.Contains(view, s) {
			t.Fatalf("view lacks %q:\n%s", s, view)
		}
	}
	if !send(t, m, down, enter) {
		t.Fatal("enter on a key should finish the TUI")
	}
	if m.result == nil || m.result.Feature != EditKey || m.result.Key != "settings.json" || m.result.CM == nil {
		t.Fatalf("result = %+v", m.result)
	}
}

// Only Exit and Ctrl+C leave dexter: q and esc do not, on the home screen or
// in a list.
func TestOnlyExitAndCtrlCLeave(t *testing.T) {
	m, state := testModel(t)
	kubetest.Seed(t, state, "compute", "settings", "app.yaml", "a: 1\n", "7")
	send(t, m, tea.WindowSizeMsg{Width: 100, Height: 40})
	if send(t, m, append(keys("q"), esc)...) || m.phase != phaseMenu {
		t.Fatalf("q or esc left the home screen (phase %v)", m.phase)
	}
	openFeature(t, m, EditKey) // the namespace list
	if send(t, m, keys("q")...) || m.phase != phaseNamespace {
		t.Fatalf("q left the namespace list (phase %v)", m.phase)
	}
	send(t, m, esc)
	if m.phase != phaseMenu {
		t.Fatalf("esc: phase %v", m.phase)
	}
	if !strings.Contains(m.View(), "Exit") {
		t.Fatalf("home screen has no Exit:\n%s", m.View())
	}

	for range len(features) {
		send(t, m, down) // the cursor stops on the last entry, Exit
	}
	if !send(t, m, enter) || m.result != nil {
		t.Fatalf("Exit: result %+v", m.result)
	}

	m, _ = testModel(t)
	if !send(t, m, tea.KeyMsg{Type: tea.KeyCtrlC}) || m.result != nil {
		t.Fatal("Ctrl+C did not leave")
	}
}

func TestFlowEditContainer(t *testing.T) {
	m, state := testModel(t)
	kubetest.SeedWorkload(t, state, "default", kubetest.FakeWorkload{Ref: "deployment/api", Replicas: 3, Strategy: "RollingUpdate",
		Containers: []kubetest.FakeContainer{
			{Name: "istio-proxy"},
			{Name: "api", Resources: map[string]any{"requests": map[string]any{"cpu": "250m"}}},
		}})
	kubetest.SeedWorkload(t, state, "default", kubetest.FakeWorkload{Ref: "daemonset/agent", Replicas: 5, Strategy: "RollingUpdate",
		Containers: []kubetest.FakeContainer{{Name: "agent"}}})

	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	openFeature(t, m, EditContainer)
	if m.feature != EditContainer {
		t.Fatalf("feature %v", m.feature)
	}
	send(t, m, keys("/default")...)
	send(t, m, enter)
	if m.phase != phaseConfigMap || m.objTyped {
		t.Fatalf("phase %v typed %v err %q notice %q", m.phase, m.objTyped, m.err, m.notice)
	}
	view := m.View()
	for _, s := range []string{"Workload", "deployment/api", "3 pods · 2 containers", "daemonset/agent", "5 pods · 1 container"} {
		if !strings.Contains(view, s) {
			t.Fatalf("view lacks %q:\n%s", s, view)
		}
	}
	send(t, m, keys("/deployment")...)
	send(t, m, enter)
	if m.phase != phaseKey || len(m.keys) != 2 {
		t.Fatalf("phase %v keys %v err %q", m.phase, m.keys, m.err)
	}
	view = m.View()
	for _, s := range []string{"Which container do you want to edit?", "example/istio-proxy · 0 variables", "example/api · 0 variables"} {
		if !strings.Contains(view, s) {
			t.Fatalf("view lacks %q:\n%s", s, view)
		}
	}
	send(t, m, down, enter)
	if m.phase != phasePick {
		t.Fatalf("phase %v err %q", m.phase, m.err)
	}
	m.picker.filter.Cursor.SetMode(cursor.CursorStatic)
	view = m.View()
	for _, s := range []string{"What do you want to edit in container api?", "image", "example/api", "resources", "requests cpu 250m · limits none", "one patch and one rollout"} {
		if !strings.Contains(view, s) {
			t.Fatalf("view lacks %q:\n%s", s, view)
		}
	}
	// Nothing selected: enter does nothing. Then resources and image, picked
	// in that order, come back in the file's order.
	if send(t, m, enter) {
		t.Fatal("enter with nothing selected finished the TUI")
	}
	send(t, m, down, down, down, space, tea.KeyMsg{Type: tea.KeyUp}, tea.KeyMsg{Type: tea.KeyUp}, tea.KeyMsg{Type: tea.KeyUp}, space)
	if !send(t, m, enter) {
		t.Fatalf("enter should finish the TUI: %s", m.View())
	}
	r := m.result
	if r == nil || r.Feature != EditContainer || r.Namespace != "default" || r.Workload != "deployment/api" || r.Container != "api" ||
		strings.Join(r.Sections, ",") != "image,resources" || len(r.RawYAML) == 0 {
		t.Fatalf("result = %+v", r)
	}
}

func TestEditContainerTypedWhenListingIsForbidden(t *testing.T) {
	m, state := testModel(t)
	kubetest.SeedWorkload(t, state, "default", kubetest.FakeWorkload{Ref: "statefulset/db", Replicas: 1, Strategy: "RollingUpdate",
		Containers: []kubetest.FakeContainer{{Name: "db"}}})
	kubetest.ForbidList(t, state, "workloads")

	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	openFeature(t, m, EditContainer)
	send(t, m, keys("/default")...)
	send(t, m, enter)
	if m.phase != phaseConfigMap || !m.objTyped || !strings.Contains(m.notice, "could not list workloads") {
		t.Fatalf("phase %v typed %v notice %q", m.phase, m.objTyped, m.notice)
	}
	send(t, m, keys("db")...)
	send(t, m, enter)
	if !strings.Contains(m.err, "deployment/NAME") {
		t.Fatalf("a bare name should be refused: err %q", m.err)
	}
	m.objInput.SetValue("")
	send(t, m, keys("statefulset/db")...)
	// One container: it is picked straight away, then the sections.
	send(t, m, enter)
	if m.phase != phasePick {
		t.Fatalf("expected the sections: phase %v err %q", m.phase, m.err)
	}
	if !send(t, m, space, enter) {
		t.Fatalf("expected the TUI to finish: phase %v err %q", m.phase, m.err)
	}
	if r := m.result; r == nil || r.Workload != "statefulset/db" || r.Container != "db" || strings.Join(r.Sections, ",") != "image" {
		t.Fatalf("result = %+v", r)
	}
}

func seedServices(t *testing.T, state string) {
	t.Helper()
	for _, name := range []string{"api", "web"} {
		kubetest.SeedObject(t, state, "default", map[string]any{
			"apiVersion": "v1", "kind": "Service",
			"metadata": map[string]any{"name": name, "namespace": "default", "resourceVersion": "3"},
			"spec":     map[string]any{"type": "ClusterIP", "ports": []any{map[string]any{"port": 80}}},
		})
	}
}

func TestFlowEditObject(t *testing.T) {
	m, state := testModel(t)
	seedServices(t, state)
	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	openFeature(t, m, EditObject)
	send(t, m, keys("/default")...)
	send(t, m, enter)
	if m.phase != phaseKind || !strings.Contains(m.View(), "Service") {
		t.Fatalf("phase %v err %q:\n%s", m.phase, m.err, m.View())
	}
	send(t, m, enter) // Service
	if m.phase != phaseConfigMap || m.objTyped {
		t.Fatalf("phase %v typed %v err %q notice %q", m.phase, m.objTyped, m.err, m.notice)
	}
	view := m.View()
	for _, s := range []string{"Service", "api", "web", "ClusterIP · ports 80"} {
		if !strings.Contains(view, s) {
			t.Fatalf("view lacks %q:\n%s", s, view)
		}
	}
	// esc goes back to the kinds, enter comes back to the list.
	send(t, m, esc)
	if m.phase != phaseKind {
		t.Fatalf("esc: phase %v", m.phase)
	}
	send(t, m, enter)
	send(t, m, keys("/web")...)
	if !send(t, m, enter) {
		t.Fatalf("enter on an object should finish the TUI: phase %v err %q", m.phase, m.err)
	}
	if r := m.result; r == nil || r.Feature != EditObject || r.Namespace != "default" || r.Resource != "service/web" || len(r.RawYAML) == 0 {
		t.Fatalf("result = %+v", r)
	}
}

func TestEditObjectTypedWhenListingIsForbidden(t *testing.T) {
	m, state := testModel(t)
	seedServices(t, state)
	kubetest.ForbidList(t, state, "services")
	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	openFeature(t, m, EditObject)
	send(t, m, keys("/default")...)
	send(t, m, enter, enter)
	if !m.objTyped || !strings.Contains(m.notice, "could not list services") {
		t.Fatalf("typed %v notice %q", m.objTyped, m.notice)
	}
	send(t, m, keys("service/api")...)
	send(t, m, enter)
	if !strings.Contains(m.err, "type only the service's name") {
		t.Fatalf("err %q", m.err)
	}
	m.objInput.SetValue("")
	send(t, m, keys("api")...)
	if !send(t, m, enter) || m.result == nil || m.result.Resource != "service/api" {
		t.Fatalf("result = %+v err %q", m.result, m.err)
	}
}
