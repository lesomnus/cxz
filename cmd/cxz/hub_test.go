//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"google.golang.org/grpc"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/webui"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli/xlitest"
)

// hubNode is what a test sees arrive at a node behind a hub.
type hubNode struct {
	resource.UnimplementedSessionServiceServer
	sent chan string
}

func (n *hubNode) session() *resource.Session {
	return resource.Session_builder{RuntimeId: "far-session", Name: "on the node", Status: resource.SessionStatus_builder{State: "idle", RunId: "run"}.Build()}.Build()
}
func (n *hubNode) List(context.Context, *resource.SessionListRequest) (*resource.SessionListResponse, error) {
	return resource.SessionListResponse_builder{Items: []*resource.Session{n.session()}}.Build(), nil
}
func (n *hubNode) Get(context.Context, *resource.SessionGetRequest) (*resource.Session, error) {
	return n.session(), nil
}
func (n *hubNode) Send(_ context.Context, r *resource.SessionSendRequest) (*resource.SessionReceipt, error) {
	n.sent <- r.GetRef().GetAlias() + " " + r.GetRunId() + " " + r.GetText()
	return resource.SessionReceipt_builder{Status: ptr("accepted")}.Build(), nil
}
func (n *hubNode) Events(_ *resource.SessionEventsRequest, s grpc.ServerStreamingServer[resource.SessionEvent]) error {
	for seq, text := range []string{"first", "second"} {
		if err := s.Send(resource.SessionEvent_builder{RunId: "run", Seq: uint64(seq + 1), Kind: "text", Text: text}.Build()); err != nil {
			return err
		}
	}
	<-s.Context().Done()
	return s.Context().Err()
}
func (n *hubNode) Search(_ *resource.SessionSearchRequest, s grpc.ServerStreamingServer[resource.SessionSearchReply]) error {
	return s.Send(resource.SessionSearchReply_builder{Summary: resource.SessionSearchSummary_builder{Hits: ptr(int32(7))}.Build()}.Build())
}

// attachNode runs an installation's gateway, attached to the hub as box.
func (f *joinFixture) attachNode(t *testing.T) *hubNode {
	t.Helper()
	n := &hubNode{sent: make(chan string, 1)}
	f.attach(t, func(g *grpc.Server) { resource.RegisterSessionServiceServer(g, n) })
	return n
}

