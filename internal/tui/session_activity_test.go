package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc"
)

// A reply is read when its end is on the screen, not when something covers it.
func TestReadAcknowledgement(t *testing.T) {
	m := conversationModel()
	m.client = &attentionClient{}
	s := m.current()
	m.events[s.Id] = []*api.Event{{Seq: 4, Kind: "assistant", Text: strings.Repeat("response\n", 60)}}
	setRows(m, s.Id, m.events[s.Id])
	m.cursor[s.Id] = 4
	m.render()
	unread := func(why string) {
		t.Helper()
		m.View()
		if len(m.attentionReads) != 0 {
			t.Fatal(why)
		}
	}
	m.view.GotoBottom()
	m.historyOpening = map[string]bool{s.Id: true}
	unread("loading acknowledged unread content")
	delete(m.historyOpening, s.Id)
	m.view.GotoTop()
	unread("older viewport acknowledged completion")
	m.view.GotoBottom()
	m.filePreview = &filePreview{session: s.Id, title: "Read", source: "code", focused: true}
	unread("focused tool preview acknowledged completion")
	m.filePreview = nil
	m.blurred = true
	unread("a window in the background acknowledged completion")
	m.blurred = false
	m.View()
	if r := m.attentionReads[s.Id]; r == nil || r.wanted != 4 {
		t.Fatal("viewing the latest response did not acknowledge it")
	}
}

type completionClient struct {
	api.SessionsClient
	events []*api.Event
	calls  int
}

func (c *completionClient) History(_ context.Context, req *api.WatchRequest, _ ...grpc.CallOption) (*api.EventBatch, error) {
	c.calls++
	out := &api.EventBatch{}
	for _, e := range c.events {
		if e.Seq > req.AfterSeq && e.Seq <= req.AfterSeq+historyPageSize {
			out.Events = append(out.Events, e)
		}
	}
	return out, nil
}

func TestSessionCompletionBetweenSnapshots(t *testing.T) {
	for _, kind := range []string{"turn_end", "usage", "permission", "updater"} {
		m := conversationModel()
		client := &completionClient{events: []*api.Event{{Seq: 150, RunId: "r", Kind: kind}}}
		m.client = client
		s := &api.Session{Id: "remote::other", RunId: "r", State: "idle", LastSeq: 10}
		m.observeSessions([]*api.Session{s})
		s.LastSeq = 300
		cmd := m.observeSessions([]*api.Session{s})
		if cmd == nil || client.calls != 0 {
			t.Fatal("history scan blocked UI or was not scheduled")
		}
		if m.observeSessions([]*api.Session{s}) != nil {
			t.Fatal("duplicate in-flight scan")
		}
		// A single command is returned directly by tea.Batch.
		_, cmd = m.Update(cmd())
		if (m.sessionActivity[s.Id].notified == 150) != (kind == "turn_end") {
			t.Fatal("wrong completion classification", kind)
		}
		if client.calls < 2 {
			t.Fatal("test failed to exercise paging")
		}
		if m.observeSessions([]*api.Session{s}) != nil {
			t.Fatal("unchanged journal fetched again")
		}
	}
}

func TestSessionCompletionScopeAndStaleProbe(t *testing.T) {
	m := conversationModel()
	m.client = &completionClient{events: []*api.Event{{Seq: 20, RunId: "r", Kind: "turn_end"}}}
	a := &api.Session{Id: "work::same", State: "idle", RunId: "r", LastSeq: 10}
	b := &api.Session{Id: "home::same", State: "idle", RunId: "r", LastSeq: 10}
	m.observeSessions([]*api.Session{a, b})
	a.LastSeq = 20
	cmd := m.observeSessions([]*api.Session{a, b})
	m.Update(cmd())
	if m.sessionActivity[a.Id].notified != 20 || m.sessionActivity[b.Id].notified != 10 {
		t.Fatal("probe crossed connections")
	}
	a.LastSeq = 30
	cmd = m.observeSessions([]*api.Session{a, b})
	a.RunId, a.LastSeq = "replacement", 31
	m.observeSessions([]*api.Session{a, b})
	m.Update(cmd())
	if m.sessionActivity[a.Id].run != "replacement" || m.sessionActivity[a.Id].notified > 30 {
		t.Fatal("stale probe affected replacement run")
	}
}
