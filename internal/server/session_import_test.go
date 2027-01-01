package server

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/assets"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/cxz/server/lifecycle"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// archivedFrames is what an installation that shares nothing with the test's
// exports: a recorded, stopped session with a transcript.
func archivedFrames(t *testing.T, agent string, more ...core.Event) []*resource.Archive {
	t.Helper()
	root := t.TempDir()
	if err := core.Prepare(root); err != nil {
		t.Fatal(err)
	}
	folder, name, backend := "projects", "vendor-one.jsonl", accounts.ProjectLocalOAuth
	if agent == "codex" {
		folder, name, backend = "sessions", "rollout-vendor-one.jsonl", accounts.BrokeredAccessToken
	}
	session := core.Session{ID: strings.Repeat("a", 24), CreateID: "source", Kind: agent, Agent: "/elsewhere/" + agent, Account: "work", ProjectID: "elsewhere", Title: "Moved", AuthBackend: backend}
	transcript := filepath.Join(accounts.Config(accounts.SessionRoot(root, session.CreateID), "work"), folder, "w", name)
	for _, dir := range []string{core.Dir(root, session.ID), filepath.Dir(transcript)} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(transcript, []byte("transcript\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := core.WriteJSON(filepath.Join(core.Dir(root, session.ID), "session.json"), session); err != nil {
		t.Fatal(err)
	}
	store, err := sessionstore.Open(t.Context(), sessionstore.Path(core.Dir(root, session.ID)), session.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	events := []core.Event{{Kind: "vendor", Text: "vendor-one"}, {Kind: "input", Text: "hello"}, {Kind: "assistant", Text: "hi"}, {Kind: "state", Text: "stopped"}}
	events = append(events, more...)
	for i := range events {
		events[i].SessionID, events[i].Seq, events[i].RunID = session.ID, uint64(i+1), "run"
	}
	if _, err = store.BulkFill(t.Context(), events, 0); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	alias, pin := "work", "provider-one"
	var frames []*resource.Archive
	source := workspace.ArchiveSource{Root: root, Session: session.ID, Installation: "source-installation"}
	if err = source.Write(t.Context(), resource.ArchiveAccount_builder{Alias: &alias, Name: &alias, Agent: &agent, AuthBackend: &backend, LoginIdentity: &pin}.Build(), func(f *resource.Archive) error {
		frames = append(frames, f)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return frames
}

func placedAt(project string, account *resource.AccountRef, client, alias string) *resource.Archive {
	return resource.Archive_builder{Target: resource.ArchiveTarget_builder{Project: projectid.Ref(project), Account: account, ClientId: &client, Alias: &alias}.Build()}.Build()
}

func aliasRef(alias string) *resource.AccountRef {
	return resource.AccountRef_builder{Alias: &alias}.Build()
}

func framesOf(frames ...*resource.Archive) sessionarchive.Recv {
	return func() (*resource.Archive, error) {
		if len(frames) == 0 {
			return nil, io.EOF
		}
		next := frames[0]
		frames = frames[1:]
		return next, nil
	}
}

func runServer(t *testing.T, root string) *grpc.ClientConn {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, root, "/here/claude", "") }()
	conn, err := Dial(root)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn.Close()
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		q, stop := context.WithTimeout(t.Context(), time.Second)
		_, err = resourceclient.New(conn).List(q, &api.Empty{})
		stop()
		if err == nil {
			return conn
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}

// relayingManager stands where a Manager does, with a real server in the place
// of the project runtime behind it. Docker is what is missing.
type relayingManager struct {
	api.UnimplementedSessionsServer
	assets.Uploader
	project *api.Project
	runtime *resourceclient.Client
	agents  []string
	// lost drops the answer to an import that was carried out.
	lost bool
}

func (*relayingManager) CheckContainer(context.Context, *api.ProjectRequest) error {
	return nil
}

func (m *relayingManager) RegisterProject(context.Context, string, string) (*api.Project, error) {
	return m.project, nil
}
func (m *relayingManager) ResourceSnapshot(context.Context) (*api.ProjectList, *api.SessionList, error) {
	list := &api.SessionList{}
	if m.lost {
		v, err := m.runtime.List(context.Background(), &api.Empty{})
		if err != nil {
			return nil, nil, err
		}
		list = v
	}
	return &api.ProjectList{Projects: []*api.Project{m.project}}, list, nil
}
func (m *relayingManager) SetSessionTitle(context.Context, string, string) (string, error) {
	return "", errors.New("unused")
}
func (m *relayingManager) ImportArchive(ctx context.Context, project, agent string, recv sessionarchive.Recv) (*api.Session, error) {
	m.agents = append(m.agents, agent)
	s, err := m.runtime.ImportSession(ctx, recv)
	if err == nil && m.lost {
		return nil, status.Error(codes.Unavailable, "the runtime went away")
	}
	return s, err
}

func (m *relayingManager) ExportSession(ctx context.Context, session string, _ *resource.ArchiveAccount, send sessionarchive.Sink) error {
	return m.runtime.ExportSession(ctx, session, send)
}

type relayed struct {
	manager       *relayingManager
	client        *resourceclient.Client
	raw           resource.SessionServiceClient
	stack         resource.Server
	project, root string
}

func relayedInstallation(t *testing.T) relayed {
	t.Helper()
	t.Setenv("CXZ_PROJECT_ID", "")
	t.Setenv("CXZ_OWNER", "")
	root, err := os.MkdirTemp("", "cxz-imp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	state, work := filepath.Join(root, "s"), filepath.Join(root, "work")
	if err = os.Mkdir(work, 0700); err != nil {
		t.Fatal(err)
	}
	runtime := resourceclient.New(runServer(t, state))
	p, err := runtime.AddProject(t.Context(), work, "", "inside", "")
	if err != nil {
		t.Fatal(err)
	}
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(root, "manager.db") + "?_pragma=foreign_keys(1)", MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m := &relayingManager{runtime: runtime, project: &api.Project{Id: p.Id, Workspace: "/host/work", Name: "Project"}}
	stack, err := lifecycle.Build(t.Context(), db, m, nil, lifecycle.Options{Manager: true})
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", filepath.Join(root, "m.sock"))
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer()
	resource.RegisterServer(g, stack)
	go g.Serve(listener)
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient("unix://"+filepath.Join(root, "m.sock"), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return relayed{manager: m, stack: stack, client: resourceclient.New(conn), raw: resource.NewSessionServiceClient(conn), project: p.Id, root: state}
}

func sessionsUnder(t *testing.T, root string) []string {
	t.Helper()
	var names []string
	for _, folder := range []string{"sessions", "session-profiles"} {
		entries, err := os.ReadDir(filepath.Join(root, folder))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		for _, e := range entries {
			names = append(names, e.Name())
		}
	}
	return names
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never happened: " + what)
		}
	}
}

func TestImportIsRelayedInTermsTheProjectKnows(t *testing.T) {
	in := relayedInstallation(t)
	frames := archivedFrames(t, "claude")

	// The account does not exist on either side. It comes to, pinned as it was.
	first, err := in.client.ImportSession(t.Context(), framesOf(append([]*resource.Archive{placedAt(in.project, aliasRef("work"), "one", "moved")}, frames...)...))
	if err != nil {
		t.Fatal(err)
	}
	if first.Alias != "moved" || first.Account != "work" || first.Title != "Moved" || first.State != "stopped" {
		t.Fatal(first)
	}
	account, err := in.client.Account(t.Context(), "work")
	if err != nil || account.GetLoginIdentity() != "provider-one" {
		t.Fatal("the account did not arrive pinned", account, err)
	}
	// What it brought was not measured on an account here, pinned alike or not.
	bound := func(id string) *resource.Session {
		v, err := in.client.Session(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if !v.HasDateAccountBound() || !proto.Equal(v.GetDateAccountBound(), v.GetDateCreated()) {
			t.Fatal("the records it came with count for its account here", v.GetDateAccountBound(), v.GetDateCreated())
		}
		return v
	}
	bound(first.Id)
	inside, err := in.manager.runtime.Get(t.Context(), &api.SessionRef{Id: first.Id})
	if err != nil || inside.Alias == "moved" {
		t.Fatal("the project's private replica was given the public alias", inside, err)
	}
	again, err := in.client.ImportSession(t.Context(), framesOf(append([]*resource.Archive{placedAt(in.project, aliasRef("work"), "one", "moved")}, frames...)...))
	if err != nil || again.Id != first.Id {
		t.Fatal("the same request made a second session", again, err)
	}
	var manifest core.Session
	raw, err := os.ReadFile(filepath.Join(core.Dir(in.root, first.Id), "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	if f := manifest.Fork; f == nil || f.Installation != "source-installation" || f.ProjectID != "elsewhere" || manifest.Installation != "" {
		t.Fatal("the session does not say which installation it came from", f, manifest.Installation)
	}
	if manifest.Agent != "/here/claude" {
		t.Fatal("the session kept the source's executable", manifest.Agent)
	}

	// An account of this installation that the project has never run, under a
	// key that is not its alias.
	added, err := in.client.Accounts.Add(t.Context(), resource.AccountAddRequest_builder{Alias: "personal", Agent: "claude"}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = in.client.Accounts.Patch(t.Context(), resource.AccountPatchRequest_builder{Ref: resource.AccountRef_builder{Id: added.GetId()}.Build(), Alias: ptr("renamed"), DateUpdated: added.GetDateUpdated()}.Build()); err != nil {
		t.Fatal(err)
	}
	chosen, err := in.client.ImportSession(t.Context(), framesOf(append([]*resource.Archive{placedAt(in.project, resource.AccountRef_builder{Id: added.GetId()}.Build(), "two", "")}, frames...)...))
	if err != nil || chosen.Account != "renamed" || chosen.Id == first.Id {
		t.Fatal("the chosen account was not used", chosen, err)
	}
	bound(chosen.Id)

	relays := len(in.manager.agents)
	_, err = in.client.ImportSession(t.Context(), framesOf(append([]*resource.Archive{placedAt(in.project, aliasRef("work"), "three", "moved")}, frames...)...))
	if status.Code(err) != codes.AlreadyExists {
		t.Fatal("a taken alias was not refused", err)
	}
	if len(in.manager.agents) != relays {
		t.Fatal("a conversation was sent on before its alias was refused")
	}
}

func TestImportPreparesTheAgentTheArchiveIsOf(t *testing.T) {
	in := relayedInstallation(t)
	frames := archivedFrames(t, "codex")
	claude, err := in.client.Accounts.Add(t.Context(), resource.AccountAddRequest_builder{Alias: "personal", Agent: "claude"}.Build())
	if err != nil {
		t.Fatal(err)
	}
	_, err = in.client.ImportSession(t.Context(), framesOf(append([]*resource.Archive{placedAt(in.project, resource.AccountRef_builder{Id: claude.GetId()}.Build(), "one", "")}, frames...)...))
	if status.Code(err) != codes.InvalidArgument || len(in.manager.agents) != 0 {
		t.Fatal("a codex conversation was sent on for a claude account", err, in.manager.agents)
	}
	// The server standing in for the project has no codex and says so, which is
	// also an import that fails once it is under way.
	_, err = in.client.ImportSession(t.Context(), framesOf(append([]*resource.Archive{placedAt(in.project, aliasRef("work"), "two", "")}, frames...)...))
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if len(in.manager.agents) != 1 || in.manager.agents[0] != "codex" {
		t.Fatal("prepared an agent the archive is not of", in.manager.agents)
	}
	if left := sessionsUnder(t, in.root); len(left) != 0 {
		t.Fatal("a failed import left something in the project", left)
	}
	if _, err = in.client.Account(t.Context(), "work"); status.Code(err) != codes.NotFound {
		t.Fatal("a failed import left an account", err)
	}
}

func TestCodexArchiveBecomesACodexSession(t *testing.T) {
	root := t.TempDir()
	state, codex := filepath.Join(root, "data"), filepath.Join(root, "codex")
	if err := core.Prepare(state); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codex, []byte("#!/bin/sh\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("CXZ_PROJECT_ID", "project")
	if err := core.WriteJSON(filepath.Join(root, "runtime.json"), workspace.Runtime{ProjectID: "project", Workspace: root, Claude: "/not/this/one", Codex: codex}); err != nil {
		t.Fatal(err)
	}
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: ":memory:", MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("CREATE TABLE sessions(id TEXT PRIMARY KEY, manifest BLOB NOT NULL, create_id TEXT UNIQUE NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	s := &Server{root: state, db: db}
	target := sessionarchive.Target{ProjectID: "project", Workspace: root, Account: "work", AuthBackend: accounts.BrokeredAccessToken, AuthBinding: accounts.BindingID("project", "work", accounts.BrokeredAccessToken), ClientID: "arrived"}
	child, err := s.ImportSession(t.Context(), target, framesOf(archivedFrames(t, "codex")...))
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.manifest(t.Context(), child.Id)
	if err != nil {
		t.Fatal(err)
	}
	if child.Agent != "codex" || m.Kind != "codex" || m.Agent != codex {
		t.Fatal("a codex conversation did not become a codex session", child.Agent, m.Kind, m.Agent)
	}
	if !strings.HasSuffix(m.Fork.NativePath, "rollout-vendor-one.jsonl") {
		t.Fatal("the codex transcript is not where codex resumes from", m.Fork.NativePath)
	}

	// Registering is the last step, and failing it takes the session away.
	if _, err = db.Exec("DROP TABLE sessions"); err != nil {
		t.Fatal(err)
	}
	before := sessionsUnder(t, state)
	target.ClientID = "not-registered"
	if _, err = s.ImportSession(t.Context(), target, framesOf(archivedFrames(t, "codex")...)); err == nil {
		t.Fatal("an unregistered session was reported as imported")
	}
	if after := sessionsUnder(t, state); len(after) != len(before) {
		t.Fatal("an import that failed to register left its session", before, after)
	}
}

func TestInterruptedImportLeavesNothing(t *testing.T) {
	in := relayedInstallation(t)
	frames := archivedFrames(t, "claude")
	staged := func() bool {
		for _, name := range sessionsUnder(t, in.root) {
			if strings.HasPrefix(name, importStaging) {
				return true
			}
		}
		return false
	}
	for name, stop := range map[string]func(context.CancelFunc, grpc.ClientStreamingClient[resource.Archive, resource.Session]){
		"the client goes away": func(cancel context.CancelFunc, _ grpc.ClientStreamingClient[resource.Archive, resource.Session]) {
			cancel()
		},
		"the stream ends early": func(_ context.CancelFunc, stream grpc.ClientStreamingClient[resource.Archive, resource.Session]) {
			if _, err := stream.CloseAndRecv(); status.Code(err) != codes.InvalidArgument {
				t.Error("an archive without its trailer was accepted", err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stream, err := in.raw.Import(ctx)
			if err != nil {
				t.Fatal(err)
			}
			// Everything but the trailer, so files are on disk when it stops.
			for _, f := range append([]*resource.Archive{placedAt(in.project, aliasRef("work"), name, "")}, frames[:len(frames)-1]...) {
				if err = stream.Send(f); err != nil {
					t.Fatal(err)
				}
			}
			eventually(t, "files staged in the project", staged)
			stop(cancel, stream)
			eventually(t, "the project cleaned up", func() bool { return len(sessionsUnder(t, in.root)) == 0 })
			for side, c := range map[string]*resourceclient.Client{"manager": in.client, "project": in.manager.runtime} {
				if side == "manager" {
					page, err := in.raw.List(t.Context(), resource.SessionListRequest_builder{Size: 10}.Build())
					if err != nil || len(page.GetItems()) != 0 {
						t.Fatal("half a session is listed by the manager", page, err)
					}
					if _, err = c.Account(t.Context(), "work"); status.Code(err) != codes.NotFound {
						t.Fatal("an account was left", err)
					}
					continue
				}
				list, err := c.List(t.Context(), &api.Empty{})
				if err != nil || len(list.Sessions) != 0 {
					t.Fatal("half a session is listed by the project", list, err)
				}
			}
		})
	}
}

// Killed rather than refused: nothing ran to clean up, so the next start does,
// and what was abandoned does not keep it from starting.
func TestStartClearsAnImportThatWasKilled(t *testing.T) {
	t.Setenv("CXZ_PROJECT_ID", "")
	t.Setenv("CXZ_OWNER", "")
	root, err := os.MkdirTemp("", "cxz-imp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	if err = os.MkdirAll(filepath.Join(root, "sessions", importStaging+"123", "history"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(core.Dir(root, strings.Repeat("b", 24)), 0700); err != nil {
		t.Fatal(err)
	}
	client := resourceclient.New(runServer(t, root))
	list, err := client.List(t.Context(), &api.Empty{})
	if err != nil || len(list.Sessions) != 0 {
		t.Fatal(list, err)
	}
	for _, name := range sessionsUnder(t, root) {
		if strings.HasPrefix(name, importStaging) {
			t.Fatal("arrived files of a killed import remain", name)
		}
	}
	// Not removed: a session's supervisor outlives this server and may still be
	// taking back a fork there. The fork's own retry clears what is left.
	if _, err = os.Stat(core.Dir(root, strings.Repeat("b", 24))); err != nil {
		t.Fatal("start touched an unfinished child:", err)
	}
}

func ptr[T any](v T) *T { return &v }

// A profile is found by the client id alone, so an import that reuses a
// registered session's would clear that session's transcript as if it were its
// own unfinished attempt, and only then fail to register. See cxz#447.
func TestImportUnderAnotherSessionsClientIDIsRefusedBeforeAnythingIsDeleted(t *testing.T) {
	s := forkRuntime(t)
	client := "create-a"
	transcript := filepath.Join(accounts.Config(accounts.SessionRoot(s.root, client), "work"), "projects", "workspace", "thread.jsonl")
	before := sessionsUnder(t, s.root)
	target := sessionarchive.Target{ProjectID: "project", Workspace: "/work", Account: "work", AuthBackend: accounts.ProjectLocalOAuth, AuthBinding: accounts.BindingID("project", "work", accounts.ProjectLocalOAuth), ClientID: client}
	// Of another conversation altogether, whose derived id is therefore free.
	_, err := s.ImportSession(t.Context(), target, framesOf(archivedFrames(t, "claude")...))
	if body, readErr := os.ReadFile(transcript); readErr != nil || string(body) != "said\n" {
		t.Error("the registered session lost its transcript:", readErr)
	}
	if status.Code(err) != codes.AlreadyExists {
		t.Error("a client id in use was not refused as one:", err)
	}
	if after := sessionsUnder(t, s.root); !slices.Equal(before, after) {
		t.Error("a refused import changed what is there", before, after)
	}
}

// What the origin recorded in a session can tell: the same conversation as far
// as the same moment is the same import, and one that has gone on is not.
func TestARepeatedClientIDIsAnsweredOnlyForTheSameImport(t *testing.T) {
	t.Setenv("CXZ_PROJECT_ID", "")
	s := forkRuntime(t)
	target := sessionarchive.Target{ProjectID: "project", Workspace: "/work", Account: "work", AuthBackend: accounts.ProjectLocalOAuth, AuthBinding: accounts.BindingID("project", "work", accounts.ProjectLocalOAuth), ClientID: "arrived"}
	child, err := s.ImportSession(t.Context(), target, framesOf(archivedFrames(t, "claude")...))
	if err != nil {
		t.Fatal(err)
	}
	again, err := s.ImportSession(t.Context(), target, framesOf(archivedFrames(t, "claude")...))
	if err != nil || again.Id != child.Id {
		t.Fatal("the same import was not answered with the session it made", again, err)
	}
	longer := archivedFrames(t, "claude", core.Event{Kind: "input", Text: "and then"}, core.Event{Kind: "state", Text: "stopped"})
	if _, err = s.ImportSession(t.Context(), target, framesOf(longer...)); status.Code(err) != codes.AlreadyExists {
		t.Fatal("more of the conversation was answered with less of it", err)
	}
	m, err := s.manifest(t.Context(), child.Id)
	if err != nil {
		t.Fatal(err)
	}
	if body, err := os.ReadFile(m.Fork.NativePath); err != nil || string(body) != "transcript\n" {
		t.Fatal("the session lost its transcript", string(body), err)
	}
}

// The Manager knows of sessions a runtime does not: another project's, and ones
// that have not started.
func TestAClientIDInUseIsRefusedBeforeTheConversationIsSentOn(t *testing.T) {
	in := relayedInstallation(t)
	frames := archivedFrames(t, "claude")
	place := func(client string, frames []*resource.Archive) sessionarchive.Recv {
		return framesOf(append([]*resource.Archive{placedAt(in.project, aliasRef("work"), client, "")}, frames...)...)
	}
	if _, err := in.client.ImportSession(t.Context(), place("one", frames)); err != nil {
		t.Fatal(err)
	}
	relays := len(in.manager.agents)

	var other core.Session
	if err := json.Unmarshal(frames[0].GetHeader().GetManifest(), &other); err != nil {
		t.Fatal(err)
	}
	other.ID = strings.Repeat("b", 24)
	manifest, err := json.Marshal(other)
	if err != nil {
		t.Fatal(err)
	}
	header := proto.CloneOf(frames[0])
	header.GetHeader().SetManifest(manifest)
	if _, err = in.client.ImportSession(t.Context(), place("one", append([]*resource.Archive{header}, frames[1:]...))); status.Code(err) != codes.AlreadyExists {
		t.Fatal("another conversation was taken under a client id in use", err)
	}

	account, err := in.client.Account(t.Context(), "work")
	if err != nil {
		t.Fatal(err)
	}
	page, err := in.raw.List(t.Context(), resource.SessionListRequest_builder{Size: 10}.Build())
	if err != nil || len(page.GetItems()) != 1 {
		t.Fatal(page, err)
	}
	binding := resource.AuthBindingRef_builder{Id: page.GetItems()[0].GetAuthBinding().GetId()}.Build()
	if _, err = in.raw.Add(t.Context(), resource.SessionAddRequest_builder{Project: projectid.Ref(in.project), Agent: "claude", Account: resource.AccountRef_builder{Id: account.GetId()}.Build(), AuthBinding: binding, ClientId: "not-started"}.Build()); err != nil {
		t.Fatal(err)
	}
	if _, err = in.client.ImportSession(t.Context(), place("not-started", frames)); status.Code(err) != codes.AlreadyExists {
		t.Fatal("the client id of a session that has not started was taken", err)
	}
	if len(in.manager.agents) != relays {
		t.Fatal("a conversation was sent on before its client id was refused")
	}
}

// Sent by a client that does not check, to a Manager and to a server that holds
// its sessions itself. Each change is one that nothing but the digest notices.
func TestADamagedArchiveIsRefusedByTheServer(t *testing.T) {
	in := relayedInstallation(t)
	whole := archivedFrames(t, "claude")
	part := func(frames []*resource.Archive, ok func(*resource.Archive) bool) *resource.Archive {
		return frames[slices.IndexFunc(frames, ok)]
	}
	for name, damage := range map[string]func([]*resource.Archive){
		"what was said": func(frames []*resource.Archive) {
			records := part(frames, func(f *resource.Archive) bool { return f.HasEvents() }).GetEvents().GetEvents()
			changed := bytes.Replace(records[2], []byte(`"hi"`), []byte(`"no"`), 1)
			if bytes.Equal(changed, records[2]) {
				t.Fatal("nothing was damaged")
			}
			records[2] = changed
		},
		"the account": func(frames []*resource.Archive) {
			part(frames, func(f *resource.Archive) bool { return f.HasAccount() }).GetAccount().SetLoginIdentity("provider-two")
		},
		"a file and its own digest": func(frames []*resource.Archive) {
			body := []byte("transcribe\n")
			sum := sha256.Sum256(body)
			part(frames, func(f *resource.Archive) bool { return f.HasFile() }).GetFile().SetDigest(sum[:])
			part(frames, func(f *resource.Archive) bool { return f.HasChunk() }).SetChunk(body)
		},
		"no digest": func(frames []*resource.Archive) {
			frames[len(frames)-1].GetTrailer().SetDigest(nil)
		},
	} {
		for side, client := range map[string]*resourceclient.Client{"manager": in.client, "standalone": in.manager.runtime} {
			t.Run(name+" to a "+side, func(t *testing.T) {
				frames := []*resource.Archive{placedAt(in.project, aliasRef("work"), name+side, "")}
				for _, f := range whole {
					frames = append(frames, proto.CloneOf(f))
				}
				damage(frames)
				_, err := client.ImportSession(t.Context(), framesOf(frames...))
				if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "damaged") {
					t.Error("not refused as damaged:", err)
				}
				// A Manager answers without waiting for the project to clean up.
				eventually(t, "the project cleaned up", func() bool { return len(sessionsUnder(t, in.root)) == 0 })
				for where, c := range map[string]*resourceclient.Client{"manager": in.client, "project": in.manager.runtime} {
					if _, err := c.Account(t.Context(), "work"); status.Code(err) != codes.NotFound {
						t.Error("an account was left with the", where, err)
					}
				}
				list, err := in.manager.runtime.List(t.Context(), &api.Empty{})
				if err != nil || len(list.Sessions) != 0 {
					t.Error("a session was left", list, err)
				}
			})
		}
	}
	// And what was not damaged is taken by both, the digest being the Manager's
	// own by the time the project checks it.
	for side, client := range map[string]*resourceclient.Client{"manager": in.client, "standalone": in.manager.runtime} {
		if _, err := client.ImportSession(t.Context(), framesOf(append([]*resource.Archive{placedAt(in.project, aliasRef("work"), "whole"+side, "")}, whole...)...)); err != nil {
			t.Fatal(side, err)
		}
	}
}

// Where a Manager stands in front, it is the Manager that holds what arrives,
// and it asks the project's runtime whether what is there is what was archived.
func TestAMoveThroughAManager(t *testing.T) {
	in, frames := relayedInstallation(t), archivedFrames(t, "claude")
	digest := frames[len(frames)-1].GetTrailer().GetDigest()
	target := placedAt(in.project, aliasRef("work"), "one", "moved")
	target.GetTarget().SetArriving(resource.ArchiveArrival_builder{From: ptr("office::lamp")}.Build())
	s, err := in.client.ImportSession(t.Context(), framesOf(append([]*resource.Archive{target}, frames...)...))
	if err != nil {
		t.Fatal(err)
	}
	v, err := in.client.Session(t.Context(), s.Id)
	if err != nil {
		t.Fatal(err)
	}
	if m := v.GetMove(); m.GetState() != "arriving" || m.GetInstallation() != "source-installation" || m.GetLabel() != "office::lamp" || !bytes.Equal(m.GetDigest(), digest) {
		t.Fatal(m)
	}
	if !v.HasDateAccountBound() || !proto.Equal(v.GetDateAccountBound(), v.GetDateCreated()) {
		t.Fatal("the records it came with count for its account here", v.GetDateAccountBound(), v.GetDateCreated())
	}
	start := func() error {
		_, err := in.client.Resume(t.Context(), &api.Control{SessionId: s.Id, RunId: s.RunId, ClientId: core.ID()})
		return err
	}
	if err = start(); err == nil || !strings.Contains(err.Error(), "not finished moving from office::lamp") {
		t.Fatal(err)
	}
	step := func(r *resource.SessionMoveRequest) error {
		r.SetRef(resource.SessionRef_builder{RuntimeId: &s.Id}.Build())
		_, err := in.client.MoveSession(t.Context(), r)
		return err
	}
	arrived := func(digest []byte) *resource.SessionMoveRequest {
		return resource.SessionMoveRequest_builder{Digest: digest, Arrived: &resource.SessionArrived{}}.Build()
	}
	other := bytes.Repeat([]byte{1}, len(digest))
	if err = step(arrived(other)); status.Code(err) != codes.FailedPrecondition {
		t.Fatal("released for something else", err)
	}
	for range 2 {
		if err = step(arrived(digest)); err != nil {
			t.Fatal(err)
		}
	}
	if err = start(); err != nil && strings.Contains(err.Error(), "moving") {
		t.Fatal(err)
	}

	// It can only be moved on as what it is now.
	moved := func(digest []byte, to string) *resource.SessionMoveRequest {
		return resource.SessionMoveRequest_builder{Digest: digest, Moved: resource.SessionMovedTo_builder{Session: &to, Label: ptr("home::" + to)}.Build()}.Build()
	}
	if err = step(moved(other, "x")); status.Code(err) != codes.Aborted {
		t.Fatal(err)
	}
	if v, err = in.client.Session(t.Context(), s.Id); err != nil || v.GetMove().GetState() != "arrived" {
		t.Fatal("a refused step changed it", v.GetMove(), err)
	}
	var now []byte
	if err = in.client.ExportSession(t.Context(), s.Id, func(f *resource.Archive) error {
		if f.HasTrailer() {
			now = f.GetTrailer().GetDigest()
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err = step(moved(now, "x")); err != nil {
			t.Fatal(err)
		}
	}
	if err = step(moved(now, "y")); status.Code(err) != codes.FailedPrecondition {
		t.Fatal("moved to two places", err)
	}
	if err = start(); err == nil || !strings.Contains(err.Error(), "moved to home::x") {
		t.Fatal(err)
	}
}

// The runtime made the session and the Manager never heard. It finds it by
// itself, and must not take it for one that can be started: its source can be.
func TestAMoveWhoseAnswerWasLostIsStillHeld(t *testing.T) {
	in, frames := relayedInstallation(t), archivedFrames(t, "claude")
	in.manager.lost = true
	send := func() (*api.Session, error) {
		target := placedAt(in.project, aliasRef("work"), "one", "")
		target.GetTarget().SetArriving(resource.ArchiveArrival_builder{From: ptr("office::lamp")}.Build())
		return in.client.ImportSession(t.Context(), framesOf(append([]*resource.Archive{target}, frames...)...))
	}
	if _, err := send(); err == nil {
		t.Fatal("the answer was not lost")
	}
	layer, _ := resource.Find[lifecycle.Layer](in.stack)
	if err := layer.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	list, err := in.client.List(t.Context(), &api.Empty{})
	if err != nil || len(list.Sessions) != 1 || list.Sessions[0].Move != "arriving" {
		t.Fatal(list, err)
	}
	found := list.Sessions[0]
	// Nobody may ever ask again, and then this is all that is recorded of it.
	if v, err := in.client.Session(t.Context(), found.Id); err != nil || !v.HasDateAccountBound() || !proto.Equal(v.GetDateAccountBound(), v.GetDateCreated()) {
		t.Fatal("the records it came with count for its account here", v, err)
	}
	if _, err = in.client.Resume(t.Context(), &api.Control{SessionId: found.Id, RunId: found.RunId, ClientId: core.ID()}); err == nil || !strings.Contains(err.Error(), "not finished moving") {
		t.Fatal(err)
	}
	in.manager.lost = false
	again, err := send()
	if err != nil || again.Id != found.Id {
		t.Fatal(again, err)
	}
	v, err := in.client.Session(t.Context(), again.Id)
	if err != nil || v.GetMove().GetLabel() != "office::lamp" || !bytes.Equal(v.GetMove().GetDigest(), frames[len(frames)-1].GetTrailer().GetDigest()) {
		t.Fatal(v.GetMove(), err)
	}
}

// A session that is moved is not one that somebody just used.
func TestAnArrivedSessionWasLastActiveWhereItWas(t *testing.T) {
	const said = 1_700_000_000_000
	in, frames := relayedInstallation(t), archivedFrames(t, "claude", core.Event{Kind: "assistant", Text: "bye", TimeMS: said})
	target := placedAt(in.project, aliasRef("work"), "one", "moved")
	target.GetTarget().SetArriving(resource.ArchiveArrival_builder{From: ptr("office::lamp")}.Build())
	s, err := in.client.ImportSession(t.Context(), framesOf(append([]*resource.Archive{target}, frames...)...))
	if err != nil {
		t.Fatal(err)
	}
	list, err := in.client.List(t.Context(), &api.Empty{})
	if err != nil || len(list.Sessions) != 1 || list.Sessions[0].Id != s.Id || list.Sessions[0].ActiveAt != said {
		t.Fatal(list, err)
	}
}
