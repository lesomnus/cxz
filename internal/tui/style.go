package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/lesomnus/bed"
)

func providerLabel(provider string) string {
	text := fmt.Sprintf("%-6s", clip(pickerLabel(provider), 6))
	switch provider {
	case "claude":
		return claude.Render(text)
	case "codex":
		return codex.Render(text)
	default:
		return lavender.Render(text)
	}
}

// Two greens. The bright one marks what is live: where the keyboard is -- a
// focused border, a focused prompt, a text cursor, the row a list cursor sits
// on, a footer hint under the pointer -- and what is running, the spinner of an
// agent that has the turn. Those are the lightest thing on screen. Everything
// else green -- unread markers, rules, unfocused borders, quiet notices, the
// labels beside a spinner, the spinner of a session left spinning by a
// background task alone -- takes the other step, with nothing in between to
// have to rank.
// Named so that the places painting a green surface, and the tests reading one
// back, cannot drift from the step they meant.
const (
	focusGreen  = "#9ef01a"
	accentGreen = "#4f772d"
)

var (
	// focus and inputCursorStyle mark where the keyboard is, so they step back to
	// the quiet green while the terminal window itself is blurred: the keyboard
	// is then not in this application at all, and claiming it is a lie the eye
	// reads from across the screen. keyboardStep reassigns them on a focus
	// change rather than per frame, so a widget built later picks up the step it
	// is built under. running means what it says and never steps back, since
	// work continues in a window you are not looking at.
	focus            = lipgloss.NewStyle().Foreground(lipgloss.Color(focusGreen))
	running          = lipgloss.NewStyle().Foreground(lipgloss.Color(focusGreen))
	accent           = lipgloss.NewStyle().Foreground(lipgloss.Color(accentGreen))
	magenta          = lipgloss.NewStyle().Foreground(lipgloss.Color("#ED79D4"))
	inputCursorStyle = focus
	brand            = lipgloss.NewStyle().Foreground(lipgloss.Color(accentGreen)).Background(lipgloss.Color("#000000")).Bold(true)
	lavender         = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#7255A0", Dark: "#C9B6EE"})
	blue             = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#42758B", Dark: "#ACD6EB"})
	peach            = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#A35D52", Dark: "#F2B8A7"})
	failure          = lipgloss.NewStyle().Foreground(lipgloss.Color("#FF6B7A"))
	claude           = lipgloss.NewStyle().Foreground(lipgloss.Color("#D97757")).Bold(true)
	codex            = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFFFFF")).Background(lipgloss.Color("#000000")).Bold(true)
	muted            = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#626773", Dark: "#969BA8"})
	timestamp        = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#777777", Dark: "#555B65"})
	metricStyle      = lipgloss.NewStyle().Foreground(lipgloss.Color("#626975"))
	zeroStyle        = lipgloss.NewStyle().Foreground(lipgloss.Color("#30343B"))
	answer           = lipgloss.NewStyle().Foreground(lipgloss.Color("250"))
	strong           = lipgloss.NewStyle().Foreground(lipgloss.Color("253")).Bold(true)
	warning          = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#945600", Dark: "#EBC078"})
	// The prompt's stamp sits on promptBackground, not on the terminal's own
	// background, so it is darker than timestamp and not adaptive: the surface it
	// has to read against is the same in a light or dark theme.
	promptTimestamp = lipgloss.NewStyle().Foreground(lipgloss.Color("#23262C"))
	// A found word, and the one the transcript is on. The two greens already
	// mean this: the bright one is where the attention is, the quiet one is the
	// same kind of thing without it.
	searchCurrentMatch = lipgloss.NewStyle().Foreground(lipgloss.Color("#000000")).Background(lipgloss.Color(focusGreen)).Bold(true)
	searchOtherMatch   = lipgloss.NewStyle().Foreground(lipgloss.Color("#000000")).Background(lipgloss.Color(accentGreen))
)

