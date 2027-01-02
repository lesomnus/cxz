package lifecycle

import (
	"bytes"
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
)

// A fork can be told where its child goes and what to call it. Empty is what a
// fork has always meant -- the same project, the parent's title, a word the
// server picks -- so the fields are only read when they are given.
func TestForkTakesAProjectAnAccountATitleAndAnAlias(t *testing.T) {
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "fork.db"), MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	parent := &api.Session{
		Id: "parent", ProjectId: "project", Title: "Conversation", Agent: "claude",
		Model: "selected-model", Account: "work", AuthBackend: accounts.ProjectLocalOAuth,
		AuthBinding: accounts.BindingID("project", "work", accounts.ProjectLocalOAuth),
		CreateId:    "parent-create", RunId: "parent-run", State: "idle", CreatedAt: time.Now().UnixMilli(),
	}
	f := &forkFixture{titleFixture: titleFixture{fixture: fixture{p: &api.Project{Id: "project", Workspace: "/workspace", Name: "Project"}}, sessions: []*api.Session{parent}}}
	stack, err := Build(t.Context(), db, f, nil, Options{Manager: true})
	if err != nil {
		t.Fatal(err)
	}
	elsewhere, err := stack.Project().Add(t.Context(), resource.ProjectAddRequest_builder{Workspace: "/elsewhere", Name: "Elsewhere"}.Build())
	if err != nil {
		t.Fatal(err)
	}
	away, err := stack.Account().Add(t.Context(), resource.AccountAddRequest_builder{Alias: "away", Agent: "claude", AuthBackend: accounts.ProjectLocalOAuth}.Build())
	if err != nil {
		t.Fatal(err)
	}

	t.Run("a project and account place the child", func(t *testing.T) {
		child, err := stack.Session().Fork(t.Context(), resource.SessionForkRequest_builder{
			Ref: sessionRef("parent"), RunId: ptr("parent-run"), ClientId: ptr("placed"),
			Project: resource.ProjectRef_builder{Id: elsewhere.GetId()}.Build(),
			Account: resource.AccountRef_builder{Id: away.GetId()}.Build(),
			Name:    ptr("A different thread"), Alias: ptr("offshoot"),
		}.Build())
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(child.GetProject().GetId(), elsewhere.GetId()) || !bytes.Equal(child.GetAccount().GetId(), away.GetId()) || child.GetAlias() != "offshoot" {
			t.Fatal("the child is not where it was asked for", child)
		}
		// The workspace is whatever the target project says it is; the point
		// is that both came from the target rather than from the source.
		if f.request.ProjectId == "" || f.request.Workspace != elsewhere.GetWorkspace() {
			t.Fatal("the target project did not reach the runtime", f.request)
		}
		if projectid.Same(f.request.ProjectId, "project") {
			t.Fatal("the fork went to the source's project", f.request.ProjectId)
		}
		if f.request.Account != "away" || f.request.AuthBackend != accounts.ProjectLocalOAuth {
			t.Fatal("the target account did not reach the runtime", f.request)
		}
		// Computed from the project and account it is going to, not inherited.
		if f.request.AuthBinding != accounts.BindingID(f.request.ProjectId, "away", accounts.ProjectLocalOAuth) {
			t.Fatal("the binding was not recomputed for the target", f.request.AuthBinding)
		}
		if f.request.Title != "A different thread" {
			t.Fatal("the title did not reach the runtime", f.request.Title)
		}
	})

	t.Run("what the child could not be registered under is refused before it is made", func(t *testing.T) {
		if _, err := stack.Session().Fork(t.Context(), resource.SessionForkRequest_builder{Ref: sessionRef("parent"), RunId: ptr("parent-run"), ClientId: ptr("beside")}.Build()); err != nil {
			t.Fatal(err)
		}
		before := f.request
		for client, alias := range map[string]string{"beside": "", "named": "offshoot"} {
			_, err := stack.Session().Fork(t.Context(), resource.SessionForkRequest_builder{
				Ref: sessionRef("parent"), RunId: ptr("parent-run"), ClientId: &client, Alias: &alias,
				Project: resource.ProjectRef_builder{Id: elsewhere.GetId()}.Build(),
				Account: resource.AccountRef_builder{Id: away.GetId()}.Build(),
			}.Build())
			if status.Code(err) != codes.AlreadyExists || f.request != before {
				t.Fatal(client, alias, err)
			}
		}
	})

	t.Run("an account for another agent is refused", func(t *testing.T) {
		other, err := stack.Account().Add(t.Context(), resource.AccountAddRequest_builder{Alias: "codexish", Agent: "codex", AuthBackend: accounts.BrokeredAccessToken}.Build())
		if err != nil {
			t.Fatal(err)
		}
		_, err = stack.Session().Fork(t.Context(), resource.SessionForkRequest_builder{
			Ref: sessionRef("parent"), RunId: ptr("parent-run"), ClientId: ptr("wrong-agent"),
			Project: resource.ProjectRef_builder{Id: elsewhere.GetId()}.Build(),
			Account: resource.AccountRef_builder{Id: other.GetId()}.Build(),
		}.Build())
		if status.Code(err) != codes.InvalidArgument {
			t.Fatal("a claude conversation was placed on a codex account", err)
		}
	})

	t.Run("a project without an account is refused", func(t *testing.T) {
		_, err := stack.Session().Fork(t.Context(), resource.SessionForkRequest_builder{
			Ref: sessionRef("parent"), RunId: ptr("parent-run"), ClientId: ptr("half"),
			Project: resource.ProjectRef_builder{Id: elsewhere.GetId()}.Build(),
		}.Build())
		if status.Code(err) != codes.InvalidArgument {
			t.Fatal("a project with no account to use there was accepted", err)
		}
	})

	t.Run("an alias that cannot be stored is refused before anything runs", func(t *testing.T) {
		before := f.request
		_, err := stack.Session().Fork(t.Context(), resource.SessionForkRequest_builder{
			Ref: sessionRef("parent"), RunId: ptr("parent-run"), ClientId: ptr("bad-alias"), Alias: ptr("No"),
		}.Build())
		if status.Code(err) != codes.InvalidArgument {
			t.Fatal("an invalid alias was accepted", err)
		}
		if f.request != before {
			t.Fatal("the runtime was asked to fork for an alias that could not be stored")
		}
	})

	t.Run("empty means what a fork has always meant", func(t *testing.T) {
		child, err := stack.Session().Fork(t.Context(), resource.SessionForkRequest_builder{
			Ref: sessionRef("parent"), RunId: ptr("parent-run"), ClientId: ptr("plain"),
		}.Build())
		if err != nil {
			t.Fatal(err)
		}
		if f.request.ProjectId != "" || f.request.Account != "" || f.request.Title != "" {
			t.Fatal("a plain fork carried a placement", f.request)
		}
		if child.GetName() != "Conversation" {
			t.Fatal("the child did not keep the parent's title", child.GetName())
		}
		if child.GetAlias() == "" || child.GetAlias() == "plain" {
			t.Fatal("the child was not given a generated alias", child.GetAlias())
		}
	})
}
