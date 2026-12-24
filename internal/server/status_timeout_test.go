package server

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
)

// A supervisor too busy to answer still runs its agent. Reporting its session
// as interrupted offered to resume work that never stopped; only a supervisor
// that is not there says that. See cxz#397.
func TestASlowSupervisorIsNotInterrupted(t *testing.T) {
	s, m, l := projectionFixture(t)
	record(t, l,
		core.Event{SessionID: m.ID, Kind: "state", Text: "working", RunID: "run"},
		core.Event{SessionID: m.ID, Kind: "approval", RequestID: "ask", RunID: "run"},
	)
	sock := core.Socket(s.root, m.ID)
	if err := os.MkdirAll(filepath.Dir(sock), 0700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	stored, err := s.lockProjection(t.Context(), m)
	if err != nil {
		t.Fatal(err)
	}
	want := stored.snapshot
	stored.mu.Unlock()
	if want.State == "stopped" || want.State == "failed" || want.State == "interrupted" || len(want.Pending) != 1 {
		t.Fatal("the fixture is not a running session waiting on an answer", want)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	v, err := s.Get(ctx, &api.SessionRef{Id: m.ID})
	if err != nil {
		t.Fatal(err)
	}
	if v.State != want.State || v.RunId != "run" || len(v.Pending) != 1 {
		t.Fatalf("a supervisor that did not answer changed the session: got %v, want state %s", v, want.State)
	}

	_ = srv.Close()
	v, err = s.Get(t.Context(), &api.SessionRef{Id: m.ID})
	if err != nil {
		t.Fatal(err)
	}
	if v.State != "interrupted" || len(v.Pending) != 0 {
		t.Fatal("a session with no supervisor was reported as running", v)
	}
}