func (f *joinFixture) attach(t *testing.T, register func(*grpc.Server)) {
	t.Helper()
	root, err := os.MkdirTemp("", "cxz-hub-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	if err = os.Mkdir(filepath.Join(root, "run"), 0700); err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer()
	register(g)
	stop, err := transport.StartConnect(t.Context(), root, g)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	f.attachManager(t, root)
}

// attachManager runs a gateway for the Manager that listens in root.
func (f *joinFixture) attachManager(t *testing.T, root string) {
	t.Helper()
	f.attachAs(t, "box", root)
}

// attachAs has an installation on the hub until stop is called.
func (f *joinFixture) attachAs(t *testing.T, name, root string) (stop func()) {
	t.Helper()
	manager, closeProxy := webui.ManagerProxy(root)
	t.Cleanup(closeProxy)

	_, body := f.post(t, "/hub/nodes", `{"name":"`+name+`"}`)
	var made struct {
		Token string `json:"join_token"`
	}
	if err := json.Unmarshal(body, &made); err != nil || made.Token == "" {
		t.Fatalf("%s %v", body, err)
	}
	hub, _ := url.Parse(f.origin)
	joined, err := attach.Target{Origin: hub, Token: made.Token}.Join(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	l.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := webui.Serve(ctx, webui.Config{Listen: address, Origin: "http://" + address, Token: strings.Repeat("n", 32), Attach: &attach.Target{Origin: hub, Token: joined.Token}},
			f.manager, fstest.MapFS{"index.html": {}}, manager); err != nil {
			t.Error(err)
		}
	}()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

func (f *joinFixture) accessToken(t *testing.T) (id, token string) {
	t.Helper()
	_, body := f.post(t, "/hub/tokens", `{"name":"laptop"}`)
	var v struct{ ID, Token string }
	if err := json.Unmarshal(body, &v); err != nil || v.Token == "" {
		t.Fatalf("%s %v", body, err)
	}
	return v.ID, v.Token
}

func waitAttached(t *testing.T, state string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		result := xlitest.Run(t, newRoot(state), "hub", "nodes")
		if result.Err != nil {
			t.Fatal(result.Err)
		}
		if strings.Contains(result.Stdout, "attached  ") {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal(result.Stdout)
		}
	}
}

func TestUsingANodeThroughAHub(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	t.Setenv("CXZ_PROJECT_ID", "")
	f := newJoinFixture(t)
	host := strings.TrimPrefix(f.origin, "http://")
	node := f.attachNode(t)
	id, token := f.accessToken(t)
	state := t.TempDir()

	// There is no installation here, and until there is a login no hub either.
	if r := xlitest.Run(t, newRoot(state), "--endpoint", "hub://"+host+"/box", "session", "ls"); r.Err == nil || !strings.Contains(r.Err.Error(), "cxz hub login") {
		t.Fatal(r.Err)
	}
	login := (&xlitest.Harness{Cmd: newRoot(state), Stdin: token + "\n"}).Run(t, "hub", "login", f.origin+"/")
	if login.Err != nil || !strings.Contains(login.Stdout, "hub://"+host+"/box") || strings.Contains(login.Stdout+login.Stderr, token) {
		t.Fatal(login)
	}
	if info, err := os.Stat(filepath.Join(state, "hub-logins.json")); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	waitAttached(t, state)
	if r := xlitest.Run(t, newRoot(state), "--format", "json", "hub", "nodes", f.origin); r.Err != nil || !strings.Contains(r.Stdout, `"target":"hub://`+host+`/box"`) || strings.Contains(r.Stdout, token) {
		t.Fatal(r)
	}

	// As an address, and as one connection among others: by its name, and by
	// being the default where nothing is installed.
	body := `{"connections": {"default": "far", "far": {"target": "hub://` + host + `/box"}, "other": {"target": "ssh://other"}}}`
	if err := os.WriteFile(filepath.Join(state, "settings.jsonc"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"--endpoint", "hub://" + host + "/box", "session", "ls"},
		{"--endpoint", "hub://" + host + "/@box", "session", "ls"},
		{"--endpoint", "far", "session", "ls"},
		{"session", "ls"},
		{"session", "get", "far::far-session"},
		{"--endpoint", "other", "session", "get", "far::far-session"},
	} {
		if r := xlitest.Run(t, newRoot(state), args...); r.Err != nil || !strings.Contains(r.Stdout, "far-session") {
			t.Fatal(args, r)
		}
	}
	if r := xlitest.Run(t, newRoot(state), "session", "send", "far::far-session", "hello"); r.Err != nil {
		t.Fatal(r)
	}
	if got := <-node.sent; got != "far-session run hello" {
		t.Fatal(got)
	}
	if r := xlitest.Run(t, newRoot(state), "conversation", "search", "x"); r.Err != nil || !strings.Contains(r.Stderr, "7 hits") {
		t.Fatal(r)
	}

	// The TUI opens every configured connection by itself.
	cfg, err := settings.Load(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, source := range configuredSources(t.Context(), state, cfg, remoteOptions{noEnroll: true}, io.Discard) {
		if source.Name != "far" {
			continue
		}
		if !source.Remote || source.Scheme != "hub" {
			t.Fatalf("%+v", source)
		}
		client, closer, err := source.Open()
		if err != nil {
			t.Fatal(err)
		}
		if all, err := client.List(t.Context(), &api.Empty{}); err != nil || len(all.Sessions) != 1 {
			t.Fatal(all, err)
		}
		closer.Close()
	}

	// A stream shows what there is while it is open, and ends with the token.
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	events := make(chan xlitest.Result, 1)
	go func() {
		events <- (&xlitest.Harness{Cmd: newRoot(state), Ctx: ctx}).Run(t, "session", "events", "far::far-session")
	}()
	time.Sleep(300 * time.Millisecond)
	select {
	case r := <-events:
		t.Fatal("the stream ended by itself", r)
	default:
	}
	r, _ := http.NewRequest(http.MethodDelete, f.origin+"/hub/tokens/"+id, nil)
	r.Header.Set("Origin", f.origin)
	r.AddCookie(f.cookie)
	res, err := http.DefaultClient.Do(r)
	if err != nil || res.StatusCode != http.StatusNoContent {
		t.Fatal(res, err)
	}
	res.Body.Close()
	if r := <-events; ctx.Err() != nil || r.Err == nil || !strings.Contains(r.Stdout, "first") || !strings.Contains(r.Stdout, "second") {
		t.Fatal(ctx.Err(), r)
	}
	if r := xlitest.Run(t, newRoot(state), "session", "ls"); r.Err == nil || !strings.Contains(r.Err.Error(), "cxz hub login") || strings.Contains(r.Err.Error(), token) {
		t.Fatal(r.Err)
	}

	if r := xlitest.Run(t, newRoot(state), "hub", "logout"); r.Err != nil {
		t.Fatal(r.Err)
	}
	if _, err := os.Stat(filepath.Join(state, "hub-logins.json")); !os.IsNotExist(err) {
		t.Fatal("the token stayed", err)
	}
	if r := xlitest.Run(t, newRoot(state), "connection", "ls"); r.Err != nil || !strings.Contains(r.Stdout, "not logged in; cxz hub login") {
		t.Fatal(r)
	}
}

// A command about this machine is not done here when a node of a hub was named.
func TestWhatIsNotAvailableThroughAHub(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	for _, args := range [][]string{{"account", "login", "work"}, {"project", "stop", "x"}, {"project", "exec", "x", "--", "ls"}} {
		r := xlitest.Run(t, newRoot(t.TempDir()), append([]string{"--endpoint", "hub://cxz.example/box"}, args...)...)
		if r.Err == nil || !strings.Contains(r.Err.Error(), "cxz "+args[0]+" "+args[1]+" is not available through a hub") {
			t.Errorf("%v: %v", args, r.Err)
		}
	}
}

func TestHubLoginRefusals(t *testing.T) {
	f := newJoinFixture(t)
	_, token := f.accessToken(t)
	for _, tc := range []struct {
		name, stdin string
		args        []string
		says        string
	}{
		{"wrong", attach.AccessTokenPrefix + "wrong", []string{f.origin}, "wrong or was revoked"},
		{"another secret", strings.Repeat("t", 32), []string{f.origin}, "begins with"},
		{"nothing", "", []string{f.origin}, "begins with"},
		{"plaintext", token, []string{"http://cxz.example"}, "https"},
		{"no file", token, []string{"--token-file", "/absent", f.origin}, "absent"},
		{"no CA", token, []string{"--hub-ca-file", "/absent.pem", f.origin}, "hub CA"},
	} {
		state := t.TempDir()
		r := (&xlitest.Harness{Cmd: newRoot(state), Stdin: tc.stdin}).Run(t, append([]string{"hub", "login"}, tc.args...)...)
		if r.Err == nil || !strings.Contains(r.Err.Error(), tc.says) || (tc.stdin != "" && strings.Contains(r.Err.Error(), tc.stdin)) {
			t.Errorf("%s: %v", tc.name, r.Err)
		}
		if _, err := os.Stat(filepath.Join(state, "hub-logins.json")); !os.IsNotExist(err) {
			t.Errorf("%s was kept", tc.name)
		}
	}
	if r := xlitest.Run(t, newRoot(t.TempDir()), "hub", "nodes"); r.Err == nil || !strings.Contains(r.Err.Error(), "cxz hub login") {
		t.Fatal(r.Err)
	}
	private := httptest.NewTLSServer(http.NotFoundHandler())
	defer private.Close()
	if r := (&xlitest.Harness{Cmd: newRoot(t.TempDir()), Stdin: token}).Run(t, "hub", "login", private.URL); r.Err == nil || !strings.Contains(r.Err.Error(), "--hub-ca-file") {
		t.Fatal("a hub behind a private CA does not say what to give:", r.Err)
	}
	file := filepath.Join(t.TempDir(), "token")
	os.WriteFile(file, []byte(token+"\n"), 0600)
	if r := xlitest.Run(t, newRoot(t.TempDir()), "hub", "login", "--token-file", file, f.origin); r.Err != nil || !strings.Contains(r.Stdout, "no nodes") {
		t.Fatal(r)
	}
}

// What a token's holder can administer on their node, and what the command says
// where only a person at the machine, or on another connection, can.
func TestAdministeringANodeThroughAHub(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	t.Setenv("CXZ_PROJECT_ID", "")
	f, far := newJoinFixture(t), &farManager{}
	f.attach(t, far.register)
	_, token := f.accessToken(t)
	state := t.TempDir()
	if r := (&xlitest.Harness{Cmd: newRoot(state), Stdin: token + "\n"}).Run(t, "hub", "login", f.origin+"/"); r.Err != nil {
		t.Fatal(r)
	}
	waitAttached(t, state)
	endpoint := "hub://" + strings.TrimPrefix(f.origin, "http://") + "/box"
	run := func(args ...string) xlitest.Result {
		return xlitest.Run(t, newRoot(state), append([]string{"--endpoint", endpoint}, args...)...)
	}
	for _, args := range [][]string{
		{"account", "ls"},
		{"account", "add", "codex", "work"},
		{"project", "set", "--name", "Shop", "web"},
		{"session", "rename", "lamp", "desk"},
		{"session", "logs", "lamp"},
		{"docker", "prune", "--yes"},
		{"manager", "records", "ls"},
		{"manager", "records", "set", "--yes", "work_detail=16"},
		{"session", "new", "--account", "shared", "web"},
	} {
		if r := run(args...); r.Err != nil {
			t.Errorf("%v: %v", args, r.Err)
		}
	}
	far.take()
	for want, args := range map[string][]string{
		"a hub does not carry logins":     {"session", "new", "--account", "main", "web"},
		"over a direct connection":        {"ai", "login", "main"},
		"cannot trust a project's config": {"session", "new", "--account", "shared", "--trust-config", "web"},
	} {
		if r := run(args...); r.Err == nil || !strings.Contains(r.Err.Error(), want) {
			t.Errorf("%v: %v", args, r.Err)
		}
	}
	far.mu.Lock()
	far.noToken = true
	far.mu.Unlock()
	if r := run("session", "new", "--account", "kept", "web"); r.Err == nil || !strings.Contains(r.Err.Error(), "account kept is not logged in there") || !strings.Contains(r.Err.Error(), "hub's web page") || !strings.Contains(r.Err.Error(), "claude setup-token") {
		t.Error("an account without its token:", r.Err)
	}
	for _, call := range far.take() {
		if !strings.HasPrefix(call, "account status ") {
			t.Fatal("something was begun on the node", call)
		}
	}
}
