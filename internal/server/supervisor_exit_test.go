package server

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// listenAsSupervisor answers a session's socket until close is called, which
// removes the socket first and then drops its connections, as a supervisor
// does on its way out.
func listenAsSupervisor(t *testing.T, root, id string, h http.HandlerFunc) (close func()) {
	t.Helper()
	sock := core.Socket(root, id)
	if err := os.MkdirAll(filepath.Dir(sock), 0700); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return func() { _ = srv.Close() }
}

// A supervisor that exits while it is being asked drops the connection rather
// than refusing it. The session was then left in the state read before the
// question, which is the one it was leaving.
func TestASupervisorThatExitsMidCall(t *testing.T) {
	for _, c := range []struct {
		name, before, last, want string
	}{
		{"stops", "stopping", "stopped", "stopped"},
		{"dies", "working", "", "interrupted"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, m, l := projectionFixture(t)
			record(t, l, core.Event{SessionID: m.ID, Kind: "state", Text: c.before, RunID: "run"})
			exit := make(chan struct{})
			close := listenAsSupervisor(t, s.root, m.ID, func(_ http.ResponseWriter, r *http.Request) {
				exit <- struct{}{}
				<-r.Context().Done()
			})
			go func() {
				<-exit
				if c.last != "" {
					record(t, l, core.Event{SessionID: m.ID, Kind: "state", Text: c.last, RunID: "run"})
				}
				close()
			}()
			v, err := s.Get(t.Context(), &api.SessionRef{Id: m.ID})
			if err != nil {
				t.Fatal(err)
			}
			if v.State != c.want {
				t.Fatalf("a session whose supervisor exited is %s, want %s", v.State, c.want)
			}
		})
	}
}

// Stop answers before the supervisor has exited, and until it does it still
// answers. That is not a running session, and a switch waits it out.
func TestSwitchWaitsForAStoppingSupervisor(t *testing.T) {
	for _, state := range []string{"stopping", "stopped"} {
		t.Run(state, func(t *testing.T) {
			s, m, _ := projectionFixture(t)
			held, err := core.Lock(filepath.Join(core.Dir(s.root, m.ID), "supervisor.lock"))
			if err != nil {
				t.Fatal(err)
			}
			close := listenAsSupervisor(t, s.root, m.ID, func(w http.ResponseWriter, _ *http.Request) {
				_ = json.NewEncoder(w).Encode(core.Snapshot{State: state, RunID: "run"})
			})
			time.AfterFunc(300*time.Millisecond, func() { close(); held.Close() })
			lease, err := s.settledLease(t.Context(), m.ID)
			if err != nil {
				t.Fatal("a stopping session was taken for a running one:", err)
			}
			lease.Close()
		})
	}
	t.Run("idle", func(t *testing.T) {
		s, m, _ := projectionFixture(t)
		listenAsSupervisor(t, s.root, m.ID, func(w http.ResponseWriter, _ *http.Request) {
			_ = json.NewEncoder(w).Encode(core.Snapshot{State: "idle", RunID: "run"})
		})
		if _, err := s.settledLease(t.Context(), m.ID); status.Code(err) != codes.FailedPrecondition {
			t.Fatal("a running session's lease was handed out", err)
		}
	})
}
