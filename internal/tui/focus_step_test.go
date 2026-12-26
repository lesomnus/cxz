package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/lesomnus/cxz/internal/agentview"
	"github.com/muesli/termenv"
)

// The bright green marks what is live: where the keyboard is, and what is
// running. A list cursor qualifies, so it carries that green rather than the
// step the rest of the green chrome sits on.
func TestCursorTakesTheFocusStep(t *testing.T) {
	profile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(profile) })
	bright, quiet := sgr(focus), sgr(accent)
	if bright == quiet {
		t.Fatal("the two greens render the same")
	}
	m := conversationModel()
	m.modelPicker = &modelPicker{id: "s", run: "run", kind: "/model", catalog: &modelCatalog{
		Models: []agentview.ModelOption{{ID: "first"}, {ID: "second"}},
	}}
	m.modelPicker.selected = 1
	for _, row := range strings.Split(m.modelPickerOverlay(strings.Repeat("\n", 20)), "\n") {
		if !strings.Contains(row, "› second") {
			continue
		}
		if !strings.Contains(row, bright) {
			t.Fatalf("the row under the cursor is not on the focus step: %q", row)
		}
		return
	}
	t.Fatal("the picker did not draw a cursor")
}
