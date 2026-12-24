package tui

import (
	"context"
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/felipeatsix/dexter/internal/kube"
	"github.com/felipeatsix/dexter/internal/ui"
)

// DefaultProduction matches the names of contexts that look like production:
// switching to one asks for yes.
var DefaultProduction = regexp.MustCompile(`(?i)prod|prd`)

// prodWarnings head the screen that asks for yes before a production
// context, one at random each time.
var prodWarnings = []string{
	"🚨 Heads up! Production ahead: eyes open, hands steady.",
	"✋ Whoa, whoa, whoa. Production? Hands where we can see them.",
	"🔥 Careful: this is where the real users live.",
	"🧯 Production ahead. Keep the fire extinguisher close.",
	"👀 PRODUCTION?! Dee Dee, is that you?",
}

type ctxListMsg struct {
	names []string
	err   error
}

type ctxCheckedMsg struct {
	client *kube.Client
	err    error
}

// isProduction reports whether a context's name looks like production.
func (m *model) isProduction(name string) bool {
	return m.prod != nil && m.prod.MatchString(name)
}

// openContexts lists the kubeconfig's contexts, from the home screen.
func (m *model) openContexts() (tea.Model, tea.Cmd) {
	m.err, m.notice, m.done, m.doneWarn = "", "", "", false
	m.phase, m.loading = phaseLoading, "listing contexts…"
	return m, tea.Batch(m.spinner.Tick, ctxListCmd(m.kube))
}

func (m *model) onContexts(msg ctxListMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil || len(msg.names) == 0 {
		m.phase = phaseMenu
		m.err = "could not list the contexts of your kubeconfig"
		if msg.err != nil {
			m.err += ": " + firstLine(msg.err.Error())
		}
		return m, nil
	}
	items := make([]pickItem, len(msg.names))
	cursor := 0
	for i, n := range msg.names {
		var hints []string
		if n == m.kube.Context() {
			hints = append(hints, "current")
			cursor = i
		}
		if m.isProduction(n) {
			hints = append(hints, "production")
		}
		items[i] = pickItem{label: n, hint: strings.Join(hints, " · ")}
	}
	m.ctxPicker = newSinglePicker(items, m.listHeight())
	m.ctxPicker.cursor = cursor
	m.ctxPicker.clamp()
	m.phase = phaseContexts
	return m, nil
}

func (m *model) updateContexts(msg tea.Msg) (tea.Model, tea.Cmd) {
	action, cmd := m.ctxPicker.update(msg)
	switch action {
	case actConfirm:
		i, _ := m.ctxPicker.current()
		name := m.ctxPicker.items[i].label
		if name == m.kube.Context() {
			if m.unconfirmed {
				m.confirmStart()
				return m, m.confirm.Focus()
			}
			m.phase, m.done, m.doneWarn = phaseMenu, "already on context "+name, false
			return m, nil
		}
		m.err = ""
		m.phase, m.loading = phaseLoading, "checking that context "+name+" answers…"
		return m, tea.Batch(m.spinner.Tick, ctxCheckCmd(m.kube.WithContext(name)))
	case actBack:
		m.err = ""
		if m.unconfirmed {
			m.confirmStart()
			return m, m.confirm.Focus()
		}
		m.phase = phaseMenu
		return m, nil
	}
	return m, cmd
}

// onChecked switches to a context that answered, after a yes if it looks
// like production; one that did not answer stays a choice in the list.
func (m *model) onChecked(msg ctxCheckedMsg) (tea.Model, tea.Cmd) {
	name := msg.client.Context()
	if msg.err != nil {
		m.phase = phaseContexts
		m.err = fmt.Sprintf("context %s does not answer: %s; log in (for example kubectl --context %s get namespaces in a terminal) and try again",
			name, firstLine(msg.err.Error()), name)
		return m, nil
	}
	if m.isProduction(name) {
		m.askYes(msg.client)
		return m, m.confirm.Focus()
	}
	return m.switchTo(msg.client)
}

