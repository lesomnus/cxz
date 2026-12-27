//go:build !windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/historywire"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/testwait"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli/xlitest"
	"golang.org/x/sys/unix"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// farManager is an installation on another machine, with one project and an
// account of each kind, that keeps what it was asked.
type farManager struct {
	mu        sync.Mutex
	calls     []string
	loggedIn  bool
	code      string
	policy    historypolicy.Policy
	engineOff bool
	noToken   bool
}

type farSessions struct {
	resource.UnimplementedSessionServiceServer
	*farManager
}
type farProjects struct {
	resource.UnimplementedProjectServiceServer
	*farManager
}
type farAccounts struct {
	resource.UnimplementedAccountServiceServer
	*farManager
}
type farBindings struct {
	resource.UnimplementedAuthBindingServiceServer
	*farManager
}
type farInstallation struct {
	resource.UnimplementedInstallationServiceServer
	*farManager
}

func (f *farManager) called(v ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.Join(v, " "))
}

func (f *farManager) take() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	v := f.calls
	f.calls = nil
	return v
}

func (f farSessions) session(id, alias string) *resource.Session {
	return resource.Session_builder{RuntimeId: id, Alias: alias, Agent: "claude", Project: project("Web shop", "web"), Status: resource.SessionStatus_builder{State: "idle", RunId: "run"}.Build()}.Build()
}
func (f farSessions) List(context.Context, *resource.SessionListRequest) (*resource.SessionListResponse, error) {
	return &resource.SessionListResponse{}, nil
}

// waiting is a session that was left at its login.
func (f farSessions) waiting() *resource.Session {
	return resource.Session_builder{RuntimeId: lampID, Alias: "lamp", Agent: "claude", ClientId: "made-with", Account: resource.Account_builder{Alias: "main"}.Build(), Project: project("Web shop", "web"), Status: resource.SessionStatus_builder{State: "created"}.Build()}.Build()
}
func (f farSessions) Get(_ context.Context, r *resource.SessionGetRequest) (*resource.Session, error) {
	if r.GetRef().GetAlias() != "lamp" && r.GetRef().GetRuntimeId() != lampID {
		return nil, status.Error(codes.NotFound, "Session not found")
	}
	return f.waiting(), nil
}
func (f farSessions) Resume(_ context.Context, r *resource.SessionControl) (*resource.Session, error) {
	f.called("resume")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.noToken {
		s, _ := status.New(codes.FailedPrecondition, "missing login").WithDetails(&errdetails.ErrorInfo{Domain: "cxz.auth", Reason: "CENTRAL_LOGIN_REQUIRED", Metadata: map[string]string{"account": "kept"}})
		return nil, s.Err()
	}
	if !f.loggedIn {
		s, _ := status.New(codes.FailedPrecondition, "missing login").WithDetails(&errdetails.ErrorInfo{Domain: "cxz.auth", Reason: "PROJECT_LOGIN_REQUIRED", Metadata: map[string]string{"account": "profile", "session_key": "made-with"}})
		return nil, s.Err()
	}
	return f.session(lampID, "lamp"), nil
}
func (f farSessions) Erase(_ context.Context, r *resource.SessionRef) (*resource.SessionEraseResponse, error) {
	f.called("erase", r.GetAlias()+r.GetRuntimeId())
	return resource.SessionEraseResponse_builder{Erased: ptr(true)}.Build(), nil
}
func (f farSessions) Patch(_ context.Context, r *resource.SessionPatchRequest) (*resource.Session, error) {
	f.called("rename", r.GetRef().GetAlias()+r.GetRef().GetRuntimeId(), r.GetAlias())
	return f.session(lampID, r.GetAlias()), nil
}
func (f farSessions) Logs(_ context.Context, r *resource.SessionLogsRequest) (*resource.SessionLogsReply, error) {
	text := "agent \x1b]52;c;aGk=\x07stderr\x1b[2J\r\n"
	if r.GetProject() {
		text += "project runtime\n"
	}
	return resource.SessionLogsReply_builder{Text: &text}.Build(), nil
}
func (f farSessions) Add(_ context.Context, r *resource.SessionAddRequest) (*resource.Session, error) {
	f.called("add session", r.GetAccount().GetAlias(), r.GetModel())
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.GetAgent() == "claude" && !f.loggedIn {
		s, _ := status.New(codes.FailedPrecondition, "missing login").WithDetails(&errdetails.ErrorInfo{Domain: "cxz.auth", Reason: "PROJECT_LOGIN_REQUIRED", Metadata: map[string]string{"account": r.GetAccount().GetAlias(), "session_key": r.GetClientId()}})
		return nil, s.Err()
	}
	return f.session(lampID, "lamp"), nil
}

