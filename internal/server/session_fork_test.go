package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/sessionfork"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/internal/supervisor"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

var forkSessions = [2]string{strings.Repeat("a", 24), strings.Repeat("b", 24)}

// A project runtime with two settled sessions. Neither has a supervisor until
// one is started for it.
func forkRuntime(t *testing.T) *Server {
	t.Helper()
	// A socket path has a short limit, which t.TempDir can exceed.
	root, err := os.MkdirTemp("", "cxz")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	if err = core.Prepare(root); err != nil {
		t.Fatal(err)
	}
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: ":memory:", MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec("CREATE TABLE sessions(id TEXT PRIMARY KEY, manifest BLOB, create_id TEXT UNIQUE)"); err != nil {
		t.Fatal(err)
	}
	s := &Server{root: root, db: db}
	for _, id := range forkSessions {
		m := core.Session{ID: id, CreateID: "create-" + id[:1], Title: "title", Kind: "claude", Account: "work", ProjectID: "project",
			AuthBackend: accounts.ProjectLocalOAuth, AuthBinding: accounts.BindingID("project", "work", accounts.ProjectLocalOAuth)}
		b, _ := json.Marshal(m)
		if _, err = db.Exec("INSERT INTO sessions VALUES(?,?,?)", m.ID, b, m.CreateID); err != nil {
			t.Fatal(err)
		}
		profile := accounts.SessionRoot(root, m.CreateID)
		if err = accounts.Install(profile, m.Account, m.Kind, []byte(`{"claudeAiOauth":{"accessToken":"synthetic"}}`)); err != nil {
			t.Fatal(err)
		}
		transcript := filepath.Join(accounts.Config(profile, m.Account), "projects", "workspace", "thread.jsonl")
		if err = os.MkdirAll(filepath.Dir(transcript), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(transcript, []byte("said\n"), 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.MkdirAll(core.Dir(root, id), 0700); err != nil {
			t.Fatal(err)
		}
		l, err := sessionstore.OpenLog(t.Context(), core.Dir(root, id), id)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = l.AppendBatch([]core.Event{
			{SessionID: id, Kind: "vendor", Text: "thread", RunID: "run"},
			{SessionID: id, Kind: "input", Text: "said", RunID: "run"},
			{SessionID: id, Kind: "state", Text: "idle", RunID: "run"},
		}); err != nil {
			t.Fatal(err)
		}
		if err = l.Store().SetState(t.Context(), supervisor.Replay(l.All())); err != nil {
			t.Fatal(err)
		}
		l.Close()
	}
	return s
}

// forkingSupervisor answers for a session as its supervisor would, with a copy
// that ends when the test says so.
type forkingSupervisor struct {
	started chan struct{}
	finish  chan error
	forks   atomic.Int32
	sends   atomic.Int32
}

func (f *forkingSupervisor) start(t *testing.T, s *Server, id string) {
	t.Helper()
	f.started, f.finish = make(chan struct{}, 8), make(chan error, 8)
	ln, err := net.Listen("unix", core.Socket(s.root, id))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_ = json.NewEncoder(w).Encode(core.Snapshot{State: "idle", RunID: "run", VendorID: "thread", LastSeq: 3})
		case "/fork":
			f.forks.Add(1)
			var request sessionfork.Request
			_ = json.NewDecoder(r.Body).Decode(&request)
			f.started <- struct{}{}
			if err := <-f.finish; err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			source, err := s.manifest(r.Context(), id)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			events, err := storedEvents(r.Context(), s.root, id)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			child, err := sessionfork.Prepare(r.Context(), s.root, source, supervisor.Replay(events), events, request)
			if err != nil {
				http.Error(w, err.Error(), http.StatusConflict)
				return
			}
			_ = json.NewEncoder(w).Encode(child)
		default:
			var c core.Command
			_ = json.NewDecoder(r.Body).Decode(&c)
			if r.URL.Path == "/send" {
				f.sends.Add(1)
			}
			_ = json.NewEncoder(w).Encode(core.Receipt{ClientID: c.ClientID, Status: "accepted"})
		}
	})}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
}

type result[T any] struct {
	v   T
	err error
}

func async[T any](fn func() (T, error)) <-chan result[T] {
	out := make(chan result[T], 1)
	go func() {
		v, err := fn()
		out <- result[T]{v, err}
	}()
	return out
}

func soon[T any](t *testing.T, what string, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(time.Minute):
		t.Fatal(what, "did not answer")
		panic("unreachable")
	}
}

func held[T any](t *testing.T, what string, c <-chan T) {
	t.Helper()
	select {
	case v := <-c:
		t.Fatal(what, "did not wait for the fork:", v)
	case <-time.After(150 * time.Millisecond):
	}
}

func forkInput(client string) *api.SessionForkInput {
	return &api.SessionForkInput{SessionId: forkSessions[0], RunId: "run", ClientId: client}
}

func (s *Server) testSend(ctx context.Context, id string) <-chan result[*api.Receipt] {
	return async(func() (*api.Receipt, error) {
		return s.Send(ctx, &api.Input{SessionId: id, RunId: "run", ClientId: "send", Text: "hello"})
	})
}

