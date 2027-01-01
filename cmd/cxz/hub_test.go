//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/lesomnus/cxz/internal/hubtest"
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
func (n *hubNode) Events(r *resource.SessionEventsRequest, s grpc.ServerStreamingServer[resource.SessionEvent]) error {
	for seq, text := range []string{"first", "second"} {
		if uint64(seq+1) <= r.GetAfterSeq() {
			continue
		}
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
	f := newRosterJoinFixture(t)
	host := strings.TrimPrefix(f.origin, "http://")
	node := f.attachNode(t)
	id, token := f.accessToken(t)
	state := t.TempDir()

	// There is no installation here, and until there is a login no hub either.
	if r := xlitest.Run(t, newRoot(state), "--endpoint", "hub://"+host+"/box", "session", "ls"); r.Err == nil || !strings.Contains(r.Err.Error(), "cxz auth login") {
		t.Fatal(r.Err)
	}
	login := (&xlitest.Harness{Cmd: newRoot(state), Stdin: token + "\n"}).Run(t, "auth", "login", "--with-token", f.origin+"/")
	if login.Err != nil || !strings.Contains(login.Stdout, "signed in as") || strings.Contains(login.Stdout+login.Stderr, token) {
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
	if r := xlitest.Run(t, newRoot(state), "session", "ls"); r.Err == nil || !strings.Contains(r.Err.Error(), "cxz auth login") || strings.Contains(r.Err.Error(), token) {
		t.Fatal(r.Err)
	}

	if r := xlitest.Run(t, newRoot(state), "auth", "logout"); r.Err != nil {
		t.Fatal(r.Err)
	}
	if _, err := os.Stat(filepath.Join(state, "hub-logins.json")); !os.IsNotExist(err) {
		t.Fatal("the token stayed", err)
	}
	if r := xlitest.Run(t, newRoot(state), "connection", "ls"); r.Err != nil || !strings.Contains(r.Stdout, "not signed in; cxz auth login") {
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

func TestSignInRefusals(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	f := newRosterJoinFixture(t)
	_, token := f.accessToken(t)
	f.roster.Allow("stranger")
	_, stranger := f.roster.Key(hubtest.ID("stranger"), "", time.Now().Add(time.Hour), "/*.*/*")
	for _, tc := range []struct {
		name, stdin string
		args        []string
		says        string
		code        int
	}{
		{"wrong", attach.AccessTokenPrefix + "wrong", []string{"--with-token", f.origin}, "wrong, expired or was revoked", 4},
		{"no access to the hub", stranger, []string{"--with-token", f.origin}, "refused for this method", 4},
		{"another secret", strings.Repeat("t", 32), []string{"--with-token", f.origin}, "did not take", 4},
		{"nothing", "", []string{"--with-token", f.origin}, "token", 2},
		{"nobody to ask", "", []string{f.origin}, "--with-token", 2},
		{"no hub", token, []string{"--with-token"}, "which hub", 2},
		{"plaintext", token, []string{"--with-token", "http://cxz.example"}, "https", 1},
		{"no CA", token, []string{"--with-token", "--hub-ca-file", "/absent.pem", f.origin}, "hub CA", 1},
	} {
		state := t.TempDir()
		r := (&xlitest.Harness{Cmd: newRoot(state), Stdin: tc.stdin}).Run(t, append([]string{"auth", "login"}, tc.args...)...)
		var exit *exitError
		if r.Err == nil || !strings.Contains(r.Err.Error(), tc.says) || (tc.stdin != "" && strings.Contains(r.Err.Error(), tc.stdin)) || !errors.As(r.Err, &exit) || exit.code != tc.code {
			t.Errorf("%s: %v, %+v", tc.name, r.Err, exit)
		}
		if _, err := os.Stat(filepath.Join(state, "hub-logins.json")); !os.IsNotExist(err) {
			t.Errorf("%s was kept", tc.name)
		}
		if left, _ := filepath.Glob(filepath.Join(state, "hub-sign-ins", "*")); len(left) != 0 {
			t.Errorf("%s left %v", tc.name, left)
		}
	}
	if r := xlitest.Run(t, newRoot(t.TempDir()), "hub", "nodes"); r.Err == nil || !strings.Contains(r.Err.Error(), "cxz auth login") {
		t.Fatal(r.Err)
	}
	private := httptest.NewTLSServer(http.NotFoundHandler())
	defer private.Close()
	for _, args := range [][]string{{"--with-token"}, {"--device"}} {
		if r := (&xlitest.Harness{Cmd: newRoot(t.TempDir()), Stdin: token}).Run(t, append(append([]string{"auth", "login"}, args...), private.URL)...); r.Err == nil || !strings.Contains(r.Err.Error(), "--hub-ca-file") {
			t.Fatal("a hub behind a private CA does not say what to give:", args, r.Err)
		}
	}
}

// A key for one thing is good for it. What it may not do is ask whose it is.
func TestSigningInWithANarrowKey(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	f := newRosterJoinFixture(t)
	_, key := f.roster.Key(hubtest.ID("owner"), "", time.Now().Add(time.Hour), "/cxz.Hub/Nodes")
	state := t.TempDir()
	r := (&xlitest.Harness{Cmd: newRoot(state), Stdin: key}).Run(t, "auth", "login", "--with-token", f.origin)
	if r.Err != nil || !strings.Contains(r.Stdout, "may not ask who it is") {
		t.Fatal(r)
	}
	for _, args := range [][]string{{"auth", "status"}, {"hub", "nodes"}} {
		if r := xlitest.Run(t, newRoot(state), args...); r.Err != nil {
			t.Fatal(args, r)
		}
	}
}

// Each hub has a sign-in of its own, and a command that is about one of several
// does not guess which.
func TestSignedInToSeveralHubs(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	one, two := newRosterJoinFixture(t), newRosterJoinFixture(t)
	state := t.TempDir()
	run := func(stdin string, args ...string) xlitest.Result {
		return (&xlitest.Harness{Cmd: newRoot(state), Stdin: stdin}).Run(t, args...)
	}
	for _, f := range []*joinFixture{one, two} {
		_, token := f.accessToken(t)
		if r := run(token, "auth", "login", "--with-token", f.origin); r.Err != nil {
			t.Fatal(r)
		}
	}
	for _, name := range []string{"status", "logout"} {
		if r := run("", "auth", name); r.Err == nil || !strings.Contains(r.Err.Error(), "signed in to 2 hubs") {
			t.Fatal(r)
		}
	}
	if r := run("", "auth", "logout", one.origin); r.Err != nil {
		t.Fatal(r)
	}
	if r := run("", "auth", "status"); r.Err != nil || !strings.Contains(r.Stdout, " at "+strings.TrimPrefix(two.origin, "http://")) {
		t.Fatal(r)
	}
	if r := run("", "auth", "status", one.origin); r.Err == nil || !strings.Contains(r.Err.Error(), "not signed in") {
		t.Fatal(r)
	}
}

// A person approves a code, and goes on as themselves past the end of each token
// until they sign out.
func TestSigningInAtTheIssuer(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	t.Setenv("CXZ_PROJECT_ID", "")
	f := newRosterJoinFixture(t)
	f.attachNode(t)
	// Less than what a token is renewed ahead of.
	f.issuer.Lifetime(3 * time.Second)
	f.issuer.ApproveAfter(1)
	state := t.TempDir()
	run := func(args ...string) xlitest.Result { return xlitest.Run(t, newRoot(state), args...) }
	login := run("auth", "login", "--device", f.origin)
	if login.Err != nil || !strings.Contains(login.Stderr, f.issuer.URL) || !strings.Contains(login.Stdout, "signed in as owner at ") {
		t.Fatal(login)
	}
	if asks := f.issuer.DeviceAuthorizations(); len(asks) != 1 || asks[0].Get("audience") != "urn:example:cxz:api" || asks[0].Get("client_id") != "cxz-cli" || !strings.Contains(asks[0].Get("scope"), "offline_access") {
		t.Fatal(asks)
	}
	waitAttached(t, state)
	if r := run("auth", "status"); r.Err != nil || !strings.Contains(r.Stdout, "renews itself") || !strings.Contains(r.Stdout, "owner at ") {
		t.Fatal(r)
	}

	// Each request has a token of its own.
	if len(f.issuer.TokenRequests()) < 4 {
		t.Fatal("the sign-in was not renewed")
	}

	if r := run("auth", "logout"); r.Err != nil || !strings.Contains(r.Stdout, "signed out") {
		t.Fatal(r)
	}
	if len(f.issuer.Revocations()) == 0 {
		t.Fatal("the issuer was not told")
	}
	if left, _ := filepath.Glob(filepath.Join(state, "hub-sign-ins", "*")); len(left) != 0 {
		t.Fatal(left)
	}
	if r := run("hub", "nodes"); r.Err == nil || !strings.Contains(r.Err.Error(), "cxz auth login") {
		t.Fatal(r)
	}
}

// The hub ends a stream with the token it was opened with. The sign-in goes on,
// and so does whoever is following a session.
func TestEventsGoOnPastATokensEnd(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	t.Setenv("CXZ_PROJECT_ID", "")
	f := newRosterJoinFixture(t)
	f.attachNode(t)
	f.issuer.Lifetime(3 * time.Second)
	f.issuer.ApproveAfter(1)
	state := t.TempDir()
	if r := xlitest.Run(t, newRoot(state), "auth", "login", "--device", f.origin); r.Err != nil {
		t.Fatal(r)
	}
	waitAttached(t, state)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	events := make(chan xlitest.Result, 1)
	go func() {
		events <- (&xlitest.Harness{Cmd: newRoot(state), Ctx: ctx}).Run(t, "--endpoint", "hub://"+strings.TrimPrefix(f.origin, "http://")+"/box", "session", "events", "far-session")
	}()
	select {
	case r := <-events:
		t.Fatal("the stream ended with its token:", r)
	case <-time.After(8 * time.Second):
	}
	cancel()
	// The node is asked for what comes after the last event, and not from the
	// beginning.
	if r := <-events; r.Err != nil || strings.Count(r.Stdout, "first") != 1 || strings.Count(r.Stdout, "second") != 1 {
		t.Fatal(r)
	}
}

// A sign-in begun in one command is finished by the next, which finds its hub.
func TestFinishingASignInLater(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	f := newRosterJoinFixture(t)
	for _, begin := range []struct {
		args []string
		code int
	}{{[]string{"--no-wait"}, 0}, {[]string{"--wait", "1"}, unanswered}} {
		state := t.TempDir()
		begun := xlitest.Run(t, newRoot(state), append(append([]string{"auth", "login", "--json"}, begin.args...), f.origin)...)
		code := 0
		var exit *exitError
		if errors.As(begun.Err, &exit) {
			code = exit.code
		}
		if code != begin.code || !strings.Contains(begun.Stdout, `"status":"pending"`) {
			t.Fatal(begin.args, begun)
		}
		if !f.issuer.Approve("") {
			t.Fatal("nothing waits to be approved")
		}
		if r := xlitest.Run(t, newRoot(state), "auth", "login", "--wait", "20"); r.Err != nil || !strings.Contains(r.Stdout, "signed in as owner") {
			t.Fatal(begin.args, r)
		}
	}
}

// What a token's holder can administer on their node, and what the command says
// where only a person at the machine, or on another connection, can.
func TestAdministeringANodeThroughAHub(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	t.Setenv("CXZ_PROJECT_ID", "")
	f, far := newRosterJoinFixture(t), &farManager{}
	f.attach(t, far.register)
	_, token := f.accessToken(t)
	state := t.TempDir()
	if r := (&xlitest.Harness{Cmd: newRoot(state), Stdin: token + "\n"}).Run(t, "auth", "login", "--with-token", f.origin+"/"); r.Err != nil {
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
