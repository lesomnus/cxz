package lifecycle

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type loginFixture struct {
	switchFixture
	loggedOut []string
	resumed   []string
}

func (f *loginFixture) AccountStatus(context.Context, string, string, string) (accounts.AuthStatus, error) {
	return accounts.AuthStatus{State: "ready", Scope: "account", Added: time.Unix(1_800_000_000, 0)}, nil
}
func (f *loginFixture) LogoutAccount(_ context.Context, account, _, _ string) error {
	f.loggedOut = append(f.loggedOut, account)
	return nil
}
func (f *loginFixture) Resume(ctx context.Context, r *api.Control) (*api.Session, error) {
	v, err := f.Get(ctx, &api.SessionRef{Id: r.SessionId})
	if err == nil {
		f.resumed = append(f.resumed, v.AuthBackend)
		v.State, v.RunId = "idle", v.RunId+"+"
	}
	return v, err
}

// An account that changes how it logs in takes its sessions along when they
// next start, and those that run are left alone.
func TestSessionsFollowHowTheirAccountLogsIn(t *testing.T) {
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "login.db"), MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	session := func(id, state string) *api.Session {
		return &api.Session{Id: id, ProjectId: "project", Title: id, Agent: "claude", Account: "work", AuthBackend: accounts.ProjectLocalOAuth, AuthBinding: accounts.BindingID("project", "work", accounts.ProjectLocalOAuth), CreateId: id + "-create", State: state, RunId: "run", CreatedAt: time.Now().UnixMilli()}
	}
	f := &loginFixture{switchFixture: switchFixture{titleFixture: titleFixture{fixture: fixture{p: &api.Project{Id: "project", Workspace: "/workspace", Name: "Project"}}, sessions: []*api.Session{session("still", "stopped"), session("busy", "idle")}}}}
	stack, err := Build(t.Context(), db, f, nil, Options{Manager: true})
	if err != nil {
		t.Fatal(err)
	}
	backend := func(id string) string {
		t.Helper()
		v, err := stack.Session().Get(t.Context(), resource.SessionGetRequest_builder{Ref: sessionRef(id), Select: resource.SessionSelect_builder{All: ptr(true), AuthBinding: resource.AuthBindingSelect_builder{All: ptr(true)}.Build()}.Build()}.Build())
		if err != nil {
			t.Fatal(err)
		}
		if v.HasDateAccountBound() {
			t.Fatal("another login of the same account counted as a switch", v)
		}
		return v.GetAuthBinding().GetAuthBackend()
	}
	backend("still") // The sessions make the account.
	change := func(to string) (*resource.Account, error) {
		return stack.Account().Patch(t.Context(), resource.AccountPatchRequest_builder{Ref: accountRef("work"), AuthBackend: &to, DateUpdated: wholeAccount(t, stack, "work").GetDateUpdated()}.Build())
	}
	start := func(id, run string) {
		t.Helper()
		if _, err := stack.Session().Start(t.Context(), resource.SessionControl_builder{Ref: sessionRef(id), RunId: &run, ClientId: ptr(id + run)}.Build()); err != nil {
			t.Fatal(err)
		}
	}

	stale := wholeAccount(t, stack, "work").GetDateUpdated()
	if a, err := change(accounts.BrokeredAccessToken); err != nil || a.GetAuthBackend() != accounts.BrokeredAccessToken || len(f.loggedOut) != 0 {
		t.Fatal(a, err, f.loggedOut)
	}
	if backend("still") != accounts.ProjectLocalOAuth || backend("busy") != accounts.ProjectLocalOAuth {
		t.Fatal("a session changed without being started")
	}
	start("busy", "run")
	if backend("busy") != accounts.ProjectLocalOAuth {
		t.Fatal("a running session changed")
	}
	start("still", "run")
	if backend("still") != accounts.BrokeredAccessToken || f.resumed[len(f.resumed)-1] != accounts.BrokeredAccessToken {
		t.Fatal("the session did not follow", f.resumed)
	}

	// Whoever saw another version does not take the token away.
	if _, err := stack.Account().Patch(t.Context(), resource.AccountPatchRequest_builder{Ref: accountRef("work"), AuthBackend: ptr(accounts.ProjectLocalOAuth), DateUpdated: stale}.Build()); status.Code(err) != codes.FailedPrecondition || len(f.loggedOut) != 0 {
		t.Fatal(err, f.loggedOut)
	}
	if _, err := change(accounts.ProjectLocalOAuth); err != nil || len(f.loggedOut) != 1 {
		t.Fatal("the token was not removed", err, f.loggedOut)
	}
	if _, err := change("api-key"); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	if got, err := stack.Account().Status(t.Context(), accountRef("work")); err != nil || got.GetDateAdded().GetSeconds() != 1_800_000_000 {
		t.Fatal(got, err)
	}
	codex, err := stack.Account().Add(t.Context(), resource.AccountAddRequest_builder{Alias: "other", Agent: "codex"}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stack.Account().Patch(t.Context(), resource.AccountPatchRequest_builder{Ref: accountRef("other"), AuthBackend: ptr(accounts.ProjectLocalOAuth), DateUpdated: codex.GetDateUpdated()}.Build()); status.Code(err) != codes.InvalidArgument {
		t.Fatal("a Codex account changed", err)
	}
}
