package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/felipeatsix/dexter/internal/pipeline"
)

// checkFits fails if the view is larger than the terminal, or hides the row
// under the cursor.
func checkFits(t *testing.T, m *model, w, h int, wantCursor bool) string {
	t.Helper()
	view := m.View()
	if gw, gh := lipgloss.Width(view), lipgloss.Height(view); gw > w || gh > h {
		t.Fatalf("phase %v: view is %dx%d in a %dx%d terminal:\n%s", m.phase, gw, gh, w, h, view)
	}
	if wantCursor && !strings.Contains(view, "❯ ") {
		t.Fatalf("phase %v at %dx%d: no cursor row:\n%s", m.phase, w, h, view)
	}
	return view
}

func TestMenuFitsTerminal(t *testing.T) {
	for _, w := range []int{30, 50, 80, 120, 200} {
		for h := 5; h <= 60; h++ {
			m, _ := testModel(t)
			m.done = "switched to context staging"
			send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
			for i, f := range features {
				m.menuCursor = i
				if view := checkFits(t, m, w, h, true); w >= 80 && !strings.Contains(view, "❯ "+f.title) {
					t.Fatalf("%dx%d: %q is not under the cursor:\n%s", w, h, f.title, view)
				}
			}
		}
	}
}

func TestMenuLayouts(t *testing.T) {
	for _, c := range []struct {
		w, h                 int
		banner, first, other bool // the banner, the first feature's description, another's
	}{
		{120, 50, true, true, true},
		{120, 30, true, true, false},
		{80, 24, false, true, false},
		{80, 18, false, false, false},
	} {
		m, _ := testModel(t)
		send(t, m, tea.WindowSizeMsg{Width: c.w, Height: c.h})
		view := checkFits(t, m, c.w, c.h, true)
		for s, want := range map[string]bool{
			banner[1]:                c.banner,
			"The spec, labels":       c.first,
			"Leave dexter.":          c.other,
			"kube context: fake-ctx": true,
			"ctrl+c exit":            true,
		} {
			if strings.Contains(view, s) != want {
				t.Errorf("%dx%d: %q shown: %v, want %v:\n%s", c.w, c.h, s, !want, want, view)
			}
		}
	}
}

func TestPickersFitTerminal(t *testing.T) {
	items := make([]pickItem, 60)
	for i := range items {
		items[i] = pickItem{label: fmt.Sprintf("item-%02d-%s", i, strings.Repeat("x", 90)), hint: "hint"}
	}
	for _, phase := range []phase{phaseNamespace, phaseConfigMap, phasePick, phaseContexts, phaseEditors} {
		for _, w := range []int{40, 80, 160} {
			for h := 6; h <= 50; h += 4 {
				m, _ := testModel(t)
				m.phase, m.feature, m.cmHidden = phase, RemoveJobs, 3
				*m.activePicker() = newPicker(items, 3)
				m.err = "something went wrong"
				send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
				for range items {
					send(t, m, down)
					checkFits(t, m, w, h, true)
				}
				if view := m.View(); !strings.Contains(view, "❯ [ ] item-59") {
					t.Fatalf("phase %v at %dx%d: the last item is not under the cursor:\n%s", phase, w, h, view)
				}
			}
		}
	}
}

func TestRunsFitTerminal(t *testing.T) {
	m, _ := testModel(t)
	m.phase, m.feature = phaseRuns, Restore
	for range 40 {
		r := pipeline.RunMeta{Context: "staging", Feature: "remove-jobs", Started: time.Now()}
		for j := range 30 {
			r.Items = append(r.Items, fmt.Sprintf("remove job %d", j))
		}
		m.runs = append(m.runs, r)
	}
	for _, w := range []int{40, 80, 160} {
		for h := 6; h <= 50; h++ {
			send(t, m, tea.WindowSizeMsg{Width: w, Height: h})
			for m.runCursor = range m.runs {
				view := checkFits(t, m, w, h, true)
				if h >= 24 && !strings.Contains(view, "more") {
					t.Fatalf("%dx%d: the changes left out are not counted:\n%s", w, h, view)
				}
			}
		}
	}
}
