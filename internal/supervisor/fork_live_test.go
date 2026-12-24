package supervisor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionfork"
	"github.com/lesomnus/cxz/internal/sessionstore"
)

const (
	forkParent = "aaaaaaaaaaaaaaaaaaaaaaaa"
	forkChild  = "bbbbbbbbbbbbbbbbbbbbbbbb"
)

// heldHistory is a copy that has begun -- it has already left something in the
// child's profile -- and goes no further until it is let go.
type heldHistory struct {
	inner   sessionfork.HistorySource
	started chan struct{}
	finish  chan error
}

func (h *heldHistory) Write(ctx context.Context, folder, vendor string) (string, error) {
	if err := os.MkdirAll(folder, 0700); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(folder, "half"), []byte("half"), 0600); err != nil {
		return "", err
	}
	close(h.started)
	select {
	case err := <-h.finish:
		if err != nil {
			return "", err
		}
	case <-ctx.Done():
		return "", ctx.Err()
	}
	return h.inner.Write(ctx, folder, vendor)
}

type liveFork struct {
	*Supervisor
	root, transcript string
	held             *heldHistory
	input            *sink
}

// A settled session with a provider transcript, answering on its own socket.
func forkSupervisor(t *testing.T) *liveFork {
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
	session := core.Session{ID: forkParent, CreateID: "parent", Kind: "claude", Account: "work", ProjectID: "project",
		AuthBackend: accounts.ProjectLocalOAuth, AuthBinding: accounts.BindingID("project", "work", accounts.ProjectLocalOAuth)}
	profile := accounts.SessionRoot(root, session.CreateID)
	if err = accounts.Install(profile, session.Account, session.Kind, []byte(`{"claudeAiOauth":{"accessToken":"synthetic"}}`)); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(accounts.Config(profile, session.Account), "projects", "workspace", "thread.jsonl")
	if err = os.MkdirAll(filepath.Dir(transcript), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(transcript, []byte("before\n"), 0600); err != nil {
		t.Fatal(err)
	}
	dir := core.Dir(root, session.ID)
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	l, err := sessionstore.OpenLog(t.Context(), dir, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	if _, err = l.AppendBatch([]core.Event{
		{SessionID: session.ID, Kind: "vendor", Text: "thread", RunID: "run"},
		{SessionID: session.ID, Kind: "input", Text: "before", RunID: "run"},
		{SessionID: session.ID, Kind: "state", Text: "idle", RunID: "run"},
	}); err != nil {
		t.Fatal(err)
	}
	input := &sink{}
	s := &Supervisor{session: session, log: l, store: l.Store(), stdin: input, snap: Replay(l.All()), quotaRoot: root, pending: map[string]core.Event{}, receipts: map[string]record{}}
	f := &liveFork{Supervisor: s, root: root, transcript: transcript, input: input}
	f.hold()
	ln, err := net.Listen("unix", core.Socket(root, session.ID))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(s.serve)}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return f
}

func (f *liveFork) hold() {
	held := &heldHistory{started: make(chan struct{}), finish: make(chan error, 1)}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.held = held
	f.forkHistory = func(inner sessionfork.HistorySource) sessionfork.HistorySource {
		held.inner = inner
		return held
	}
}

type forkAnswer struct {
	child core.Session
	err   error
}

// fork asks for a fork and returns once its copy is under way.
func (f *liveFork) fork(t *testing.T, ctx context.Context) <-chan forkAnswer {
	t.Helper()
	out := make(chan forkAnswer, 1)
	go func() {
		var a forkAnswer
		a.err = f.call(ctx, "fork", sessionfork.Request{ID: forkChild, ClientID: "child", RunID: "run"}, &a.child)
		out <- a
	}()
	select {
	case <-f.held.started:
	case a := <-out:
		t.Fatal("the fork ended before its copy began:", a.err)
	case <-time.After(time.Minute):
		t.Fatal("the copy never began")
	}
	return out
}

// call is Call without its five seconds. A command waiting for a fork is held
// by the runtime server before it gets here, so those are the caller's limit
// and not this wait's, and a slow disk alone can use them up.
func (f *liveFork) call(ctx context.Context, op string, in, out any) error {
	method, body := http.MethodGet, []byte(nil)
	if in != nil {
		method = http.MethodPost
		var err error
		if body, err = json.Marshal(in); err != nil {
			return err
		}
	}
	r, err := http.NewRequestWithContext(ctx, method, "http://unix/"+op, bytes.NewReader(body))
	if err != nil {
		return err
	}
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", core.Socket(f.root, forkParent))
	}}
	defer tr.CloseIdleConnections()
	res, err := (&http.Client{Transport: tr}).Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(res.Body)
		return errors.New(string(b))
	}
	return json.NewDecoder(res.Body).Decode(out)
}