// keyboardStep moves every mark that means "the keyboard is here" between the
// two greens. Called only when the terminal's focus changes, so a frame costs
// nothing and widgets constructed afterwards inherit the current step; the live
// ones carry a copy of the style, so they are repainted by their owner.
func keyboardStep(blurred bool) {
	step := lipgloss.NewStyle().Foreground(lipgloss.Color(focusGreen))
	if blurred {
		step = lipgloss.NewStyle().Foreground(lipgloss.Color(accentGreen))
	}
	focus, inputCursorStyle = step, step
}

// Code uses an intermediate truecolor gray, with an indexed fallback.
// Prompt fills stay indexed and agree between transcript and pinned rows.
const (
	// ANSI256 cannot represent a shade between 235 and the panel's 236.
	codeBackground      = 235
	codeBackgroundColor = "#2B2B2B"
	promptBackground    = 239
)

// Columns of promptBackground kept to the left of the cursor, so the fill does
// not end where the cursor begins. The transcript and the pinned row both draw
// the prompt and have to indent by the same amount.
const (
	promptIndent     = 1
	promptIndentText = " "
)

// A hint is one offer in a footer row. It is a value rather than a string so
// that the renderer and the mouse hit test measure the same thing: text() is the
// single source of a hint's width, and press is what clicking it sends, which
// keeps the click on the keyboard's path instead of beside it.
type hintSpec struct {
	key, label string
	press      tea.KeyMsg
	disabled   bool
	note       bool // Describes an outcome rather than a key: never a target.
}

// A key that opens its own label needs no column of its own: colouring the
// letter in place says "press this" without spending width on repeating it.
// Anything the label cannot carry -- Ctrl+X, Esc -- keeps the key in front.
func (h hintSpec) folded() bool {
	return len(h.key) == 1 && h.label != "" && strings.EqualFold(h.key, h.label[:1])
}

func (h hintSpec) text() string {
	if h.note || h.folded() {
		return h.label
	}
	return h.key + " " + h.label
}

func (h hintSpec) render(hovered bool) string {
	key, label := accent, muted
	switch {
	case h.note:
		return muted.Render(h.label)
	case h.disabled:
		// One dim colour for both halves: a disabled offer has no key to press.
		key, label = zeroStyle, zeroStyle
	case hovered:
		key, label = focus.Bold(true), strong
	}
	if h.folded() {
		return key.Render(h.label[:1]) + label.Render(h.label[1:])
	}
	return key.Render(h.key) + label.Render(" "+h.label)
}

const hintSeparator = " · "

func hintRow(hovered string, specs []hintSpec) string {
	parts := make([]string, 0, len(specs))
	for _, h := range specs {
		parts = append(parts, h.render(h.actionable() && h.key == hovered))
	}
	return strings.Join(parts, muted.Render(hintSeparator))
}

func (h hintSpec) actionable() bool { return !h.note && !h.disabled && h.key != "" }

// hintAt reports which hint covers x cells into a row, measuring the same text
// the row drew. Separators and trailing space belong to no hint.
func hintAt(specs []hintSpec, x int) hintSpec {
	at := 0
	for _, h := range specs {
		width := ansi.StringWidth(h.text())
		if x >= at && x < at+width {
			return h
		}
		at += width + len(hintSeparator)
	}
	return hintSpec{}
}

func newComposer() bed.Model {
	input := bed.New()
	input.EditorKeys.Duplicate.SetKeys("alt+d")
	input.Gutter = func(line int) string {
		if line == 0 {
			return "❯ "
		}
		return fmt.Sprintf("%d ", line%10)
	}
	input.KeyMap.WordBackward = key.NewBinding(key.WithKeys("ctrl+left", "alt+b"))
	input.KeyMap.WordForward = key.NewBinding(key.WithKeys("ctrl+right", "alt+f"))
	input.Cursor.Style = inputCursorStyle
	// Init starts the native timer when the model enters a running program.
	input.Cursor.SetMode(cursor.CursorStatic)
	input.Placeholder = "Ask a question… (Ctrl+S to send · /help)"
	input.Prompt = "❯ "
	input.SetPromptFunc(2, func(line int) string {
		if line == 0 {
			return "❯ "
		}
		return timestamp.Render(fmt.Sprintf("%d ", line%10))
	})
	input.ShowLineNumbers = false
	input.CharLimit = 100000
	input.MaxHeight = 0
	input.MaxWidth = 0
	input.SetWidth(92)
	input.SetHeight(3)
	input.FocusedStyle.Prompt = focus
	input.BlurredStyle.Prompt = muted
	input.FocusedStyle.CursorLine = lipgloss.NewStyle()
	input.BlurredStyle.CursorLine = lipgloss.NewStyle()
	input.Focus()
	return input
}

