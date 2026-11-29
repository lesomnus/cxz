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
)

// An account on another connection is the same account when its alias is: the
// resource id is derived from the profile key, so both installations name it
// identically without being told. What has to travel is what cannot be derived
// -- the metadata, and the pin that says which provider account the alias
// means. A credential never travels; the arriving side logs in for itself.
func TestAccountCrossesConnectionsWithItsPinAndNothingElse(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	open := func(t *testing.T) resource.Server {
		db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db"), MaxOpenConns: 1}).Open(ctx)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		f := &fixture{p: &api.Project{Id: "project", Name: "workspace", Workspace: "/workspace", State: "running"}}
		stack, err := Build(ctx, db, f, nil, Options{Manager: true})
		if err != nil {
			t.Fatal(err)
		}
		return stack
	}
	here, there := open(t), open(t)

	// On the first connection the account logs in and takes a pin.
	added, err := here.Account().Add(ctx, resource.AccountAddRequest_builder{Alias: "work1", Name: "Work", Desc: "the one", Agent: "claude", AuthBackend: accounts.ProjectLocalOAuth}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if added.GetLoginIdentity() != "" {
		t.Fatal("a new account came out already pinned", added.GetLoginIdentity())
	}
	pinned, err := here.Account().Patch(ctx, resource.AccountPatchRequest_builder{
		Ref: resource.AccountRef_builder{Id: added.GetId()}.Build(), LoginIdentity: ptr("an-opaque-token"), DateUpdated: added.GetDateUpdated(),
	}.Build())
	if err != nil {
		t.Fatal(err)
	}

	// Carrying it across is reading one and adding the other: no new call, and
	// nothing in the request can hold a secret.
	arrived, err := there.Account().Add(ctx, resource.AccountAddRequest_builder{
		Alias: pinned.GetAlias(), Name: pinned.GetName(), Desc: pinned.GetDesc(),
		Agent: pinned.GetAgent(), AuthBackend: pinned.GetAuthBackend(),
		LoginIdentity: ptr(pinned.GetLoginIdentity()),
	}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if string(arrived.GetId()) != string(pinned.GetId()) {
		t.Fatal("the same alias did not name the same account on both connections")
	}
	if arrived.GetLoginIdentity() != "an-opaque-token" {
		t.Fatal("the pin did not cross", arrived.GetLoginIdentity())
	}
	if arrived.GetName() != "Work" || arrived.GetDesc() != "the one" {
		t.Fatal("the metadata did not cross", arrived.GetName(), arrived.GetDesc())
	}
	// That no credential crossed is structural rather than observed: an Account
	// has no field that could hold one -- "Secrets never enter resource fields"
	// -- so the request that carried this one across could not have. What the
	// arriving side has is a name, a backend and a pin, and it logs in itself.
	if arrived.GetAgent() != "claude" || arrived.GetAuthBackend() != accounts.ProjectLocalOAuth {
		t.Fatal("the account arrived describing a different login shape", arrived.GetAgent(), arrived.GetAuthBackend())
	}
}
