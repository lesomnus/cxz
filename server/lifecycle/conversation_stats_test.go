package lifecycle

import (
	"bytes"
	"context"
	"encoding/hex"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"net"
	"path/filepath"
	"testing"
	"time"
)

type statsFixture struct {
	*fixture
	analytics      bool
	analyticsError error
	scope, id      string
	historyCalls   int
	used           func(func([]byte, uint64) *resource.ConversationStatsAccount) []*resource.ConversationStatsAccount
}

func (f *statsFixture) TelemetryStats(_ context.Context, scope, id string, from, to int64) (*resource.ConversationStatsReply, bool, error) {
	if !f.analytics {
		return nil, false, nil
	}
	f.scope, f.id = scope, id
	if f.analyticsError != nil {
		return nil, true, f.analyticsError
	}
	return resource.ConversationStatsReply_builder{FromMs: &from, ToMs: &to, Total: resource.ConversationStatsValues_builder{InputTokens: ptr(uint64(321))}.Build(), Complete: ptr(false)}.Build(), true, nil
}

func (f *statsFixture) ResourceSnapshot(context.Context) (*api.ProjectList, *api.SessionList, error) {
	p := &api.Project{Id: "other-project", Workspace: "/other", State: "running"}
	other := &api.Session{Id: "abcdef0123456789abcdef01", ProjectId: p.Id, Agent: "codex", Account: "personal", AuthBackend: accounts.ProjectLocalOAuth, AuthBinding: accounts.BindingID(p.Id, "personal", accounts.ProjectLocalOAuth), CreateId: "other-create", State: "idle"}
	return &api.ProjectList{Projects: []*api.Project{f.p, p}}, &api.SessionList{Sessions: []*api.Session{f.s, other}}, nil
}

func (f *statsFixture) TelemetryAccountStats(_ context.Context, from, to int64) (*resource.ConversationStatsReply, bool, error) {
	if !f.analytics || f.analyticsError != nil {
		return nil, f.analytics, f.analyticsError
	}
	used := func(id []byte, tokens uint64) *resource.ConversationStatsAccount {
		values := resource.ConversationStatsValues_builder{InputTokens: &tokens}.Build()
		return resource.ConversationStatsAccount_builder{Account: resource.Account_builder{Id: id}.Build(), Total: values,
			Days: []*resource.ConversationStatsDay{resource.ConversationStatsDay_builder{Date: ptr("2026-10-01"), Values: values}.Build()}}.Build()
	}
	return resource.ConversationStatsReply_builder{FromMs: &from, ToMs: &to, Accounts: f.used(used)}.Build(), true, nil
}

// Statistics never read conversation history; counting the calls proves it.
func (f *statsFixture) History(context.Context, *api.WatchRequest) (*api.EventBatch, error) {
	f.historyCalls++
	return &api.EventBatch{}, nil
}

