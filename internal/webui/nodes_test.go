package webui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubstore"
)

// nodesFixture is a hub on a real listener, which a gateway needs to attach,
// with two users and an administrator.
type nodesFixture struct {
	*identityFixture
	url                *url.URL
	alice, bob, root   string
	streams, streamEnd chan string
	manager            grpc.ClientConnInterface // every gateway's
}

func newNodesFixture(t *testing.T, configure ...func(*Config)) *nodesFixture {
	t.Helper()
	p := newFakeProvider(t)
	p.server.Start()
	f := startNodesHub(t, Identity{TokenLogin: true, OIDC: p.config()}, t.TempDir(), configure...)
	f.alice, f.bob, f.root = f.person(t, p, "alice", "alice@example.com"), f.person(t, p, "bob", "bob@example.com"), f.person(t, p, "root", "root@example.com")
	return f
}

// startNodesHub runs a hub on what is in dir, for as long as the test or until it
// is stopped.
func startNodesHub(t *testing.T, identity Identity, dir string, configure ...func(*Config)) *nodesFixture {
	t.Helper()
	f := &nodesFixture{identityFixture: newIdentityFixture(t, identity, dir, configure...), streams: make(chan string, 1), streamEnd: make(chan string, 1)}
	server := httptest.NewServer(f.handler)
	t.Cleanup(server.Close)
	f.url, _ = url.Parse(server.URL)
	return f
}

type createdNode struct {
	ID, Name, State string
	Token           string    `json:"join_token"`
	Expires         time.Time `json:"expires"`
	Owner           *struct{ ID, Email, Name string }
}

func (f *nodesFixture) create(t *testing.T, session, name string) createdNode {
	t.Helper()
	w := f.ask(http.MethodPost, "/hub/nodes", `{"name":"`+name+`"}`, session)
	var v createdNode
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusCreated {
		t.Fatalf("create %s: %d %s", name, w.Code, w.Body)
	}
	return v
}

func (f *nodesFixture) list(t *testing.T, session, query string) []createdNode {
	t.Helper()
	w := f.get("/hub/nodes"+query, session)
	var v struct{ Nodes []createdNode }
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), "token") {
		t.Fatalf("the list tells a token: %s", w.Body)
	}
	return v.Nodes
}

func (f *nodesFixture) join(t *testing.T, token string) attach.Joined {
	t.Helper()
	v, err := attach.Target{Origin: f.url, Token: token}.Join(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// gateway runs a real gateway attached with a credential. It answers with its
// name, so that a test sees which machine it reached.
func (f *nodesFixture) gateway(t *testing.T, name, credential string) (stop func()) {
	t.Helper()
	return attachGateway(t, f.url, name, credential, f.manager, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "SkillService") || strings.Contains(r.URL.Path, "AccountService") {
			// A Manager without the services: what the hub asks by itself is not
			// what these tests are about.
			http.NotFound(w, r)
			return
		}
		if strings.Contains(r.URL.Path, "Stream") {
			_ = http.NewResponseController(w).Flush()
			f.streams <- name
			<-r.Context().Done()
			f.streamEnd <- name
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "theirs", Value: "x"})
		_, _ = io.WriteString(w, name+" "+r.URL.Path+" cookie="+r.Header.Get("Cookie"))
	}))
}

// attachGateway runs a real gateway attached to a hub, in front of a Manager that
// answers a browser's calls with rpc and is reached for terminals over manager,
// nil when a test opens none.
func attachGateway(t *testing.T, hub *url.URL, name, credential string, manager grpc.ClientConnInterface, rpc http.Handler) (stop func()) {
	t.Helper()
	return attachEditing(t, hub, name, credential, nil, manager, rpc)
}