func (f farProjects) Get(_ context.Context, r *resource.ProjectGetRequest) (*resource.Project, error) {
	p := project("Web shop", "web")
	ref := r.GetRef()
	if string(ref.GetId()) == string(p.GetId()) || ref.GetAlias() == "web" || ref.GetWorkspace() == p.GetWorkspace() {
		return p, nil
	}
	return nil, status.Error(codes.NotFound, "Project not found")
}
func (f farProjects) List(context.Context, *resource.ProjectListRequest) (*resource.ProjectListResponse, error) {
	return resource.ProjectListResponse_builder{Items: []*resource.Project{project("Web shop", "web")}}.Build(), nil
}
func (f farProjects) Start(context.Context, *resource.ProjectStartRequest) (*resource.Project, error) {
	f.called("start project")
	return project("Web shop", "web"), nil
}
func (f farProjects) Patch(_ context.Context, r *resource.ProjectPatchRequest) (*resource.Project, error) {
	f.called("patch project", r.GetName())
	return project("Web shop", "web"), nil
}
func (f farProjects) login(stream grpc.BidiStreamingServer[resource.ProjectLoginRequest, resource.ProjectLoginOutput]) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	f.called("login", first.GetAccount().GetAlias(), projectid.String(first.GetRef().GetId()))
	if err := stream.Send(resource.ProjectLoginOutput_builder{Output: []byte("Visit https://example.invalid/login\n\x1b]0;title\x07Paste code > ")}.Build()); err != nil {
		return err
	}
	v, err := stream.Recv()
	if err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.code, f.loggedIn = string(v.GetInput()), true
	return nil
}
func (f farProjects) SessionLogin(s grpc.BidiStreamingServer[resource.ProjectLoginRequest, resource.ProjectLoginOutput]) error {
	return f.login(s)
}
func (f farProjects) AuxiliaryLogin(s grpc.BidiStreamingServer[resource.ProjectLoginRequest, resource.ProjectLoginOutput]) error {
	return f.login(s)
}

func (f farAccounts) all() []*resource.Account {
	return []*resource.Account{
		resource.Account_builder{Id: []byte("a"), Alias: "main", Agent: "claude", AuthBackend: accounts.ProjectLocalOAuth}.Build(),
		resource.Account_builder{Id: []byte("b"), Alias: "shared", Agent: "codex", AuthBackend: accounts.BrokeredAccessToken}.Build(),
		resource.Account_builder{Id: []byte("c"), Alias: "own", Agent: "codex", AuthBackend: accounts.ProjectLocalOAuth}.Build(),
		resource.Account_builder{Id: []byte("d"), Alias: "kept", Agent: "claude", AuthBackend: accounts.BrokeredAccessToken}.Build(),
	}
}
func (f farAccounts) List(context.Context, *resource.AccountListRequest) (*resource.AccountListResponse, error) {
	return resource.AccountListResponse_builder{Items: f.all()}.Build(), nil
}
func (f farAccounts) Get(_ context.Context, r *resource.AccountGetRequest) (*resource.Account, error) {
	for _, a := range f.all() {
		if a.GetAlias() == r.GetRef().GetAlias() || len(r.GetRef().GetId()) > 0 && string(a.GetId()) == string(r.GetRef().GetId()) {
			return a, nil
		}
	}
	return nil, status.Error(codes.NotFound, "Account not found")
}
func (f farAccounts) Add(_ context.Context, r *resource.AccountAddRequest) (*resource.Account, error) {
	f.called("add account", r.GetAgent(), r.GetAlias())
	return resource.Account_builder{Alias: r.GetAlias(), Agent: r.GetAgent()}.Build(), nil
}

