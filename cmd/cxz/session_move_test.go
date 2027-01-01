//go:build !windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/server"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli/xlitest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// moving is two installations and a client of both, which is on neither.
type moving struct {
	office, home installation
	client       string
}

func startMoving(t *testing.T, events []core.Event) moving {
	t.Helper()
	t.Setenv("CXZ_ENDPOINT", "")
	m := moving{
		office: startInstallation(t, func(state, work string) { recordedSession(t, state, work, events) }),
		home:   startInstallation(t, nil), client: t.TempDir(),
	}
	addProject(t, m.home)
	if err := m.home.client.EnsureAccount(t.Context(), "work", "claude", accounts.ProjectLocalOAuth); err != nil {
		t.Fatal(err)
	}
	m.connect(t, "unix://"+filepath.Join(m.home.state, "run", "daemon.sock"))
	return m
}

func (m moving) connect(t *testing.T, home string) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"connections": map[string]any{
		"office": map[string]string{"target": "unix://" + filepath.Join(m.office.state, "run", "daemon.sock")},
		"home":   map[string]string{"target": home},
	}})
	if err := os.WriteFile(filepath.Join(m.client, "settings.jsonc"), body, 0600); err != nil {
		t.Fatal(err)
	}
}

func (m moving) run(t *testing.T, args ...string) xlitest.Result {
	t.Helper()
	return xlitest.Run(t, newRoot(m.client), append([]string{"session", "move"}, args...)...)
}

func (m moving) must(t *testing.T, args ...string) (id string) {
	t.Helper()
	got := m.run(t, append([]string{"--format", "json"}, args...)...)
	if got.Err != nil {
		t.Fatal(got.Err, got.Stderr)
	}
	var v struct{ Session string }
	if err := json.Unmarshal([]byte(got.Stdout), &v); err != nil || v.Session == "" {
		t.Fatal(got.Stdout, err)
	}
	return v.Session
}