// attachEditing is attachGateway for one that has the installation's files.
func attachEditing(t *testing.T, hub *url.URL, name, credential string, files http.Handler, manager grpc.ClientConnInterface, rpc http.Handler) (stop func()) {
	t.Helper()
	l := listenLoopback(t)
	address := l.Addr().String()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		err := serve(ctx, Config{Listen: address, Origin: "http://" + address, Token: identityToken, Attach: &attach.Target{Origin: hub, Token: credential}, ConfigurationEditor: files},
			manager, fstest.MapFS{"index.html": {Data: []byte("node shell")}}, rpc, func() (net.Listener, error) { return l, nil })
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

func (f *nodesFixture) waitState(t *testing.T, session, id, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		nodes := f.list(t, session, "")
		if i := slices.IndexFunc(nodes, func(n createdNode) bool { return n.ID == id }); i >= 0 && nodes[i].State == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("node never became %s: %+v", want, nodes)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// rpc calls through a handle as a browser would.
func (f *nodesFixture) rpc(handle, session string) *httptest.ResponseRecorder {
	return f.ask(http.MethodPost, "/c/"+handle+"/cxz.SessionService/List", "{}", session, "Connect-Protocol-Version", "1")
}

func TestANodeIsReachedByItsOwnerOnly(t *testing.T) {
	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	if node.State != "pending" || node.Name != "box" || len(node.Token) != 64 || time.Until(node.Expires) > hubstore.JoinTokenLifetime {
		t.Fatalf("%+v", node)
	}
	if w := f.rpc(node.ID, f.alice); w.Code != http.StatusForbidden || strings.Contains(f.ask(http.MethodPost, connectionListPath, "{}", f.alice).Body.String(), `"box"`) {
		t.Fatalf("a node that never joined is a connection: %d", w.Code)
	}
	joined := f.join(t, node.Token)
	if joined.ID != node.ID || joined.Name != "box" {
		t.Fatalf("%+v", joined)
	}
	// Joined and not there is a state, and its owner's to know.
	f.waitState(t, f.alice, node.ID, "detached")
	if w := f.rpc("@box", f.alice); w.Code != http.StatusServiceUnavailable {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.gateway(t, "alice-box", joined.Token)
	f.waitState(t, f.alice, node.ID, "attached")

	// Bob calls a machine of his own by the same name.
	other := f.create(t, f.bob, "box")
	f.gateway(t, "bob-box", f.join(t, other.Token).Token)
	f.waitState(t, f.bob, other.ID, "attached")

	unknown := f.rpc(uuid.NewString(), f.root)
	for _, tc := range []struct{ name, session, handle, reaches string }{
		{"alice by id", f.alice, node.ID, "alice-box"},
		{"alice by name", f.alice, "@box", "alice-box"},
		{"bob by name", f.bob, "@box", "bob-box"},
		{"bob by alice's id", f.bob, node.ID, ""},
		{"alice by bob's id", f.alice, other.ID, ""},
		{"administrator by id", f.root, node.ID, ""},
		{"administrator by name", f.root, "@box", ""},
		{"alice by an id nobody has", f.alice, uuid.NewString(), ""},
		{"alice by a configured name", f.alice, "@far", ""},
	} {
		for range 2 { // the second carries whatever the first left behind
			w := f.rpc(tc.handle, tc.session)
			if tc.reaches == "" {
				if w.Code != unknown.Code || w.Body.String() != unknown.Body.String() || w.Code != http.StatusForbidden {
					t.Fatalf("%s: %d %s, unlike an unknown handle: %d %s", tc.name, w.Code, w.Body, unknown.Code, unknown.Body)
				}
				continue
			}
			if want := tc.reaches + " /cxz.SessionService/List cookie="; w.Code != http.StatusOK || w.Body.String() != want || len(w.Result().Cookies()) != 0 {
				t.Fatalf("%s: %d %s %v", tc.name, w.Code, w.Body, w.Header())
			}
		}
	}
	if w := f.rpc(node.ID, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", w.Code)
	}

	// The list is the same set.
	for _, tc := range []struct {
		name, session string
		ids           []string
	}{{"alice", f.alice, []string{node.ID}}, {"bob", f.bob, []string{other.ID}}, {"administrator", f.root, nil}, {"nobody", "", nil}} {
		body := f.ask(http.MethodPost, connectionListPath, "{}", tc.session).Body.String()
		for _, id := range []string{node.ID, other.ID} {
			if want := slices.Contains(tc.ids, id); strings.Contains(body, `"attach://`+id+`"`) != want {
				t.Fatalf("%s: %s", tc.name, body)
			}
		}
	}

	// Signed in by being attached, in a cache of this user's.
	status := f.get("/c/"+node.ID+"/auth/status", f.alice)
	if identity := status.Header().Get("Payday-Identity"); status.Code != http.StatusNoContent || len(identity) != 32 ||
		identity == f.get("/auth/status", f.alice).Header().Get("Payday-Identity") || identity == f.get("/c/@box/auth/status", f.bob).Header().Get("Payday-Identity") {
		t.Fatalf("%d %v", status.Code, status.Header())
	}
}

// A joined node whose gateway is not attached is waited for, like any attached
// connection, and that it is so is its owner's to know.
func TestADetachedNodeSaysSoToItsOwner(t *testing.T) {
	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	credential := f.join(t, node.Token).Token
	paths := map[string]func(session string) *httptest.ResponseRecorder{
		"rpc":    func(session string) *httptest.ResponseRecorder { return f.rpc(node.ID, session) },
		"status": func(session string) *httptest.ResponseRecorder { return f.get("/c/"+node.ID+"/auth/status", session) },
	}
	detached := func(when string) {
		t.Helper()
		for name, ask := range paths {
			if w := ask(f.alice); w.Code != http.StatusServiceUnavailable || w.Header().Get(connectionStateHeader) != connectionDetached || w.Header().Get("Retry-After") == "" {
				t.Fatalf("%s, %s: %d %v", when, name, w.Code, w.Header())
			}
			for who, session := range map[string]string{"bob": f.bob, "administrator": f.root, "nobody": ""} {
				if w := ask(session); w.Code == http.StatusServiceUnavailable || w.Header().Get(connectionStateHeader) != "" {
					t.Fatalf("%s, %s tells %s: %d %v", when, name, who, w.Code, w.Header())
				}
			}
		}
	}
	detached("before attaching")
	stop := f.gateway(t, "box", credential)
	f.waitState(t, f.alice, node.ID, "attached")
	for name, ask := range paths {
		if w := ask(f.alice); w.Code >= 400 || w.Header().Get(connectionStateHeader) != "" {
			t.Fatalf("attached, %s: %d %v", name, w.Code, w.Header())
		}
	}
	stop()
	f.waitState(t, f.alice, node.ID, "detached")
	detached("after it went away")
}

// Joining again is how a credential is replaced: what is attached with the old
// one ends at once, with its streams, and cannot come back.
func TestJoiningAgainReplacesTheCredential(t *testing.T) {
	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	old := f.join(t, node.Token)
	f.gateway(t, "old", old.Token)
	f.waitState(t, f.alice, node.ID, "attached")
	f.openStream(t, node.ID)

	w := f.ask(http.MethodPost, "/hub/nodes/"+node.ID+"/join-token", "", f.alice)
	var issued createdNode
	if err := json.Unmarshal(w.Body.Bytes(), &issued); err != nil || w.Code != http.StatusOK || len(issued.Token) != 64 || issued.Expires.IsZero() {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if got := f.rpc(node.ID, f.alice); got.Code != http.StatusOK {
		t.Fatal("asking for a token already ended the attachment:", got.Code)
	}
	fresh := f.join(t, issued.Token)
	f.waitStreamEnd(t)
	if conn, err := (attach.Target{Origin: f.url, Token: old.Token}).Dial(t.Context()); err == nil {
		conn.Close()
		t.Fatal("the replaced credential attaches")
	} else if !strings.Contains(err.Error(), "401") {
		t.Fatal(err)
	}
	f.gateway(t, "new", fresh.Token)
	f.waitState(t, f.alice, node.ID, "attached")
	if got := f.rpc("@box", f.alice); !strings.HasPrefix(got.Body.String(), "new ") {
		t.Fatalf("%d %s", got.Code, got.Body)
	}
}

func TestRemovingANodeEndsItsAttachment(t *testing.T) {
	logged := captureLog(t)
	f := newNodesFixture(t)
	for _, remover := range []struct{ name, session string }{{"owner", f.alice}, {"administrator", f.root}} {
		node := f.create(t, f.alice, "box")
		joined := f.join(t, node.Token)
		stop := f.gateway(t, "box", joined.Token)
		f.waitState(t, f.alice, node.ID, "attached")
		f.openStream(t, node.ID)
		if w := f.ask(http.MethodDelete, "/hub/nodes/"+node.ID, "", remover.session); w.Code != http.StatusNoContent {
			t.Fatalf("%s: %d %s", remover.name, w.Code, w.Body)
		}
		f.waitStreamEnd(t)
		if _, err := (attach.Target{Origin: f.url, Token: joined.Token}).Dial(t.Context()); err == nil || !strings.Contains(err.Error(), "401") {
			t.Fatalf("%s: a removed node attaches: %v", remover.name, err)
		}
		if w := f.rpc(node.ID, f.alice); w.Code != http.StatusForbidden || len(f.list(t, f.alice, "")) != 0 {
			t.Fatalf("%s: %d", remover.name, w.Code)
		}
		stop()
		// Who removed it: its owner, or somebody else.
		line := regexp.MustCompile("cxz web: node " + node.ID + ` of user (\S+) removed by user (\S+) from \S+`).FindStringSubmatch(logged.String())
		if len(line) != 3 || uuid.Validate(line[1]) != nil || uuid.Validate(line[2]) != nil || (line[1] == line[2]) != (remover.name == "owner") {
			t.Fatalf("%s: %q in\n%s", remover.name, line, logged)
		}
	}
}

func (f *nodesFixture) rename(t *testing.T, session, id, name string) {
	t.Helper()
	w := f.ask(http.MethodPatch, "/hub/nodes/"+id, `{"name":"`+name+`"}`, session)
	var v createdNode
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK || v.ID != id || v.Name != name || v.Token != "" {
		t.Fatalf("rename to %s: %d %s", name, w.Code, w.Body)
	}
}

// A name is only what its owner calls a node. What is under way over its
// attachment does not notice.
func TestRenamingANodeInterruptsNothing(t *testing.T) {
	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	credential := f.join(t, node.Token).Token
	entered, release := make(chan struct{}), make(chan struct{})
	attachGateway(t, f.url, "box", credential, nil, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "SkillService"):
			http.NotFound(w, r)
		case strings.HasSuffix(r.URL.Path, "/Get"):
			close(entered)
			<-release
			_, _ = io.WriteString(w, "finished")
		default:
			_, _ = io.WriteString(w, "answered")
		}
	}))
	f.waitState(t, f.alice, node.ID, "attached")
	before, err := f.auth(t).NodeByCredential(t.Context(), credential)
	if err != nil {
		t.Fatal(err)
	}

	answered := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		answered <- f.ask(http.MethodPost, "/c/@box/cxz.SessionService/Get", "{}", f.alice, "Connect-Protocol-Version", "1")
	}()
	<-entered
	f.rename(t, f.alice, node.ID, "laptop")
	select {
	case w := <-answered:
		t.Fatalf("the rename ended a request: %d %s", w.Code, w.Body)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if w := <-answered; w.Code != http.StatusOK || w.Body.String() != "finished" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	for handle, want := range map[string]int{node.ID: http.StatusOK, "@laptop": http.StatusOK, "@box": http.StatusForbidden} {
		if w := f.rpc(handle, f.alice); w.Code != want {
			t.Fatalf("%s: %d %s", handle, w.Code, w.Body)
		}
	}
	if body := f.ask(http.MethodPost, connectionListPath, "{}", f.alice).Body.String(); !strings.Contains(body, `"laptop"`) || strings.Contains(body, `"box"`) || !strings.Contains(body, "attach://"+node.ID) {
		t.Fatal(body)
	}
	if v := (skillsHub{f}).skills(t, f.alice); len(v.Nodes) != 1 || v.Nodes[0].Name != "laptop" || !v.Nodes[0].Attached {
		t.Fatalf("%+v", v)
	}
	if nodes := f.list(t, f.alice, ""); len(nodes) != 1 || nodes[0].Name != "laptop" || nodes[0].State != "attached" {
		t.Fatalf("%+v", nodes)
	}
	// The name it had is free, its credential is still the one it has, and it did
	// not have to attach again.
	f.create(t, f.alice, "box")
	if stored, err := f.auth(t).NodeByCredential(t.Context(), credential); err != nil || stored.Name != "laptop" || !stored.LastAttached.Equal(before.LastAttached) {
		t.Fatalf("%+v, was %+v: %v", stored, before, err)
	}
}

