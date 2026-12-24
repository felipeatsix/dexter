// Package confirm asks dexter's questions: [yes/NO] for anything that changes
// something, and [yes/NO/save] or [YES/no/save] for the questions of a run
// before its patch, where save keeps the run to resume later.
package confirm

import (
	"bufio"
	"context"
	"strings"

	"github.com/felipeatsix/dexter/internal/ui"
)

// Answer is the answer to a question that also offers save.
type Answer int

const (
	No Answer = iota
	Yes
	// Save keeps the run pending, for "Resume a pending run".
	Save
)

// Ask prints question with a [yes/NO] suffix and reads one line from in.
// Only exactly "yes", in any letter case and with no surrounding spaces, is a
// yes; NO is the default, so an empty answer, any other answer, end of input
// or a cancelled ctx (Ctrl+C) is a no.
func Ask(ctx context.Context, in *bufio.Reader, p *ui.Printer, question string) bool {
	p.Prompt(ui.Bold.Render(question+" ") +
		"[" + ui.Warning.Render("yes") + "/" + ui.Bold.Render("NO") + "]" + ui.Bold.Render("? "))
	line, ok := readLine(ctx, in, p)
	// Only the line ending is stripped: " yes" or "yes " is not "yes".
	return ok && strings.EqualFold(line, "yes")
}

// AskOrSave prints question with a [yes/NO/save] suffix and reads one line
// from in. Exactly "yes" is a yes and exactly "save" a save, in any letter
// case and with no surrounding spaces; anything else, end of input or a
// cancelled ctx (Ctrl+C) is a no.
func AskOrSave(ctx context.Context, in *bufio.Reader, p *ui.Printer, question string) Answer {
	p.Prompt(ui.Bold.Render(question+" ") +
		"[" + ui.Warning.Render("yes") + "/" + ui.Bold.Render("NO") + "/" + ui.Accent.Render("save") + "]" + ui.Bold.Render("? "))
	line, ok := readLine(ctx, in, p)
	switch {
	case !ok:
		return No
	case strings.EqualFold(line, "yes"):
		return Yes
	case strings.EqualFold(line, "save"):
		return Save
	}
	return No
}

// AskYesOrSave prints question with a [YES/no/save] suffix, for a harmless
// retry such as reopening the editor, and reads one line from in. YES is the
// default, so an empty answer is a yes; "no" or "n" (any case, surrounding
// spaces ignored) is a no, exactly "save" (any case) a save, and any other
// answer a yes. End of input or a cancelled ctx (Ctrl+C) is a no, so a closed
// input never loops on the default.
func AskYesOrSave(ctx context.Context, in *bufio.Reader, p *ui.Printer, question string) Answer {
	p.Prompt(ui.Bold.Render(question+" ") +
		"[" + ui.Bold.Render("YES") + "/" + ui.Warning.Render("no") + "/" + ui.Accent.Render("save") + "]" + ui.Bold.Render("? "))
	line, ok := readLine(ctx, in, p)
	if !ok {
		return No
	}
	if strings.EqualFold(line, "save") {
		return Save
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "no", "n":
		return No
	}
	return Yes
}

// PressEnter prints text and waits for Enter. It reports false at end of input
// or when ctx is cancelled (Ctrl+C).
func PressEnter(ctx context.Context, in *bufio.Reader, p *ui.Printer, text string) bool {
	p.Prompt(ui.Dim.Render(text + " "))
	_, ok := readLine(ctx, in, p)
	return ok
}

// readLine reads one line without its line ending. ok is false at end of
// input with nothing typed, or when ctx is cancelled.
func readLine(ctx context.Context, in *bufio.Reader, p *ui.Printer) (string, bool) {
	type result struct {
		line string
		err  error
	}
	answer := make(chan result, 1)
	go func() {
		line, err := in.ReadString('\n')
		answer <- result{line, err}
	}()
	select {
	case r := <-answer:
		if r.err != nil && r.line == "" {
			return "", false
		}
		return strings.TrimRight(r.line, "\r\n"), true
	case <-ctx.Done():
		p.Blank()
		return "", false
	}
}