type commandAnswer struct {
	receipt core.Receipt
	err     error
}

func (f *liveFork) command(op string, c core.Command) <-chan commandAnswer {
	out := make(chan commandAnswer, 1)
	c.RunID = "run"
	go func() {
		var a commandAnswer
		a.err = f.call(context.Background(), op, c, &a.receipt)
		out <- a
	}()
	return out
}

func (f *liveFork) status(t *testing.T) core.Snapshot {
	t.Helper()
	type snapshot struct {
		v   core.Snapshot
		err error
	}
	out := make(chan snapshot, 1)
	go func() {
		var s snapshot
		s.err = f.call(t.Context(), "status", nil, &s.v)
		out <- s
	}()
	s := answer(t, "status", out)
	if s.err != nil {
		t.Fatal("status during a fork:", s.err)
	}
	return s.v
}

func answer[T any](t *testing.T, what string, c <-chan T) T {
	t.Helper()
	select {
	case v := <-c:
		return v
	case <-time.After(time.Minute):
		t.Fatal(what, "did not answer")
		panic("unreachable")
	}
}

func waits[T any](t *testing.T, what string, c <-chan T) {
	t.Helper()
	select {
	case v := <-c:
		t.Fatal(what, "did not wait for the fork:", v)
	case <-time.After(150 * time.Millisecond):
	}
}

func (f *liveFork) noChild(t *testing.T) {
	t.Helper()
	for _, path := range []string{core.Dir(f.root, forkChild), accounts.SessionRoot(f.root, "child")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("the fork left something behind:", path, err)
		}
	}
}

