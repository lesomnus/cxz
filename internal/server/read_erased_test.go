package server

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

// servedSessions is the server as a client reaches it, with its rule about
// errors in between.
func servedSessions(t *testing.T, s *Server) api.SessionsClient {
	t.Helper()
	g := grpc.NewServer(servingOptions(t.Context())...)
	t.Cleanup(g.Stop)
	api.RegisterSessionsServer(g, s)
	listener := bufconn.Listen(1 << 20)
	go g.Serve(listener)
	conn, err := grpc.NewClient("passthrough:///fixture", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return api.NewSessionsClient(conn)
}

func unlist(t *testing.T, s *Server, id string) {
	t.Helper()
	if _, err := s.db.Exec("DELETE FROM sessions WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
}

// unreadable leaves the session a store that is there and cannot be opened.
func unreadable(t *testing.T, s *Server, l *recordingLog, id string) {
	t.Helper()
	l.Close()
	l.Close()
	// A socket cannot be opened as a file, whoever runs the test. It is made
	// under a short path, which is all a socket may have.
	dir, err := os.MkdirTemp("", "cxz")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	listener, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err = os.Rename(filepath.Join(dir, "s"), sessionstore.Path(core.Dir(s.root, id))); err != nil {
		t.Fatal(err)
	}
}

// A reader that looked the session up before an erase goes on to its store
// during or after it, and is told what one that asks later is.
func TestAReaderThatOutlivesItsSessionFindsItGone(t *testing.T) {
	for _, c := range []struct {
		name  string
		erase func(*testing.T, *Server, *recordingLog, string)
	}{
		{"erased", func(t *testing.T, s *Server, _ *recordingLog, id string) {
			if _, err := s.EraseSession(t.Context(), purgeIn(id, false)); err != nil {
				t.Fatal(err)
			}
		}},
		{"files not taken yet", func(t *testing.T, s *Server, _ *recordingLog, id string) { unlist(t, s, id) }},
		{"files half taken", func(t *testing.T, s *Server, l *recordingLog, id string) {
			unlist(t, s, id)
			unreadable(t, s, l, id)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("CXZ_PROJECT_ID", "")
			s, m, l := projectionFixture(t)
			record(t, l, core.Event{SessionID: m.ID, Kind: "state", RunID: "run", Text: "stopped"})
			c.erase(t, s, l, m.ID)
			_, missing := s.manifest(t.Context(), m.ID)
			if status.Code(missing) != codes.NotFound {
				t.Fatal("the session is still listed", missing)
			}
			if _, err := s.snapshot(t.Context(), m); status.Code(err) != codes.NotFound || err.Error() != missing.Error() {
				t.Fatal("a reader of an erased session was answered", err)
			}
			if len(s.projections) != 0 {
				t.Fatal("the reader left a projection of an erased session")
			}
		})
	}
}

func TestAStoreThatCannotBeReadIsNotAMissingSession(t *testing.T) {
	s, m, l := projectionFixture(t)
	unreadable(t, s, l, m.ID)
	// What the log gets does name the file, or the client's check proves nothing.
	if _, err := s.snapshot(t.Context(), m); err == nil || !strings.Contains(err.Error(), s.root) {
		t.Fatal("the fixture's failure does not name the store", err)
	}
	client := servedSessions(t, s)
	_, get := client.Get(t.Context(), &api.SessionRef{Id: m.ID})
	stream, err := client.Watch(t.Context(), &api.WatchRequest{SessionId: m.ID})
	if err != nil {
		t.Fatal(err)
	}
	_, watch := stream.Recv()
	for _, err := range []error{get, watch} {
		got := status.Convert(err)
		if got.Code() != codes.Unknown || !strings.Contains(got.Message(), "unable to open database file") || strings.Contains(got.Message(), filepath.Base(s.root)) || strings.Contains(got.Message(), sessionstore.Name) {
			t.Fatal("a store that cannot be read was answered", err)
		}
	}
}

func TestStreamsEndWhenTheirSessionIsErased(t *testing.T) {
	t.Setenv("CXZ_PROJECT_ID", "")
	s, m, l := projectionFixture(t)
	record(t, l, core.Event{SessionID: m.ID, Kind: "assistant", RunID: "run", Text: "hello"})
	client := servedSessions(t, s)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	events, err := client.Watch(ctx, &api.WatchRequest{SessionId: m.ID})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := client.Rows(ctx, &api.RowsRequest{SessionId: m.ID})
	if err != nil {
		t.Fatal(err)
	}
	// Both are reading before the erase.
	if _, err = events.Recv(); err != nil {
		t.Fatal(err)
	}
	if _, err = rows.Recv(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.EraseSession(t.Context(), purgeIn(m.ID, false)); err != nil {
		t.Fatal(err)
	}
	for name, recv := range map[string]func() error{
		"Watch": func() error { _, err := events.Recv(); return err },
		"Rows":  func() error { _, err := rows.Recv(); return err },
	} {
		for err = nil; err == nil; {
			err = recv()
		}
		if got := status.Convert(err); got.Code() != codes.NotFound || got.Message() != "session not found" {
			t.Fatal(name, "ended with", err)
		}
	}
}

// Watch reads the events over a connection of its own, which the projection's
// lock does not keep an erase away from.
func TestWatchFindsTheSessionGoneWhenItsOwnReadFails(t *testing.T) {
	s, m, l := projectionFixture(t)
	record(t, l, core.Event{SessionID: m.ID, Kind: "state", RunID: "run", Text: "stopped"})
	stream := &watchStream{ctx: t.Context(), sent: func() {
		// The projection has its store open and has reduced this state, so only
		// the read of the events fails.
		unlist(t, s, m.ID)
		if _, err := l.Store().DB().Exec("DROP TABLE events"); err != nil {
			t.Error(err)
		}
	}}
	if err := s.Watch(&api.WatchRequest{SessionId: m.ID}, stream); status.Code(err) != codes.NotFound {
		t.Fatal("the stream ended with", err)
	}
}

type watchStream struct {
	grpc.ServerStream
	ctx  context.Context
	sent func()
}

func (w *watchStream) Context() context.Context { return w.ctx }
func (w *watchStream) Send(*api.Event) error {
	if w.sent != nil {
		w.sent()
		w.sent = nil
	}
	return nil
}