// LoginInfo names the profile, which stays when an account is renamed.
func (f farAccounts) LoginInfo(context.Context, *resource.AccountRef) (*resource.AccountLoginInfo, error) {
	return resource.AccountLoginInfo_builder{Owner: ptr("far"), Account: ptr("profile"), Agent: ptr("codex"), Backend: ptr(accounts.BrokeredAccessToken)}.Build(), nil
}
func (f farAccounts) Patch(_ context.Context, r *resource.AccountPatchRequest) (*resource.Account, error) {
	f.called("patch account", string(r.GetRef().GetId()))
	return resource.Account_builder{Alias: "main", Agent: "claude", Retired: r.GetRetired(), AuthBackend: r.GetAuthBackend()}.Build(), nil
}
func (f farAccounts) Logout(_ context.Context, r *resource.AccountRef) (*resource.AccountAuthStatus, error) {
	f.called("log out", string(r.GetId()))
	return resource.AccountAuthStatus_builder{Message: ptr("gone there")}.Build(), nil
}
func (f farAccounts) Status(_ context.Context, r *resource.AccountRef) (*resource.AccountAuthStatus, error) {
	f.called("account status", string(r.GetId()))
	if f.noToken {
		state := resource.AccountAuthStatus_STATE_LOGIN_REQUIRED
		return resource.AccountAuthStatus_builder{State: &state}.Build(), nil
	}
	return resource.AccountAuthStatus_builder{Message: ptr("saved there")}.Build(), nil
}
func (f farBindings) List(context.Context, *resource.AuthBindingListRequest) (*resource.AuthBindingListResponse, error) {
	f.called("list bindings")
	return &resource.AuthBindingListResponse{}, nil
}
func (f farBindings) Add(context.Context, *resource.AuthBindingAddRequest) (*resource.AuthBinding, error) {
	return resource.AuthBinding_builder{BindingId: "binding"}.Build(), nil
}

func (f farInstallation) Engine(context.Context, *resource.EngineRequest) (*resource.EngineInfo, error) {
	state := "running"
	if f.engineOff {
		state = "stopped"
	}
	return resource.EngineInfo_builder{State: &state, BuildCache: ptr("4.2GB"), Reclaimable: ptr("3.1GB")}.Build(), nil
}
func (f farInstallation) StartEngine(_ context.Context, r *resource.StartEngineRequest) (*resource.EngineReply, error) {
	f.called("start engine", fmt.Sprint(r.HasSpec()))
	return resource.EngineReply_builder{Status: ptr("running")}.Build(), nil
}
func (f farInstallation) StopEngine(context.Context, *resource.EngineRequest) (*resource.EngineReply, error) {
	f.called("stop engine")
	return resource.EngineReply_builder{Status: ptr("stopped")}.Build(), nil
}
func (f farInstallation) EngineStatus(context.Context, *resource.EngineRequest) (*resource.EngineReply, error) {
	f.called("engine status")
	return resource.EngineReply_builder{Status: ptr("running")}.Build(), nil
}
func (f farInstallation) PruneEngine(context.Context, *resource.EngineRequest) (*resource.EngineReply, error) {
	f.called("prune")
	return resource.EngineReply_builder{Status: ptr("Total reclaimed space: 3.1GB")}.Build(), nil
}
func (f farInstallation) Retention(context.Context, *resource.RetentionRequest) (*resource.HistoryPolicy, error) {
	return historywire.ToResource(historywire.FromPolicy(f.policy)), nil
}
func (f farInstallation) SaveRetention(_ context.Context, r *resource.SaveRetentionRequest) (*resource.HistoryPolicy, error) {
	f.called("save records")
	f.policy = historywire.ToPolicy(historywire.FromResource(r.GetRetention()), f.policy)
	v := historywire.FromPolicy(f.policy)
	v.Targets = []*api.RetentionTarget{{Project: "shelf", State: "failed", Message: "no answer"}, {Project: "desk", State: "pending"}}
	return historywire.ToResource(v), nil
}

func (f *farManager) register(g *grpc.Server) {
	resource.RegisterSessionServiceServer(g, farSessions{farManager: f})
	resource.RegisterProjectServiceServer(g, farProjects{farManager: f})
	resource.RegisterAccountServiceServer(g, farAccounts{farManager: f})
	resource.RegisterAuthBindingServiceServer(g, farBindings{farManager: f})
	resource.RegisterInstallationServiceServer(g, farInstallation{farManager: f})
}