// The point of the snapshot: everything up to it, and nothing after, however
// much the agent says and writes while the files are being copied.
func TestAForkHoldsExactlyWhatPrecededItWhileTheSessionGoesOn(t *testing.T) {
	f := forkSupervisor(t)
	through := f.status(t).LastSeq
	forked := f.fork(t, t.Context())

	f.consume([]byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"said during the copy"}]}}`))
	b, err := os.OpenFile(f.transcript, os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = b.WriteString("said during the copy\n"); err != nil {
		t.Fatal(err)
	}
	b.Close()
	if v := f.status(t); v.LastSeq <= through || v.State != "idle" {
		t.Fatal("the session did not go on during the fork", v)
	}

	sent := f.command("send", core.Command{ClientID: "after", Text: "sent during the copy"})
	setting := f.command("permission", core.Command{ClientID: "mode", Text: "ask"})
	waits(t, "a send", sent)
	waits(t, "a permission change", setting)
	if strings.Contains(f.input.String(), "sent during the copy") {
		t.Fatal("the message reached the agent during the fork")
	}
	var update UpdateStatus
	if err = f.call(t.Context(), "update-status", core.Command{RunID: "run"}, &update); err != nil || update.Ready {
		t.Fatal("an update may take a session that is being forked", update, err)
	}

	f.held.finish <- nil
	a := answer(t, "the fork", forked)
	if a.err != nil {
		t.Fatal(a.err)
	}
	if v := answer(t, "the send", sent); v.err != nil || v.receipt.Status != "accepted" {
		t.Fatal("the send did not go through after the fork", v)
	}
	if v := answer(t, "the permission change", setting); v.err != nil || v.receipt.Status != "accepted" {
		t.Fatal("the permission change did not go through after the fork", v)
	}

	if a.child.Fork.ThroughSeq != through {
		t.Fatal("wrong snapshot point", a.child.Fork.ThroughSeq, through)
	}
	store, err := sessionstore.Open(t.Context(), sessionstore.Path(core.Dir(f.root, forkChild)), forkChild, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	events, err := store.Events(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for i, e := range events {
		if strings.Contains(e.Text, "during the copy") || strings.Contains(string(e.Raw), "during the copy") {
			t.Fatal("the child holds what came after its snapshot", e)
		}
		// Contiguous, with the boundary directly after the last inherited one.
		if e.Seq != uint64(i+1) || (e.Kind == core.ForkBoundaryKind) != (e.Seq == through+1) {
			t.Fatal("the child does not hold exactly the snapshot", kinds(events))
		}
	}
	if native, err := os.ReadFile(a.child.Fork.NativePath); err != nil || string(native) != "before\n" {
		t.Fatalf("the child's transcript is not the snapshot's: %q %v", native, err)
	}
}

func TestStoppingTheSessionCancelsItsForkAndLeavesNoChild(t *testing.T) {
	f := forkSupervisor(t)
	forked := f.fork(t, t.Context())
	sent := f.command("send", core.Command{ClientID: "after", Text: "too late"})
	waits(t, "a send", sent)
	if v := answer(t, "the stop", f.command("stop", core.Command{ClientID: "stop"})); v.err != nil || v.receipt.Status != "accepted" {
		t.Fatal("a stop during a fork", v)
	}
	if a := answer(t, "the fork", forked); a.err == nil || !strings.Contains(a.err.Error(), errForkStopped.Error()) {
		t.Fatal("the fork did not say it was stopped:", a.err)
	}
	f.settleFork(t.Context())
	f.noChild(t)
	if v := answer(t, "the send", sent); v.err == nil {
		t.Fatal("a stopped session took a message", v)
	}
	var child core.Session
	if err := f.call(t.Context(), "fork", sessionfork.Request{ID: forkChild, ClientID: "child", RunID: "run"}, &child); err == nil {
		t.Fatal("a session on its way out began another fork")
	}
}

func TestAFailedCopyLeavesNoChildAndLetsInputThrough(t *testing.T) {
	f := forkSupervisor(t)
	forked := f.fork(t, t.Context())
	sent := f.command("send", core.Command{ClientID: "mode", Text: "/model"})
	waits(t, "a settings change", sent)
	f.held.finish <- errors.New("disk is full")
	if a := answer(t, "the fork", forked); a.err == nil || !strings.Contains(a.err.Error(), "disk is full") {
		t.Fatal("the failure did not travel:", a.err)
	}
	f.noChild(t)
	if v := answer(t, "the settings change", sent); v.err != nil {
		t.Fatal("a failed fork kept input out:", v.err)
	}
	// The same request again is a fork like any other.
	f.hold()
	f.held.finish <- nil
	if a := answer(t, "the retry", f.fork(t, t.Context())); a.err != nil || a.child.ID != forkChild {
		t.Fatal("the retry failed", a)
	}
}

func TestAForkNobodyIsWaitingForIsTakenBack(t *testing.T) {
	f := forkSupervisor(t)
	ctx, cancel := context.WithCancel(t.Context())
	forked := f.fork(t, ctx)
	cancel()
	if a := answer(t, "the fork", forked); a.err == nil {
		t.Fatal("a canceled fork succeeded")
	}
	if v := answer(t, "a send", f.command("send", core.Command{ClientID: "after", Text: "hello"})); v.err != nil {
		t.Fatal(v.err)
	}
	f.noChild(t)
}

// Terminating the supervisor waits for the copy to be taken back; the agent
// dying does not end it.
func TestALeavingSupervisorSettlesItsFork(t *testing.T) {
	f := forkSupervisor(t)
	forked := f.fork(t, t.Context())
	ctx, cancel := context.WithCancel(t.Context())
	settled := make(chan struct{})
	go func() { f.settleFork(ctx); close(settled) }()
	waits(t, "the supervisor", settled)
	cancel()
	answer(t, "the supervisor", settled)
	f.noChild(t)
	if a := answer(t, "the fork", forked); a.err == nil {
		t.Fatal("a fork outlived its supervisor")
	}
}
