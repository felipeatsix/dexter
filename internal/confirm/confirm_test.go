package confirm

import (
	"bufio"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/felipeatsix/dexter/internal/ui"
)

func reader(input string) *bufio.Reader { return bufio.NewReader(strings.NewReader(input)) }

var quiet = ui.NewPrinter(io.Discard)

func TestAskDefaultsToNo(t *testing.T) {
	for input, want := range map[string]bool{
		"yes\n": true, "YES\r\n": true, "yes": true,
		"\n": false, "y\n": false, " yes\n": false, "no\n": false, "save\n": false, "": false,
	} {
		if got := Ask(context.Background(), reader(input), quiet, "Go on"); got != want {
			t.Errorf("Ask(%q) = %v, want %v", input, got, want)
		}
	}
}

func TestAskOrSaveDefaultsToNo(t *testing.T) {
	for input, want := range map[string]Answer{
		"yes\n": Yes, "Yes\r\n": Yes,
		"save\n": Save, "SAVE": Save,
		"\n": No, "y\n": No, " yes\n": No, " save\n": No, "s\n": No, "": No,
	} {
		if got := AskOrSave(context.Background(), reader(input), quiet, "Go on"); got != want {
			t.Errorf("AskOrSave(%q) = %v, want %v", input, got, want)
		}
	}
}

func TestAskYesOrSaveDefaultsToYes(t *testing.T) {
	for input, want := range map[string]Answer{
		"\n": Yes, "\r\n": Yes, "yes\n": Yes, "y\n": Yes,
		"no\n": No, "NO\n": No, " n \n": No, "no": No,
		"save\n": Save, "Save": Save,
		"": No, // end of input is a no, so a closed input never loops
	} {
		if got := AskYesOrSave(context.Background(), reader(input), quiet, "Go on"); got != want {
			t.Errorf("AskYesOrSave(%q) = %v, want %v", input, got, want)
		}
	}
}

func TestCancelledQuestionIsNo(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, _ := io.Pipe() // never answers
	if AskOrSave(ctx, bufio.NewReader(r), quiet, "Go on") != No {
		t.Fatal("a cancelled AskOrSave must be a no")
	}
	r2, _ := io.Pipe()
	if AskYesOrSave(ctx, bufio.NewReader(r2), quiet, "Go on") != No {
		t.Fatal("a cancelled AskYesOrSave must be a no")
	}
}

func TestPressEnter(t *testing.T) {
	for input, want := range map[string]bool{"\n": true, "anything\n": true, "": false} {
		if got := PressEnter(context.Background(), reader(input), quiet, "Press Enter"); got != want {
			t.Errorf("PressEnter(%q) = %v, want %v", input, got, want)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, _ := io.Pipe() // never answers
	if PressEnter(ctx, bufio.NewReader(r), quiet, "Press Enter") {
		t.Error("PressEnter after Ctrl+C = true")
	}
}
