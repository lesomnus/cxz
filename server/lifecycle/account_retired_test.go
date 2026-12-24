package lifecycle

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/auxiliary"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// retiredRuntime counts what reached it for something new.
type retiredRuntime struct {
	forkFixture
	asked []string
}

func (f *retiredRuntime) ask(what string) { f.asked = append(f.asked, what) }
func (f *retiredRuntime) Get(_ context.Context, r *api.SessionRef) (*api.Session, error) {
	for _, v := range f.sessions {
		if v.Id == r.Id {
			return v, nil
		}
	}
	return nil, status.Error(codes.NotFound, "session not found")
}
func (f *retiredRuntime) Resume(_ context.Context, r *api.Control) (*api.Session, error) {
	return f.Get(context.Background(), &api.SessionRef{Id: r.SessionId})
}
func (f *retiredRuntime) Create(_ context.Context, r *api.CreateRequest) (*api.Session, error) {
	s := &api.Session{Id: core.SessionID(r.ClientId), ProjectId: "project", Agent: r.Agent, Account: r.Account, AuthBackend: r.AuthBackend, AuthBinding: r.AuthBinding, CreateId: r.ClientId, State: "idle", RunId: "first-run", CreatedAt: 1}
	f.sessions = append(f.sessions, s)
	return s, nil
}
func (f *retiredRuntime) History(context.Context, *api.WatchRequest) (*api.EventBatch, error) {
	return &api.EventBatch{Events: []*api.Event{{Seq: 1, Kind: "assistant", Text: "still here"}}}, nil
}
func (f *retiredRuntime) SwitchSessionAccount(_ context.Context, r *api.SessionAccountInput) (*api.Session, error) {
	f.ask("switch")
	return f.Get(context.Background(), &api.SessionRef{Id: r.SessionId})
}
func (f *retiredRuntime) AuxSetConfig(_ context.Context, in *api.AuxSetConfigInput) (*api.AuxConfigReply, error) {
	f.ask("aux config")
	return &api.AuxConfigReply{Profiles: in.Profiles}, nil
}
func (f *retiredRuntime) AuxLoginInfo(_ context.Context, in *api.AuxLoginInfoInput) (*api.AuxLoginInfoReply, error) {
	f.ask("login info")
	return &api.AuxLoginInfoReply{Account: in.Account, Agent: in.Agent, Backend: in.Backend}, nil
}
func (f *retiredRuntime) LoginSession(context.Context, accounts.SessionLogin) (accounts.SessionLoginResult, error) {
	f.ask("session login")
	return accounts.SessionLoginResult{}, nil
}
func (f *retiredRuntime) AuxiliaryLogin(context.Context, auxiliary.Profile, io.Reader, io.Writer, io.Writer) error {
	f.ask("auxiliary login")
	return nil
}
func (f *retiredRuntime) ImportArchive(context.Context, string, string, sessionarchive.Recv) (*api.Session, error) {
	f.ask("import")
	return nil, status.Error(codes.Aborted, "reached the runtime")
}
func (f *retiredRuntime) AccountStatus(context.Context, string, string, string) (accounts.AuthStatus, error) {
	return accounts.AuthStatus{State: "login_required", Scope: "account", CanLogin: true}, nil
}
func (f *retiredRuntime) LogoutAccount(context.Context, string, string, string) error { return nil }

// oneSided is a stream whose client says what is in it and then hangs up.
type oneSided[In, Out any] struct {
	grpc.ServerStream
	ctx context.Context
	in  []*In
}

func (s *oneSided[In, Out]) Context() context.Context { return s.ctx }
func (s *oneSided[In, Out]) Send(*Out) error          { return nil }
func (s *oneSided[In, Out]) SendAndClose(*Out) error  { return nil }
func (s *oneSided[In, Out]) Recv() (*In, error) {
	if len(s.in) == 0 {
		return nil, io.EOF
	}
	v := s.in[0]
	s.in = s.in[1:]
	return v, nil
}

func setRetired(t *testing.T, stack resource.Server, alias string, retired bool) *resource.Account {
	t.Helper()
	a := wholeAccount(t, stack, alias)
	out, err := stack.Account().Patch(t.Context(), resource.AccountPatchRequest_builder{Ref: accountRef(alias), Retired: &retired, DateUpdated: a.GetDateUpdated()}.Build())
	if err != nil || out.GetRetired() != retired {
		t.Fatal(out, err)
	}
	return out
}