func (f *farManager) serve(t *testing.T) (state string) {
	t.Helper()
	t.Setenv("CXZ_ENDPOINT", "")
	t.Setenv("CXZ_TOKEN_FILE", "")
	t.Setenv("CXZ_PROJECT_ID", "")
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer()
	f.register(g)
	go g.Serve(l)
	t.Cleanup(g.Stop)
	state = t.TempDir()
	if err := os.WriteFile(filepath.Join(state, "token"), []byte(strings.Repeat("t", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"claude_model": "", "connections": map[string]any{"far": map[string]string{"target": "tcp://" + l.Addr().String(), "token_file": "token"}, "gone": map[string]string{"target": "tcp://127.0.0.1:1", "token_file": "token"}, "default": "gone"}})
	body = bytes.Replace(body, []byte(`"claude_model":"",`), nil, 1)
	if err := os.WriteFile(settings.Path(state), body, 0600); err != nil {
		t.Fatal(err)
	}
	return state
}

func TestSessionRenameAndLogsOnAConnection(t *testing.T) {
	f := &farManager{}
	state := f.serve(t)
	got := xlitest.Run(t, newRoot(state), "session", "rename", "far::lamp", "desk")
	if got.Err != nil || !strings.Contains(got.Stdout, "desk") || !slices.Equal(f.take(), []string{"rename lamp desk"}) {
		t.Fatal(got)
	}
	if got := xlitest.Run(t, newRoot(state), "session", "rename", "far::lamp", "No_Good"); got.Err == nil || !strings.Contains(got.Err.Error(), "3–20 characters") || len(f.take()) != 0 {
		t.Fatal(got.Err)
	}
	got = xlitest.Run(t, newRoot(state), "--endpoint", "far", "session", "logs", "lamp")
	if got.Err != nil || got.Stdout != "agent stderr\n" {
		t.Fatalf("%q %v", got.Stdout, got.Err)
	}
	got = xlitest.Run(t, newRoot(state), "session", "logs", "--project", "--format", "json", "far::lamp")
	var v struct{ Text string }
	if got.Err != nil || json.Unmarshal([]byte(got.Stdout), &v) != nil || !strings.Contains(v.Text, "project runtime") {
		t.Fatal(got)
	}
}

// A new Claude account keeps one token, and has none until a person saves it.
func TestASessionOfAnAccountWithoutItsTokenSaysHowToLogIn(t *testing.T) {
	f := &farManager{noToken: true}
	state := f.serve(t)
	for _, args := range [][]string{
		{"--endpoint", "far", "session", "new", "--account", "kept", "web"},
		{"--endpoint", "far", "session", "resume", "lamp"},
	} {
		got := xlitest.Run(t, newRoot(state), args...)
		if got.Err == nil || !strings.Contains(got.Err.Error(), "claude setup-token") || !strings.Contains(got.Err.Error(), "cxz --endpoint far ai login kept") {
			t.Fatal(args, got.Err)
		}
		for _, call := range f.take() {
			if call != "account status d" && call != "resume" {
				t.Fatal("something was made first", call)
			}
		}
	}
}

func TestDockerPruneShowsTheSizeAndAsks(t *testing.T) {
	f := &farManager{}
	state := f.serve(t)
	got := xlitest.Run(t, newRoot(state), "--endpoint", "far", "docker", "prune")
	if got.Err == nil || !strings.Contains(got.Err.Error(), "--yes") || !strings.Contains(got.Stderr, "4.2GB, reclaimable 3.1GB") || len(f.take()) != 0 {
		t.Fatal(got)
	}
	got = xlitest.Run(t, newRoot(state), "--endpoint", "far", "docker", "prune", "--yes")
	if got.Err != nil || !strings.Contains(got.Stdout, "reclaimed space: 3.1GB") || len(f.take()) != 1 {
		t.Fatal(got)
	}
	got = xlitest.Run(t, newRoot(state), "--endpoint", "far", "docker", "prune", "--yes", "--format", "json")
	var v map[string]string
	if got.Err != nil || json.Unmarshal([]byte(got.Stdout), &v) != nil || v["build_cache"] != "4.2GB" {
		t.Fatal(got)
	}
	f.take()
	f.engineOff = true
	if got := xlitest.Run(t, newRoot(state), "--endpoint", "far", "docker", "prune", "--yes"); got.Err == nil || !strings.Contains(got.Err.Error(), "not running") || len(f.take()) != 0 {
		t.Fatal(got)
	}
}

func TestAccountsAndProjectNamesOnAConnection(t *testing.T) {
	f := &farManager{}
	state := f.serve(t)
	if got := xlitest.Run(t, newRoot(state), "--endpoint", "far", "account", "ls"); got.Err != nil || !strings.Contains(got.Stdout, "main") || !strings.Contains(got.Stdout, "shared") {
		t.Fatal(got)
	}
	if got := xlitest.Run(t, newRoot(state), "--endpoint", "far", "account", "add", "codex", "work"); got.Err != nil || !slices.Equal(f.take(), []string{"add account codex work"}) {
		t.Fatal(got)
	}
	if got := xlitest.Run(t, newRoot(state), "--endpoint", "far", "account", "logout", "shared"); got.Err != nil || !slices.Equal(f.take(), []string{"log out b"}) || !strings.Contains(got.Stderr, "until they are restarted") {
		t.Fatal(got)
	}
	if got := xlitest.Run(t, newRoot(state), "--endpoint", "far", "account", "set", "--auth-backend", accounts.BrokeredAccessToken, "main"); got.Err != nil || !slices.Equal(f.take(), []string{"patch account a"}) || !strings.Contains(got.Stderr, "cxz account login main") {
		t.Fatal(got)
	}
	if got := xlitest.Run(t, newRoot(state), "--endpoint", "far", "account", "set", "main"); got.Err == nil || len(f.take()) != 0 {
		t.Fatal(got)
	}
	// A directory of this machine is not what a project of another is called.
	t.Chdir(t.TempDir())
	if err := os.Mkdir("web", 0700); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"--endpoint", "far", "project", "set", "--name", "Shop", "web"}, {"project", "set", "--name", "Shop", "far::web"}} {
		if got := xlitest.Run(t, newRoot(state), args...); got.Err != nil || !slices.Equal(f.take(), []string{"patch project Shop"}) {
			t.Fatal(args, got)
		}
	}
}

