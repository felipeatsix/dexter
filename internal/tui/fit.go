package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// Bubble Tea drops the top lines of a view taller than the terminal, and cuts
// lines wider than it. The functions here make every screen fit instead.

// padX and padY are the empty columns and rows around every screen, both
// sides together.
const (
	padX = 4
	padY = 2
)

// innerWidth and innerHeight are the room inside the padding.
func (m *model) innerWidth() int  { return max(m.width-padX, 1) }
func (m *model) innerHeight() int { return max(m.height-padY, 1) }

// fitWidth wraps the lines of s wider than width. List rows (they start with
// the cursor or its indent) are shortened with "…", to stay one line each.
func fitWidth(s string, width int) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		if lipgloss.Width(l) <= width {
			continue
		}
		if plain := ansi.Strip(l); isCursorRow(l) || strings.HasPrefix(plain, "  ") {
			lines[i] = ansi.Truncate(l, width, "…")
		} else {
			lines[i] = lipgloss.NewStyle().Width(width).Render(l)
		}
	}
	return strings.Join(lines, "\n")
}

func isCursorRow(line string) bool { return strings.HasPrefix(ansi.Strip(line), "❯ ") }

// fitHeight shortens s to height lines: it drops blank lines, only as many as
// needed, then the lines furthest from the cursor's row. The last line (the
// keys, or an error) always stays; without a cursor row, so does the end.
func fitHeight(s string, height int) string {
	lines := strings.Split(s, "\n")
	over := len(lines) - height
	if over <= 0 {
		return s
	}
	kept := make([]string, 0, len(lines))
	for _, l := range lines {
		if over > 0 && strings.TrimSpace(ansi.Strip(l)) == "" {
			over--
			continue
		}
		kept = append(kept, l)
	}
	if over <= 0 {
		return strings.Join(kept, "\n")
	}
	last := len(kept) - 1
	if height <= 1 {
		return kept[last]
	}
	cursor := last - 1
	for i, l := range kept {
		if isCursorRow(l) {
			cursor = i
			break
		}
	}
	rows := height - 1
	start := min(max(cursor-rows+1, 0), last-rows)
	return strings.Join(append(kept[start:start+rows:start+rows], kept[last]), "\n")
}

// activePicker is the list on screen, or nil.
func (m *model) activePicker() *picker {
	switch {
	case m.phase == phaseNamespace && !m.nsTyped:
		return &m.nsPicker
	case m.phase == phaseConfigMap && !m.objTyped:
		return &m.objPicker
	case m.phase == phasePick:
		return &m.picker
	case m.phase == phaseContexts:
		return &m.ctxPicker
	case m.phase == phaseEditors:
		return &m.edPicker
	}
	return nil
}

// fitPicker gives the list on screen the rows that the rest of its screen
// leaves free, measured by rendering it with a single row.
func (m *model) fitPicker() {
	p := m.activePicker()
	if p == nil {
		return
	}
	height := p.height
	p.height = 1
	rest := lipgloss.Height(m.content()) - min(len(p.visible), 1)
	p.height = height
	p.setHeight(max(m.innerHeight()-rest, 3))
}
