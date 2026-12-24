package tui

import (
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/felipeatsix/dexter/internal/editor"
	"github.com/felipeatsix/dexter/internal/pipeline"
	"github.com/felipeatsix/dexter/internal/ui"
)

// installed caches which known editors are installed, by ID: the home
// screen shows it on every render.
func (m *model) refreshInstalled() {
	m.installed = map[string]bool{}
	for _, e := range editor.Known {
		m.installed[e.ID] = e.Installed()
	}
}

// editorPanel is the home screen's top-right panel: each editor dexter can
// open files in, installed or uninstalled (dim), and the one in use (green).
func (m *model) editorPanel() string {
	var b strings.Builder
	b.WriteString(ui.Bold.Render("dexter's editors") + "\n")
	width := 0
	for _, e := range editor.Known {
		width = max(width, len(e.Name))
	}
	for _, e := range editor.Known {
		name := e.Name + strings.Repeat(" ", width-len(e.Name))
		var line string
		switch {
		case e.ID == m.editor.ID:
			line = ui.Success.Render(name + "  in use")
		case m.installed[e.ID]:
			line = ui.Dim.Render(name + "  installed")
		default:
			line = ui.Dim.Render(name + "  uninstalled")
		}
		b.WriteString(line + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// countRuns counts the runs the home screen's runs panel shows.
func (m *model) countRuns() {
	runs, _ := pipeline.ListRuns(m.baseDir)
	m.pendingRuns, m.rollbackRuns = 0, 0
	for _, r := range runs {
		switch {
		case r.Status == pipeline.StatusPending:
			m.pendingRuns++
		case r.Restorable():
			m.rollbackRuns++
		}
	}
}

// runsPanel is the home screen's runs column: how many runs "Resume a
// pending run" and "Rollback a previous run" can pick from.
func (m *model) runsPanel() string {
	line := func(label string, n int) string {
		text := fmt.Sprintf("%-10s %d", label, n)
		if n == 0 {
			return ui.Dim.Render(text)
		}
		return ui.Accent.Render(text)
	}
	return ui.Bold.Render("dexter's runs") + "\n" + line("pending", m.pendingRuns) + "\n" + line("roll back", m.rollbackRuns)
}

// besidePanel puts the editor and runs panels to the right of left when the
// screen is wide enough, else under it.
func (m *model) besidePanel(left string) string {
	panel := lipgloss.JoinHorizontal(lipgloss.Top, m.editorPanel(), "    ", m.runsPanel())
	gap := m.width - 4 - lipgloss.Width(left) - lipgloss.Width(panel)
	if gap < 4 {
		return left + "\n\n" + panel
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, left, strings.Repeat(" ", gap), panel)
}

// openEditors lists the editors to pick from, from the home screen.
func (m *model) openEditors() (tea.Model, tea.Cmd) {
	m.err, m.notice, m.done, m.doneWarn = "", "", "", false
	m.refreshInstalled()
	items := make([]pickItem, len(editor.Known))
	cursor := 0
	for i, e := range editor.Known {
		hint := "uninstalled"
		if m.installed[e.ID] {
			hint = "installed"
		}
		if e.ID == m.editor.ID {
			hint = "in use"
			cursor = i
		}
		if e.ID == "vi" {
			hint += " · fallback"
		}
		items[i] = pickItem{label: e.Name, hint: hint}
	}
	m.edPicker = newSinglePicker(items, m.listHeight())
	m.edPicker.cursor = cursor
	m.edPicker.clamp()
	m.phase = phaseEditors
	return m, nil
}

func (m *model) updateEditors(msg tea.Msg) (tea.Model, tea.Cmd) {
	action, cmd := m.edPicker.update(msg)
	switch action {
	case actConfirm:
		i, _ := m.edPicker.current()
		e := editor.Known[i]
		if !m.installed[e.ID] {
			m.err = e.Name + " is uninstalled: install it, or pick an installed editor"
			return m, nil
		}
		m.editor, m.phase, m.err = e, phaseMenu, ""
		m.done = "files open in " + e.Name + " from now on"
		if err := editor.SaveChoice(m.settingsPath, e.ID); err != nil {
			m.done += " (for this session: could not save the choice: " + firstLine(err.Error()) + ")"
		}
		return m, nil
	case actBack:
		m.err, m.phase = "", phaseMenu
		return m, nil
	}
	return m, cmd
}

func (m *model) viewEditors() string {
	var b strings.Builder
	b.WriteString(ui.Title.Render("Pick an editor") + "\n\n")
	b.WriteString(m.edPicker.view())
	b.WriteString("\n\n" + ui.Accent.Render("micro and vim open YAML and JSON with dexter's settings: highlighting, 2-space indent, spaces for tabs"))
	b.WriteString("\n" + ui.Accent.Render("until you pick one, dexter uses micro, else vim, else vi: vi opens files as they are, without highlighting or indentation settings"))
	return b.String()
}
