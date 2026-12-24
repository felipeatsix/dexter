package tui

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/cursor"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/felipeatsix/dexter/internal/kube/kubetest"
)

func openContextList(t *testing.T, m *model) {
	t.Helper()
	send(t, m, keys("c")...)
	if m.phase != phaseContexts {
		t.Fatalf("phase %v err %q", m.phase, m.err)
	}
	m.ctxPicker.filter.Cursor.SetMode(cursor.CursorStatic)
}

func pickContext(t *testing.T, m *model, name string) {
	t.Helper()
	openContextList(t, m)
	send(t, m, keys("/"+name)...)
	send(t, m, enter)
}

func TestSwitchContext(t *testing.T) {
	m, state := testModel(t)
	kubetest.SeedContexts(t, state, []string{"fake-ctx", "staging", "prod-eu"})
	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	if !strings.Contains(m.View(), "c switch context") {
		t.Fatalf("home screen hint:\n%s", m.View())
	}
	openContextList(t, m)
	view := m.View()
	for _, s := range []string{"Switch context", "fake-ctx", "current", "staging", "prod-eu", "production", "Only dexter switches, until you exit"} {
		if !strings.Contains(view, s) {
			t.Fatalf("view lacks %q:\n%s", s, view)
		}
	}
	send(t, m, esc)

	pickContext(t, m, "staging")
	if m.phase != phaseMenu || m.kube.Context() != "staging" {
		t.Fatalf("phase %v context %s err %q", m.phase, m.kube.Context(), m.err)
	}
	if view := m.View(); !strings.Contains(view, "kube context: staging") || !strings.Contains(view, "switched to context staging") {
		t.Fatalf("home screen:\n%s", view)
	}
	// The features use the new context, and a result carries it.
	openFeature(t, m, EditKey)
	if calls := strings.Join(kubetest.Calls(t, state), "\n"); !strings.Contains(calls, "--context staging get namespaces") {
		t.Fatalf("namespaces not listed in staging:\n%s", calls)
	}
}

func TestSwitchContextThatDoesNotAnswer(t *testing.T) {
	m, state := testModel(t)
	kubetest.SeedContexts(t, state, []string{"fake-ctx", "dev"}, "dev")
	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	pickContext(t, m, "dev")
	if m.phase != phaseContexts || m.kube.Context() != "fake-ctx" || !strings.Contains(m.err, "context dev does not answer") ||
		!strings.Contains(m.err, "kubectl --context dev get namespaces") {
		t.Fatalf("phase %v context %s err %q", m.phase, m.kube.Context(), m.err)
	}
}

func TestSwitchToProductionAsksForYes(t *testing.T) {
	m, state := testModel(t)
	kubetest.SeedContexts(t, state, []string{"fake-ctx", "prod-eu"})
	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})

	// Anything but yes keeps the current context.
	pickContext(t, m, "prod-eu")
	if m.phase != phaseConfirmContext || !strings.Contains(m.View(), "looks like production") || !slices.Contains(prodWarnings, m.prodWarning) ||
		!strings.Contains(m.View(), m.prodWarning) {
		t.Fatalf("phase %v:\n%s", m.phase, m.View())
	}
	m.confirm.Cursor.SetMode(cursor.CursorStatic)
	send(t, m, keys("y")...)
	send(t, m, enter)
	if m.phase != phaseMenu || m.kube.Context() != "fake-ctx" || !strings.Contains(m.View(), "still on context fake-ctx") {
		t.Fatalf("phase %v context %s:\n%s", m.phase, m.kube.Context(), m.View())
	}

	// YES, in any case, switches.
	pickContext(t, m, "prod-eu")
	m.confirm.Cursor.SetMode(cursor.CursorStatic)
	send(t, m, keys("YES")...)
	send(t, m, enter)
	if m.kube.Context() != "prod-eu" {
		t.Fatalf("context %s", m.kube.Context())
	}
	if view := m.View(); !strings.Contains(view, "kube context: prod-eu") || !strings.Contains(view, "⚠ switched to context prod-eu: careful out there") {
		t.Fatalf("home screen:\n%s", view)
	}
	// Choosing the current context again changes nothing.
	pickContext(t, m, "prod-eu")
	if m.phase != phaseMenu || !strings.Contains(m.View(), "already on context prod-eu") {
		t.Fatalf("phase %v:\n%s", m.phase, m.View())
	}
}

func TestProdWarnings(t *testing.T) {
	seen := map[string]bool{}
	for _, w := range prodWarnings {
		if r, _ := utf8.DecodeRuneInString(w); r < 0x2000 || seen[w] {
			t.Fatalf("a warning starts without an emoji, or twice: %q", w)
		}
		seen[w] = true
	}
	if len(prodWarnings) != 5 {
		t.Fatalf("%d warnings", len(prodWarnings))
	}
}

// startedOnProduction is a model as Run builds it when dexter starts on a
// production context.
func startedOnProduction(t *testing.T) (*model, string) {
	t.Helper()
	m, state := testModel(t)
	kubetest.SeedContexts(t, state, []string{"prod-eu", "staging"})
	m.kube = m.kube.WithContext("prod-eu")
	m.confirmStart()
	m.confirm.Cursor.SetMode(cursor.CursorStatic)
	send(t, m, tea.WindowSizeMsg{Width: 120, Height: 40})
	return m, state
}

func TestStartOnProductionAsksForYes(t *testing.T) {
	m, _ := startedOnProduction(t)
	view := m.View()
	if m.phase != phaseConfirmContext || !strings.Contains(view, m.prodWarning) || !strings.Contains(view, "dexter starts on it") {
		t.Fatalf("phase %v:\n%s", m.phase, view)
	}
	// No yes: the context list. Leaving it, or picking the same context,
	// comes back here: no home screen on production without a yes.
	send(t, m, keys("no")...)
	send(t, m, enter)
	if m.phase != phaseContexts {
		t.Fatalf("phase %v", m.phase)
	}
	send(t, m, esc)
	if m.phase != phaseConfirmContext {
		t.Fatalf("esc from the list: phase %v", m.phase)
	}
	send(t, m, esc)
	m.ctxPicker.filter.Cursor.SetMode(cursor.CursorStatic)
	send(t, m, keys("/prod-eu")...)
	send(t, m, enter)
	if m.phase != phaseConfirmContext {
		t.Fatalf("same context from the list: phase %v", m.phase)
	}
	// yes: the home screen, on production.
	m.confirm.Cursor.SetMode(cursor.CursorStatic)
	send(t, m, keys("yes")...)
	send(t, m, enter)
	if m.phase != phaseMenu || m.kube.Context() != "prod-eu" || m.unconfirmed || !strings.Contains(m.View(), "⚠ on context prod-eu: careful out there") {
		t.Fatalf("phase %v context %s:\n%s", m.phase, m.kube.Context(), m.View())
	}
}

func TestStartOnProductionPickAnother(t *testing.T) {
	m, _ := startedOnProduction(t)
	send(t, m, esc) // pick another context
	m.ctxPicker.filter.Cursor.SetMode(cursor.CursorStatic)
	send(t, m, keys("/staging")...)
	send(t, m, enter)
	if m.phase != phaseMenu || m.kube.Context() != "staging" || m.unconfirmed {
		t.Fatalf("phase %v context %s unconfirmed %v", m.phase, m.kube.Context(), m.unconfirmed)
	}
}
