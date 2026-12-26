package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/lesomnus/cxz/api"
)

func TestTheOpenSessionIsNeverReplaced(t *testing.T) {
	m := projectModel()
	m.project = nil
	m.wantID = "old"
	all := []*api.Session{{Id: "old", ProjectId: "p", Workspace: "/work", CreatedAt: 1}, {Id: "foreign", ProjectId: "other", CreatedAt: 9}, {Id: "new", ProjectId: "p", CreatedAt: 2}}

	// Its connection may list others, or nothing, before it lists this one.
	for _, early := range [][]*api.Session{nil, all[1:]} {
		m.Update(listing{sessions: early})
		if m.current() != nil || m.notice == notListed {
			t.Fatal("something else was opened", m.current(), m.notice)
		}
	}
	m.Update(listing{sessions: all})
	if m.current().GetId() != "old" || m.project.GetId() != "p" || len(m.sessions) != 2 {
		t.Fatal(m.current(), m.project, m.sessions)
	}
	if all[0].Id != "old" {
		t.Fatal("the caller's inventory was reordered")
	}

	if m.notice != "old · work" {
		t.Fatal("the notice row does not name the conversation", m.notice)
	}

	m.input.SetValue("draft")
	for range 2 {
		m.Update(listing{sessions: all[1:]})
		if m.current().GetId() != "old" || m.notice != notListed || m.input.Value() != "draft" || len(m.sessions) != 2 {
			t.Fatal("an unlisted session was left", m.current(), m.notice)
		}
	}
	m.Update(listing{sessions: all})
	if m.current().GetId() != "old" || m.notice == notListed {
		t.Fatal(m.current(), m.notice)
	}
	s := m.current()
	s.Id, s.Alias, s.Title = "far::old", "lamp", "Fix CI"
	if got := m.openName(); got != "lamp · Fix CI · work · via far" {
		t.Fatal(got)
	}
}

func TestResponsiveViewWidthsAndBlankRemainder(t *testing.T) {
	for _, width := range []int{40, 70, 100, 133, 134, 200, 300} {
		m := conversationModel()
		m.Update(tea.WindowSizeMsg{Width: width, Height: 30})
		if m.width != min(width, maxViewWidth) {
			t.Fatal("wrong content width", width, m.width)
		}
		lines := strings.Split(m.View(), "\n")
		if len(lines) != 30 {
			t.Fatal("wrong height", width)
		}
		for _, line := range lines {
			if ansi.StringWidth(line) != width {
				t.Fatal("wrong screen width", width)
			}
			if strings.TrimSpace(ansi.Strip(ansi.Cut(line, m.width, width))) != "" {
				t.Fatal("right remainder not blank")
			}
		}
	}
}