// Drafts stay on this client and never cross session boundaries. What is left of
// them when the TUI is left is kept by [draftStore].
func (m *model) saveDraft() {
	if m.projectView || m.creating {
		return
	}
	if s := m.current(); s != nil {
		if m.drafts == nil {
			m.drafts = map[string]string{}
		}
		m.drafts[s.Id] = m.input.Value()
	}
}

func (m *model) restoreDraft() {
	m.input.ClearSelection()
	m.interruptKey = ""
	m.approvalOffset = 0
	m.input.Reset()
	m.composerID = ""
	if s := m.current(); s != nil {
		m.loadDraft(s.Id)
		m.input.SetValue(m.drafts[s.Id])
		// It is in the composer now, and may be sent or cleared from there.
		delete(m.drafts, s.Id)
		m.composerID = s.Id
	}
	m.resize()
}

func (m *model) resize() {
	if m.width <= 0 || m.height <= 0 {
		return
	}
	follow := m.view.AtBottom()
	if m.terminalWidth > 0 {
		available := m.terminalWidth - m.contentOffset()
		m.width = min(maxViewWidth, available)
		if m.previewVisible() && available >= 140 {
			m.width = min(m.width, available-52)
		}
	}
	// The scrollbar's column is reserved whether or not a bar is in it. Taking
	// the cell only once the draft outgrows the composer would rewrap the text
	// at the moment a line is added, which reads as the editor stumbling over
	// the keystroke that caused it.
	m.input.SetWidth(max(2, m.width-2-composerBarCells))
	// Ask the widget how its draft wraps instead of estimating it. A line that
	// exactly fills the width occupies two rows -- the cursor sits on the second,
	// past the last character -- and words wrap before the edge, so an estimate
	// runs short exactly as a row is filled and leaves the row being typed on
	// off screen.
	previousHeight := m.input.Height()
	rows := len(m.composerRows())
	m.input.SetHeight(min(max(2, rows), min(maxComposerRows, max(1, m.height/3), max(1, m.height-6-m.errorHeight()))))
	// SetValue/SetHeight alone do not reveal a cursor below the old viewport.
	// Populate its new content, then let the widget re-anchor its scroll offset.
	_ = m.input.View()
	m.input, _ = m.input.UpdateText(nil)
	if previousHeight != m.input.Height() && rows <= m.input.Height() && m.composerScroll(m.composerRows()) > 0 {
		selections := m.input.Selections()
		primary := m.input.PrimarySelection().ID
		pos := composerPosition(m.input)
		m.input.SetPosition(0)
		m.input.SetPosition(pos)
		for i, s := range selections {
			if s.ID == primary {
				_ = m.input.SetSelections(selections, i)
				break
			}
		}
	}
	viewWidth := max(1, m.width-2)
	if m.view.Width != viewWidth {
		m.renderedTools = nil
		m.renderedInputs = nil
		m.renderedSummaries = nil
	}
	m.view.Width = viewWidth
	if m.liveRenderWidth != nil {
		m.liveRenderWidth.Store(int64(viewWidth))
	}
	// Blank separator + status (2), composer border (2), session information (1).
	m.view.Height = max(1, m.height-m.input.Height()-5-m.approvalHeight()-m.terminalHeight()-m.previewHeight()-m.errorHeight()-m.questionHeight())
	// Height is a plain field, so growing it leaves an offset that was valid
	// pointing past the end: the conversation stops partway down the view, and
	// the next rebuild reads that as following the bottom and jumps there.
	// Re-applying the offset clamps it, holding the last row against the bottom
	// and revealing the rows the taller view has room for above it.
	m.view.SetYOffset(m.view.YOffset)
	if p := m.terminal(); p != nil && p.session != nil && m.terminalHeight() > 0 {
		p.session.Resize(m.width, m.terminalHeight()-2)
	}
	if follow {
		m.view.GotoBottom()
	}
}

