//go:build !windows

package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lesomnus/payday/config"
	"github.com/lesomnus/xli/xlitest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/assets"
	"github.com/lesomnus/cxz/internal/resourceid"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/cxz/server/lifecycle"
)

// usageDaemon is a Manager's own resource server over a database of its own,
// with only what is under it made up: its telemetry store has these tokens.
type usageDaemon struct {
	api.UnimplementedSessionsServer
	assets.Uploader
	// tokens are by profile key and then by date.
	tokens map[string]map[string]uint64
	asked  atomic.Int32
	from   atomic.Int64
	to     atomic.Int64

	accounts resource.AccountServiceServer
	server   *grpc.Server
	root     string
	address  string
}

func (*usageDaemon) CheckContainer(context.Context, *api.ProjectRequest) error { return nil }
func (*usageDaemon) RegisterProject(context.Context, string, string) (*api.Project, error) {
	return nil, status.Error(codes.Unimplemented, "no projects")
}
func (*usageDaemon) ResourceSnapshot(context.Context) (*api.ProjectList, *api.SessionList, error) {
	return &api.ProjectList{}, &api.SessionList{}, nil
}
func (*usageDaemon) SetSessionTitle(context.Context, string, string) (string, error) {
	return "", status.Error(codes.Unimplemented, "no sessions")
}

func (d *usageDaemon) of(key string) (*resource.ConversationStatsValues, []*resource.ConversationStatsDay) {
	total := uint64(0)
	var days []*resource.ConversationStatsDay
	for _, date := range []string{"2026-10-01", "2026-10-02"} {
		if n := d.tokens[key][date]; n > 0 {
			total += n
			days = append(days, resource.ConversationStatsDay_builder{Date: &date, Values: resource.ConversationStatsValues_builder{InputTokens: &n, FinishedTurns: ptr(uint64(1))}.Build()}.Build())
		}
	}
	return resource.ConversationStatsValues_builder{InputTokens: &total, FinishedTurns: ptr(uint64(len(days)))}.Build(), days
}

func (d *usageDaemon) TelemetryStats(_ context.Context, scope, id string, from, to int64) (*resource.ConversationStatsReply, bool, error) {
	d.asked.Add(1)
	reply := resource.ConversationStatsReply_builder{FromMs: &from, ToMs: &to, Total: &resource.ConversationStatsValues{}}.Build()
	for key := range d.tokens {
		if scope == "account" && hex.EncodeToString(resourceid.Bytes(9, key)) == id {
			total, days := d.of(key)
			reply.SetTotal(total)
			reply.SetDays(days)
		}
	}
	return reply, true, nil
}

func (d *usageDaemon) TelemetryAccountStats(_ context.Context, from, to int64) (*resource.ConversationStatsReply, bool, error) {
	d.asked.Add(1)
	d.from.Store(from)
	d.to.Store(to)
	var all []*resource.ConversationStatsAccount
	for key := range d.tokens {
		total, days := d.of(key)
		all = append(all, resource.ConversationStatsAccount_builder{Account: resource.Account_builder{Id: resourceid.Bytes(9, key)}.Build(), Total: total, Days: days}.Build())
	}
	return resource.ConversationStatsReply_builder{FromMs: &from, ToMs: &to, Total: &resource.ConversationStatsValues{}, Accounts: all}.Build(), true, nil
}

// olderSessions is a Manager that does not know of by_account.
type olderSessions struct{ resource.SessionServiceServer }

func (s olderSessions) ConversationStats(ctx context.Context, r *resource.ConversationStatsRequest) (*resource.ConversationStatsReply, error) {
	r.ClearByAccount()
	return s.SessionServiceServer.ConversationStats(ctx, r)
}

type identifiedInstallation struct {
	resource.UnimplementedInstallationServiceServer
	id string
}

func (v identifiedInstallation) Version(context.Context, *resource.EngineRequest) (*resource.InstallationVersion, error) {
	return resource.InstallationVersion_builder{InstallationId: &v.id}.Build(), nil
}

type registrar struct {
	*grpc.Server
	older bool
}

func (r registrar) RegisterService(desc *grpc.ServiceDesc, impl any) {
	if s, ok := impl.(resource.SessionServiceServer); ok && r.older {
		impl = olderSessions{s}
	}
	r.Server.RegisterService(desc, impl)
}

