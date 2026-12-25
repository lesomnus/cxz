package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/historywire"
)

// recordLabels name what a category holds, for a person who has never seen a
// provider's event. The order is the one they are shown in.
var recordLabels = []struct {
	category    historypolicy.Category
	label, note string
}{
	{historypolicy.CategoryConversation, "Conversation", "Whole turns, oldest first, are permanently removed over this limit."},
	{historypolicy.CategoryWorkDetail, "Tool input and output", "The contents of old work are permanently removed over this limit. That it was done, and on what, stays."},
	{historypolicy.CategoryWorkDiff, "File changes", "The contents of old changes are permanently removed over this limit. Which files changed stays."},
	{historypolicy.CategoryWorkSummary, "Work done", "The oldest tool runs are permanently removed over this limit."},
	{historypolicy.CategoryTurnMetrics, "Usage per turn", "The oldest usage reports are permanently removed over this limit."},
	{historypolicy.CategoryProviderStream, "Provider stream, verbatim", "The oldest lines are permanently removed over this limit. The conversation made from them stays."},
	{historypolicy.CategoryProviderReply, "Provider replies, verbatim", "Applies to what is recorded from now on."},
	{historypolicy.CategoryDiagnostic, "Diagnostics", "The oldest are permanently removed over this limit."},
}

var recordSizes = []int{1, 4, 8, 16, 32, 64, 128, 256, 512, 0}

type recordsPage struct {
	selected, offset int
	confirm          *api.HistoryPolicy
	confirmText      string
	confirmYes       bool
}

func recordLimit(n int) string {
	if n == 0 {
		return "unlimited"
	}
	return fmt.Sprintf("%d MiB", n)
}

func (m *model) openRecords() tea.Cmd {
	m.settingsPage.records = &recordsPage{}
	return nil
}

func (m *model) recordValue(c historypolicy.Category) string {
	p := m.settingsPage.info.History
	if p == nil {
		return "unavailable"
	}
	records := p.Records()
	v := records.For(c)
	if records.Storage(c) == historypolicy.StorageOff {
		return "not recorded"
	}
	if p.Disabled {
		return "nothing is removed"
	}
	if v.MiB == nil {
		return "unlimited"
	}
	return recordLimit(*v.MiB)
}

// nextRecord is the policy with the selected category's next choice. Verbatim
// replies are turned on and off; everything else is a size.
func (m *model) nextRecord() (*api.HistoryPolicy, string) {
	p := m.settingsPage
	row := recordLabels[p.records.selected]
	next := *p.info.History
	next.Categories = map[historypolicy.Category]historypolicy.CategoryPolicy{}
	for c, v := range p.info.History.Categories {
		next.Categories[c] = v
	}
	records, set := p.info.History.Records(), next.Categories[row.category]
	value := ""
	if row.category == historypolicy.CategoryProviderReply {
		set.Storage, value = historypolicy.StorageDisk, "recorded"
		if records.Storage(row.category) == historypolicy.StorageDisk {
			set.Storage, value = historypolicy.StorageOff, "not recorded"
		}
	} else {
		now := 0
		if v := records.For(row.category).MiB; v != nil {
			now = *v
		}
		// A size set elsewhere goes on to the next larger one.
		i := slices.IndexFunc(recordSizes, func(n int) bool { return n > now || n == 0 })
		if now == 0 {
			i = 0
		}
		n := recordSizes[i]
		set.MiB, value = &n, recordLimit(n)
	}
	next.Categories[row.category] = set
	text := fmt.Sprintf("%s: %s per session? %s Provider context is preserved.", row.label, value, row.note)
	if p.info.History.Disabled {
		text += " Removal is off on this server, so no limit applies until it is on."
	}
	if !p.info.History.ApplyToExisting {
		next.ApplyToExisting = true
		text += " Sessions from before cxz had these limits have been kept without them. This applies every limit on this page to them as well: what they hold over one, the oldest first, is permanently removed. Export a session first to keep all of it."
	}
	return historywire.FromPolicy(next), text
}