func TestRemoteSessionNewWithoutATerminal(t *testing.T) {
	f := &farManager{}
	state := f.serve(t)
	for want, args := range map[string][]string{
		"on a terminal":         {"--account", "main", "far::web"},
		"on that machine":       {"--account", "own", "far::web"},
		"name a project":        {"--account", "main", "far::"},
		`no project "other"`:    {"--account", "main", "far::other"},
		"Account not found":     {"--account", "nobody", "far::web"},
		"agent does not match":  {"--account", "main", "--agent", "codex", "far::web"},
		"--config is an absol":  {"--account", "shared", "--config", "dev.json", "far::web"},
		`unknown connection "x`: {"--account", "main", "x::web"},
	} {
		got := xlitest.Run(t, newRoot(state), append([]string{"session", "new"}, args...)...)
		if got.Err == nil || !strings.Contains(got.Err.Error(), want) {
			t.Errorf("%v: %v", args, got.Err)
		}
		if calls := f.take(); len(calls) != 0 {
			t.Errorf("%v was refused after %v", args, calls)
		}
	}
	// What is typed without a project is this directory, which is not there.
	if got := xlitest.Run(t, newRoot(state), "--endpoint", "far", "session", "new", "--account", "shared"); got.Err == nil || !strings.Contains(got.Err.Error(), "name a project") {
		t.Fatal(got.Err)
	}
	// An account that is logged in centrally needs nobody.
	got := xlitest.Run(t, newRoot(state), "session", "new", "--account", "shared", "--model", "m1", "--format", "json", "far::web")
	var s struct{ ID string }
	if got.Err != nil || json.Unmarshal([]byte(got.Stdout), &s) != nil || s.ID != lampID || !strings.Contains(got.Stderr, "cxz chat far::lamp") {
		t.Fatal(got)
	}
	if calls := f.take(); !slices.Equal(calls, []string{"account status b", "start project", "add session shared m1"}) {
		t.Fatal(calls)
	}
	if got := xlitest.Run(t, newRoot(state), "--endpoint", "far", "ai", "login", "shared"); got.Err == nil || !strings.Contains(got.Err.Error(), "run cxz ai login shared on a terminal") {
		t.Fatal(got.Err)
	}
}

