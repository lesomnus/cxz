package tui

import (
	"regexp"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

const maxViewWidth = 133

// A wheel over the transcript takes the keyboard back to the composer from
// whatever panel held it.
func (m *model) focusConversationWheel(v tea.MouseMsg) {
	if m.busy || v.Action != tea.MouseActionPress ||
		(v.Button != tea.MouseButtonWheelUp && v.Button != tea.MouseButtonWheelDown) ||
		v.X >= m.width || v.Y < 0 || v.Y >= m.view.Height {
		return
	}
	if d := m.questionDialog; d != nil {
		d.suspended = true
	}
	m.focusApproval = false
	m.toolSelector = nil
	if m.filePreview != nil {
		m.filePreview.focused = false
	}
	if p := m.terminal(); p != nil {
		p.focused = false
	}
	m.focusComposer()
}

var panelStyleSequence = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

// panelBackground fills a line of a panel. It uses ANSI grayscale indices so RGB
// and 256-color terminals show the same fill.
func panelBackground(line string) string {
	background := "\x1b[48;2;48;48;48m"
	switch lipgloss.ColorProfile().Name() {
	case "Ascii":
		return line
	case "ANSI256":
		background = "\x1b[48;5;236m"
	case "ANSI":
		// Preserve a visible gray fill when only the 16-color palette is available.
		background = "\x1b[100m"
	}
	// Child labels end with SGR resets, and some badges set their own background.
	// Restore the panel background after every generated style change, including
	// resets before the padded spaces, then reset at the actual panel boundary.
	line = panelStyleSequence.ReplaceAllStringFunc(line, func(style string) string { return style + background })
	return background + line + "\x1b[0m"
}

// wideScreen fills the terminal's width: the conversation, and beside it the
// tool preview where there is room.
func (m *model) wideScreen(content string) string {
	if m.terminalWidth <= 0 {
		return content
	}
	right := []string{}
	if width := m.previewSideWidth(); width > 0 {
		right = strings.Split(m.previewRows(width, m.height), "\n")
	}
	main := strings.Split(content, "\n")
	lines := make([]string, max(0, m.height))
	for i := range lines {
		line := ""
		if i < len(main) {
			line = main[i]
		}
		if i < len(right) {
			line += strings.Repeat(" ", max(0, m.width+2-ansi.StringWidth(line))) + right[i]
		}
		line = clip(line, m.terminalWidth)
		lines[i] = line + strings.Repeat(" ", max(0, m.terminalWidth-ansi.StringWidth(line)))
	}
	return strings.Join(lines, "\n")
}
