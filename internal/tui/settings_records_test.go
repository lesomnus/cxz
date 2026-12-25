package tui

import (
	"context"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/historywire"
	"google.golang.org/grpc"
)

type recordsClient struct {
	settingsClient
	policy historypolicy.Policy
	old    bool
}

func (c *recordsClient) GetHistoryPolicy(context.Context, *api.Empty, ...grpc.CallOption) (*api.HistoryPolicy, error) {
	if c.old {
		return &api.HistoryPolicy{}, nil
	}
	return historywire.FromPolicy(c.policy), nil
}

func (c *recordsClient) SetHistoryPolicy(_ context.Context, v *api.HistoryPolicy, _ ...grpc.CallOption) (*api.HistoryPolicy, error) {
	c.policy = historywire.ToPolicy(v, c.policy)
	out := historywire.FromPolicy(c.policy)
	out.Targets = []*api.RetentionTarget{{Project: "one", State: "applied"}, {Project: "two", State: "outdated"}, {Project: "three", State: "failed", Message: "unreachable"}, {Project: "four", State: "pending"}}
	return out, nil
}

func TestRecordLimitsAreSetAfterAConfirmation(t *testing.T) {
	m := conversationModel()
	m.width, m.height = 100, 40
	c := &recordsClient{}
	m.client = c
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyF19})
	m.Update(cmd())
	m.settingsPage.selected = 11
	press := func(keys ...tea.KeyType) (cmd tea.Cmd) {
		for _, k := range keys {
			_, cmd = m.Update(tea.KeyMsg{Type: k})
		}
		return
	}
	press(tea.KeyEnter)
	if s := ansi.Strip(m.View()); !strings.Contains(s, "Tool input and output: 32 MiB") || !strings.Contains(s, "Provider replies, verbatim: not recorded") {
		t.Fatal(s)
	}
	press(tea.KeyDown, tea.KeyEnter)
	if s := ansi.Strip(m.View()); !strings.Contains(s, "64 MiB per session?") || !strings.Contains(s, "Sessions from before") {
		t.Fatal(s)
	}
	if cmd := press(tea.KeyEnter); cmd != nil || len(c.policy.Categories) != 0 {
		t.Fatal("saved on the default answer, which is to cancel")
	}
	cmd = press(tea.KeyEnter, tea.KeyRight, tea.KeyEnter)
	if cmd == nil {
		t.Fatal("not saved")
	}
	m.Update(cmd())
	if v := c.policy.Categories[historypolicy.CategoryWorkDetail]; v.MiB == nil || *v.MiB != 64 || len(c.policy.Categories) != 1 || !c.policy.ApplyToExisting {
		t.Fatal(c.policy)
	}
	s := ansi.Strip(m.View())
	for _, want := range []string{"Tool input and output: 64 MiB", "two: its runtime is older", "three: not applied. unreachable", "1 stopped project(s)"} {
		if !strings.Contains(s, want) {
			t.Fatal(want, s)
		}
	}
	press(tea.KeyEnter)
	if s := ansi.Strip(m.View()); strings.Contains(s, "Sessions from before") {
		t.Fatal("asked again for what was settled", s)
	}
	press(tea.KeyEsc)
	press(tea.KeyEsc)
	if m.settingsPage == nil || m.settingsPage.records != nil {
		t.Fatal("did not go back")
	}
	// A server that would drop them is not offered them.
	c.old = true
	cmd = m.settingsRequest("info")
	m.Update(cmd())
	if m.settingsEnabled(11) {
		t.Fatal("offered to a server that does not know categories")
	}
}
