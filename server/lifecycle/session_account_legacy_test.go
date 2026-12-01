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
	"google.golang.org/grpc/status"
)

// legacySwitchFixture is a project old enough that its bindings were derived
// from the id it had before projects were UUIDs. The runtime still reports that
// id, which is what lets a binding made then be recognised now.
type legacySwitchFixture struct {
	switchFixture
	legacy string
}

func (f *legacySwitchFixture) LegacyProjectID(_ context.Context, id string) (string, error) {
	if projectid.Same(f.legacy, id) {
		return f.legacy, nil
	}
	return "", nil
}

// A session on a project whose bindings predate UUID project ids could not be
// moved to another account: the switch looked for a binding derived from the
// current id, did not find the one derived from the old id, and tried to make
// it -- against an account reference built from the profile key, which is not
// how an account is addressed.
func TestSwitchAccountOnAProjectWhoseBindingsPredateUUIDs(t *testing.T) {
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "legacy.db"), MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	backend := accounts.BrokeredAccessToken
	legacy := "62eee52be6e40b2126f091ba"
	project := projectid.Canonical(legacy)
	session := func(id, account, state string) *api.Session {
		return &api.Session{
			Id: id, ProjectId: project, Title: id, Agent: "codex",
			Account: account, AuthBackend: backend,
			// Derived from the id the project had when the binding was made.
			AuthBinding: accounts.BindingID(legacy, account, backend),
			CreateId:    id + "-create", State: state, RunId: id + "-run",
			CreatedAt: time.Now().UnixMilli(),
		}
	}
	f := &legacySwitchFixture{legacy: legacy, switchFixture: switchFixture{titleFixture: titleFixture{
		fixture: fixture{p: &api.Project{Id: project, Workspace: "/workspace", Name: "Project"}},
		sessions: []*api.Session{
			session("target", "work", "stopped"),
			session("other", "personal", "stopped"),
		},
	}}}
	stack, err := Build(t.Context(), db, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	read := func() *resource.Session {
		v, err := stack.Session().Get(t.Context(), resource.SessionGetRequest_builder{Ref: sessionRef("target"), Select: resource.SessionSelect_builder{All: ptr(true), Account: resource.AccountSelect_builder{All: ptr(true)}.Build(), AuthBinding: resource.AuthBindingSelect_builder{All: ptr(true)}.Build()}.Build()}.Build())
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := read()
	if before.GetAuthBinding().GetBindingId() != accounts.BindingID(legacy, "work", backend) {
		t.Fatalf("the projection did not keep the old binding: %s", before.GetAuthBinding().GetBindingId())
	}
	out, err := stack.Session().SwitchAccount(t.Context(), resource.SessionSwitchAccountRequest_builder{
		Ref:     resource.SessionRef_builder{Alias: ptr(before.GetAlias())}.Build(),
		Account: resource.AccountRef_builder{Alias: ptr("personal")}.Build(),
	}.Build())
	if err != nil {
		t.Fatalf("switch refused: %v (code %s)", err, status.Code(err))
	}
	after := read()
	if after.GetAccount().GetAlias() != "personal" || out.GetAccount().GetAlias() != "personal" {
		t.Fatalf("account edge not switched: %v", after.GetAccount())
	}
	// The runtime is told the binding it already knows this project by, so its
	// own manifest and the resource edge agree afterwards.
	if f.request == nil || f.request.AuthBinding != after.GetAuthBinding().GetBindingId() {
		t.Fatalf("runtime and resource disagree: %v vs %s", f.request, after.GetAuthBinding().GetBindingId())
	}
}