func TestConversationStatsRPC(t *testing.T) {
	ctx := context.Background()
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "db"), MaxOpenConns: 1}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	day := time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	f := &statsFixture{fixture: &fixture{p: &api.Project{Id: "project", Workspace: "/workspace", Name: "project", State: "running"}, s: &api.Session{Id: "0123456789abcdef01234567", ProjectId: "project", Agent: "codex", CreateId: "create", RunId: "run", State: "idle", LastSeq: 4}}}
	f.s.Account = "work"
	f.s.AuthBackend = accounts.ProjectLocalOAuth
	f.s.AuthBinding = accounts.BindingID(f.p.Id, f.s.Account, f.s.AuthBackend)
	stack, err := Build(ctx, db, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	ln := bufconn.Listen(1 << 20)
	g := grpc.NewServer()
	resource.RegisterServer(g, stack)
	go g.Serve(ln)
	defer g.Stop()
	conn, err := grpc.NewClient("passthrough:///test", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return ln.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	c := resource.NewSessionServiceClient(conn)
	request := func(scope string) *resource.ConversationStatsRequest {
		r := resource.ConversationStatsRequest_builder{FromMs: ptr(day), ToMs: ptr(day + 86400000)}.Build()
		switch scope {
		case "project":
			r.SetProject(projectRef("project"))
		case "session":
			r.SetSession(sessionRef(f.s.Id))
		case "account":
			r.SetAccount(accountRef("work"))
		}
		return r
	}
	// Without the telemetry store there is no usage, rather than a second answer.
	for _, scope := range []string{"all", "project", "session", "account"} {
		if _, err := c.ConversationStats(ctx, request(scope)); status.Code(err) != codes.Unavailable {
			t.Fatal(scope, "answered without telemetry", err)
		}
	}
	f.analytics = true
	ids := map[string]string{"all": "", "project": hex.EncodeToString(projectid.Bytes("project")), "session": hex.EncodeToString(resourceID(8, f.s.Id)), "account": hex.EncodeToString(resourceID(9, "work"))}
	for _, scope := range []string{"all", "project", "session", "account"} {
		got, err := c.ConversationStats(ctx, request(scope))
		want := scope
		if scope == "all" {
			want = ""
		}
		if err != nil || got.GetTotal().GetInputTokens() != 321 || got.GetComplete() || f.scope != want || f.id != ids[scope] {
			t.Fatal(scope, got, err, f.scope, f.id)
		}
	}
	f.analyticsError = status.Error(codes.Unavailable, "telemetry database unavailable")
	if _, err = c.ConversationStats(ctx, request("account")); status.Code(err) != codes.Unavailable {
		t.Fatal("telemetry failure was not reported", err)
	}
	// Every account in one answer, and with it which ones there are.
	all := resource.ConversationStatsRequest_builder{FromMs: ptr(day), ToMs: ptr(day + 86400000), ByAccount: ptr(true)}
	if _, err = c.ConversationStats(ctx, all.Build()); status.Code(err) != codes.Unavailable {
		t.Fatal("telemetry failure was not reported", err)
	}
	f.analyticsError = nil
	gone := bytes.Repeat([]byte{7}, 16)
	f.used = func(used func([]byte, uint64) *resource.ConversationStatsAccount) []*resource.ConversationStatsAccount {
		return []*resource.ConversationStatsAccount{used(resourceID(9, "work"), 5), used(gone, 3)}
	}
	got, err := c.ConversationStats(ctx, all.Build())
	if err != nil || !got.GetByAccount() || got.GetAccountsOmitted() != 0 || len(got.GetAccounts()) != 3 {
		t.Fatal(got, err)
	}
	for i, want := range []struct {
		alias, key string
		id         []byte
		tokens     uint64
	}{{"", "", gone, 3}, {"work", "work", resourceID(9, "work"), 5}, {"personal", "personal", resourceID(9, "personal"), 0}} {
		v := got.GetAccounts()[i]
		if v.GetAccount().GetAlias() != want.alias || v.GetAccount().GetProfileKey() != want.key || !bytes.Equal(v.GetAccount().GetId(), want.id) || !v.HasTotal() || v.GetTotal().GetInputTokens() != want.tokens {
			t.Fatal(i, v)
		}
	}
	// More than are listed is said, and what is left out first has no usage.
	f.used = func(used func([]byte, uint64) *resource.ConversationStatsAccount) (out []*resource.ConversationStatsAccount) {
		for i := range maxStatsAccounts {
			id := make([]byte, 16)
			id[14], id[15] = byte(i>>8), byte(i)
			out = append(out, used(id, 1))
		}
		return out
	}
	if got, err = c.ConversationStats(ctx, all.Build()); err != nil || len(got.GetAccounts()) != maxStatsAccounts || got.GetAccountsOmitted() != 2 || got.GetAccounts()[maxStatsAccounts-1].GetTotal().GetInputTokens() != 1 {
		t.Fatal(len(got.GetAccounts()), got.GetAccountsOmitted(), err)
	}
	all.Account = accountRef("work")
	if _, err = c.ConversationStats(ctx, all.Build()); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	if f.historyCalls != 0 {
		t.Fatal("statistics read conversation history", f.historyCalls)
	}
	_, err = c.ConversationStats(ctx, resource.ConversationStatsRequest_builder{Account: accountRef("missing")}.Build())
	if status.Code(err) != codes.NotFound {
		t.Fatal(err)
	}
	_, err = c.ConversationStats(ctx, resource.ConversationStatsRequest_builder{Account: accountRef("work"), Project: projectRef("project")}.Build())
	if status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	_, err = c.ConversationStats(ctx, resource.ConversationStatsRequest_builder{Project: projectRef("project"), Session: sessionRef(f.s.Id)}.Build())
	if status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	_, err = c.ConversationStats(ctx, resource.ConversationStatsRequest_builder{Project: projectRef("missing")}.Build())
	if status.Code(err) != codes.NotFound {
		t.Fatal(err)
	}
	_, err = c.ConversationStats(ctx, resource.ConversationStatsRequest_builder{FromMs: ptr(day), ToMs: ptr(day)}.Build())
	if status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
}
