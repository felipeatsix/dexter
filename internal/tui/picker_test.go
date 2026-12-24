package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"github.com/felipeatsix/dexter/internal/ui"
)

func TestTargetRowColorsJobAndTargetApart(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI)
	defer lipgloss.SetColorProfile(prev)

	p := newPicker([]pickItem{{label: "blackbox", detail: "https://a.example/", hint: "team=x"}}, 10)
	view := p.view()
	// Job in cyan (ANSI 96), target in blue (ANSI 94), "›" between them. The
	// row is under the cursor, so both are also bold (1;).
	for _, s := range []string{"96mblackbox", "94mhttps://a.example/", " › "} {
		if !strings.Contains(view, s) {
			t.Fatalf("view lacks %q:\n%q", s, view)
		}
	}
}

func TestSearchMatchesJobAndTargetTogether(t *testing.T) {
	p := newPicker([]pickItem{
		{label: "blackbox", detail: "https://a.example/"},
		{label: "blackbox", detail: "https://b.example/"},
	}, 10)
	p.filter.SetValue("blackbox › https://b")
	p.refilter()
	if len(p.visible) != 1 || p.visible[0] != 1 {
		t.Fatalf("visible = %v", p.visible)
	}
}

// A selected row reads as removed (red, struck through) only in a picker of
// what a feature removes; elsewhere it reads as picked (green).
func TestSelectedRowStyle(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI)
	defer lipgloss.SetColorProfile(prev)
	items := []pickItem{{label: "image"}, {label: "env"}}
	for _, c := range []struct {
		p       picker
		want    string
		notWant string
	}{
		{newRemovePicker(items, 5), ui.JobRemoved.Bold(true).Render("image"), ui.Picked.Bold(true).Render("image")},
		{newPicker(items, 5), ui.Picked.Bold(true).Render("image"), ui.JobRemoved.Bold(true).Render("image")},
	} {
		c.p.toggle()
		view := c.p.view()
		if !strings.Contains(view, c.want) || strings.Contains(view, c.notWant) {
			t.Fatalf("removes=%v:\n%q", c.p.removes, view)
		}
	}
}