func newUsageDaemon(t *testing.T, id string, older bool) *usageDaemon {
	t.Helper()
	d := &usageDaemon{tokens: map[string]map[string]uint64{}}
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db") + "?_pragma=foreign_keys(1)", MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	stack, err := lifecycle.Build(t.Context(), db, d, nil, lifecycle.Options{Manager: true})
	if err != nil {
		t.Fatal(err)
	}
	d.accounts = stack.Account()
	d.server = grpc.NewServer()
	resource.RegisterServer(registrar{d.server, older}, stack)
	resource.RegisterInstallationServiceServer(d.server, identifiedInstallation{id: id})
	if d.root, err = os.MkdirTemp("", "cxz-usage-"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(d.root) })
	if err = os.Mkdir(filepath.Join(d.root, "run"), 0700); err != nil {
		t.Fatal(err)
	}
	stop, err := transport.StartConnect(t.Context(), d.root, d.server)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	d.address = l.Addr().String()
	go d.server.Serve(l)
	t.Cleanup(d.server.Stop)
	return d
}

// has waits for the hub to bring an account.
func (d *usageDaemon) has(t *testing.T, key string) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		all, err := d.accounts.List(t.Context(), resource.AccountListRequest_builder{Size: 200}.Build())
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range all.GetItems() {
			if v.GetProfileKey() == key {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the hub never brought the account", all)
		}
	}
}

type usageOutput struct {
	Accounts []struct {
		Alias      string
		KeptAtHub  bool `json:"kept_at_hub"`
		Nodes      []string
		Of         int
		Incomplete bool
		Missing    []struct{ Node, Reason string }
		Total      *struct {
			Input uint64 `json:"input_tokens"`
		}
		Days []struct {
			Date  string
			Input uint64 `json:"input_tokens"`
		}
	}
	NotCounted []struct{ Node, Reason string } `json:"not_counted"`
}

