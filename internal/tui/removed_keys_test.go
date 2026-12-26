package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/lesomnus/cxz/api"
)

// A key or a command of a screen that is gone says where it went, and does
// nothing to the conversation, the draft or a request waiting for an answer.
func TestRemovedScreensLeaveTheConversationAlone(t *testing.T) {
	keys := map[string]tea.KeyType{"ctrl+q": tea.KeyCtrlQ, "ctrl+n": tea.KeyCtrlN, "f2": tea.KeyF2, "f18": tea.KeyF18, "f19": tea.KeyF19}
	for name, key := range keys {
		m := conversationModel()
		c := m.client.(*recordingClient)
		m.current().Pending = []*api.Event{{RunId: m.current().RunId, RequestId: "permission", Text: "Bash"}}
		for _, focused := range []bool{false, true} {
			m.focusApproval, m.notice = focused, ""
			m.input.SetValue("draft")
			m.Update(tea.KeyMsg{Type: key})
			if m.notice != movedKeys[name] || m.notice == "" {
				t.Errorf("%s: %q", name, m.notice)
			}
			if m.input.Value() != "draft" || m.focusApproval != focused || m.search != nil || m.current() == nil || len(c.answers)+len(c.inputs) != 0 {
				t.Errorf("%s did something", name)
			}
		}
	}
	for name, notice := range movedCommands {
		for _, args := range []string{"", " project"} {
			m := conversationModel()
			c := m.client.(*recordingClient)
			m.input.SetValue(name + args)
			_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
			if cmd != nil {
				cmd()
			}
			if len(c.inputs) != 0 || m.notice != notice || m.report != nil {
				t.Errorf("%s%s: %q, sent %v", name, args, m.notice, c.inputs)
			}
		}
	}
	// What switched between visited sessions leaves the draft as it is.
	m := conversationModel()
	m.input.SetValue("one two")
	for _, key := range []tea.KeyType{tea.KeyLeft, tea.KeyRight} {
		m.Update(tea.KeyMsg{Type: key, Alt: true})
	}
	if m.input.Value() != "one two" || m.current().Id != "s" {
		t.Fatal("Alt+arrows did something", m.input.Value())
	}
}

func TestHelpDoesNotOfferRemovedScreens(t *testing.T) {
	text := ansi.Strip(helpView(400))
	for _, entry := range commandHelpEntries {
		text += "\n" + ansi.Strip(helpView(4000, entry.name))
	}
	text = strings.Join(strings.Fields(text), " ")
	for _, gone := range []string{"/settings", "/memory", "/help logs", "Ctrl + Q", "Ctrl+Q", "Ctrl + N", "Ctrl + .", "F2 ", "Alt + ←", "project panel", "session list", "Settings →", "Ctrl+Shift+F"} {
		if strings.Contains(text, gone) {
			t.Errorf("help still says %q", gone)
		}
	}
	for _, c := range slashCommands {
		if _, moved := movedCommands[c.name]; moved {
			t.Errorf("%s is still offered", c.name)
		}
	}
}

func TestF2F3DoNotDecideMCPConsent(t *testing.T) {
	m := confirmationModel("ask")
	for _, key := range []tea.KeyType{tea.KeyF2, tea.KeyF3} {
		handled, cmd := m.elicitationKey(m.current().Pending[0], tea.KeyMsg{Type: key})
		if handled || cmd != nil {
			t.Fatal("legacy MCP shortcut still active")
		}
	}
}
