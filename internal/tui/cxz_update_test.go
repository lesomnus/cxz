package tui

import (
	"errors"
	"strings"
	"testing"
)

func TestADownloadedUpdateNeverInterruptsTheConversation(t *testing.T) {
	m := conversationModel()
	m.autoChecking = true
	if _, cmd := m.Update(cxzUpdateResult{err: errors.New("offline")}); cmd != nil || m.autoStaged || m.autoChecking || strings.Contains(m.notice, "offline") {
		t.Fatal("a failed check was not left for the next one", m.notice)
	}
	m.input.SetValue("draft")
	_, cmd := m.Update(cxzUpdateResult{path: "/staged"})
	if cmd != nil || !m.autoStaged || !strings.Contains(m.notice, "next conversation") {
		t.Fatal(m.notice)
	}
	if m.input.Value() != "draft" || m.frontendUpdate() != nil {
		t.Fatal("the conversation was disturbed, or the update downloaded again")
	}
}