func (v usageOutput) told() string {
	var out []string
	for _, a := range v.Accounts {
		line := fmt.Sprintf("%s[%s] %d/%d", a.Alias, strings.Join(a.Nodes, "|"), len(a.Nodes), a.Of)
		if a.Total != nil {
			line += fmt.Sprintf(" =%d", a.Total.Input)
		}
		for _, d := range a.Days {
			line += fmt.Sprintf(" %s:%d", d.Date, d.Input)
		}
		if a.KeptAtHub {
			line += " hub"
		}
		if a.Incomplete {
			line += " incomplete"
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func TestUsageOfAnAccountOverTheNodesOfAHub(t *testing.T) {
	for _, name := range []string{"CXZ_ENDPOINT", "CXZ_TOKEN_FILE", "CXZ_PROJECT_ID"} {
		t.Setenv(name, "")
	}
	f := newRosterJoinFixture(t)
	box, lap := newUsageDaemon(t, "one", false), newUsageDaemon(t, "two", true)
	for _, d := range []*usageDaemon{box, lap} {
		if _, err := d.accounts.Add(t.Context(), resource.AccountAddRequest_builder{Alias: "mine", Agent: "claude"}.Build()); err != nil {
			t.Fatal(err)
		}
	}
	f.attachAs(t, "box", box.root)
	leave := f.attachAs(t, "lap", lap.root)
	_, body := f.post(t, "/hub/accounts", `{"agent":"claude","alias":"work"}`)
	var made struct{ Key string }
	if err := json.Unmarshal(body, &made); err != nil || made.Key == "" {
		t.Fatalf("%s %v", body, err)
	}
	box.has(t, made.Key)
	lap.has(t, made.Key)
	box.tokens = map[string]map[string]uint64{made.Key: {"2026-10-01": 3}, "mine": {"2026-10-01": 1}}
	lap.tokens = map[string]map[string]uint64{made.Key: {"2026-10-01": 4, "2026-10-02": 5}, "mine": {"2026-10-02": 2}}

	_, token := f.accessToken(t)
	state := t.TempDir()
	host := strings.TrimPrefix(f.origin, "http://")
	if r := (&xlitest.Harness{Cmd: newRoot(state), Stdin: token + "\n"}).Run(t, "auth", "login", "--with-token", f.origin); r.Err != nil {
		t.Fatal(r)
	}
	if err := os.WriteFile(filepath.Join(state, "token"), []byte(strings.Repeat("t", 32)), 0600); err != nil {
		t.Fatal(err)
	}
	// The first is reached a second time without the hub.
	cfg, _ := json.Marshal(map[string]any{"connections": map[string]any{
		"box": map[string]string{"target": "hub://" + host + "/box"}, "lap": map[string]string{"target": "hub://" + host + "/@lap"},
		"direct": map[string]string{"target": "tcp://" + box.address, "token_file": "token"},
	}})
	if err := os.WriteFile(settings.Path(state), cfg, 0600); err != nil {
		t.Fatal(err)
	}
	run := func(t *testing.T, newRoot rootFunc, endpoint string, args ...string) xlitest.Result {
		t.Helper()
		return xlitest.Run(t, newRoot(state), append([]string{"--endpoint", endpoint, "account", "usage"}, args...)...)
	}
	usage := func(t *testing.T, newRoot rootFunc, endpoint string, args ...string) (usageOutput, xlitest.Result) {
		t.Helper()
		r := run(t, newRoot, endpoint, append(args, "--format", "json")...)
		var v usageOutput
		if r.Err != nil || json.Unmarshal([]byte(r.Stdout), &v) != nil {
			t.Fatal(r)
		}
		return v, r
	}
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		box.asked.Store(0)
		v, r := usage(t, newRoot, "", "--all-connections", "--from", "2026-10-01", "--to", "2026-10-03")
		if got, want := v.told(), "mine[box, direct] 1/1 =1 2026-10-01:1\nmine[lap] 1/1 =2 2026-10-02:2\nwork[box, direct|lap] 2/2 =12 2026-10-01:7 2026-10-02:5 hub"; got != want {
			t.Fatalf("got\n%s\nwant\n%s", got, want)
		}
		if !strings.Contains(r.Stderr, "mine is listed more than once") || strings.Contains(r.Stderr, "work is") || strings.Contains(r.Stderr, "did not say") {
			t.Fatal(r.Stderr)
		}
		// One question for each connection, whatever accounts there are.
		if n := box.asked.Load(); n != 2 {
			t.Fatal("the store was asked", n, "times")
		}
		day := func(v string) int64 { at, _ := time.Parse(time.DateOnly, v); return at.UnixMilli() }
		if box.from.Load() != day("2026-10-01") || box.to.Load() != day("2026-10-03") {
			t.Fatal(box.from.Load(), box.to.Load())
		}
		if r := xlitest.Run(t, newRoot(state), "account", "usage", "--all-connections", "--format", "tsv"); r.Err != nil || !strings.Contains(r.Stdout, "work\twork\tclaude\tbox, direct, lap\t2\t2\t12\t0\t0\t0\t3\t\tyes\t") {
			t.Fatal(r)
		}
		// One of them, through the hub and without.
		for _, endpoint := range []string{"lap", "hub://" + host + "/lap"} {
			if v, _ := usage(t, newRoot, endpoint); len(v.Accounts) != 2 || v.Accounts[1].Total.Input != 9 {
				t.Fatal(endpoint, v)
			}
		}
		if v, _ := usage(t, newRoot, "direct"); len(v.Accounts) != 2 || v.Accounts[1].Total.Input != 3 {
			t.Fatal(v)
		}
		for says, args := range map[string][]string{
			"before --to":      {"--from", "2026-10-03", "--to", "2026-10-03"},
			"at most 366 days": {"--from", "2024-10-03", "--to", "2026-10-03"},
			"--from: expected": {"--from", "yesterday"},
		} {
			if r := run(t, newRoot, "box", args...); r.Err == nil || !strings.Contains(r.Err.Error(), says) {
				t.Error(args, r.Err)
			}
		}
		if r := run(t, newRoot, "box", "--all-connections"); r.Err == nil || !strings.Contains(r.Err.Error(), "leave out --endpoint") {
			t.Error(r)
		}
	})

	leave()
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		v, r := usage(t, newRoot, "", "--all-connections")
		if got, want := v.told(), "mine[box, direct] 1/1 =1 2026-10-01:1\nwork[box, direct] 1/2 =3 2026-10-01:3 hub incomplete"; got != want {
			t.Fatalf("got\n%s\nwant\n%s", got, want)
		}
		if len(v.NotCounted) != 1 || v.NotCounted[0].Node != "lap" || v.Accounts[1].Missing[0].Node != "lap" || !strings.Contains(r.Stderr, "lap was not counted: ") {
			t.Fatal(v, r.Stderr)
		}
		if r := xlitest.Run(t, newRoot(state), "account", "usage", "--all-connections"); r.Err != nil || !strings.Contains(r.Stdout, "incomplete: 1 of 2 nodes") {
			t.Fatal(r)
		}
	})
	if err := os.WriteFile(settings.Path(state), []byte(`{"connections":{"lap":{"target":"hub://`+host+`/lap"}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if r := xlitest.Run(t, newRoot(state), "account", "usage", "--all-connections"); r.Err == nil || !strings.Contains(r.Err.Error(), "no connection answered") {
		t.Fatal("nothing answered, and it is a result", r)
	}
}
