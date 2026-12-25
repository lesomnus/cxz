package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/engine"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/historywire"
	"github.com/lesomnus/cxz/internal/versionpin"
)

// settingsInfo is this page's aggregate, not an API shape. The engine's own
// info, the installation's history budgets and the cxz build are three calls
// now; one reply used to answer all three because one envelope carried all
// three questions.
type settingsInfo struct {
	engine.Info
	History      *historypolicy.Policy
	HistoryError string
	// HistoryCategories is whether this server takes limits per category.
	HistoryCategories bool
	CXZVersion        string
	CXZRevision       string
	CXZChannel        string
	CXZPin            string
	CXZError          string
}

type settingsPage struct {
	auxiliary                           *auxiliaryPage
	mcp                                 *mcpPage
	records                             *recordsPage
	connection                          string
	info                                settingsInfo
	loaded, loading, busy, inputFocused bool
	selected, offset                    int
	request                             uint64
	lastRefresh                         time.Time
	message, statusError                string
	confirm                             string
	confirmYes                          bool
	upstream                            map[string]string
	upstreamAt                          time.Time
	upstreamLoading                     bool
}
type settingsResult struct {
	page         *settingsPage
	request      uint64
	action       string
	info         settingsInfo
	text         string
	err, infoErr error
}

var settingsActions = []struct{ label, action string }{
	{"Refresh", "info"}, {"Activate", "up"}, {"Clear unused build cache", "prune"}, {"Start debug recording", "record"}, {"Automatic frontend updates", "auto-update"},
	{"Server history limit", "history-policy"}, {"Vendor stream limit", "history-policy"}, {"Client scroll bytes", "history-window"}, {"Client scroll turns", "history-window"}, {"MCP servers", "mcp"}, {"AI tasks", "auxiliary"}, {"What a session records", "records"},
}

const settingsActionRow = 12

func (m *model) openSettings() tea.Cmd {
	m.settingsPage = &settingsPage{inputFocused: m.input.Focused(), connection: m.connectionRef()}
	m.input.Blur()
	return m.settingsRequest("info")
}
func (m *model) settingsRequest(action string) tea.Cmd {
	p := m.settingsPage
	if p == nil || p.loading || p.busy {
		return nil
	}
	p.request++
	request := p.request
	p.loading = true
	p.busy = action != "info"
	p.lastRefresh = time.Now()
	if action != "info" {
		p.message = "Working…"
	}
	var historyNext *historypolicy.Policy
	if action == "history-policy" && p.info.History != nil {
		next := *p.info.History
		if p.selected == 6 {
			// The vendor stream has no "off": turning retention off is one
			// switch, and a budget large enough is the way to keep all of it.
			next.RawMiB = nextHistoryChoice(int(next.RawLimit()/historypolicy.MiB), []int{5, 20, 50, 100, 500})
		} else {
			n, _, _ := next.Limits()
			value := nextHistoryChoice(int(n)/(1<<20), []int{25, 50, 100, 250, 500, 0})
			next.Disabled = value == 0
			next.MaxMiB = value
		}
		historyNext = &next
	}
	client, ctx := m.client, m.contextFor(p.connection)
	return func() tea.Msg {
		timeout := 20 * time.Second
		if action != "info" {
			timeout = 3 * time.Minute
		}
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		result := settingsResult{page: p, request: request, action: action}
		if action == "history-policy" {
			out, err := client.SetHistoryPolicy(ctx, historywire.FromPolicy(*historyNext))
			result.err = err
			if err == nil {
				result.text = historySaved(out)
			}
		} else if action != "info" {
			out, err := engineAction(ctx, client, action)
			result.err = err
			if out != nil {
				result.text = out.Status
			}
		}
		result.info, result.infoErr = readSettingsInfo(ctx, client)
		return result
	}
}
func (m *model) receiveSettings(r settingsResult) {
	p := m.settingsPage
	if p == nil || p != r.page || p.request != r.request {
		return
	}
	p.loading = false
	p.busy = false
	p.lastRefresh = time.Now()
	p.statusError = ""
	if r.infoErr == nil {
		p.info = r.info
		p.loaded = true
	}
	if r.action != "info" {
		p.message = r.text
	}
	if r.err != nil {
		p.message = "Action failed: " + r.err.Error()
	}
	if r.infoErr != nil {
		p.statusError = "Status unavailable: " + r.infoErr.Error() + "\nUpdate the host manager if this operation is unavailable."
	}
	if !m.settingsEnabled(p.selected) {
		m.moveSetting(1)
	}
}
func (m *model) pollSettings() tea.Cmd {
	p := m.settingsPage
	if p != nil && (p.mcp != nil || p.auxiliary != nil || p.records != nil) {
		return nil
	}
	if p == nil || p.confirm != "" || time.Since(p.lastRefresh) < 10*time.Second {
		return nil
	}
	return m.settingsRequest("info")
}

