package tui

import (
	"context"
	"io"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc"
)

type multipleWatchClient struct {
	api.SessionsClient
	streams  map[string]chan streamEvent
	rows     map[string]chan streamRow
	requests chan *api.WatchRequest
}

func (c *multipleWatchClient) Watch(ctx context.Context, r *api.WatchRequest, _ ...grpc.CallOption) (api.Sessions_WatchClient, error) {
	c.requests <- r
	return &liveWatchStream{channelEvents: channelEvents{ctx, c.streams[r.SessionId]}}, nil
}

func (c *multipleWatchClient) Rows(ctx context.Context, r *api.RowsRequest, _ ...grpc.CallOption) (api.Sessions_RowsClient, error) {
	return &liveRowStream{ctx: ctx, rows: c.rows[r.SessionId]}, nil
}

func TestOnlyTheOpenSessionIsWatched(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	m := conversationModel()
	m.ctx = ctx
	m.sessions = append(m.sessions, &api.Session{Id: "second", Agent: "claude", RunId: "other-run"})
	c := &multipleWatchClient{
		streams:  map[string]chan streamEvent{"s": make(chan streamEvent, 2), "second": make(chan streamEvent, 2)},
		rows:     map[string]chan streamRow{"s": make(chan streamRow, 2), "second": make(chan streamRow, 2)},
		requests: make(chan *api.WatchRequest, 4),
	}
	m.client = c
	probe := &liveWatchProbe{messages: make(chan liveRows, 4)}
	p := tea.NewProgram(probe, tea.WithContext(ctx), tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
	m.program = p
	done := make(chan struct{})
	go func() { p.Run(); close(done) }()
	defer func() { cancel(); <-done }()
	m.watch()
	if r := <-c.requests; r.SessionId != "s" {
		t.Fatal("watched", r.SessionId)
	}
	m.watch()
	select {
	case r := <-c.requests:
		t.Fatal("subscribed again, to", r.SessionId)
	case <-time.After(50 * time.Millisecond):
	}
	if len(m.sessionWatches) != 1 || m.watchID != "s" {
		t.Fatal(m.sessionWatches, m.watchID)
	}
}
