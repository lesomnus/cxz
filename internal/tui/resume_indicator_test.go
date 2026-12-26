package tui

import (
	"errors"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"strings"
	"testing"
)

func TestResumeIndicatorLifecycle(t *testing.T) {
	for _, failure := range []error{nil, errors.New("resume failed")} {
		m := conversationModel()
		s := m.current()
		s.State = "stopped"
		m.client = &restartClient{run: s.RunId, resumeErr: failure}
		_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
		if cmd == nil || !m.resumePending[s.Id] {
			t.Fatal("resume not tracked")
		}
		if !strings.Contains(ansi.Strip(m.sessionScreen()), "resuming…") {
			t.Fatal("resume not shown")
		}
		if m.action("resume", "") != nil {
			t.Fatal("duplicate resume submitted")
		}
		m.Update(result{text: "unrelated"})
		if !m.resumePending[s.Id] {
			t.Fatal("unrelated action cleared resume")
		}
		result := cmd()
		m.Update(result)
		if m.resumePending[s.Id] {
			t.Fatal("completed resume indicator retained")
		}
	}
}