func (in installation) session(t *testing.T, id string) *resource.Session {
	t.Helper()
	v, err := in.client.Session(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// startable is whether a session may be started, as far as a move decides.
func (m moving) startable(t *testing.T, in installation, id string) bool {
	t.Helper()
	v := in.session(t, id)
	_, err := in.client.Resume(t.Context(), &api.Control{SessionId: id, RunId: v.GetStatus().GetRunId(), ClientId: core.ID()})
	if err == nil {
		t.Fatal("there is no agent here to start")
	}
	return !strings.Contains(err.Error(), "moved to") && !strings.Contains(err.Error(), "not finished moving")
}

func TestSessionMove(t *testing.T) {
	m := startMoving(t, conversationOf("stopped"))
	got := m.run(t, "office::"+movedID, "home")
	if got.Err != nil {
		t.Fatal(got.Err, got.Stderr)
	}
	there := m.office.session(t, movedID).GetMove()
	arrived := m.home.session(t, there.GetSession())
	if there.GetState() != "moved" || arrived.GetMove().GetState() != "arrived" || arrived.GetMove().GetSession() != movedID ||
		arrived.GetMove().GetLabel() != "office::"+movedID || !bytes.Equal(there.GetDigest(), arrived.GetMove().GetDigest()) {
		t.Fatal(there, arrived.GetMove())
	}
	name := "home::" + arrived.GetAlias()
	for _, want := range []string{"cannot be started there", "cxz session resume " + name, "login did not move"} {
		if !strings.Contains(got.Stderr, want) {
			t.Error("not said:", want, "in", got.Stderr)
		}
	}
	if !strings.Contains(got.Stdout, "Moved session office::"+movedID+" to "+name) {
		t.Fatal(got.Stdout)
	}
	id := arrived.GetRuntimeId()
	if a, b := storedEvents(t, m.office.state, movedID), storedEvents(t, m.home.state, id); len(b) <= len(a) || a[100].Seq != b[100].Seq || a[100].TimeMS != b[100].TimeMS {
		t.Fatal("the conversation is not the same", len(a), len(b))
	}
	if _, err := accounts.Credential(accounts.SessionRoot(m.home.state, arrived.GetClientId()), "work", "claude"); err == nil {
		t.Fatal("a login arrived")
	}
	if _, err := accounts.Credential(accounts.SessionRoot(m.office.state, "source-create"), "work", "claude"); err != nil {
		t.Fatal("the record lost its login", err)
	}
	if m.startable(t, m.office, movedID) || !m.startable(t, m.home, id) {
		t.Fatal("not exactly the session at the destination is the session")
	}
	for what, err := range map[string]error{
		"send": func() error {
			_, err := m.office.client.Send(t.Context(), &api.Input{SessionId: movedID, RunId: "run", ClientId: "x", Text: "x"})
			return err
		}(),
		"permission": func() error {
			_, err := m.office.client.Permission(t.Context(), &api.PermissionInput{SessionId: movedID, RunId: "run", ClientId: "x", Mode: "manual"})
			return err
		}(),
	} {
		if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "moved to "+name) {
			t.Error(what, err)
		}
	}
	for _, c := range []struct {
		in    installation
		id    string
		state string
	}{{m.office, movedID, "moved"}, {m.home, id, "stopped"}} {
		if got := xlitest.Run(t, newRoot(c.in.state), "session", "ls", "--status", c.state); got.Err != nil || !strings.Contains(got.Stdout, c.id) {
			t.Error(c.state, got.Err, got.Stdout)
		}
	}

	// Again, it is where it is; and somewhere else it cannot be moved to.
	before := leftovers(t, m.home)
	if again := m.must(t, "office::"+movedID, "home::dest"); again != id || len(leftovers(t, m.home)) != len(before) {
		t.Fatal("moved twice", again, id)
	}
	if got := m.run(t, "office::"+movedID, "office"); got.Err == nil || !strings.Contains(got.Err.Error(), "already moved to "+name) {
		t.Fatal(got.Err)
	}
	// It can be moved back, which makes it a session of the first place again.
	if _, err := m.office.client.AddProject(t.Context(), m.office.work, "Back", "back", ""); err != nil {
		t.Fatal(err)
	}
	back := m.must(t, name, "office::back")
	if back == movedID || m.startable(t, m.home, id) || !m.startable(t, m.office, back) || m.startable(t, m.office, movedID) {
		t.Fatal("moving back left the wrong one usable")
	}

	// The record is erased by the same command, with the login.
	if got := m.run(t, "--erase-source", "office::"+movedID, "home"); got.Err != nil || !strings.Contains(got.Stderr, "erased where it was") {
		t.Fatal(got.Err, got.Stderr)
	}
	if _, err := m.office.client.Session(t.Context(), movedID); status.Code(err) != codes.NotFound {
		t.Fatal(err)
	}
	if _, err := os.Stat(accounts.SessionRoot(m.office.state, "source-create")); !os.IsNotExist(err) {
		t.Fatal("the profile was kept", err)
	}
}

// rawFrame carries a message as it is on the wire.
type rawFrame struct{ data []byte }
type rawFrames struct{}

func (rawFrames) Name() string                  { return "proto" }
func (rawFrames) Marshal(v any) ([]byte, error) { return v.(*rawFrame).data, nil }
func (rawFrames) Unmarshal(b []byte, v any) error {
	v.(*rawFrame).data = bytes.Clone(b)
	return nil
}

// faults is what goes wrong on a link, each by the method it happens to.
type faults struct {
	// refuse drops a call before it is delivered, and lose the answer of one
	// that was.
	refuse, lose func(method string, request []byte) bool
	// answer sees each message on its way back.
	answer func(method string, n int, b []byte) ([]byte, error)
}

var errCable = status.Error(codes.Unavailable, "the cable was pulled")

// link is a socket that leads to an installation, for as long as it does.
func (in installation) link(t *testing.T, f *faults) string {
	t.Helper()
	conn, err := server.Dial(in.state)
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer(grpc.ForceServerCodec(rawFrames{}), grpc.UnknownServiceHandler(func(_ any, s grpc.ServerStream) error {
		method, _ := grpc.MethodFromServerStream(s)
		ctx, cancel := context.WithCancel(s.Context())
		defer cancel()
		out, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true, ClientStreams: true}, method, grpc.ForceCodec(rawFrames{}))
		if err != nil {
			return err
		}
		var request []byte
		streams := method == resource.SessionService_Import_FullMethodName
		if !streams {
			var b rawFrame
			if err := s.RecvMsg(&b); err != nil {
				return err
			}
			request = b.data
		}
		if f.refuse != nil && f.refuse(method, request) {
			return errCable
		}
		if !streams {
			if err := out.SendMsg(&rawFrame{request}); err != nil {
				return err
			}
			out.CloseSend()
		} else {
			go func() {
				for {
					var b rawFrame
					if err := s.RecvMsg(&b); err == io.EOF {
						out.CloseSend()
						return
					} else if err != nil {
						cancel()
						return
					}
					if out.SendMsg(&b) != nil {
						return
					}
				}
			}()
		}
		for n := 0; ; n++ {
			var b rawFrame
			if err := out.RecvMsg(&b); err == io.EOF {
				return nil
			} else if err != nil {
				return err
			}
			if f.lose != nil && f.lose(method, request) {
				return errCable
			}
			if f.answer != nil {
				if b.data, err = f.answer(method, n, b.data); err != nil {
					return err
				}
			}
			if err := s.SendMsg(&b); err != nil {
				return err
			}
		}
	}))
	dir, err := os.MkdirTemp("", "cxz-ln-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "s")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	go g.Serve(l)
	t.Cleanup(func() { g.Stop(); conn.Close() })
	return "unix://" + socket
}