func TestAForkHoldsUpOnlyTheSessionItIsTakenFrom(t *testing.T) {
	s := forkRuntime(t)
	var source, other forkingSupervisor
	source.start(t, s, forkSessions[0])
	other.start(t, s, forkSessions[1])
	forked := async(func() (*api.Session, error) { return s.ForkSession(t.Context(), forkInput("child")) })
	soon(t, "the fork", source.started)

	if v := soon(t, "another session", s.testSend(t.Context(), forkSessions[1])); v.err != nil {
		t.Fatal(v.err)
	}
	if v := soon(t, "the list", async(func() (*api.SessionList, error) { return s.List(t.Context(), &api.Empty{}) })); v.err != nil || len(v.v.Sessions) != 2 || v.v.Sessions[1].State != "idle" {
		t.Fatal("the sessions during a fork", v)
	}
	sent := s.testSend(t.Context(), forkSessions[0])
	held(t, "a send to the source", sent)
	// The one waiting is not in the way of the others either.
	if v := soon(t, "another session", s.testSend(t.Context(), forkSessions[1])); v.err != nil {
		t.Fatal(v.err)
	}
	// Nor in the way of ending the fork.
	if v := soon(t, "a stop", async(func() (*api.Receipt, error) {
		return s.Stop(t.Context(), &api.Control{SessionId: forkSessions[0], RunId: "run", ClientId: "stop"})
	})); v.err != nil {
		t.Fatal(v.err)
	}
	if source.sends.Load() != 0 {
		t.Fatal("the send reached the supervisor during the fork")
	}
	source.finish <- nil
	if v := soon(t, "the fork", forked); v.err != nil || v.v.State != "stopped" || v.v.Title != "title" {
		t.Fatal(v)
	}
	if v := soon(t, "the send", sent); v.err != nil || source.sends.Load() != 1 {
		t.Fatal("the send did not go through after the fork", v)
	}
}

func TestTheSameForkAskedTwiceAtOnceIsOneFork(t *testing.T) {
	s := forkRuntime(t)
	var source, other forkingSupervisor
	source.start(t, s, forkSessions[0])
	other.start(t, s, forkSessions[1])
	first := async(func() (*api.Session, error) { return s.ForkSession(t.Context(), forkInput("child")) })
	soon(t, "the fork", source.started)
	second := async(func() (*api.Session, error) { return s.ForkSession(t.Context(), forkInput("child")) })
	held(t, "the repeated request", second)
	// A client id names one child, whatever it is forked from: both would be
	// writing the same profile.
	reused := async(func() (*api.Session, error) {
		in := forkInput("child")
		in.SessionId = forkSessions[1]
		return s.ForkSession(t.Context(), in)
	})
	held(t, "the reused client id", reused)
	source.finish <- nil
	a, b := soon(t, "the fork", first), soon(t, "the repeated request", second)
	if a.err != nil || b.err != nil || a.v.Id != b.v.Id || source.forks.Load() != 1 {
		t.Fatal("not one fork", a, b, source.forks.Load())
	}
	if v := soon(t, "the reused client id", reused); status.Code(v.err) != codes.AlreadyExists || other.forks.Load() != 0 {
		t.Fatal("a client id was used for two children", v)
	}
}

func TestAFailedForkRegistersNothingAndLetsInputThrough(t *testing.T) {
	s := forkRuntime(t)
	var source forkingSupervisor
	source.start(t, s, forkSessions[0])
	forked := async(func() (*api.Session, error) { return s.ForkSession(t.Context(), forkInput("child")) })
	soon(t, "the fork", source.started)
	sent := s.testSend(t.Context(), forkSessions[0])
	ctx, cancel := context.WithCancel(t.Context())
	gone := s.testSend(ctx, forkSessions[0])
	held(t, "a send", sent)
	cancel()
	if v := soon(t, "a send given up on", gone); status.Code(v.err) != codes.Canceled {
		t.Fatal(v)
	}
	source.finish <- errors.New("disk is full")
	if v := soon(t, "the fork", forked); v.err == nil || !strings.Contains(v.err.Error(), "disk is full") {
		t.Fatal("the failure did not travel", v)
	}
	if v := soon(t, "the send", sent); v.err != nil || source.sends.Load() != 1 {
		t.Fatal("a failed fork kept input out", v, source.sends.Load())
	}
	if ms, err := s.list(t.Context()); err != nil || len(ms) != 2 {
		t.Fatal("a failed fork was registered", ms, err)
	}
	if len(s.forks) != 0 {
		t.Fatal("a failed fork is still in the way", s.forks)
	}
}

func TestAStoppedSessionIsForkedFromItsStore(t *testing.T) {
	s := forkRuntime(t)
	child, err := s.ForkSession(t.Context(), forkInput("child"))
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.ForkSession(t.Context(), forkInput("child"))
	if err != nil || again.Id != child.Id || child.State != "stopped" {
		t.Fatal(child, again, err)
	}
	// The lease went back with the fork.
	lock, err := core.Lock(filepath.Join(core.Dir(s.root, forkSessions[0]), "supervisor.lock"))
	if err != nil {
		t.Fatal(err)
	}
	lock.Close()
}

// An import makes its child in the profile its client id names, as a fork does.
func TestAnImportWaitsForAForkWithItsClientID(t *testing.T) {
	t.Setenv("CXZ_PROJECT_ID", "")
	s := forkRuntime(t)
	s.mu.Lock()
	release := s.claimFork(forkSource(forkSessions[0]), forkClient("child"))
	s.mu.Unlock()
	target := sessionarchive.Target{ProjectID: "project", ClientID: "child", Account: "work",
		AuthBackend: accounts.ProjectLocalOAuth, AuthBinding: accounts.BindingID("project", "work", accounts.ProjectLocalOAuth)}
	frames := archivedFrames(t, "claude")
	imported := async(func() (*api.Session, error) { return s.ImportSession(t.Context(), target, framesOf(frames...)) })
	held(t, "the import", imported)
	release()
	if v := soon(t, "the import", imported); v.err != nil || v.v.CreateId != "child" {
		t.Fatal(v)
	}
}