// Names are changed while they are listed, resolved and compared. Two nodes that
// swap names are both there whenever somebody looks.
func TestNodesAreRenamedWhileTheyAreUsed(t *testing.T) {
	f := newNodesFixture(t)
	var ids []string
	for _, name := range []string{"a", "b"} {
		node := f.create(t, f.alice, name)
		ids = append(ids, node.ID)
		f.gateway(t, name, f.join(t, node.Token).Token)
		f.waitState(t, f.alice, node.ID, "attached")
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range 2 {
		for _, look := range []func(){
			func() {
				body := f.ask(http.MethodPost, connectionListPath, "{}", f.alice).Body.String()
				if !strings.Contains(body, ids[0]) || !strings.Contains(body, ids[1]) {
					t.Errorf("a node is missing: %s", body)
				}
			},
			func() {
				for _, id := range ids {
					if w := f.rpc(id, f.alice); w.Code != http.StatusOK {
						t.Errorf("%d %s", w.Code, w.Body)
					}
				}
			},
			func() { f.rpc("@a", f.alice) },
			func() { f.get("/hub/skills", f.alice) },
			func() { f.get("/hub/nodes", f.alice) },
		} {
			wg.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
						look()
					}
				}
			})
		}
	}
	for i := range 10 {
		at := i % 2
		f.rename(t, f.alice, ids[at], "spare")
		f.rename(t, f.alice, ids[1-at], []string{"a", "b"}[i%2])
		f.rename(t, f.alice, ids[at], []string{"b", "a"}[i%2])
	}
	close(stop)
	wg.Wait()
}

