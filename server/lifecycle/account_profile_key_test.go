package lifecycle

import (
	"bytes"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func accountStack(t *testing.T) (resource.Server, *sql.DB) {
	t.Helper()
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db") + "?_pragma=foreign_keys(1)", MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	stack, err := Build(t.Context(), db, &fixture{p: &api.Project{Id: "project", Workspace: "/work"}}, nil, Options{Manager: true})
	if err != nil {
		t.Fatal(err)
	}
	return stack, db
}

func wholeAccount(t *testing.T, stack resource.Server, alias string) *resource.Account {
	t.Helper()
	a, err := stack.Account().Get(t.Context(), resource.AccountGetRequest_builder{Ref: accountRef(alias), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Two installations that never heard of each other hold the same account once
// they were given the same key, even where the alias alone would have made two:
// on one of them it was taken before.
func TestTheSameProfileKeyIsTheSameAccountEverywhere(t *testing.T) {
	ctx := t.Context()
	here, _ := accountStack(t)
	there, _ := accountStack(t)

	old, err := there.Account().Add(ctx, resource.AccountAddRequest_builder{Alias: "work", Agent: "claude"}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = there.Account().Patch(ctx, resource.AccountPatchRequest_builder{Ref: accountRef("work"), Alias: ptr("former"), DateUpdated: old.GetDateUpdated()}.Build()); err != nil {
		t.Fatal(err)
	}
	add := resource.AccountAddRequest_builder{Alias: "work", Agent: "claude", ProfileKey: ptr("account-0123456789abcdef"), LoginIdentity: ptr("pin")}.Build()
	a, err := here.Account().Add(ctx, add)
	if err != nil {
		t.Fatal(err)
	}
	b, err := there.Account().Add(ctx, add)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a.GetId(), b.GetId()) || !bytes.Equal(a.GetId(), resourceID(9, "account-0123456789abcdef")) {
		t.Fatalf("one key made two accounts: %x %x", a.GetId(), b.GetId())
	}
	if a.GetProfileKey() != "account-0123456789abcdef" || wholeAccount(t, there, "work").GetProfileKey() != a.GetProfileKey() {
		t.Fatal("the key is not told", a, b)
	}
	page, err := there.Account().List(ctx, &resource.AccountListRequest{})
	if err != nil {
		t.Fatal(err)
	}
	keys := map[string]string{}
	for _, v := range page.GetItems() {
		keys[v.GetAlias()] = v.GetProfileKey()
	}
	if len(keys) != 2 || keys["work"] != a.GetProfileKey() || keys["former"] != "work" {
		t.Fatal("list", keys)
	}
	// It is what logins are filed under, too.
	if key, err := layerOf(t, here).accountProfile(ctx, a); err != nil || key != a.GetProfileKey() {
		t.Fatal(key, err)
	}
}

func TestAddingAProfileKeyAgainAnswersWhatIsThere(t *testing.T) {
	ctx := t.Context()
	stack, _ := accountStack(t)
	request := func(alias, agent, backend string) *resource.AccountAddRequest {
		return resource.AccountAddRequest_builder{Alias: alias, Agent: agent, AuthBackend: backend, ProfileKey: ptr("key")}.Build()
	}
	first, err := stack.Account().Add(ctx, request("work", "codex", ""))
	if err != nil {
		t.Fatal(err)
	}
	renamed, err := stack.Account().Patch(ctx, resource.AccountPatchRequest_builder{Ref: accountRef("work"), Alias: ptr("mine"), DateUpdated: first.GetDateUpdated()}.Build())
	if err != nil {
		t.Fatal(err)
	}
	// Whatever it is called by now: nothing of it is written over.
	again, err := stack.Account().Add(ctx, request("work", "codex", ""))
	if err != nil || !bytes.Equal(again.GetId(), first.GetId()) || again.GetAlias() != "mine" || !again.GetDateUpdated().AsTime().Equal(renamed.GetDateUpdated().AsTime()) {
		t.Fatal(again, err)
	}
	for _, conflict := range []*resource.AccountAddRequest{request("other", "claude", ""), request("other", "codex", accounts.ProjectLocalOAuth)} {
		if _, err = stack.Account().Add(ctx, conflict); status.Code(err) != codes.FailedPrecondition {
			t.Fatal("a key was given to a different account", conflict, err)
		}
	}
	page, err := stack.Account().List(ctx, &resource.AccountListRequest{})
	if err != nil || len(page.GetItems()) != 1 {
		t.Fatal(page, err)
	}
	// Another account's alias is a different refusal from another one's key.
	if _, err = stack.Account().Add(ctx, resource.AccountAddRequest_builder{Alias: "mine", Agent: "codex", ProfileKey: ptr("another")}.Build()); status.Code(err) != codes.AlreadyExists {
		t.Fatal("taken alias", err)
	}
	// A key is a directory name.
	for _, key := range []string{"", "../escape", "Upper", "a/b", "0digit", string(bytes.Repeat([]byte("a"), 64))} {
		if _, err = stack.Account().Add(ctx, resource.AccountAddRequest_builder{Alias: "fresh", Agent: "codex", ProfileKey: &key}.Build()); status.Code(err) != codes.InvalidArgument {
			t.Fatalf("key %q: %v", key, err)
		}
	}
}

// Without a key an alias somebody else's key happens to spell is not theirs.
func TestAnAliasDoesNotReachAnotherAccountsKey(t *testing.T) {
	ctx := t.Context()
	stack, _ := accountStack(t)
	keyed, err := stack.Account().Add(ctx, resource.AccountAddRequest_builder{Alias: "work", Agent: "codex", ProfileKey: ptr("personal")}.Build())
	if err != nil {
		t.Fatal(err)
	}
	local, err := stack.Account().Add(ctx, resource.AccountAddRequest_builder{Alias: "personal", Agent: "codex"}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(keyed.GetId(), local.GetId()) || local.GetProfileKey() == "personal" || local.GetProfileKey() == "" {
		t.Fatal(keyed, local)
	}
}

// Rows of before the column, and rows an older Manager adds after it, have the
// key only where that Manager keeps it.
func TestProfileKeysAreFilledInFromTheirOwnTable(t *testing.T) {
	ctx := t.Context()
	stack, db := accountStack(t)
	a, err := stack.Account().Add(ctx, resource.AccountAddRequest_builder{Alias: "work", Agent: "codex", ProfileKey: ptr("chosen")}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, "UPDATE account SET profile_key=NULL, retired=NULL"); err != nil {
		t.Fatal(err)
	}
	if stack, err = Build(ctx, db, &fixture{p: &api.Project{Id: "project", Workspace: "/work"}}, nil, Options{Manager: true}); err != nil {
		t.Fatal(err)
	}
	after := wholeAccount(t, stack, "work")
	if after.GetProfileKey() != "chosen" || after.GetRetired() || !after.GetDateUpdated().AsTime().Equal(a.GetDateUpdated().AsTime()) {
		t.Fatal(after)
	}
}

// A hub finds out whether a Manager knows of profile keys without making an
// account on one that does not: it asks for what either refuses, and goes by which
// of the two reasons it is given. So the key is looked at before the name, and the
// refusal says what it is about. See nodeAccountsClient.keyed in internal/webui.
func TestARefusedProfileKeySaysSoBeforeAnythingElse(t *testing.T) {
	stack, _ := accountStack(t)
	probe := resource.AccountAddRequest_builder{Alias: "probe", Name: "\n", Agent: "claude"}
	_, err := stack.Account().Add(t.Context(), probe.Build())
	if status.Code(err) != codes.InvalidArgument || strings.Contains(err.Error(), "profile key") {
		t.Fatal(err)
	}
	probe.ProfileKey = ptr("-")
	_, err = stack.Account().Add(t.Context(), probe.Build())
	if status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "profile key") {
		t.Fatal(err)
	}
	if page, err := stack.Account().List(t.Context(), &resource.AccountListRequest{}); err != nil || len(page.GetItems()) != 0 {
		t.Fatal(page, err)
	}
}
