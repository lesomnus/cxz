//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/hubclient"
	"github.com/lesomnus/cxz/internal/hubupdate"
	"github.com/lesomnus/cxz/internal/versionpin"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli/xlitest"
)

// updatedNode is a Manager that takes updates from its hub, and is done at once.
type updatedNode struct {
	resource.UnimplementedInstallationServiceServer
	mu   sync.Mutex
	last *hubupdate.Progress
	asks []hubupdate.Ask
	hold bool // it waits for turns instead
	fail bool
}

func (n *updatedNode) HubUpdates(context.Context, *resource.HubUpdatesRequest) (*resource.HubUpdatesReply, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	data, err := json.Marshal(hubupdate.Report{Status: hubupdate.Status{Protocol: 1, Installation: "far", Mode: "hub", Hub: true, Running: hubupdate.Version{Version: "v1.0.0"},
		Available: &hubupdate.Version{Version: "v1.1.0"}, Outdated: []hubupdate.Runtimes{{Projects: 2}}, Request: n.last}})
	return resource.HubUpdatesReply_builder{Report: data}.Build(), err
}

func (n *updatedNode) ChangeHubUpdate(_ context.Context, r *resource.ChangeHubUpdateRequest) (*resource.ChangeHubUpdateReply, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	var c hubupdate.Change
	if err := json.Unmarshal(r.GetChange(), &c); err != nil {
		return nil, err
	}
	out := hubupdate.Answer{}
	switch {
	case c.Start != nil:
		n.asks = append(n.asks, *c.Start)
		n.last = &hubupdate.Progress{ID: c.Start.ID, State: hubupdate.Succeeded, From: hubupdate.Version{Version: "v1.0.0"}, To: hubupdate.Version{Version: "v1.1.0"}}
		if n.hold {
			n.last.State, n.last.Turns = hubupdate.Waiting, 2
		}
		if n.fail {
			n.last.State, n.last.Reason = hubupdate.Failed, "it did not start"
		}
		out.Progress = n.last
	case c.Cancel != nil:
		n.last.State, n.last.Turns = hubupdate.Cancelled, 0
		out.Progress = n.last
	}
	data, err := json.Marshal(out)
	return resource.ChangeHubUpdateReply_builder{Answer: data}.Build(), err
}