// askYes opens the [yes] screen before using client's production context.
func (m *model) askYes(client *kube.Client) {
	m.pending = client
	m.prodWarning = prodWarnings[rand.IntN(len(prodWarnings))]
	m.confirm = textinput.New()
	m.confirm.Prompt = "› "
	m.confirm.PromptStyle = ui.Warning
	m.confirm.Cursor.SetMode(filterCursor)
	m.confirm.Focus()
	m.phase = phaseConfirmContext
}

// confirmStart asks for yes before the context dexter started on, which
// looks like production.
func (m *model) confirmStart() {
	m.unconfirmed = true
	m.askYes(m.kube)
}

func (m *model) switchTo(c *kube.Client) (tea.Model, tea.Cmd) {
	started := m.unconfirmed && c.Context() == m.kube.Context()
	m.kube, m.pending, m.unconfirmed = c, nil, false
	m.phase, m.err = phaseMenu, ""
	m.done = "switched to context " + c.Context()
	// Production, whether dexter started on it or you switched to it: a
	// caution, not a success.
	m.doneWarn = m.isProduction(c.Context())
	switch {
	case started:
		m.done = "on context " + c.Context() + ": careful out there"
	case m.doneWarn:
		m.done = "switched to context " + c.Context() + ": careful out there"
	}
	return m, nil
}

// updateConfirmContext is the [yes/NO] before a production context: only yes
// (any case) switches, as at dexter's other questions.
func (m *model) updateConfirmContext(msg tea.Msg) (tea.Model, tea.Cmd) {
	if key, ok := msg.(tea.KeyMsg); ok {
		switch key.String() {
		case "enter":
			if strings.EqualFold(strings.TrimSpace(m.confirm.Value()), "yes") {
				return m.switchTo(m.pending)
			}
			fallthrough
		case "esc":
			m.pending = nil
			if m.unconfirmed {
				// No yes for the context dexter started on: pick another.
				return m.openContexts()
			}
			m.phase, m.done, m.doneWarn = phaseMenu, "still on context "+m.kube.Context(), false
			return m, nil
		}
	}
	var cmd tea.Cmd
	m.confirm, cmd = m.confirm.Update(msg)
	return m, cmd
}

func ctxListCmd(k *kube.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		names, err := k.ListContexts(ctx)
		return ctxListMsg{names: names, err: err}
	}
}

func ctxCheckCmd(k *kube.Client) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		return ctxCheckedMsg{client: k, err: k.Reachable(ctx)}
	}
}

func (m *model) viewContexts() string {
	var b strings.Builder
	b.WriteString(ui.Title.Render("Switch context") + "\n\n")
	b.WriteString(m.contextLine() + "\n\n")
	b.WriteString(m.ctxPicker.view())
	b.WriteString("\n\n" + ui.Warning.Render("Only dexter switches, until you exit: kubectl, your kubeconfig and your other terminals stay on their current context."))
	return b.String()
}

func (m *model) viewConfirmContext() string {
	name := m.pending.Context()
	var b strings.Builder
	b.WriteString(ui.Title.Render(m.prodWarning) + "\n\n")
	b.WriteString(ui.ContextTag.Render("kube context: "+name) + " " + ui.Warning.Render("looks like production") + "\n\n")
	b.WriteString("Every action from the home screen will run against " + ui.Bold.Render(name) + ".\n")
	if m.unconfirmed {
		b.WriteString("dexter starts on it. Type " + ui.Bold.Render("yes") + " to carry on; anything else lets you pick another context.\n\n")
		b.WriteString(m.confirm.View() + "\n\n")
		b.WriteString(ui.Accent.Render("enter confirm · esc pick another context · ctrl+c exit"))
		return b.String()
	}
	b.WriteString("Type " + ui.Bold.Render("yes") + " to switch; anything else keeps " + m.kube.Context() + ".\n\n")
	b.WriteString(m.confirm.View() + "\n\n")
	b.WriteString(ui.Accent.Render("enter confirm · esc keep the current context · ctrl+c exit"))
	return b.String()
}