// step is whether a call is this step of a move, not the question of whether
// moving is known.
func step(which string) func(string, []byte) bool {
	return func(method string, request []byte) bool {
		r := &resource.SessionMoveRequest{}
		return method == resource.SessionService_Move_FullMethodName && proto.Unmarshal(request, r) == nil &&
			((which == "moved" && r.HasMoved()) || (which == "arrived" && r.HasArrived()))
	}
}

func isImport(method string, _ []byte) bool {
	return method == resource.SessionService_Import_FullMethodName
}

// Where the source is lost for good, what arrived is still a session.
func TestSessionMoveFinishedWithoutItsSource(t *testing.T) {
	m := startMoving(t, conversationOf("stopped"))
	f := &faults{lose: step("moved")}
	m.connect(t, "unix://"+filepath.Join(m.home.state, "run", "daemon.sock"))
	raw, err := os.ReadFile(filepath.Join(m.client, "settings.jsonc"))
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.Replace(raw, []byte("unix://"+filepath.Join(m.office.state, "run", "daemon.sock")), []byte(m.office.link(t, f)), 1)
	if err = os.WriteFile(filepath.Join(m.client, "settings.jsonc"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	if got := m.run(t, "--finish", "office::"+movedID); got.Err == nil || !strings.Contains(got.Err.Error(), "is not one that is arriving") {
		t.Fatal(got.Err)
	}
	if got := m.run(t, "office::"+movedID, "home"); got.Err == nil {
		t.Fatal("it was not cut off")
	}
	list, err := m.home.client.List(t.Context(), &api.Empty{})
	if err != nil || len(list.Sessions) != 1 || m.startable(t, m.home, list.Sessions[0].Id) {
		t.Fatal(list, err)
	}
	if got := m.run(t, "--finish", "home::"+list.Sessions[0].Alias); got.Err != nil || !m.startable(t, m.home, list.Sessions[0].Id) {
		t.Fatal(got.Err)
	}
}

// Wherever it is cut off, at most one session can be started, and the same
// command run again leaves exactly the one at the destination.
func TestSessionMoveInterrupted(t *testing.T) {
	export := func(change func(*resource.Archive) bool) func(string, int, []byte) ([]byte, error) {
		return func(method string, _ int, b []byte) ([]byte, error) {
			frame := &resource.Archive{}
			if method != resource.SessionService_Export_FullMethodName {
				return b, nil
			}
			if err := proto.Unmarshal(b, frame); err != nil {
				return nil, err
			}
			if !change(frame) {
				return nil, errCable
			}
			return proto.Marshal(frame)
		}
	}
	for name, tc := range map[string]struct {
		office, home faults
		says         string
		// which end's session can be started after the failure
		atOffice, atHome bool
		held             bool
	}{
		"while it is read": {office: faults{answer: export(func(f *resource.Archive) bool { return !f.HasFile() })}, says: "cable", atOffice: true},
		"damaged on the way": {office: faults{answer: export(func(f *resource.Archive) bool {
			if e := f.GetEvents().GetEvents(); len(e) > 3 {
				e[3] = bytes.Replace(e[3], []byte("remembered"), []byte("misplaced."), 1)
			}
			return true
		})}, says: "do not match its digest", atOffice: true},
		"before it is sent":                {home: faults{refuse: isImport}, says: "cable", atOffice: true},
		"after it was taken":               {home: faults{lose: isImport}, says: "cable", atOffice: true, held: true},
		"before its source is marked":      {office: faults{refuse: step("moved")}, says: "run the same command again", atOffice: true, held: true},
		"after its source was marked":      {office: faults{lose: step("moved")}, says: "run the same command again", held: true},
		"before the destination lets go":   {home: faults{refuse: step("arrived")}, says: "run the same command again", held: true},
		"after the destination has let go": {home: faults{lose: step("arrived")}, says: "run the same command again", atHome: true, held: true},
	} {
		t.Run(name, func(t *testing.T) {
			m := startMoving(t, conversationOf("stopped"))
			body, _ := json.Marshal(map[string]any{"connections": map[string]any{
				"office": map[string]string{"target": m.office.link(t, &tc.office)}, "home": map[string]string{"target": m.home.link(t, &tc.home)},
			}})
			if err := os.WriteFile(filepath.Join(m.client, "settings.jsonc"), body, 0600); err != nil {
				t.Fatal(err)
			}
			got := m.run(t, "office::"+movedID, "home")
			if got.Err == nil || !strings.Contains(got.Err.Error(), tc.says) {
				t.Fatal(got.Err)
			}
			if m.startable(t, m.office, movedID) != tc.atOffice {
				t.Fatal("the source can be started:", !tc.atOffice)
			}
			list, err := m.home.client.List(t.Context(), &api.Empty{})
			if err != nil || (len(list.Sessions) == 1) != tc.held {
				t.Fatal(list, err)
			}
			for _, s := range list.Sessions {
				if m.startable(t, m.home, s.Id) != tc.atHome {
					t.Fatal("the copy can be started:", !tc.atHome)
				}
			}
			tc.office, tc.home = faults{}, faults{}
			id := m.must(t, "office::"+movedID, "home")
			if list, err = m.home.client.List(t.Context(), &api.Empty{}); err != nil || len(list.Sessions) != 1 || list.Sessions[0].Id != id {
				t.Fatal("not one session", list, err)
			}
			if m.startable(t, m.office, movedID) || !m.startable(t, m.home, id) {
				t.Fatal("the wrong one can be started")
			}
		})
	}
}

// A source that went on after it was copied is moved as it is by then, and the
// copy nobody could start is replaced.
func TestSessionMoveOfASessionThatWentOn(t *testing.T) {
	m := startMoving(t, conversationOf("stopped"))
	f := &faults{refuse: step("moved")}
	body, _ := json.Marshal(map[string]any{"connections": map[string]any{
		"office": map[string]string{"target": m.office.link(t, f)}, "home": map[string]string{"target": "unix://" + filepath.Join(m.home.state, "run", "daemon.sock")},
	}})
	if err := os.WriteFile(filepath.Join(m.client, "settings.jsonc"), body, 0600); err != nil {
		t.Fatal(err)
	}
	if got := m.run(t, "office::"+movedID, "home"); got.Err == nil {
		t.Fatal("it was not cut off")
	}
	list, err := m.home.client.List(t.Context(), &api.Empty{})
	if err != nil || len(list.Sessions) != 1 {
		t.Fatal(list, err)
	}
	stale := m.home.session(t, list.Sessions[0].Id)

	events := storedEvents(t, m.office.state, movedID)
	last := events[len(events)-1].Seq
	store, err := sessionstore.Open(t.Context(), sessionstore.Path(core.Dir(m.office.state, movedID)), movedID, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.BulkFill(t.Context(), []core.Event{
		{SessionID: movedID, RunID: "run", Seq: last + 1, TimeMS: 9000, Kind: "assistant", Text: "and then"},
		{SessionID: movedID, RunID: "run", Seq: last + 2, TimeMS: 9001, Kind: "state", Text: "stopped"},
	}, last); err != nil {
		t.Fatal(err)
	}
	store.Close()

	// What was copied before is not what is there now, whoever says it moved.
	id, label := stale.GetRuntimeId(), "home::x"
	if _, err = m.office.client.MoveSession(t.Context(), resource.SessionMoveRequest_builder{Ref: resource.SessionRef_builder{RuntimeId: ptr(movedID)}.Build(), Digest: stale.GetMove().GetDigest(), Moved: resource.SessionMovedTo_builder{Session: &id, Label: &label}.Build()}.Build()); status.Code(err) != codes.Aborted {
		t.Fatal(err)
	}
	f.refuse = nil
	moved := m.must(t, "office::"+movedID, "home")
	if list, err = m.home.client.List(t.Context(), &api.Empty{}); err != nil || len(list.Sessions) != 1 || moved == id || list.Sessions[0].Id != moved {
		t.Fatal(list, err)
	}
	found := false
	for _, e := range storedEvents(t, m.home.state, moved) {
		found = found || e.Text == "and then"
	}
	if !found {
		t.Fatal("what was said since was left behind")
	}
}

func TestSessionMoveRefusals(t *testing.T) {
	m := startMoving(t, conversationOf("stopped"))
	refused := func(says string, args ...string) {
		t.Helper()
		got := m.run(t, args...)
		if got.Err == nil || !strings.Contains(got.Err.Error(), says) {
			t.Errorf("%v: %v", args, got.Err)
		}
		if left := leftovers(t, m.home); len(left) != 0 {
			t.Fatal(args, "left", left)
		}
		if m.office.session(t, movedID).HasMove() {
			t.Fatal(args, "marked the source")
		}
	}
	source := "office::" + movedID
	refused("unknown connection", source, "nowhere")
	refused("configured connection", source, "hub://cxz.example/box")
	refused("no project \"attic\"", source, "home::attic")
	refused("already in that project", source, "office::"+m.office.session(t, movedID).GetProject().GetAlias())

	// Whose account it is, is not guessed from an alias.
	pin := func(in installation, identity string) {
		t.Helper()
		a, err := in.client.Account(t.Context(), "work")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = in.client.Accounts.Patch(t.Context(), resource.AccountPatchRequest_builder{Ref: resource.AccountRef_builder{Id: a.GetId()}.Build(), LoginIdentity: &identity, DateUpdated: a.GetDateUpdated()}.Build()); err != nil {
			t.Fatal(err)
		}
	}
	pin(m.office, "one")
	pin(m.home, "two")
	refused("different provider account", source, "home")
	if err := m.home.client.EnsureAccount(t.Context(), "gpt", "codex"); err != nil {
		t.Fatal(err)
	}
	refused("is for codex", "--account", "gpt", source, "home")
	refused("account nobody at home", "--account", "nobody", source, "home")

	// Two projects, and it is not said which.
	second := filepath.Join(filepath.Dir(m.home.work), "second")
	if err := os.Mkdir(second, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := m.home.client.AddProject(t.Context(), second, "", "second", ""); err != nil {
		t.Fatal(err)
	}
	refused("home::dest, home::second", "--account", "work", source, "home")
	m.must(t, "--account", "work", source, "home::second")
}

// unchanged answers a check that neither end has other sessions, or other marks
// on them, than now.
func (m moving) unchanged(t *testing.T) func() {
	t.Helper()
	look := func() (all []*resource.Session, files []string) {
		for _, in := range []installation{m.office, m.home} {
			files = append(files, leftovers(t, in)...)
			list, err := in.client.List(t.Context(), &api.Empty{})
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range list.Sessions {
				all = append(all, in.session(t, s.Id))
			}
		}
		return all, files
	}
	sessions, files := look()
	return func() {
		t.Helper()
		now, left := look()
		if !slices.EqualFunc(sessions, now, func(a, b *resource.Session) bool { return proto.Equal(a, b) }) || !slices.Equal(files, left) {
			t.Fatal("something changed:", sessions, files, "is now", now, left)
		}
	}
}

// calls keeps what a link was asked that could change something.
type calls struct {
	mu   sync.Mutex
	made []string
}

func (c *calls) see(method string, request []byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	name := method[strings.LastIndex(method, "/")+1:]
	if name != "Get" && name != "List" && (name != "Move" || step("moved")(method, request) || step("arrived")(method, request)) {
		c.made = append(c.made, method)
	}
	return false
}

func TestSessionMoveDryRun(t *testing.T) {
	m := startMoving(t, conversationOf("stopped"))
	c := &calls{}
	f := &faults{refuse: c.see}
	body, _ := json.Marshal(map[string]any{"connections": map[string]any{
		"office": map[string]string{"target": m.office.link(t, f)}, "home": map[string]string{"target": m.home.link(t, f)},
	}})
	if err := os.WriteFile(filepath.Join(m.client, "settings.jsonc"), body, 0600); err != nil {
		t.Fatal(err)
	}
	source := "office::" + movedID
	same := m.unchanged(t)
	for range 2 {
		got := m.run(t, "--dry-run", "--account", "work", source, "home")
		if got.Err != nil {
			t.Fatal(got.Err, got.Stderr)
		}
		for _, want := range []string{"nothing was sent or changed", source, "stopped", "Agent: claude", "To: home::dest", "work (named with --account)", "Moved: " + moveCarries, "Not moved: " + moveLeaves, "Not checked until the transfer: "} {
			if !strings.Contains(got.Stdout, want) {
				t.Error("not said:", want, "in", got.Stdout)
			}
		}
		same()
	}
	got := m.run(t, "--format", "json", "--dry-run", "--account", "work", source, "home")
	var v struct {
		DryRun      bool `json:"dry_run"`
		Step        string
		Destination struct{ Project string }
	}
	if err := json.Unmarshal([]byte(got.Stdout), &v); got.Err != nil || err != nil || !v.DryRun || v.Step != "move" || v.Destination.Project != "dest" {
		t.Fatal(got.Err, err, got.Stdout)
	}

	// Refused as the move is.
	for _, args := range [][]string{{source, "home::attic"}, {"--account", "nobody", source, "home"}, {source, "nowhere"}} {
		real, dry := m.run(t, args...), m.run(t, append([]string{"--dry-run"}, args...)...)
		if real.Err == nil || dry.Err == nil || real.Err.Error() != dry.Err.Error() || dry.Stdout != "" {
			t.Error(args, real.Err, dry.Err, dry.Stdout)
		}
	}
	for _, args := range [][]string{{"--finish", source}, {"--erase-source", source, "home"}} {
		if got := m.run(t, append([]string{"--dry-run"}, args...)...); got.Err == nil || !strings.Contains(got.Err.Error(), "--dry-run cannot be used with") {
			t.Error(args, got.Err)
		}
	}
	same()
	if len(c.made) != 0 {
		t.Fatal("asked for", c.made)
	}

	// Cut off after the source was marked, only the release is left.
	f.refuse = step("arrived")
	if got := m.run(t, source, "home"); got.Err == nil {
		t.Fatal("it was not cut off")
	}
	f.refuse = c.see
	same = m.unchanged(t)
	if got := m.run(t, "--dry-run", source, "home"); got.Err != nil || !strings.Contains(got.Stdout, "would let it be started") {
		t.Fatal(got.Err, got.Stdout)
	}
	same()
	if len(c.made) != 0 {
		t.Fatal("asked for", c.made)
	}
	id := m.must(t, source, "home")
	if m.startable(t, m.office, movedID) || !m.startable(t, m.home, id) {
		t.Fatal("the wrong one can be started")
	}
	same = m.unchanged(t)
	if got := m.run(t, "--dry-run", source, "home"); got.Err != nil || !strings.Contains(got.Stdout, "Nothing is left to do") {
		t.Fatal(got.Err, got.Stdout)
	}
	same()
}

// movingNode says it runs, which nothing here can.
type movingNode struct {
	resource.UnimplementedSessionServiceServer
	state string
	// stops is after how many looks it is stopped, if at all.
	stops int
	knows bool
	asked []string
}

func (n *movingNode) Get(context.Context, *resource.SessionGetRequest) (*resource.Session, error) {
	if n.stops--; n.stops == 0 {
		n.state = "stopped"
	}
	return resource.Session_builder{RuntimeId: movedID, Alias: "lamp", Agent: "claude", Status: resource.SessionStatus_builder{State: n.state, RunId: "run"}.Build()}.Build(), nil
}
func (n *movingNode) Move(_ context.Context, r *resource.SessionMoveRequest) (*resource.Session, error) {
	if !n.knows {
		return n.UnimplementedSessionServiceServer.Move(nil, nil)
	}
	if r.HasStep() {
		n.asked = append(n.asked, "move")
	}
	return nil, status.Error(codes.InvalidArgument, "step required")
}
func (n *movingNode) Export(*resource.SessionRef, grpc.ServerStreamingServer[resource.Archive]) error {
	n.asked = append(n.asked, "export")
	return status.Error(codes.Internal, "asked")
}

func TestSessionMoveOfARunningSession(t *testing.T) {
	home := startInstallation(t, nil)
	t.Setenv("CXZ_ENDPOINT", "")
	wait, poll := stopWait, stopPoll
	stopWait, stopPoll = 200*time.Millisecond, time.Millisecond
	t.Cleanup(func() { stopWait, stopPoll = wait, poll })
	for _, tc := range []struct {
		state, says string
		knows       bool
		stops       int
	}{
		{"idle", "cxz session stop office::lamp", true, 0},
		{"working", "cxz session stop office::lamp", true, 0},
		{"waiting_input", "cxz session stop office::lamp", true, 0},
		{"stopping", "is stopping", true, 0},
		// A stop answers before the session has stopped: it goes on to the next step.
		{"stopping", "home has no project", true, 3},
		{"created", "has not started", true, 0},
		{"stopped", "cannot move sessions; update it", false, 0},
	} {
		n := &movingNode{state: tc.state, knows: tc.knows, stops: tc.stops}
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		g := grpc.NewServer()
		resource.RegisterSessionServiceServer(g, n)
		go g.Serve(l)
		client := t.TempDir()
		os.WriteFile(filepath.Join(client, "token"), []byte(strings.Repeat("t", 32)), 0600)
		body, _ := json.Marshal(map[string]any{"connections": map[string]any{
			"office": map[string]string{"target": "tcp://" + l.Addr().String(), "token_file": "token"},
			"home":   map[string]string{"target": "unix://" + filepath.Join(home.state, "run", "daemon.sock")},
		}})
		os.WriteFile(filepath.Join(client, "settings.jsonc"), body, 0600)
		got := xlitest.Run(t, newRoot(client), "session", "move", "office::lamp", "home")
		if got.Err == nil || !strings.Contains(got.Err.Error(), tc.says) || len(n.asked) != 0 {
			t.Errorf("%s: %v %v", tc.state, got.Err, n.asked)
		}
		if tc.stops == 0 {
			dry := xlitest.Run(t, newRoot(client), "session", "move", "--dry-run", "office::lamp", "home")
			says := tc.says
			if tc.state == "stopping" {
				says = "home has no project" // Not waited for, and no reason to refuse.
			}
			if dry.Err == nil || !strings.Contains(dry.Err.Error(), says) || len(n.asked) != 0 {
				t.Errorf("dry run, %s: %v %v", tc.state, dry.Err, n.asked)
			}
		}
		g.Stop()
	}
}

// What an installation is sent may be written by anybody.
func TestSessionImportOfAnUntrustedArchive(t *testing.T) {
	m := startMoving(t, conversationOf("stopped"))
	project, err := m.home.client.ResolveProject(t.Context(), "dest")
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		change func([]*resource.Archive)
		says   string
	}{
		"of a newer version":           {func(f []*resource.Archive) { f[0].GetHeader().SetVersion(sessionarchive.Version + 1) }, "cannot be read by this build"},
		"too large":                    {func(f []*resource.Archive) { f[0].GetHeader().SetBytes(sessionarchive.MaxFileBytes + 1) }, "larger than an import takes"},
		"with a flag for the provider": {func(f []*resource.Archive) { f[0].GetHeader().SetVendorId("--mcp-config=/x") }, "can be resumed"},
		"with a file of the provider's own": {func(f []*resource.Archive) {
			for _, v := range f {
				if v.HasFile() {
					v.GetFile().SetPath("workspace/.credentials.json")
				}
			}
		}, "not of this conversation"},
	} {
		t.Run(name, func(t *testing.T) {
			var frames []*resource.Archive
			if err := m.office.client.ExportSession(t.Context(), movedID, func(f *resource.Archive) error {
				frames = append(frames, f)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			client := "untrusted"
			tc.change(frames)
			frames = append([]*resource.Archive{resource.Archive_builder{Target: resource.ArchiveTarget_builder{
				Project: projectid.Ref(project.Id), Account: resource.AccountRef_builder{Alias: ptr("work")}.Build(), ClientId: &client,
				Arriving: &resource.ArchiveArrival{},
			}.Build()}.Build()}, frames...)
			next := sessionarchive.Sealed(func() (*resource.Archive, error) {
				if len(frames) == 0 {
					return nil, io.EOF
				}
				frame := frames[0]
				frames = frames[1:]
				return frame, nil
			})
			// The target is the client's own and is no part of the digest.
			sealed := false
			_, err := m.home.client.ImportSession(t.Context(), func() (*resource.Archive, error) {
				if !sealed {
					sealed = true
					target := frames[0]
					frames = frames[1:]
					return target, nil
				}
				return next()
			})
			if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), tc.says) {
				t.Fatal(err)
			}
			if left := leftovers(t, m.home); len(left) != 0 {
				t.Fatal(left)
			}
		})
	}
}

// The destination is a node behind a hub, reached with an access token, and the
// conversation is more than a gateway otherwise takes in one request.
func TestSessionMoveThroughAHub(t *testing.T) {
	events := conversationOf("stopped")
	for i := range events[10:40] {
		events[10+i].Text = strings.Repeat("x", 512<<10)
	}
	m := startMoving(t, events)
	f := newRosterJoinFixture(t)
	f.attachManager(t, m.home.state)
	_, token := f.accessToken(t)
	if login := (&xlitest.Harness{Cmd: newRoot(m.client), Stdin: token + "\n"}).Run(t, "auth", "login", "--with-token", f.origin); login.Err != nil {
		t.Fatal(login.Err)
	}
	waitAttached(t, m.client)
	m.connect(t, "hub://"+strings.TrimPrefix(f.origin, "http://")+"/box")

	// Refused before all of it was sent, in the node's words.
	if _, err := m.home.client.AddProject(t.Context(), m.client, "", "other", ""); err != nil {
		t.Fatal(err)
	}
	if got := m.run(t, "office::"+movedID, "home"); got.Err == nil || !strings.Contains(got.Err.Error(), "home::dest, home::other") {
		t.Fatal(got.Err)
	}
	same := m.unchanged(t)
	if got := m.run(t, "--dry-run", "office::"+movedID, "home::dest"); got.Err != nil || !strings.Contains(got.Stdout, "To: home::dest") {
		t.Fatal(got.Err, got.Stdout)
	}
	same()
	id := m.must(t, "office::"+movedID, "home::dest")
	if a, b := storedEvents(t, m.office.state, movedID), storedEvents(t, m.home.state, id); len(b) <= len(a) || b[20].Text != a[20].Text {
		t.Fatal("the conversation did not arrive", len(a), len(b))
	}
	if m.startable(t, m.office, movedID) || !m.startable(t, m.home, id) {
		t.Fatal("the wrong one can be started")
	}
	// And back out of it.
	if _, err := m.office.client.AddProject(t.Context(), m.office.work, "", "back", ""); err != nil {
		t.Fatal(err)
	}
	back := m.must(t, "home::"+id, "office::back")
	if !m.startable(t, m.office, back) || m.startable(t, m.home, id) {
		t.Fatal("the wrong one can be started")
	}
}