func clip(s string, width int) string {
	return ansi.Truncate(s, max(1, width), "…")
}

func frame(body string, width int, highlighted bool) string {
	border := accent
	if highlighted {
		border = focus
	}
	style := lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).Width(max(1, width-2))
	// Lip Gloss 1.x emits empty SGR parameters when both border colors are
	// configured on an uncolored renderer.
	if lipgloss.ColorProfile().Name() != "Ascii" {
		style = style.BorderForeground(border.GetForeground())
	}
	return style.Render(body)
}

// Clip by display cells, not bytes: CJK text and ANSI styling stay intact.
func screen(s string, width, height int) string {
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = clip(lines[i], width)
	}
	if height > 0 && len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func (m *model) sessionScreen() string {
	width := max(1, m.width)
	status, _, _ := m.composerStatus()
	box := m.approvalBox()
	if box != "" {
		box += "\n"
	}
	agent := m.agentStatus()
	context := muted.Render(m.contextStatus())
	quota := m.quotaStatus(time.Now(), max(1, width-ansi.StringWidth(agent)-ansi.StringWidth(context)-3))
	if quota != "" {
		quota += " "
	}
	quota += context
	info := agent + strings.Repeat(" ", max(1, width-1-ansi.StringWidth(agent)-ansi.StringWidth(quota))) + quota + " "
	track := ""
	if !m.view.AtBottom() {
		track = m.scrollTrack()
	}
	preview := ""
	if h := m.previewHeight(); h > 0 {
		rows := strings.Split(m.previewRows(max(1, width-4), h), "\n")
		for i := range rows {
			rows[i] = "  " + rows[i] + "  "
		}
		preview = strings.Join(rows, "\n") + "\n"
	}
	composer := m.input
	if !m.creating {
		if hint := m.suggestionGhost(); hint != "" {
			composer.Placeholder = safeText(hint)
		}
	}
	modal := m.errorFocused() || m.redactDialog != nil || m.terminalFocused() || m.panelFocus || m.report != nil || m.search != nil || m.modelPicker != nil || m.restartConfirm != nil || m.questionFocused() || m.pasteDialog != nil || m.selectingTools() || (m.previewVisible() && m.filePreview.focused)
	if modal {
		composer.Model.Blur()
	}
	conversation := m.searchBar(m.restartOverlay(m.reportView(m.modelPickerOverlay(m.commandOverlay(m.conversationView())))))
	body := ""
	if question := m.questionPanel(); question != "" {
		// Question reserves its own rows. Nested paste previews can still use
		// the combined region without hiding the composer or losing its draft.
		body = m.redactOverlay(m.pasteOverlay(conversation+"\n"+track+"\n"+question)) + "\n"
	} else {
		body = m.redactOverlay(m.pasteOverlay(conversation)) + "\n" + track + "\n"
	}
	body += box + preview + strings.Repeat("\n", m.errorHeight()) + m.recordingStatusRow("  "+status, width) + "\n" +
		frame(m.composerScrollbar(m.composerSelectionView(m.composerDisplay(m.decorateInputPastes(composer.RawView())))), width, !modal && !m.focusList && !m.focusApproval && m.pathHints == nil) + "\n"
	if m.terminalHeight() > 0 {
		body += m.terminalView() + "\n"
	}
	body += clip(info, width)
	return screen(body, m.width, m.height)
}

func indentBlock(s string) string {
	if s == "" {
		return ""
	}
	return "  " + strings.ReplaceAll(s, "\n", "\n  ")
}

func insetRule(width int, style lipgloss.Style) string {
	if width <= 4 {
		return strings.Repeat(" ", max(0, width))
	}
	return "  " + style.Render(strings.Repeat("─", width-4)) + "  "
}