func TestARetiredAccountStartsNothingNewAndKeepsWhatItHas(t *testing.T) {
	ctx := t.Context()
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "retired.db"), MaxOpenConns: 1}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	session := func(id, account string) *api.Session {
		return &api.Session{Id: id, ProjectId: "project", Title: id, Agent: "claude", Account: account, AuthBackend: accounts.ProjectLocalOAuth, AuthBinding: accounts.BindingID("project", account, accounts.ProjectLocalOAuth), CreateId: id + "-create", RunId: id + "-run", State: "stopped", CreatedAt: time.Now().UnixMilli()}
	}
	f := &retiredRuntime{forkFixture: forkFixture{titleFixture: titleFixture{fixture: fixture{p: &api.Project{Id: "project", Workspace: "/workspace", Name: "Project"}}, sessions: []*api.Session{session("kept", "work"), session("elsewhere", "personal")}}}}
	stack, err := Build(ctx, db, f, nil, Options{Manager: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stack.Session().List(ctx, &resource.SessionListRequest{}); err != nil {
		t.Fatal(err)
	}
	binding := bindingRef(accounts.BindingID("project", "work", accounts.ProjectLocalOAuth))
	add := func(client string) (*resource.Session, error) {
		return stack.Session().Add(ctx, resource.SessionAddRequest_builder{Project: projectRef("project"), Account: accountRef("work"), AuthBinding: binding, ClientId: client}.Build())
	}
	made, err := add("made-before")
	if err != nil {
		t.Fatal(err)
	}
	installation := layerOf(t, stack).Installation()
	login := func() *oneSided[resource.ProjectLoginRequest, resource.ProjectLoginOutput] {
		return &oneSided[resource.ProjectLoginRequest, resource.ProjectLoginOutput]{ctx: ctx}
	}
	summary := resource.AuxKind_AUX_KIND_SUMMARY
	aux := func(enabled bool) error {
		_, err := installation.SaveAgents(ctx, resource.SaveAgentsRequest_builder{Account: ptr("work"), Profiles: []*resource.AgentProfile{resource.AgentProfile_builder{Kind: &summary, Enabled: &enabled, Model: ptr("model")}.Build()}}.Build())
		return err
	}
	// Every way there is to choose an account for something new.
	entries := map[string]func() error{
		"binding": func() error {
			_, err := stack.AuthBinding().Add(ctx, resource.AuthBindingAddRequest_builder{Project: projectRef("project"), Account: accountRef("work")}.Build())
			return err
		},
		"session": func() error { _, err := add("made-after"); return err },
		"fork": func() error {
			_, err := stack.Session().Fork(ctx, resource.SessionForkRequest_builder{Ref: sessionRef("kept"), RunId: ptr("kept-run"), ClientId: ptr("fork")}.Build())
			return err
		},
		"fork onto it": func() error {
			_, err := stack.Session().Fork(ctx, resource.SessionForkRequest_builder{Ref: sessionRef("elsewhere"), RunId: ptr("kept-run"), ClientId: ptr("fork-onto"), Project: projectRef("project"), Account: accountRef("work")}.Build())
			return err
		},
		"switch to it": func() error {
			_, err := stack.Session().SwitchAccount(ctx, resource.SessionSwitchAccountRequest_builder{Ref: sessionRef("elsewhere"), Account: accountRef("work")}.Build())
			return err
		},
		"import": func() error {
			return stack.Session().Import(&oneSided[resource.Archive, resource.Session]{ctx: ctx, in: []*resource.Archive{
				resource.Archive_builder{Target: resource.ArchiveTarget_builder{Project: projectRef("project"), Account: accountRef("work"), ClientId: ptr("import")}.Build()}.Build(),
				resource.Archive_builder{Header: resource.ArchiveHeader_builder{Version: ptr(uint32(sessionarchive.Version)), Manifest: []byte(`{"kind":"claude"}`)}.Build()}.Build(),
				resource.Archive_builder{Account: resource.ArchiveAccount_builder{Alias: ptr("work"), Agent: ptr("claude"), AuthBackend: ptr(accounts.ProjectLocalOAuth)}.Build()}.Build(),
			}})
		},
		"AI task": func() error { return aux(true) },
		"session login": func() error {
			s := login()
			s.in = []*resource.ProjectLoginRequest{resource.ProjectLoginRequest_builder{Ref: projectRef("project"), Account: accountRef("work"), SessionKey: ptr("kept-create")}.Build()}
			return stack.Project().SessionLogin(s)
		},
		"account login": func() error {
			s := login()
			s.in = []*resource.ProjectLoginRequest{resource.ProjectLoginRequest_builder{Account: accountRef("work")}.Build()}
			return stack.Project().AuxiliaryLogin(s)
		},
		"where to log in": func() error { _, err := stack.Account().LoginInfo(ctx, accountRef("work")); return err },
	}
	refused := func(err error) bool {
		return status.Code(err) == codes.FailedPrecondition && strings.Contains(err.Error(), "account work is retired")
	}

	before := wholeAccount(t, stack, "work")
	setRetired(t, stack, "work", true)
	for name, enter := range entries {
		f.asked, f.request = nil, nil
		if err := enter(); !refused(err) {
			t.Errorf("%s: a retired account was taken: %v", name, err)
		}
		if len(f.asked) != 0 || f.request != nil {
			t.Errorf("%s: the runtime was asked before the refusal: %v", name, f.asked)
		}
	}
	page, err := stack.Account().List(ctx, &resource.AccountListRequest{})
	if err != nil || len(page.GetItems()) != 2 {
		t.Fatal(page, err)
	}
	for _, a := range page.GetItems() {
		if a.GetRetired() != (a.GetAlias() == "work") {
			t.Fatal("not listed as it is", a)
		}
	}
	if st, err := stack.Account().Status(ctx, accountRef("work")); err != nil || st.GetCanLogin() || !strings.Contains(st.GetMessage(), "retired") {
		t.Fatal("status offers a login", st, err)
	}
	// A task that names it can still be turned off.
	if err := aux(false); err != nil {
		t.Fatal(err)
	}

	// What it has is as it was: listed, read, resumed, and a creation that is
	// asked for again answers the session it made.
	v, err := stack.Session().Get(ctx, resource.SessionGetRequest_builder{Ref: sessionRef("kept"), Select: resource.SessionSelect_builder{All: ptr(true), Account: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build()}.Build())
	if err != nil || string(v.GetAccount().GetId()) != string(before.GetId()) || !v.GetAccount().GetRetired() {
		t.Fatal(v, err)
	}
	history, err := stack.Session().History(ctx, resource.SessionEventsRequest_builder{Ref: sessionRef("kept")}.Build())
	if err != nil || len(history.GetEvents()) != 1 {
		t.Fatal(history, err)
	}
	if _, err = stack.Session().Resume(ctx, resource.SessionControl_builder{Ref: sessionRef("kept"), RunId: ptr("kept-run"), ClientId: ptr("resume")}.Build()); err != nil {
		t.Fatal("an existing session does not open", err)
	}
	if again, err := add("made-before"); err != nil || string(again.GetId()) != string(made.GetId()) {
		t.Fatal("creation retry", again, err)
	}
	if started, err := stack.Session().Start(ctx, resource.SessionControl_builder{Ref: sessionRef(made.GetRuntimeId()), ClientId: ptr("start")}.Build()); err != nil || started.GetStatus().GetState() != "idle" {
		t.Fatal("a session made before does not start", started, err)
	}
	// It can go where it is still allowed to.
	f.asked = nil
	if _, err = stack.Session().SwitchAccount(ctx, resource.SessionSwitchAccountRequest_builder{Ref: sessionRef("kept"), Account: accountRef("personal")}.Build()); err != nil {
		t.Fatal("a session could not leave a retired account", err)
	}

	setRetired(t, stack, "work", false)
	for name, enter := range entries {
		if err := enter(); refused(err) {
			t.Errorf("%s: refused after the account was restored: %v", name, err)
		}
	}
	if len(f.asked) == 0 {
		t.Fatal("nothing reached the runtime once restored")
	}
}

func TestAnAccountCanArriveRetiredAndIsErasedLikeAnyOther(t *testing.T) {
	f, stack, _ := accountEraseStack(t)
	a, err := stack.Account().Add(t.Context(), resource.AccountAddRequest_builder{Alias: "past", Agent: "claude", ProfileKey: ptr("past"), Retired: ptr(true)}.Build())
	if err != nil || !a.GetRetired() {
		t.Fatal(a, err)
	}
	// Asking for it again does not bring it back.
	if a, err = stack.Account().Add(t.Context(), resource.AccountAddRequest_builder{Alias: "past", Agent: "claude", ProfileKey: ptr("past")}.Build()); err != nil || !a.GetRetired() {
		t.Fatal(a, err)
	}
	setRetired(t, stack, "work", true)
	if len(f.purged) != 0 || len(f.accounts) != 0 {
		t.Fatal("retiring erased something", f.purged, f.accounts)
	}
	if out, err := stack.Account().Erase(t.Context(), accountRef("work")); err != nil || !out.GetErased() || len(f.purged) != 2 {
		t.Fatal(out, err, f.purged)
	}
}
