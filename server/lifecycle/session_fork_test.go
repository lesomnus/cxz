package lifecycle

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

type forkFixture struct {
	titleFixture
	request *api.SessionForkInput
	// forked runs once the runtime has the child and its caller does not yet.
	forked func()
}

func (f *forkFixture) ForkSession(_ context.Context, r *api.SessionForkInput) (*api.Session, error) {
	f.request = r
	if r.RunId != f.sessions[0].RunId {
		return nil, status.Error(codes.FailedPrecondition, "stale run_id")
	}
	child := proto.Clone(f.sessions[0]).(*api.Session)
	child.Id = "child"
	child.CreateId = r.ClientId
	child.State = "stopped"
	child.RunId = ""
	if r.ProjectId != "" {
		child.ProjectId, child.Account, child.AuthBackend, child.AuthBinding = r.ProjectId, r.Account, r.AuthBackend, r.AuthBinding
	}
	child.CreatedAt = time.Now().UnixMilli()
	f.sessions = append(f.sessions, child)
	if f.forked != nil {
		f.forked()
	}
	return child, nil
}

func TestForkResolvesSourceAndPublishesChildWithSameResourceEdges(t *testing.T) {
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "fork.db"), MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := &forkFixture{titleFixture: titleFixture{fixture: fixture{p: &api.Project{Id: "project", Workspace: "/workspace", Name: "Project"}}, sessions: []*api.Session{{Id: "parent", ProjectId: "project", Title: "Conversation", Agent: "codex", Model: "selected-model", Account: "work", AuthBackend: accounts.BrokeredAccessToken, AuthBinding: accounts.BindingID("project", "work", accounts.BrokeredAccessToken), CreateId: "parent-create", RunId: "parent-run", State: "idle", CreatedAt: time.Now().UnixMilli()}}}}
	stack, err := Build(t.Context(), db, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	source, err := stack.Session().Get(t.Context(), resource.SessionGetRequest_builder{Ref: sessionRef("parent"), Select: resource.SessionSelect_builder{All: ptr(true), Project: resource.ProjectSelect_builder{All: ptr(true)}.Build(), Account: resource.AccountSelect_builder{All: ptr(true)}.Build(), AuthBinding: resource.AuthBindingSelect_builder{All: ptr(true)}.Build()}.Build()}.Build())
	if err != nil {
		t.Fatal(err)
	}
	child, err := stack.Session().Fork(t.Context(), resource.SessionForkRequest_builder{Ref: resource.SessionRef_builder{Alias: ptr(source.GetAlias())}.Build(), RunId: ptr("parent-run"), ClientId: ptr("fork-key")}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if f.request.SessionId != "parent" || f.request.ClientId != "fork-key" || child.GetRuntimeId() != "child" || child.GetAlias() == source.GetAlias() || child.GetModel() != source.GetModel() || child.GetName() != source.GetName() {
		t.Fatal("fork mapping/publishing failed", f.request, child)
	}
	child, err = stack.Session().Get(t.Context(), resource.SessionGetRequest_builder{Ref: sessionRef("child"), Select: resource.SessionSelect_builder{All: ptr(true), Project: resource.ProjectSelect_builder{All: ptr(true)}.Build(), Account: resource.AccountSelect_builder{All: ptr(true)}.Build(), AuthBinding: resource.AuthBindingSelect_builder{All: ptr(true)}.Build()}.Build()}.Build())
	if err != nil || projectid.String(child.GetProject().GetId()) != projectid.String(source.GetProject().GetId()) || child.GetAccount().GetAlias() != source.GetAccount().GetAlias() || child.GetAuthBinding().GetBindingId() != source.GetAuthBinding().GetBindingId() {
		t.Fatal("fork lost resource edges", child, err)
	}
	if child.GetStatus().GetState() != "stopped" || child.GetStatus().GetRunId() != "" {
		t.Fatal("fork did not publish a stopped session", child)
	}
}

func TestForkKeepsAnotherAccountsRecordsApart(t *testing.T) {
	for _, tc := range []struct {
		name           string
		switched, onto bool
		// swept is whether a sweep finds the child before Fork publishes it.
		swept bool
	}{
		{name: "same account, never switched"},
		{name: "same account, switched", switched: true},
		{name: "same account, switched, swept", switched: true, swept: true},
		{name: "another account", onto: true},
		{name: "another account, swept", onto: true, swept: true},
		{name: "another account, switched", onto: true, switched: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "fork.db"), MaxOpenConns: 1}).Open(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			backend := accounts.BrokeredAccessToken
			session := func(id, account string) *api.Session {
				return &api.Session{Id: id, ProjectId: "project", Title: id, Agent: "codex", Account: account, AuthBackend: backend, AuthBinding: accounts.BindingID("project", account, backend), CreateId: id + "-create", RunId: id + "-run", State: "stopped", CreatedAt: time.Now().Add(-time.Hour).UnixMilli()}
			}
			f := &forkFixture{titleFixture: titleFixture{fixture: fixture{p: &api.Project{Id: "project", Workspace: "/workspace", Name: "Project"}}, sessions: []*api.Session{session("parent", "work"), session("other", "personal")}}}
			stack, err := Build(t.Context(), db, f, nil)
			if err != nil {
				t.Fatal(err)
			}
			read := func(id string) *resource.Session {
				v, err := stack.Session().Get(t.Context(), resource.SessionGetRequest_builder{Ref: sessionRef(id), Select: resource.SessionSelect_builder{All: ptr(true), Account: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build()}.Build())
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			read("parent")
			bound := time.Now().Add(-time.Minute).UTC().Truncate(time.Millisecond)
			if tc.switched {
				if _, err = db.ExecContext(t.Context(), `UPDATE session SET date_account_bound=? WHERE id=?`, bound, projectid.String(resourceID(8, "parent"))); err != nil {
					t.Fatal(err)
				}
			}
			if tc.swept {
				f.forked = func() {
					if err := layerOf(t, stack).sync(t.Context()); err != nil {
						t.Error(err)
					}
				}
			}
			request := resource.SessionForkRequest_builder{Ref: sessionRef("parent"), RunId: ptr("parent-run"), ClientId: ptr("fork-key")}
			account := "work"
			if tc.onto {
				account = "personal"
				request.Project, request.Account = projectRef("project"), accountRef(account)
			}
			if _, err = stack.Session().Fork(t.Context(), request.Build()); err != nil {
				t.Fatal(err)
			}
			child := read("child")
			if child.GetAccount().GetAlias() != account {
				t.Fatal("the child is on another account", child.GetAccount())
			}
			switch at := child.GetDateAccountBound().AsTime(); {
			case tc.onto:
				if !child.HasDateAccountBound() || !at.Equal(child.GetDateCreated().AsTime()) {
					t.Fatal("the source's records count for the child's account", child)
				}
			case tc.switched:
				if !child.HasDateAccountBound() || !at.Equal(bound) {
					t.Fatal("the child lost when its account was switched to", child)
				}
			case child.HasDateAccountBound():
				t.Fatal("the child's own account was taken for another", child)
			}
		})
	}
}
