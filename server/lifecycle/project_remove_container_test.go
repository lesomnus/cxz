package lifecycle

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/configtrust"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/config"
	"google.golang.org/protobuf/proto"
)

type retainedProjectFixture struct{ deletionFixture }

func (f *retainedProjectFixture) History(_ context.Context, r *api.WatchRequest) (*api.EventBatch, error) {
	return &api.EventBatch{Events: []*api.Event{
		{SessionId: r.SessionId, Seq: 1, Kind: "input", Text: "Remember this conversation"},
		{SessionId: r.SessionId, Seq: 2, Kind: "text", Text: "An earlier response"},
	}}, nil
}

func TestRemovingAContainerRetainsSessions(t *testing.T) {
	ctx := context.Background()
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db"), MaxOpenConns: 1}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := &retainedProjectFixture{deletionFixture: deletionFixture{fixture: fixture{
		p: &api.Project{Id: "project", Workspace: "/work", Name: "work", State: "running"},
		s: &api.Session{Id: "session", ProjectId: "project", Workspace: "/work", Title: "Existing conversation", Agent: "claude", Account: "work", AuthBackend: accounts.ProjectLocalOAuth, State: "idle", RunId: "run", CreateId: "create", VendorId: "vendor-conversation", LastSeq: 2},
	}}}
	f.s.AuthBinding = accounts.BindingID(f.p.Id, f.s.Account, f.s.AuthBackend)
	stack, err := Build(ctx, db, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	getProject := func() *resource.Project {
		t.Helper()
		p, err := stack.Project().Get(ctx, resource.ProjectGetRequest_builder{Ref: projectRef("project"), Select: resource.ProjectSelect_builder{All: ptr(true)}.Build()}.Build())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	getSession := func() *resource.Session {
		t.Helper()
		s, err := stack.Session().Get(ctx, resource.SessionGetRequest_builder{Ref: sessionRef("session"), Select: resource.SessionSelect_builder{All: ptr(true)}.Build()}.Build())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	p, s := getProject(), getSession()
	historyRequest := resource.SessionEventsRequest_builder{Ref: resource.SessionRef_builder{Alias: ptr(s.GetAlias())}.Build()}.Build()
	history, err := stack.Session().History(ctx, historyRequest)
	if err != nil || len(history.GetEvents()) != 2 {
		t.Fatal(history, err)
	}
	if _, err := stack.Project().Remove(ctx, resource.ProjectControl_builder{Ref: projectRef("project"), ClientId: ptr("remove")}.Build()); err != nil || f.removals != 1 {
		t.Fatal(err, f.removals)
	}
	for _, phase := range []string{"remove", "up"} {
		if phase == "up" {
			if _, err := stack.Project().Start(ctx, resource.ProjectStartRequest_builder{Ref: projectRef("project"), ClientId: ptr("up")}.Build()); err != nil {
				t.Fatal(err)
			}
			// Creating a container cannot create a session -- that is the
			// point of the split -- so what is checked is that nothing else
			// did either.
			if f.up == nil || f.up.NewSession || f.resume != nil {
				t.Fatal("up must prepare the existing project without creating or resuming a session", f.up, f.resume)
			}
		}
		// Rebuild the resource stack to verify persistence and fresh runtime snapshots.
		stack, err = Build(ctx, db, f, nil)
		if err != nil {
			t.Fatal(err)
		}
		projects, err := stack.Project().List(ctx, &resource.ProjectListRequest{})
		if err != nil || len(projects.GetItems()) != 1 {
			t.Fatal(phase, "project disappeared", projects, err)
		}
		sessions, err := stack.Session().List(ctx, &resource.SessionListRequest{})
		if err != nil || len(sessions.GetItems()) != 1 {
			t.Fatal(phase, "session disappeared", sessions, err)
		}
		gotP, gotS := getProject(), getSession()
		if !bytes.Equal(gotP.GetId(), p.GetId()) || gotP.GetAlias() != p.GetAlias() || gotP.GetName() != p.GetName() {
			t.Fatal(phase, "project identity changed", gotP)
		}
		if !bytes.Equal(gotS.GetId(), s.GetId()) || gotS.GetRuntimeId() != s.GetRuntimeId() || gotS.GetAlias() != s.GetAlias() || gotS.GetName() != s.GetName() || gotS.GetStatus().GetVendorId() != s.GetStatus().GetVendorId() || gotS.GetStatus().GetState() != "stopped" {
			t.Fatal(phase, "session identity or saved conversation changed", gotS)
		}
		gotHistory, err := stack.Session().History(ctx, historyRequest)
		if err != nil || !proto.Equal(gotHistory, history) {
			t.Fatal(phase, "existing history unavailable", gotHistory, err)
		}
	}
	if _, err := stack.Session().Resume(ctx, resource.SessionControl_builder{Ref: historyRequest.GetRef(), RunId: ptr("run"), ClientId: ptr("resume")}.Build()); err != nil {
		t.Fatal("cannot resume the retained session", err)
	}
	if f.resume == nil || f.resume.SessionId != "session" {
		t.Fatal("resume did not reach the original runtime session", f.resume)
	}
}

func TestCheckingAProjectIsNoStart(t *testing.T) {
	ctx := t.Context()
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db"), MaxOpenConns: 1}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := &retainedProjectFixture{deletionFixture: deletionFixture{fixture: fixture{
		p: &api.Project{Id: "project", Workspace: "/work", Name: "work", State: "running", Config: "own.json"},
		s: &api.Session{Id: "session", ProjectId: "project", Workspace: "/work", Agent: "claude", Account: "work", AuthBackend: accounts.ProjectLocalOAuth, State: "idle", RunId: "run", CreateId: "create"},
	}}}
	f.s.AuthBinding = accounts.BindingID(f.p.Id, f.s.Account, f.s.AuthBackend)
	stack, err := Build(ctx, db, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stack.Project().List(ctx, &resource.ProjectListRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err = stack.Project().Check(ctx, resource.ProjectStartRequest_builder{Ref: projectRef("project"), Config: ptr("next.json"), TrustConfig: ptr(true)}.Build()); err != nil {
		t.Fatal(err)
	}
	if f.checked == nil || f.checked.Config != "next.json" || !f.checked.TrustConfig || f.up != nil || f.removals != 0 {
		t.Fatal(f.checked, f.up, f.removals)
	}
	f.refusal = (&configtrust.Required{Findings: []string{"x"}})
	if _, err = stack.Project().Check(ctx, resource.ProjectStartRequest_builder{Ref: projectRef("project")}.Build()); !configtrust.IsRequired(err) || f.checked.Config != "own.json" || f.checked.TrustConfig {
		t.Fatal(err, f.checked)
	}
}
