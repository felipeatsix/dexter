package tui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/felipeatsix/dexter/internal/ui"
)

type pickerAction int

const (
	actNone pickerAction = iota
	actConfirm
	actBack
)

// pickItem is one row: a label, an optional detail shown after "›" in its own
// color (a job's target), and a dim hint. Search matches all three.
type pickItem struct {
	label  string
	detail string
	hint   string
}

// text is the row as search sees it: "label › detail hint".
func (it pickItem) text() string {
	s := it.label
	if it.detail != "" {
		s += " › " + it.detail
	}
	return s + " " + it.hint
}

// picker is a searchable list: multi-select (space toggles, enter confirms
// the selection) or, with single, a chooser (enter picks the row under the
// cursor, also straight from the search).
type picker struct {
	single bool
	// removes marks a selected row as removed (red, struck through), for the
	// pickers of what a feature deletes; otherwise a selected row is picked
	// (green), as for the sections of a container to edit.
	removes  bool
	items    []pickItem
	selected map[int]bool
	visible  []int // indexes into items that match the filter
	cursor   int   // position in visible
	offset   int   // first visible row on screen
	height   int   // rows available for items

	filter    textinput.Model
	filtering bool
	notice    string
}

// filterCursor is the search box's cursor mode; tests make it static so no
// command waits on a blink timer.
var filterCursor = cursor.CursorBlink

func newPicker(items []pickItem, height int) picker {
	f := textinput.New()
	f.Cursor.SetMode(filterCursor)
	f.Prompt = "/"
	f.Placeholder = "search"
	f.PromptStyle = ui.Accent
	p := picker{items: items, selected: map[int]bool{}, height: height, filter: f}
	p.refilter()
	return p
}

// newRemovePicker is a multi-select picker of what the feature removes.
func newRemovePicker(items []pickItem, height int) picker {
	p := newPicker(items, height)
	p.removes = true
	return p
}

func newSinglePicker(items []pickItem, height int) picker {
	p := newPicker(items, height)
	p.single = true
	return p
}

// current returns the index of the item under the cursor.
func (p *picker) current() (int, bool) {
	if len(p.visible) == 0 {
		return 0, false
	}
	return p.visible[p.cursor], true
}

func (p *picker) setHeight(h int) {
	p.height = h
	p.clamp()
}

func (p *picker) refilter() {
	q := strings.ToLower(strings.TrimSpace(p.filter.Value()))
	p.visible = p.visible[:0]
	for i, it := range p.items {
		if q == "" || strings.Contains(strings.ToLower(it.text()), q) {
			p.visible = append(p.visible, i)
		}
	}
	p.clamp()
}

func (p *picker) clamp() {
	if p.cursor >= len(p.visible) {
		p.cursor = len(p.visible) - 1
	}
	if p.cursor < 0 {
		p.cursor = 0
	}
	h := max(p.height, 1)
	if p.cursor < p.offset {
		p.offset = p.cursor
	}
	if p.cursor >= p.offset+h {
		p.offset = p.cursor - h + 1
	}
	if maxOff := max(len(p.visible)-h, 0); p.offset > maxOff {
		p.offset = maxOff
	}
}

func (p *picker) move(delta int) {
	p.cursor += delta
	p.clamp()
}

func (p *picker) toggle() {
	if len(p.visible) == 0 {
		return
	}
	idx := p.visible[p.cursor]
	if p.selected[idx] {
		delete(p.selected, idx)
	} else {
		p.selected[idx] = true
	}
}

func (p *picker) clearFilter() {
	p.filter.SetValue("")
	p.refilter()
}

// selectedIndexes returns the selected items' indexes, in list order.
func (p *picker) selectedIndexes() []int {
	var out []int
	for i := range p.items {
		if p.selected[i] {
			out = append(out, i)
		}
	}
	return out
}