// Of several who take one name at once, one gets it.
func TestOneNodeGetsAName(t *testing.T) {
	f := newNodesFixture(t)
	var ids []string
	for i := range 6 {
		ids = append(ids, f.create(t, f.alice, fmt.Sprintf("n%d", i)).ID)
	}
	codes := make(chan int, len(ids)+1)
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { codes <- f.ask(http.MethodPatch, "/hub/nodes/"+id, `{"name":"box"}`, f.alice).Code })
	}
	wg.Go(func() { codes <- f.ask(http.MethodPost, "/hub/nodes", `{"name":"box"}`, f.alice).Code })
	wg.Wait()
	close(codes)
	won := 0
	for code := range codes {
		if code < 300 {
			won++
		} else if code != http.StatusConflict {
			t.Error(code)
		}
	}
	if won != 1 {
		t.Fatalf("%d have one name", won)
	}
}

// A browser that left does not leave the hub and its store with two names.
func TestARenameNobodyWaitsForIsWhole(t *testing.T) {
	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	f.join(t, node.Token)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f.askContext(ctx, http.MethodPatch, "/hub/nodes/"+node.ID, `{"name":"laptop"}`, f.alice)
	stored := f.list(t, f.alice, "")[0].Name
	if body := f.ask(http.MethodPost, connectionListPath, "{}", f.alice).Body.String(); stored != "laptop" || !strings.Contains(body, `"laptop"`) {
		t.Fatal(stored, body)
	}
}