func (m *model) saveRecords(v *api.HistoryPolicy) tea.Cmd {
	p := m.settingsPage
	p.request++
	p.loading, p.busy, p.message = true, true, "Working…"
	p.lastRefresh = time.Now()
	request, client, ctx := p.request, m.client, m.contextFor(p.connection)
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		result := settingsResult{page: p, request: request, action: "history-policy"}
		out, err := client.SetHistoryPolicy(ctx, v)
		if result.err = err; err == nil {
			result.text = historySaved(out)
		}
		result.info, result.infoErr = readSettingsInfo(ctx, client)
		return result
	}
}

// historySaved says what a save came to in each project it did not reach.
func historySaved(v *api.HistoryPolicy) string {
	text := "Server history policy saved; running sessions apply it at their next check."
	var waiting int
	for _, t := range v.GetTargets() {
		switch t.State {
		case "pending":
			waiting++
		case "outdated":
			text += "\n" + t.Project + ": its runtime is older than these limits and keeps to the ones it knows."
		case "failed":
			text += "\n" + t.Project + ": not applied. " + t.Message
		}
	}
	if waiting > 0 {
		text += fmt.Sprintf("\n%d stopped project(s) take it when they start.", waiting)
	}
	return text
}

func (m *model) recordsKey(k tea.KeyMsg) tea.Cmd {
	p := m.settingsPage
	r := p.records
	if k.Paste {
		return nil
	}
	if k.String() == "ctrl+d" {
		return tea.Quit
	}
	if r.confirm != nil {
		switch k.String() {
		case "esc":
			r.confirm = nil
		case "left", "right", "tab", "shift+tab":
			r.confirmYes = !r.confirmYes
		case "enter":
			next, yes := r.confirm, r.confirmYes
			r.confirm = nil
			if yes {
				return m.saveRecords(next)
			}
		}
		return nil
	}
	switch k.String() {
	case "esc":
		p.records = nil
	case "up", "shift+tab":
		r.selected = (r.selected - 1 + len(recordLabels)) % len(recordLabels)
	case "down", "tab":
		r.selected = (r.selected + 1) % len(recordLabels)
	case "enter":
		if !p.busy && !p.loading && p.info.History != nil {
			r.confirm, r.confirmText = m.nextRecord()
			r.confirmYes = false
		}
	}
	return nil
}

func (m *model) recordsScreen() string {
	p := m.settingsPage
	r := p.records
	width := m.settingsWidth()
	inner := max(1, width-4)
	wrap := func(s string) []string { return strings.Split(ansi.Hardwrap(safeText(s), inner, true), "\n") }
	lines := []string{"", accent.Bold(true).Render("What a session records" + m.connectionLabel(p.connection)), ""}
	at := 0
	if r.confirm != nil {
		lines = append(lines, wrap(r.confirmText)...)
		lines = append(lines, "")
		for i, label := range []string{"Cancel", "Confirm"} {
			line := "  [ " + label + " ]"
			if (i == 1) == r.confirmYes {
				line, at = focus.Bold(true).Render("› [ "+label+" ]"), len(lines)
			}
			lines = append(lines, line)
		}
		lines = append(lines, "", "←/→ choose · Enter select · Esc cancel")
	} else {
		for i, row := range recordLabels {
			line := clip(fmt.Sprintf("  [ %s: %s ]", row.label, m.recordValue(row.category)), inner)
			if i == r.selected {
				line, at = focus.Bold(true).Render("›"+line[1:]), len(lines)
			}
			lines = append(lines, line)
		}
		lines = append(lines, "")
		lines = append(lines, wrap(recordLabels[r.selected].note)...)
		lines = append(lines, "")
		lines = append(lines, wrap("Limits are per session, for everything on this server, and a category over its own takes nothing from another. What a restart needs is always kept. The provider's own files are not affected.")...)
		if p.message != "" {
			lines = append(lines, "")
			lines = append(lines, wrap(p.message)...)
		}
		if p.info.HistoryError != "" {
			lines = append(lines, wrap("History policy unavailable: "+p.info.HistoryError)...)
		}
		lines = append(lines, "", "↑/↓ select · Enter next choice · Esc back")
	}
	r.offset = max(0, min(max(r.offset, at-m.height+1), at))
	lines = lines[r.offset:]
	return screen(indentBlock(strings.Join(lines[:min(len(lines), max(1, m.height))], "\n")), width, m.height)
}