// onPty runs a login with a person at a terminal: what they see, and what a
// terminal does with what they type.
func onPty(t *testing.T, run func(ctx context.Context, tty *os.File) error, react func(master *os.File, seen string) bool) (string, error) {
	t.Helper()
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	ctx, cancel := context.WithCancel(testwait.Context(t))
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx, tty) }()
	var mu sync.Mutex
	var seen bytes.Buffer
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := master.Read(b)
			mu.Lock()
			seen.Write(b[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	text := func() string { mu.Lock(); defer mu.Unlock(); return seen.String() }
	reacted := false
	for {
		select {
		case err := <-done:
			time.Sleep(50 * time.Millisecond)
			return text(), err
		case <-time.After(20 * time.Millisecond):
			if !reacted {
				reacted = react(master, text())
			}
		}
	}
}

func TestRemoteSessionNewLogsInOnATerminal(t *testing.T) {
	f := &farManager{}
	state := f.serve(t)
	var stdout bytes.Buffer
	seen, err := onPty(t, func(ctx context.Context, tty *os.File) error {
		root := newRoot(state)
		root.ReadCloser, root.Writer, root.ErrWriter = tty, &stdout, tty
		return root.Run(ctx, []string{"session", "new", "--account", "main", "--format", "json", "far::web"})
	}, func(master *os.File, seen string) bool {
		if !strings.Contains(seen, "Paste code > ") {
			return false
		}
		// The read is started beside the output it answers.
		time.Sleep(100 * time.Millisecond)
		master.WriteString("the-code#state\n")
		return true
	})
	if err != nil {
		t.Fatal(err, seen)
	}
	if !strings.Contains(seen, "https://example.invalid/login") || strings.Contains(seen, "the-code") || strings.Contains(seen, "\x1b]0;") {
		t.Fatalf("%q", seen)
	}
	if f.code != "the-code#state\n" || !json.Valid(stdout.Bytes()) || !strings.Contains(stdout.String(), lampID) {
		t.Fatalf("%q %q", f.code, stdout.String())
	}
	id := projectid.String(projectid.Bytes("Web shop"))
	if calls := f.take(); !slices.Equal(calls, []string{"start project", "add session main ", "login main " + id, "start project", "add session main "}) {
		t.Fatalf("%q", calls)
	}
}

func TestRemoteAILoginOnATerminal(t *testing.T) {
	f := &farManager{}
	state := f.serve(t)
	run := func(ctx context.Context, tty *os.File) error {
		root := newRoot(state)
		root.ReadCloser, root.Writer, root.ErrWriter = tty, tty, tty
		return root.Run(ctx, []string{"--endpoint", "far", "ai", "login", "shared"})
	}
	seen, err := onPty(t, run, func(master *os.File, seen string) bool {
		if !strings.Contains(seen, "Paste code > ") {
			return false
		}
		time.Sleep(100 * time.Millisecond)
		master.WriteString("code\n")
		return true
	})
	if err != nil || f.code != "code\n" || strings.Contains(seen, "code\r\n") {
		t.Fatalf("%v %q %q", err, f.code, seen)
	}
	if calls := f.take(); !slices.Equal(calls, []string{"login shared "}) {
		t.Fatalf("%q", calls)
	}
}

// Ctrl+C ends a login nobody answers, and gives the terminal back as it was.
func TestCanceledLoginRestoresTheTerminal(t *testing.T) {
	f := &farManager{}
	state := f.serve(t)
	echo := func(tty *os.File) bool {
		v, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS)
		if err != nil {
			t.Fatal(err)
		}
		return v.Lflag&unix.ECHO != 0
	}
	hidden, restored := make(chan bool, 1), false
	seen, err := onPty(t, func(ctx context.Context, tty *os.File) error {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		go func() {
			for echo(tty) && ctx.Err() == nil {
				time.Sleep(10 * time.Millisecond)
			}
			hidden <- true
			cancel()
		}()
		root := newRoot(state)
		root.ReadCloser, root.Writer, root.ErrWriter = tty, tty, tty
		err := root.Run(ctx, []string{"session", "new", "--account", "main", "far::web"})
		restored = echo(tty)
		return err
	}, func(*os.File, string) bool { return true })
	<-hidden
	if err == nil || !strings.Contains(err.Error(), "login canceled") || !restored {
		t.Fatalf("%v, echo %v: %q", err, restored, seen)
	}
}

func TestPlainWriter(t *testing.T) {
	const in = "a\x1b[31mé\x1b[0m\x1b]8;;https://x\x1b\\l\x1b]0;t\x07\x1b(B\r\n\u009b2J\x7fz\x1bPq\x1b\\!"
	for size := 1; size <= len(in); size++ {
		var out bytes.Buffer
		w := &plainWriter{w: &out}
		for i := 0; i < len(in); i += size {
			if _, err := w.Write([]byte(in[i:min(len(in), i+size)])); err != nil {
				t.Fatal(err)
			}
		}
		if out.String() != "aél\n2Jz!" {
			t.Fatalf("by %d: %q", size, out.String())
		}
	}
}

