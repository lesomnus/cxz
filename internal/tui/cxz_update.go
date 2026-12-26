package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/lesomnus/cxz/internal/cxzupdate"
)

type cxzUpdateResult struct {
	state cxzupdate.State
	path  string
	err   error
}

// frontendUpdate downloads a newer release while the conversation is open. It is
// not applied here: a conversation is never restarted under the person in it, so
// the next one that is opened starts on it. See cxzupdate.Staged.
func (m *model) frontendUpdate() tea.Cmd {
	c, ok := cxzupdate.ClientFrom(m.ctx)
	if !ok || m.program == nil || m.autoChecking || m.autoStaged || time.Since(m.autoChecked) < time.Minute {
		return nil
	}
	m.autoChecking = true
	m.autoChecked = time.Now()
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.ctx, 6*time.Minute)
		defer cancel()
		s, path, e := cxzupdate.ClientCandidate(ctx, c)
		return cxzUpdateResult{s, path, e}
	}
}

func (m *model) receiveUpdate(v cxzUpdateResult) {
	m.autoChecking = false
	if v.err != nil || v.path == "" {
		return
	}
	m.autoStaged = true
	m.notice = "A new cxz is downloaded; the next conversation you open starts on it"
}