// hostOfHub is a state directory whose web configuration is that of the hub.
func (f *joinFixture) hostOfHub(t *testing.T, identity string) string {
	t.Helper()
	root := t.TempDir()
	listen := strings.TrimPrefix(f.origin, "http://")
	for name, text := range map[string]string{
		"web.json":  `{"origin":"` + f.origin + `","listen":"` + listen + `","access_token_file":"web-token","identity":` + identity + `}`,
		"web-token": strings.Repeat("t", 32) + "\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func (f *joinFixture) attachUpdated(t *testing.T) *updatedNode {
	t.Helper()
	n := &updatedNode{}
	g := grpc.NewServer()
	resource.RegisterInstallationServiceServer(g, n)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go g.Serve(l)
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient(l.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	f.manager = conn
	f.attach(t, func(g *grpc.Server) { resource.RegisterInstallationServiceServer(g, n) })
	return n
}

func TestUpdatingNodesOnTheHubsHost(t *testing.T) {
	was := updatesAsked
	updatesAsked = 20 * time.Millisecond
	t.Cleanup(func() { updatesAsked = was })
	f := newJoinFixture(t)
	node := f.attachUpdated(t)
	root := f.hostOfHub(t, "{}")
	run := func(args ...string) xlitest.Result {
		t.Helper()
		return xlitest.Run(t, newRoot(root), append([]string{"hub", "update"}, args...)...)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		got := run("status")
		if got.Err != nil {
			t.Fatal(got.Err, got.Stderr)
		}
		if strings.Contains(got.Stdout, "from the hub") {
			for _, want := range []string{"NAME", "box", "v1.0.0 (2 projects on another)", "v1.1.0"} {
				if !strings.Contains(got.Stdout, want) {
					t.Fatalf("no %q in %s", want, got.Stdout)
				}
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(got.Stdout)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got := run("start", "--to", "@stable", "--wait", "box"); got.Err != nil || !strings.Contains(got.Stdout, "box: v1.1.0 succeeded") {
		t.Fatal(got.Err, got.Stdout, got.Stderr)
	}
	if len(node.asks) != 1 || node.asks[0].Target != "@stable" || !strings.HasPrefix(node.asks[0].By, "user ") {
		t.Fatalf("%+v", node.asks)
	}
	node.mu.Lock()
	node.fail = true
	node.mu.Unlock()
	if got := run("start", "--all", "--wait"); got.Err == nil || !strings.Contains(got.Err.Error(), "not updated: box") || !strings.Contains(got.Stdout, "it did not start") {
		t.Fatal(got.Err, got.Stdout)
	}
	node.mu.Lock()
	node.fail, node.hold = false, true
	node.mu.Unlock()
	if got := run("start", "@box"); got.Err != nil {
		t.Fatal(got.Err)
	}
	for !strings.Contains(run("status").Stdout, "waiting for 2 turns") {
		if time.Now().After(deadline) {
			t.Fatal(run("status").Stdout)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := run("start", "box"); got.Err == nil || !strings.Contains(got.Err.Error(), "under way or waiting already") {
		t.Fatal(got.Err)
	}
	if got := run("cancel", "box"); got.Err != nil {
		t.Fatal(got.Err)
	}
	for !strings.Contains(run("status").Stdout, "cancelled") {
		if time.Now().After(deadline) {
			t.Fatal(run("status").Stdout)
		}
		time.Sleep(20 * time.Millisecond)
	}
	got := run("status", "--format", "json")
	var rows []struct {
		Hub, Name string
		Update    hubclient.Update
	}
	if err := json.Unmarshal([]byte(got.Stdout), &rows); err != nil || len(rows) != 1 || rows[0].Hub != f.origin || rows[0].Name != "box" || rows[0].Update.State != "cancelled" {
		t.Fatal(err, got.Stdout)
	}

	for want, args := range map[string][]string{
		"name one node, or --all": {"start"},
		"no node \"other\"":       {"start", "other"},
		"name a version":          {"start", "--to", "https://evil.example/cxz", "box"},
		"no update of box":        {"cancel", "box"},
	} {
		if got := run(args...); got.Err == nil || !strings.Contains(got.Err.Error(), want) {
			t.Errorf("%v: %v", args, got.Err)
		}
	}
	if got := run("start", "--all", "box"); got.Err == nil {
		t.Error("both one and all")
	}
	if strings.Contains(got.Stdout+got.Stderr, strings.Repeat("t", 32)) {
		t.Error("a secret was printed")
	}
}

func TestUpdatesAreStartedOnTheHubsHostOnly(t *testing.T) {
	f := newJoinFixture(t)
	node := f.attachUpdated(t)
	// Somebody with an access token sees, and starts nothing.
	client := t.TempDir()
	_, token := f.accessToken(t)
	h := &xlitest.Harness{Cmd: newRoot(client), Stdin: token + "\n"}
	if got := h.Run(t, "hub", "login", f.origin); got.Err != nil {
		t.Fatal(got.Err, got.Stderr)
	}
	if got := xlitest.Run(t, newRoot(client), "hub", "update", "status"); got.Err != nil || !strings.Contains(got.Stdout, "box") {
		t.Fatal(got.Err, got.Stdout)
	}
	for _, args := range [][]string{{"start", "box"}, {"cancel", "box"}} {
		if got := xlitest.Run(t, newRoot(client), append([]string{"hub", "update"}, args...)...); got.Err == nil || !strings.Contains(got.Err.Error(), "no hub runs on this host") {
			t.Fatal(got.Err)
		}
	}
	if got := xlitest.Run(t, newRoot(f.hostOfHub(t, `{"token_login":false,"oidc":{"issuer":"https://idp.example","client_id":"x","client_secret_file":"web-token"},"admins":["a@example.com"]}`)), "hub", "update", "start", "--all"); got.Err == nil || !strings.Contains(got.Err.Error(), "token_login") {
		t.Fatal(got.Err)
	}
	if len(node.asks) != 0 {
		t.Fatal(node.asks)
	}
}

func TestNodesOfTheSameNameAreNamedByID(t *testing.T) {
	owner := func(email string) *hubclient.Owner { return &hubclient.Owner{Email: email} }
	nodes := []hubclient.NodeUpdate{{ID: "1", Name: "box", Owner: owner("a@example.com")}, {ID: "2", Name: "box", Owner: owner("b@example.com")}, {ID: "3", Name: "other"}}
	if n, err := namedNode(nodes, "@other"); err != nil || n.ID != "3" {
		t.Fatal(n, err)
	}
	if n, err := namedNode(nodes, "2"); err != nil || n.ID != "2" {
		t.Fatal(n, err)
	}
	if _, err := namedNode(nodes, "box"); err == nil || !strings.Contains(err.Error(), "1 of a@example.com, 2 of b@example.com") {
		t.Fatal(err)
	}
}

func TestTheModeIsSetOnTheHost(t *testing.T) {
	root := t.TempDir()
	if got := xlitest.Run(t, newRoot(root), "self-update", "mode", "hub"); got.Err == nil || !strings.Contains(got.Err.Error(), "--server") {
		t.Fatal(got.Err)
	}
	for want, args := range map[string][]string{
		"attached to no hub": {"--server", "hub"},
		"mode must be":       {"--server", "always"},
		"goes with mode hub": {"--server", "--hub", "https://hub.example", "self"},
	} {
		if got := xlitest.Run(t, newRoot(root), append([]string{"self-update", "mode"}, args...)...); got.Err == nil || !strings.Contains(got.Err.Error(), want) {
			t.Errorf("%v: %v", args, got.Err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "web.json"), []byte(`{"hub":{"origin":"https://Hub.example:443/","token_file":"x"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if hub, err := consentedHub(root, ""); err != nil || !strings.HasPrefix(strings.ToLower(hub), "https://hub.example") {
		t.Fatal(hub, err)
	}
	if _, err := localUpdateCommand(t.Context(), root, "mode-hub=not a hub"); err == nil {
		t.Fatal("anything is a hub")
	}
	if _, err := localUpdateCommand(t.Context(), root, "mode-hub=https://hub.example"); err != nil {
		t.Fatal(err)
	}
	if p, err := cxzupdate.Policy(root); err != nil || p.Mode != versionpin.ModeHub || p.Hub != "https://hub.example" || p.Active() {
		t.Fatalf("%+v %v", p, err)
	}
	// The commands there were before still say what they said.
	if _, err := localUpdateCommand(t.Context(), root, "enable"); err != nil {
		t.Fatal(err)
	}
	if p, _ := cxzupdate.Policy(root); p.Mode != versionpin.ModeSelf || p.Hub != "" {
		t.Fatalf("%+v", p)
	}
}