func TestChangeRecords(t *testing.T) {
	five := 5
	stored := historypolicy.Policy{MaxMiB: 200, Categories: map[historypolicy.Category]historypolicy.CategoryPolicy{historypolicy.CategoryWorkDiff: {MiB: &five, Events: &five}}}
	next, changes, err := changeRecords(stored, []string{"work_detail=64", "provider_reply=on", "max-mib=default", "removal=off", "work_diff=default", "diagnostic=unlimited"}, true)
	if err != nil || len(changes) != 6 {
		t.Fatal(changes, err)
	}
	c := next.Categories
	if !next.Disabled || next.MaxMiB != 0 || *c["work_detail"].MiB != 64 || c["provider_reply"].Storage != "disk" || *c["diagnostic"].MiB != 0 || c["work_diff"].MiB != nil || *c["work_diff"].Events != 5 {
		t.Fatalf("%+v", next)
	}
	if *stored.Categories[historypolicy.CategoryWorkDiff].MiB != 5 || len(stored.Categories) != 1 {
		t.Fatal("the stored policy was changed")
	}
	if _, changes, _ := changeRecords(stored, []string{"max-mib=200", "work_diff=5"}, true); len(changes) != 0 {
		t.Fatal(changes)
	}
	for _, bad := range []string{"work_detail", "work_detail=", "work_detail=0", "work_detail=off", "work_detail=99999", "max-mib=unlimited", "removal=yes", "control=5", "nope=1"} {
		if _, _, err := changeRecords(stored, []string{bad}, true); err == nil {
			t.Error(bad, "was taken")
		}
	}
	if _, _, err := changeRecords(stored, []string{"work_detail=5"}, false); err == nil || !strings.Contains(err.Error(), "update") {
		t.Fatal(err)
	}
}

func TestRecordsOnAConnection(t *testing.T) {
	five := 5
	f := &farManager{policy: historypolicy.Policy{RawMiB: 30, WindowMiB: 7, Categories: map[historypolicy.Category]historypolicy.CategoryPolicy{historypolicy.CategoryWorkDiff: {Events: &five}}}}
	state := f.serve(t)
	run := func(args ...string) xlitest.Result {
		return xlitest.Run(t, newRoot(state), append([]string{"--endpoint", "far", "manager", "records"}, args...)...)
	}
	if got := run("ls"); got.Err != nil || !strings.Contains(got.Stdout, "work_detail") || !strings.Contains(got.Stdout, "32 MiB") || !strings.Contains(got.Stdout, "not recorded") || !strings.Contains(got.Stderr, "--apply-to-existing") {
		t.Fatal(got)
	}
	if got := run("set", "work_detail=16"); got.Err == nil || !strings.Contains(got.Err.Error(), "permanently removed") || !strings.Contains(got.Stderr, "work_detail: 32 MiB → 16 MiB") || len(f.take()) != 0 {
		t.Fatal(got)
	}
	got := run("set", "--yes", "work_detail=16")
	if got.Err != nil || !strings.Contains(got.Stderr, "shelf: not applied. no answer") || !strings.Contains(got.Stderr, "1 stopped project(s)") || !strings.Contains(got.Stdout, "16 MiB") {
		t.Fatal(got)
	}
	// What was not named stays, and older sessions are not included unasked.
	if p := f.policy; p.RawMiB != 30 || p.WindowMiB != 7 || *p.Categories[historypolicy.CategoryWorkDiff].Events != 5 || p.ApplyToExisting {
		t.Fatalf("%+v", p)
	}
	f.take()
	if got := run("set", "--yes", "work_detail=16"); got.Err != nil || !strings.Contains(got.Stderr, "Nothing changes") || len(f.take()) != 0 {
		t.Fatal(got)
	}
	if got := run("set", "--yes", "--apply-to-existing"); got.Err != nil || !f.policy.ApplyToExisting {
		t.Fatal(got)
	}
	if got := run("set"); got.Err == nil {
		t.Fatal("set nothing")
	}
}