// Resolve the toggle from the latest reported engine state.
func (m *model) settingsAction(index int) (string, string) {
	if index >= 5 && index <= 8 {
		return m.historySettingLabel(index), settingsActions[index].action
	}
	if index == 4 {
		if c, ok := cxzupdate.ClientFrom(m.ctx); ok {
			p, e := cxzupdate.Policy(c.Root)
			if e == nil && p.Active() {
				return "Pause frontend updates", "auto-update"
			}
		}
		return "Enable frontend updates", "auto-update"
	}
	if index == 3 {
		label := "Start debug recording"
		if m.debugRecorder.Active() {
			label = "Stop recording and save"
		} else if m.recordingSaving {
			label = "Saving recording…"
		} else if m.recordingPending != nil {
			label = "Retry saving recording"
		}
		return label, "record"
	}
	if index == 1 && m.settingsPage.loaded && m.settingsPage.info.State == "running" {
		return "Deactivate", "down"
	}
	a := settingsActions[index]
	return a.label, a.action
}

func (m *model) moveSetting(direction int) {
	p := m.settingsPage
	for step := 1; step <= len(settingsActions); step++ {
		index := (p.selected + direction*step + len(settingsActions)) % len(settingsActions)
		if m.settingsEnabled(index) {
			p.selected = index
			m.revealSetting()
			return
		}
	}
}

