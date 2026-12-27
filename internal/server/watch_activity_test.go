package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
)

func TestWatchActivity(t *testing.T) {
	s, m, _ := projectionFixture(t)
	sock := core.Socket(s.root, m.ID)
	if err := os.MkdirAll(filepath.Dir(sock), 0700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	reports := make(chan core.Command, 2)
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(core.Snapshot{State: "idle", RunID: "run"})
		case "/activity":
			var c core.Command
			if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
				t.Error(err)
			}
			reports <- c
			_ = json.NewEncoder(w).Encode(core.Receipt{Status: "accepted"})
		default:
			http.NotFound(w, r)
		}
	})}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	// A CLI tail and an interactive reader both receive the stream. Only
	// the interactive reader needs a hold until it reports its own activity.
	for _, client := range []string{"", "tui"} {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		sink := &eventSink{ctx: ctx, cancel: cancel, done: func([]*api.Event) bool { return true }}
		err := s.Watch(&api.WatchRequest{SessionId: m.ID, ClientId: client}, sink)
		cancel()
		if !errors.Is(err, context.Canceled) || len(sink.frames) != 1 {
			t.Fatal(client, err, len(sink.frames))
		}
	}
	if len(reports) != 1 {
		t.Fatalf("got %d activity reports, want one", len(reports))
	}
	if c := <-reports; c.RunID != "run" || c.ClientID != "tui" || !c.Busy {
		t.Fatal(c)
	}
}