// A command that is given another machine works on that one or refuses. It does
// not do it here.
func TestAnEndpointIsHonouredOrRefused(t *testing.T) {
	f := &farManager{}
	state := f.serve(t)
	for want, args := range map[string][]string{
		"start engine false": {"docker", "up"},
		"stop engine":        {"docker", "down"},
		"engine status":      {"docker", "status"},
		"account status b":   {"account", "status", "shared"},
		"patch account a":    {"account", "retire", "main"},
		"list bindings":      {"binding", "ls", "main"},
		"":                   {"account", "get", "main"},
	} {
		got := xlitest.Run(t, newRoot(state), append([]string{"--endpoint", "far"}, args...)...)
		if got.Err != nil || strings.Join(f.take(), ",") != want {
			t.Errorf("%v: %v", args, got)
		}
	}
	for _, args := range [][]string{
		{"docker", "sync"},
		{"account", "login", "shared"},
		{"project", "stop", "web"},
		{"project", "up", "."},
		{"project", "erase", "--yes", "web"},
		{"github", "sync"},
		{"gitconfig", "sync"},
		{"purge", "--dry-run"},
		{"uninstall"},
		{"install"},
		{"install", "--recreate"},
		{"use"},
		{"use", "@edge"},
		{"self-update"},
		{"self-update", "status"},
		{"self-update", "apply", "--server"},
		{"self-update", "retry", "--server", "--project", "web"},
		{"manager", "update", "image:tag"},
		{"manager", "rollback"},
		{"manager", "logs"},
		{"manager", "doctor"},
		{"project", "logs", "web"},
		{"config", "files", "ls"},
		{"config", "files", "add", "/src", "/dst"},
		{"config", "files", "remove", "/dst"},
		{"edit", "share", "CLAUDE.md"},
		{"edit", "docker-compose"},
		{"web", "up"},
		{"web", "down"},
		{"web", "status"},
		{"web", "serve"},
		{"web", "join", "https://hub.example"},
		{"web", "config-editor"},
		{"expose"},
		{"expose", "up"},
		{"expose", "status"},
		{"expose", "ca"},
	} {
		for _, endpoint := range []string{"far", "tcp://127.0.0.1:1", "nonsense"} {
			got := xlitest.Run(t, newRoot(state), append([]string{"--endpoint", endpoint}, args...)...)
			if got.Err == nil || !strings.Contains(got.Err.Error(), endpoint) || strings.Contains(got.Err.Error(), "not installed") {
				t.Errorf("%s %v: %v", endpoint, args, got.Err)
			}
		}
		t.Setenv("CXZ_ENDPOINT", "far")
		if got := xlitest.Run(t, newRoot(state), args...); got.Err == nil || !strings.Contains(got.Err.Error(), "CXZ_ENDPOINT") {
			t.Errorf("%v: %v", args, got.Err)
		}
		t.Setenv("CXZ_ENDPOINT", "")
	}
	// This machine by name is this machine.
	if got := xlitest.Run(t, newRoot(state), "--endpoint", "local://", "project", "stop", "web"); got.Err == nil || !strings.Contains(got.Err.Error(), "not installed") {
		t.Error(got.Err)
	}
	if got := xlitest.Run(t, newRoot(state), "--endpoint", "far", "account", "login", "shared"); !strings.Contains(got.Err.Error(), "cxz --endpoint far ai login") {
		t.Error(got.Err)
	}
	if calls := f.take(); len(calls) != 0 {
		t.Error("refused after", calls)
	}
}

func TestSessionResumeAsksForTheLoginItWasLeftAt(t *testing.T) {
	f := &farManager{}
	state := f.serve(t)
	if got := xlitest.Run(t, newRoot(state), "session", "resume", "far::lamp"); got.Err == nil || !strings.Contains(got.Err.Error(), "on a terminal") || strings.Contains(got.Err.Error(), "account login") {
		t.Fatal(got.Err)
	}
	f.take()
	seen, err := onPty(t, func(ctx context.Context, tty *os.File) error {
		root := newRoot(state)
		root.ReadCloser, root.Writer, root.ErrWriter = tty, tty, tty
		return root.Run(ctx, []string{"session", "resume", "far::lamp"})
	}, func(master *os.File, seen string) bool {
		if !strings.Contains(seen, "Paste code > ") {
			return false
		}
		time.Sleep(100 * time.Millisecond)
		master.WriteString("code\n")
		return true
	})
	// By the account's name, not by the profile the refusal names.
	if calls := f.take(); err != nil || len(calls) != 3 || !strings.HasPrefix(calls[1], "login main ") {
		t.Fatalf("%q %v %q", calls, err, seen)
	}
}

func TestSessionEraseForgetsTheDraft(t *testing.T) {
	f := &farManager{}
	state := f.serve(t)
	drafts := filepath.Join(state, "drafts")
	os.Mkdir(drafts, 0700)
	mine, other := filepath.Join(drafts, lampID+".json"), filepath.Join(drafts, deskID+".json")
	for _, path := range []string{mine, other} {
		if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := xlitest.Run(t, newRoot(state), "session", "erase", "--yes", "far::lamp"); got.Err != nil || got.Stderr != "" {
		t.Fatal(got)
	}
	if _, err := os.Stat(mine); !os.IsNotExist(err) {
		t.Fatal("the draft stayed", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal(err)
	}
}