func (m *model) settingsEnabled(index int) bool {
	if index == 6 || index == 7 {
		_, ok := versionpin.ClientFrom(m.ctx)
		return ok
	}
	if index == 5 {
		p := m.settingsPage
		return p != nil && !p.loading && !p.busy && p.info.History != nil && p.statusError == ""
	}
	if index == 4 {
		_, ok := cxzupdate.ClientFrom(m.ctx)
		return ok
	}
	p := m.settingsPage
	if index == 3 {
		return !m.recordingSaving
	}
	if p == nil || index < 0 || index >= len(settingsActions) || p.loading || p.busy {
		return false
	}
	if index == 0 {
		return true
	}
	if !p.loaded || p.statusError != "" {
		return false
	}
	if index == 1 {
		return p.info.State == "running" || p.info.Mode == "dind"
	}
	if index == 9 || index == 10 {
		return true
	}
	if index == 11 {
		// A server from before categories would drop them without a word.
		return p.info.History != nil && p.info.HistoryCategories
	}
	return p.info.State == "running"
}
func (m *model) activateSetting() tea.Cmd {
	p := m.settingsPage
	if p.selected == 11 && m.settingsEnabled(11) {
		return m.openRecords()
	}
	if p.selected == 10 {
		return m.openAuxiliary()
	}
	if p.selected == 9 {
		return m.openMCP()
	}
	if !m.settingsEnabled(p.selected) {
		return nil
	}
	if p.selected == 7 || p.selected == 8 {
		return m.changeHistoryWindow(p.selected)
	}
	_, action := m.settingsAction(p.selected)
	if action == "auto-update" {
		if c, ok := cxzupdate.ClientFrom(m.ctx); ok {
			policy, e := cxzupdate.Policy(c.Root)
			if e == nil {
				e = cxzupdate.SetPolicy(c.Root, !policy.Active())
			}
			if e != nil {
				p.message = e.Error()
			} else {
				p.message = "Frontend update policy saved"
				m.autoChecked = time.Time{}
				m.autoCandidate = ""
			}
		}
		return nil
	}
	if action == "record" {
		return m.toggleRecording()
	}
	if action == "down" || action == "prune" || action == "history-policy" {
		p.confirm = action
		p.confirmYes = false
		return nil
	}
	if action == "info" {
		p.upstreamAt = time.Time{}
	}
	return m.settingsRequest(action)
}
func (m *model) settingsKey(k tea.KeyMsg) tea.Cmd {
	p := m.settingsPage
	if p.auxiliary != nil {
		return m.auxiliaryKey(k)
	}
	if p.mcp != nil {
		return m.mcpKey(k)
	}
	if p.records != nil {
		return m.recordsKey(k)
	}
	if k.Paste {
		return nil
	}
	if k.String() == "ctrl+d" {
		return tea.Quit
	}
	if p.confirm != "" {
		switch k.String() {
		case "esc":
			p.confirm = ""
		case "left", "right", "tab", "shift+tab":
			p.confirmYes = !p.confirmYes
		case "enter":
			action, yes := p.confirm, p.confirmYes
			p.confirm = ""
			if yes {
				return m.settingsRequest(action)
			}
		}
		return nil
	}
	switch k.String() {
	case "esc", "f19":
		m.settingsPage = nil
		if p.inputFocused {
			return m.focusComposer()
		}
		return nil
	case "up", "shift+tab":
		m.moveSetting(-1)
	case "down", "tab":
		m.moveSetting(1)
	case "enter":
		return m.activateSetting()
	case "r":
		p.upstreamAt = time.Time{}
		return m.settingsRequest("info")
	case "pgdown":
		p.offset += max(1, m.height-4)
	case "pgup":
		p.offset = max(0, p.offset-max(1, m.height-4))
	case "home":
		p.offset = 0
	case "end":
		p.offset = 1 << 20
	}
	return nil
}
func (m *model) revealSetting() {
	p := m.settingsPage
	row := settingsActionRow + p.selected
	p.offset = max(0, min(p.offset, row))
	p.offset = max(p.offset, row-max(1, m.height-2)+1)
}
func (m *model) settingsMouse(v tea.MouseMsg) tea.Cmd {
	p := m.settingsPage
	if p.auxiliary != nil || p.records != nil {
		return nil
	}
	if p.mcp != nil {
		return m.mcpMouse(v)
	}
	if p.confirm != "" {
		if v.Button == tea.MouseButtonLeft && v.Action == tea.MouseActionPress {
			_, cancelRow, yesRow := m.settingsConfirmation()
			width := max(1, m.settingsWidth()-4)
			if v.X >= 2 && v.X < width+2 {
				if v.Y == cancelRow {
					p.confirm = ""
				}
				if v.Y == yesRow {
					action := p.confirm
					p.confirm = ""
					return m.settingsRequest(action)
				}
			}
		}
		return nil
	}
	switch v.Button {
	case tea.MouseButtonWheelUp:
		p.offset = max(0, p.offset-3)
	case tea.MouseButtonWheelDown:
		p.offset += 3
	case tea.MouseButtonLeft:
		if v.Action != tea.MouseActionPress || v.Y >= m.height-1 || v.X < 2 || v.X >= m.settingsWidth()-2 {
			return nil
		}
		index := v.Y + p.offset - settingsActionRow
		if m.settingsEnabled(index) {
			p.selected = index
			return m.activateSetting()
		}
	}
	return nil
}
func (m *model) settingsWidth() int {
	if m.terminalWidth > 0 {
		return m.terminalWidth
	}
	return max(1, m.width)
}
func (m *model) settingsConfirmation() ([]string, int, int) {
	p := m.settingsPage
	width := max(1, m.settingsWidth()-4)
	text := map[string]string{"down": "Deactivate Docker for all projects? Images and volumes will be retained.", "prune": "Remove unused build cache from the shared Docker engine? Images and volumes will be retained."}[p.confirm]
	if p.confirm == "history-policy" && p.info.History != nil {
		if p.selected == 6 {
			next := nextHistoryChoice(int(p.info.History.RawLimit()/historypolicy.MiB), []int{5, 20, 50, 100, 500})
			text = fmt.Sprintf("Set the vendor stream limit to %d MiB per session? The verbatim provider stream of older turns will be permanently removed when the limit is exceeded; the conversation around it is kept.", next)
		} else {
			n, _, _ := p.info.History.Limits()
			next := nextHistoryChoice(int(n)/(1<<20), []int{25, 50, 100, 250, 500, 0})
			text = fmt.Sprintf("Set server history to %d MiB per session? It is divided over what a session records, except where a limit of its own is set, and the oldest of each is permanently removed over its share. The conversation keeps at least 64 MiB. Provider context is preserved.", next)
			if !p.info.History.ApplyToExisting {
				text += " In a session from before cxz had those limits, the oldest completed turns are permanently removed when all it holds is over this."
			}
			if next == 0 {
				text = "Disable automatic display-history pruning on this server? Previously removed records cannot be restored."
			}
		}
	}
	lines := []string{"", accent.Bold(true).Render("Confirm action"), ""}
	lines = append(lines, strings.Split(ansi.Hardwrap(text, width, true), "\n")...)
	lines = append(lines, "")
	cancelRow := len(lines)
	yesRow := cancelRow + 1
	for i, label := range []string{"Cancel", "Confirm"} {
		line := "  [ " + label + " ]"
		if (i == 1) == p.confirmYes {
			line = focus.Bold(true).Render("› [ " + label + " ]")
		}
		lines = append(lines, panelBackground(line+strings.Repeat(" ", max(0, width-ansi.StringWidth(line)))))
	}
	lines = append(lines, "", "←/→ choose · Enter select · Esc cancel")
	return lines, cancelRow, yesRow
}
func (m *model) settingsScreen() string {
	p := m.settingsPage
	if p.auxiliary != nil {
		return m.auxiliaryScreen()
	}
	if p.mcp != nil {
		return m.mcpScreen()
	}
	if p.records != nil {
		return m.recordsScreen()
	}
	width := m.settingsWidth()
	inner := max(1, width-4)
	if p.confirm != "" {
		lines, _, _ := m.settingsConfirmation()
		return screen(indentBlock(strings.Join(lines, "\n")), width, m.height)
	}
	state := "Loading…"
	mode := "—"
	if p.statusError != "" {
		state = "Unavailable"
	}
	image, endpoint, cache := "—", "—", "—"
	if p.loaded {
		state = p.info.State
		if p.statusError != "" {
			state += " (last known)"
		}
		if p.info.Health != "" {
			state += " · " + p.info.Health
		}
		mode = p.info.Mode
		image = p.info.Image
		endpoint = p.info.Endpoint
		if p.info.BuildCache != "" {
			cache = p.info.BuildCache + " · reclaimable " + p.info.Reclaimable
		}
	}
	lines := []string{"", accent.Bold(true).Render("Settings" + m.connectionLabel(p.connection)), m.settingsClientVersion(), settingsRemoteVersion(p), "Upstream @edge: " + p.upstreamVersion("edge"), "Upstream @stable: " + p.upstreamVersion("stable"), "", "Mode: " + mode + "   Status: " + state, "Image: " + image, "Endpoint: " + endpoint, "Build cache: " + cache, ""}
	for i := range settingsActions {
		name, _ := m.settingsAction(i)
		label := "  [ " + name + " ]"
		if p.selected == i && m.settingsEnabled(i) {
			label = "› [ " + name + " ]"
		}
		line := clip(label, inner)
		if !m.settingsEnabled(i) {
			line = muted.Render(line)
		} else if p.selected == i {
			line = focus.Bold(true).Render(line)
		}
		lines = append(lines, panelBackground(line+strings.Repeat(" ", max(0, inner-ansi.StringWidth(line)))))
	}
	lines = append(lines, accent.Render(strings.Repeat("─", inner)), "", "Configure defaults and overrides with cxz edit.", "History limits affect cxz display records only; provider context is preserved.", "Server: each kind of record has its own share and gives up its own oldest, down to 80% of it. Client: bound the loaded scroll window.")
	current := cxzupdate.Current()
	lines = append(lines, "", "cxz automatic updates", "Frontend running: "+current.Revision, "Frontend state: "+m.autoState.State+" · "+m.autoState.Reason)
	if m.autoState.Release != nil {
		lines = append(lines, "Target: "+m.autoState.Release.Revision)
	}
	lines = append(lines, "Server policy/status: cxz self-update status --server", "Server and frontend policies are independent.")
	if selection := m.releaseSelectionText(); selection != "" {
		lines = append(lines, "", selection)
	}
	if p.loaded && p.info.ConfiguredImage != p.info.Image {
		lines = append(lines, "Saved image: "+p.info.ConfiguredImage)
	}
	if p.busy {
		lines = append(lines, "Working… You can close this page; the request continues.")
	} else if p.loading {
		lines = append(lines, "Refreshing…")
	}
	if p.info.UsageError != "" {
		lines = append(lines, "Cache usage: "+p.info.UsageError)
	}
	if p.statusError != "" {
		lines = append(lines, "", p.statusError)
	}
	if m.debugRecorder.Active() {
		lines = append(lines, "Recording TUI debug events · F9 stops and saves.")
	}
	if m.recordingError != "" {
		lines = append(lines, "Recording save failed: "+m.recordingError)
	}
	if m.lastRecording != "" {
		lines = append(lines, "Last recording: "+m.lastRecording)
	}
	if p.message != "" {
		lines = append(lines, "", p.message)
	}
	// Keep the button rows stable; wrap detail text so complete errors are readable.
	var wrapped []string
	for i, line := range lines {
		if i < settingsActionRow+len(settingsActions)+1 {
			wrapped = append(wrapped, clip(line, inner))
		} else {
			wrapped = append(wrapped, strings.Split(ansi.Hardwrap(safeText(line), inner, true), "\n")...)
		}
	}
	height := max(1, m.height-1)
	p.offset = max(0, min(p.offset, max(0, len(wrapped)-height)))
	rows := make([]string, height)
	for i := range rows {
		if p.offset+i < len(wrapped) {
			rows[i] = "  " + wrapped[p.offset+i]
		}
	}
	footer := "↑/↓ select · Enter act · PgUp/PgDn scroll · r refresh · Esc back"
	rows = append(rows, "  "+muted.Render(clip(footer, inner)))
	return screen(strings.Join(rows, "\n"), width, m.height)
}