func (f *nodesFixture) openStream(t *testing.T, id string) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }() // how the proxy reports a response cut short
		f.ask(http.MethodPost, "/c/"+id+"/cxz.SessionService/Stream", "{}", f.alice, "Connect-Protocol-Version", "1")
	}()
	t.Cleanup(func() {
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("the browser's side of the stream stayed open")
		}
	})
	select {
	case <-f.streams:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not open")
	}
}

func (f *nodesFixture) waitStreamEnd(t *testing.T) {
	t.Helper()
	select {
	case <-f.streamEnd:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream outlived the attachment")
	}
}

func TestNodesOutliveTheHubsProcess(t *testing.T) {
	dir := t.TempDir()
	first := &nodesFixture{identityFixture: newIdentityFixture(t, Identity{TokenLogin: true}, dir)}
	owner := first.token(t)
	node := first.create(t, owner, "box")
	first.rename(t, owner, node.ID, "renamed")
	first.stop()
	second := &nodesFixture{identityFixture: newIdentityFixture(t, Identity{TokenLogin: true}, dir)}
	server := httptest.NewServer(second.handler)
	defer server.Close()
	second.url, _ = url.Parse(server.URL)
	session := second.token(t)
	if nodes := second.list(t, session, ""); len(nodes) != 1 || nodes[0].ID != node.ID || nodes[0].Name != "renamed" || nodes[0].State != "pending" {
		t.Fatalf("%+v", nodes)
	}
	second.gateway(t, "box", second.join(t, node.Token).Token)
	second.waitState(t, session, node.ID, "attached")
}

