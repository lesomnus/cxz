package tui

import (
	"context"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// backwardClient pages a conversation backwards the way a runtime does.
type backwardClient struct {
	api.SessionsClient
	first, last uint64
	pages       int
}

func (c *backwardClient) Transcript(_ context.Context, r *api.TranscriptRequest, _ ...grpc.CallOption) (*api.TranscriptReply, error) {
	c.pages++
	end := c.last + 1
	if r.BeforeSeq > 0 {
		end = r.BeforeSeq
	}
	start := max(c.first, end-min(end, 64))
	return &api.TranscriptReply{SnapshotSeq: c.last, HasOlder: start > c.first, Events: historyFixture(start-1, int(end-start))}, nil
}

// open is what a session's watch does first, followed by whatever paging the
// model asks for because of it.
func (c *backwardClient) open(t *testing.T, m *model) {
	t.Helper()
	m.client = c
	m.ctx = t.Context()
	reply, _ := c.Transcript(t.Context(), &api.TranscriptRequest{})
	page := historyPage{id: "s", rows: reply.Events, snapshotSeq: reply.SnapshotSeq, hasOlder: reply.HasOlder, initial: true}
	if reply.HasOlder {
		page.start = reply.Events[0].Seq - 1
	}
	m.applyHistoryPage(page)
	for m.autoRestorePosition > 0 {
		cmd := m.requestOlderHistory(true)
		if cmd == nil {
			return
		}
		m.applyHistoryPage(cmd().(historyPage))
	}
}

func TestOpeningAtAPosition(t *testing.T) {
	for name, tc := range map[string]struct {
		first, last, at uint64
		top             string
		bottom          bool
	}{
		"in the first page loaded":     {first: 1, last: 640, at: 600, top: "response 600"},
		"pages back":                   {first: 1, last: 640, at: 200, top: "response 200"},
		"the first record is no row":   {first: 3, last: 640, at: 1, top: "response 3"},
		"the oldest were removed":      {first: 300, last: 640, at: 20, top: "response 300"},
		"past the end":                 {first: 1, last: 640, at: 900, bottom: true},
		"a conversation of one screen": {first: 1, last: 2, at: 2, bottom: true},
	} {
		t.Run(name, func(t *testing.T) {
			m := conversationModel()
			m.autoRestorePosition = float64(tc.at)
			c := &backwardClient{first: tc.first, last: tc.last}
			c.open(t, m)
			if m.autoRestorePosition != 0 {
				t.Fatal("still looking for the position after", c.pages, "pages")
			}
			if m.view.AtBottom() != tc.bottom {
				t.Fatal("at the bottom:", m.view.AtBottom())
			}
			if tc.bottom {
				return
			}
			var top string
			for _, line := range strings.Split(m.view.View(), "\n") {
				if strings.Contains(line, "response ") {
					top = line
					break
				}
			}
			if strings.TrimSpace(top) != tc.top && !strings.HasSuffix(strings.TrimSpace(top), tc.top) {
				t.Fatalf("top row is %q, not %q", top, tc.top)
			}
		})
	}
}

type namedClient struct{ api.SessionsClient }

func (namedClient) Get(_ context.Context, r *api.SessionRef, _ ...grpc.CallOption) (*api.Session, error) {
	switch r.Id {
	case "lamp", "0123456789abcdef01234567":
		return &api.Session{Id: "0123456789abcdef01234567", Alias: "lamp", ProjectId: "p", ProjectName: "Web", Workspace: "/work"}, nil
	case "down":
		return nil, status.Error(codes.Unavailable, "manager is gone")
	}
	return nil, status.Error(codes.NotFound, "Session not found")
}

func TestLocateNamesTheSessionByID(t *testing.T) {
	for _, name := range []string{"lamp", "0123456789abcdef01234567"} {
		p, id, err := Locate(t.Context(), namedClient{}, name)
		if err != nil || id != "0123456789abcdef01234567" || p.Id != "p" || p.Workspace != "/work" {
			t.Fatal(name, p, id, err)
		}
	}
	if _, _, err := Locate(t.Context(), namedClient{}, "lmap"); err == nil || !strings.Contains(err.Error(), `no session "lmap"`) {
		t.Fatal(err)
	}
	if _, _, err := Locate(t.Context(), namedClient{}, "down"); status.Code(err) != codes.Unavailable {
		t.Fatal("an unreachable manager was reported as a missing session", err)
	}
}