func (p *picker) update(msg tea.Msg) (pickerAction, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		if p.filtering {
			var cmd tea.Cmd
			p.filter, cmd = p.filter.Update(msg)
			return actNone, cmd
		}
		return actNone, nil
	}
	p.notice = ""

	if p.filtering {
		switch key.String() {
		case "enter":
			p.filtering = false
			p.filter.Blur()
			if p.single {
				if _, ok := p.current(); ok {
					return actConfirm, nil
				}
			}
			return actNone, nil
		case "esc":
			p.filtering = false
			p.filter.Blur()
			p.clearFilter()
			return actNone, nil
		case "up", "ctrl+p":
			p.move(-1)
			return actNone, nil
		case "down", "ctrl+n":
			p.move(1)
			return actNone, nil
		}
		var cmd tea.Cmd
		p.filter, cmd = p.filter.Update(msg)
		p.refilter()
		return actNone, cmd
	}

	switch key.String() {
	case "up", "k":
		p.move(-1)
	case "down", "j":
		p.move(1)
	case "pgup", "ctrl+u":
		p.move(-p.height)
	case "pgdown", "ctrl+d":
		p.move(p.height)
	case "home", "g":
		p.cursor = 0
		p.clamp()
	case "end", "G":
		p.cursor = len(p.visible) - 1
		p.clamp()
	case " ", "space":
		if !p.single {
			p.toggle()
		}
	case "/":
		p.filtering = true
		return actNone, p.filter.Focus()
	case "esc":
		if p.filter.Value() != "" {
			p.clearFilter()
			return actNone, nil
		}
		return actBack, nil
	case "enter":
		if p.single {
			if _, ok := p.current(); !ok {
				p.notice = "nothing to select"
				return actNone, nil
			}
			return actConfirm, nil
		}
		if len(p.selected) == 0 {
			p.notice = "select at least one item with space"
			return actNone, nil
		}
		return actConfirm, nil
	}
	return actNone, nil
}

func (p *picker) view() string {
	var b strings.Builder

	if p.filtering || p.filter.Value() != "" {
		b.WriteString(p.filter.View())
		b.WriteString("\n\n")
	}

	if len(p.visible) == 0 {
		b.WriteString(ui.Dim.Render("  nothing matches the search"))
		b.WriteString("\n")
	}
	end := min(p.offset+p.height, len(p.visible))
	for row := p.offset; row < end; row++ {
		idx := p.visible[row]
		cursor, box, name, detail := "  ", ui.Dim.Render("[ ]")+" ", ui.Job, ui.Target
		if p.single {
			box = ""
		} else if p.selected[idx] && p.removes {
			box = ui.Danger.Render("[x]") + " "
			name, detail = ui.JobRemoved, ui.JobRemoved
		} else if p.selected[idx] {
			box = ui.Picked.Render("[x]") + " "
			name, detail = ui.Picked, ui.Picked
		}
		if row == p.cursor {
			cursor = ui.Cursor.Render("❯ ")
			name, detail = name.Bold(true), detail.Bold(true)
		}
		line := cursor + box + name.Render(p.items[idx].label)
		if d := p.items[idx].detail; d != "" {
			line += ui.Dim.Render(" › ") + detail.Render(d)
		}
		if h := p.items[idx].hint; h != "" {
			line += "  " + ui.Dim.Render(h)
		}
		b.WriteString(line + "\n")
	}

	b.WriteString("\n")
	status := fmt.Sprintf("%d selected · %d/%d shown", len(p.selected), len(p.visible), len(p.items))
	if p.single {
		status = fmt.Sprintf("%d/%d shown", len(p.visible), len(p.items))
	}
	if p.offset > 0 || end < len(p.visible) {
		status += fmt.Sprintf(" · rows %d–%d", p.offset+1, end)
	}
	b.WriteString(ui.Dim.Render(status))
	if p.notice != "" {
		b.WriteString("  " + ui.Warning.Render(p.notice))
	}
	b.WriteString("\n")

	switch {
	case p.filtering && p.single:
		b.WriteString(ui.Accent.Render("type to search · ↑/↓ move · enter select · esc clear search"))
	case p.filtering:
		b.WriteString(ui.Accent.Render("type to search · ↑/↓ move · enter keep search · esc clear search"))
	case p.single:
		b.WriteString(ui.Accent.Render("↑/↓ move · / search · enter select · esc back · ctrl+c exit"))
	default:
		b.WriteString(ui.Accent.Render("↑/↓ move · space select · / search · enter confirm · esc back · ctrl+c exit"))
	}
	return b.String()
}
