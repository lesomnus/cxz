package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

func TestComposerTransparent(t *testing.T) {
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(old)
	input := newComposer()
	input.SetValue("prompt\nnext")
	for _, focused := range []bool{true, false} {
		if !focused {
			input.Blur()
		}
		view := frame(input.View(), 80, focused)
		if strings.Contains(view, "48;") || strings.Contains(view, "[40m") {
			t.Fatal("composer still sets background", view)
		}
	}
}

func TestCompactCostAndMetricSlots(t *testing.T) {
	for _, n := range []float64{0, 1, 10, 100, 999.9, 1000, 1234, 999999, 1e6} {
		value, scale := compactMetric(n)
		if len(value) != 3 || len(scale) != 1 {
			t.Fatalf("bad slot %q %q", value, scale)
		}
	}
	for n, want := range map[float64]string{0: "$  0 ", 0.1: "$0.1 ", 0.0123: "¢1.2 ", 0.0001: "¢<.1 "} {
		if got := costMetric(n); got != want {
			t.Fatalf("cost %v = %q, want %q", n, got, want)
		}
	}
}
