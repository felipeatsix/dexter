package ui

import (
	"bytes"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func TestChangeColorsLikeTheDiff(t *testing.T) {
	prev := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.ANSI)
	defer lipgloss.SetColorProfile(prev)
	for line, style := range map[string]lipgloss.Style{
		"+ spec.ports.1.protocol  TCP":          Success,
		"− spec.externalName":                   Danger,
		"- metadata.labels.tier":                Danger,
		"~ spec.type  ClusterIP → LoadBalancer": Warning,
		"requests.cpu  250m → 500m":             Dim,
	} {
		var b bytes.Buffer
		NewPrinter(&b).Change(line)
		if got, want := b.String(), "    "+style.Render(line)+"\n"; got != want {
			t.Fatalf("%q: got %q, want %q", line, got, want)
		}
	}
	if Success.Render("x") == Dim.Render("x") {
		t.Fatal("the test needs colors")
	}
}