// Nodes come and go while people list, open and attach them. What this checks is
// mostly the race detector's to say.
func TestNodesChangeWhileTheyAreUsed(t *testing.T) {
	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	credential := f.join(t, node.Token).Token
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for range 5 {
				w := f.ask(http.MethodPost, "/hub/nodes", fmt.Sprintf(`{"name":"n%d"}`, i), f.alice)
				var v createdNode
				if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
					t.Errorf("%d %s", w.Code, w.Body)
					return
				}
				f.rpc(v.ID, f.alice)
				f.ask(http.MethodPost, connectionListPath, "{}", f.alice)
				if w := f.ask(http.MethodDelete, "/hub/nodes/"+v.ID, "", f.alice); w.Code != http.StatusNoContent {
					t.Errorf("%d %s", w.Code, w.Body)
				}
			}
		})
		wg.Go(func() {
			for range 5 {
				if conn, err := (attach.Target{Origin: f.url, Token: credential}).Dial(t.Context()); err == nil {
					conn.Close()
				}
			}
		})
	}
	// The credential is taken away in the middle of that.
	if w := f.ask(http.MethodDelete, "/hub/nodes/"+node.ID, "", f.alice); w.Code != http.StatusNoContent {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	wg.Wait()
	if left := f.list(t, f.alice, ""); len(left) != 0 {
		t.Fatalf("%+v", left)
	}
}

func TestManagingNodes(t *testing.T) {
	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	path := "/hub/nodes/" + node.ID
	other := f.create(t, f.alice, "other")
	for _, tc := range []struct {
		name, method, path, body, session string
		code                              int
	}{
		{"list signed out", "GET", "/hub/nodes", "", "", 401},
		{"create signed out", "POST", "/hub/nodes", `{"name":"x"}`, "", 401},
		{"remove signed out", "DELETE", path, "", "", 401},
		{"another user's: remove", "DELETE", path, "", f.bob, 404},
		{"another user's: join token", "POST", path + "/join-token", "", f.bob, 404},
		{"another user's: anything", "GET", path, "", f.bob, 404},
		{"nobody's: remove", "DELETE", "/hub/nodes/" + uuid.NewString(), "", f.bob, 404},
		{"no id", "DELETE", "/hub/nodes/box", "", f.alice, 404},
		{"nothing there", "POST", path + "/other", "", f.alice, 404},
		{"administrator takes a join token", "POST", path + "/join-token", "", f.root, 403},
		{"everybody's as a user", "GET", "/hub/nodes?all=true", "", f.alice, 403},
		{"wrong method", "PUT", "/hub/nodes", "", f.alice, 405},

		{"rename signed out", "PATCH", path, `{"name":"x"}`, "", 401},
		{"another user's: rename", "PATCH", path, `{"name":"x"}`, f.bob, 404},
		{"nobody's: rename", "PATCH", "/hub/nodes/" + uuid.NewString(), `{"name":"x"}`, f.alice, 404},
		{"administrator renames another's", "PATCH", path, `{"name":"x"}`, f.root, 403},
		{"rename without a name", "PATCH", path, `{}`, f.alice, 400},
		{"rename with something else", "PATCH", path, `{"name":"x","owner":"y"}`, f.alice, 400},
		{"rename to what is no path", "PATCH", path, `{"name":"My Box"}`, f.alice, 400},
		{"rename to the hub's name", "PATCH", path, `{"name":"mine"}`, f.alice, 409},
		{"rename to a configured connection's", "PATCH", path, `{"name":"far"}`, f.alice, 409},
		{"rename to another of one's own", "PATCH", path, `{"name":"other"}`, f.alice, 409},
		{"rename to the name it has", "PATCH", path, `{"name":"box"}`, f.alice, 200},

		{"no body", "POST", "/hub/nodes", "", f.alice, 400},
		{"unknown field", "POST", "/hub/nodes", `{"name":"x","owner":"y"}`, f.alice, 400},
		{"no name", "POST", "/hub/nodes", `{}`, f.alice, 400},
		{"name that is no path", "POST", "/hub/nodes", `{"name":"My Box"}`, f.alice, 400},
		{"name of the hub", "POST", "/hub/nodes", `{"name":"mine"}`, f.alice, 409},
		{"name of a configured connection", "POST", "/hub/nodes", `{"name":"far"}`, f.alice, 409},
		{"own name again", "POST", "/hub/nodes", `{"name":"box"}`, f.alice, 409},
	} {
		if w := f.ask(tc.method, tc.path, tc.body, tc.session); w.Code != tc.code {
			t.Errorf("%s: %d %s, want %d", tc.name, w.Code, w.Body, tc.code)
		}
	}
	if a, b := f.ask("DELETE", path, "", f.bob), f.ask("DELETE", "/hub/nodes/"+uuid.NewString(), "", f.bob); a.Body.String() != b.Body.String() {
		t.Fatal("somebody else's node is told apart:", a.Body, b.Body)
	}
	r := httptest.NewRequest(http.MethodDelete, identityOrigin+path, nil)
	r.AddCookie(&http.Cookie{Name: cookieName, Value: f.alice})
	w := httptest.NewRecorder()
	if f.handler.ServeHTTP(w, r); w.Code != http.StatusForbidden {
		t.Fatal("removed without an origin:", w.Code)
	}

	f.ask("DELETE", "/hub/nodes/"+other.ID, "", f.alice)
	f.create(t, f.bob, "box")
	if own := f.list(t, f.alice, ""); len(own) != 1 || own[0].ID != node.ID || own[0].Owner != nil {
		t.Fatalf("%+v", own)
	}
	if own := f.list(t, f.root, ""); len(own) != 0 {
		t.Fatalf("%+v", own)
	}
	all := f.list(t, f.root, "?all=true")
	if len(all) != 2 || all[0].Owner == nil || all[0].Owner.Email != "alice@example.com" || all[1].Owner.Email != "bob@example.com" {
		t.Fatalf("%+v", all)
	}

	for i := range maxUserNodes - 1 {
		f.create(t, f.alice, fmt.Sprintf("n%d", i))
	}
	if w := f.ask("POST", "/hub/nodes", `{"name":"more"}`, f.alice); w.Code != http.StatusConflict {
		t.Fatal(w.Code, w.Body)
	}
	f.create(t, f.bob, "more")
}

