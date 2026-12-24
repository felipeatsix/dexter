// Package ui holds dexter's shared styles and the step printer used for the
// non-interactive part of a run.
package ui

import (
	"fmt"
	"io"
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Palette. ANSI colours so they follow the user's terminal theme, except
// green: many themes draw ANSI bright green as lime, so it is GitHub's diff
// green, for dark and light backgrounds.
var (
	cyan    = lipgloss.Color("14")
	red     = lipgloss.Color("9")
	green   = lipgloss.AdaptiveColor{Dark: "#3FB950", Light: "#1A7F37"}
	yellow  = lipgloss.Color("11")
	magenta = lipgloss.Color("13")
	blue    = lipgloss.Color("12")
	grey    = lipgloss.Color("8")
)

// Styles shared by the TUI and the printer.
var (
	Title      = lipgloss.NewStyle().Bold(true).Foreground(magenta)
	Accent     = lipgloss.NewStyle().Foreground(magenta)
	Dim        = lipgloss.NewStyle().Foreground(grey)
	Bold       = lipgloss.NewStyle().Bold(true)
	Job        = lipgloss.NewStyle().Foreground(cyan)
	Target     = lipgloss.NewStyle().Foreground(blue) // a job's target, after "›"
	JobRemoved = lipgloss.NewStyle().Foreground(red).Strikethrough(true)
	Picked     = lipgloss.NewStyle().Foreground(green) // selected, to keep or edit
	Cursor     = lipgloss.NewStyle().Bold(true).Foreground(magenta)
	Success    = lipgloss.NewStyle().Foreground(green)
	Warning    = lipgloss.NewStyle().Foreground(yellow)
	Danger     = lipgloss.NewStyle().Foreground(red)
	ContextTag = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("0")).Background(yellow).Padding(0, 1)
)

// Printer writes styled, step-by-step progress for a run.
type Printer struct{ w io.Writer }

// NewPrinter returns a Printer writing to w.
func NewPrinter(w io.Writer) *Printer { return &Printer{w: w} }

func (p *Printer) line(s string) { fmt.Fprintln(p.w, s) }

// Line prints s as-is.
func (p *Printer) Line(s string) { p.line(s) }

// Blank prints an empty line.
func (p *Printer) Blank() { p.line("") }

// Step prints a step header.
func (p *Printer) Step(n, total int, title string) {
	p.line("")
	p.line(Title.Render(fmt.Sprintf("━━ [%d/%d] %s", n, total, title)))
}

// OK prints a passed check.
func (p *Printer) OK(format string, a ...any) {
	p.line("  " + Success.Render("✔") + " " + fmt.Sprintf(format, a...))
}

// Warn prints a warning.
func (p *Printer) Warn(format string, a ...any) {
	p.line("  " + Warning.Render("⚠ "+fmt.Sprintf(format, a...)))
}

// Fail prints a failed check.
func (p *Printer) Fail(format string, a ...any) {
	p.line("  " + Danger.Render("✖ "+fmt.Sprintf(format, a...)))
}

// Info prints a neutral note.
func (p *Printer) Info(format string, a ...any) {
	p.line("  " + Accent.Render("• "+fmt.Sprintf(format, a...)))
}

// KV prints an indented key/value detail.
func (p *Printer) KV(key, value string) {
	p.line("    " + Dim.Render(key+":") + " " + value)
}

// File prints a generated file's path.
func (p *Printer) File(label, path string) {
	p.line("    " + Dim.Render(label+" →") + " " + path)
}

// RemovedJob prints a job name as removed.
func (p *Printer) RemovedJob(name string) {
	p.line("    " + Danger.Render("−") + " " + JobRemoved.Render(name))
}

// Indented prints text indented under the current step, dimmed.
func (p *Printer) Indented(text string) {
	for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		p.line("    " + Dim.Render(l))
	}
}

// Diff prints a unified diff with +/- colouring.
// Change prints one line of a list of changes, colored as the diff is: an
// addition ("+ ...") in green, a removal ("− ..." or "- ...") in red, a
// change ("~ ...") in yellow, anything else dim.
func (p *Printer) Change(line string) {
	switch {
	case strings.HasPrefix(line, "+ "):
		line = Success.Render(line)
	case strings.HasPrefix(line, "− "), strings.HasPrefix(line, "- "):
		line = Danger.Render(line)
	case strings.HasPrefix(line, "~ "):
		line = Warning.Render(line)
	default:
		line = Dim.Render(line)
	}
	p.line("    " + line)
}

func (p *Printer) Diff(diff string) {
	for _, l := range strings.Split(strings.TrimRight(diff, "\n"), "\n") {
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
			l = Bold.Render(l)
		case strings.HasPrefix(l, "@@"):
			l = Job.Render(l)
		case strings.HasPrefix(l, "+"):
			l = Success.Render(l)
		case strings.HasPrefix(l, "-"):
			l = Danger.Render(l)
		default:
			l = Dim.Render(l)
		}
		p.line("    " + l)
	}
}

// Command prints a command unstyled on its own line, between rules, so it can
// be copied with a triple-click and pasted without stray border characters.
func (p *Printer) Command(cmd string) {
	rule := Warning.Render(strings.Repeat("─", 60))
	p.line(rule)
	p.line(cmd)
	p.line(rule)
}

// Prompt prints text without a trailing newline.
func (p *Printer) Prompt(s string) { fmt.Fprint(p.w, s) }