func TestARefusedJoinSaysNothing(t *testing.T) {
	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	replaced := node.Token
	w := f.ask(http.MethodPost, "/hub/nodes/"+node.ID+"/join-token", "", f.alice)
	var issued createdNode
	if err := json.Unmarshal(w.Body.Bytes(), &issued); err != nil {
		t.Fatal(err)
	}
	try := func(address, authorization string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, f.url.String()+attach.JoinPath, nil)
		r.RemoteAddr = address
		if authorization != "" {
			r.Header.Set("Authorization", authorization)
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		return w
	}
	ok := try("192.0.2.1:1", "Bearer "+issued.Token)
	if ok.Code != http.StatusOK || ok.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(ok.Code, ok.Header())
	}
	var joined attach.Joined
	_ = json.Unmarshal(ok.Body.Bytes(), &joined)
	var first *httptest.ResponseRecorder
	for _, bad := range []string{"", "Basic x", "Bearer ", "Bearer wrong", "Bearer " + issued.Token, "Bearer " + replaced, "Bearer " + joined.Token} {
		w := try("192.0.2.2:1", bad)
		if first == nil {
			first = w
		}
		if w.Code != http.StatusUnauthorized || w.Body.String() != first.Body.String() || fmt.Sprint(w.Header()) != fmt.Sprint(first.Header()) {
			t.Fatalf("%q: %d %s %v", bad, w.Code, w.Body, w.Header())
		}
	}
	for range failuresPerMinute {
		try("192.0.2.3:1", "Bearer wrong")
	}
	again := f.create(t, f.alice, "other")
	if w := try("192.0.2.3:2", "Bearer "+again.Token); w.Code != http.StatusTooManyRequests {
		t.Fatal(w.Code)
	}
	if w := try("192.0.2.4:1", "Bearer "+again.Token); w.Code != http.StatusOK {
		t.Fatal("being made to wait used up the token:", w.Code)
	}
	if f.token(t) == "" {
		t.Fatal("failed joins closed the sign-in")
	}
}

func TestAGatewayWithoutIdentitiesTakesNoNodes(t *testing.T) {
	h, _, _ := hubFixture(t)
	server := httptest.NewServer(h)
	defer server.Close()
	origin, _ := url.Parse(server.URL)
	_, err := attach.Target{Origin: origin, Token: identityToken}.Join(t.Context())
	if err == nil || errors.Is(err, attach.ErrJoinRefused) || !strings.Contains(err.Error(), "not a hub that takes nodes") {
		t.Fatal(err)
	}
	if conn, err := (attach.Target{Origin: origin, Token: identityToken}).Dial(t.Context()); err == nil {
		conn.Close()
		t.Fatal("it takes attachments")
	}
}
