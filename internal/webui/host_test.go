package webui

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/fstest"

	"google.golang.org/grpc"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/hostaudit"
)

// testHost is a host with one topic, which counts what it was asked to change.
func testHost(name string, changes *[]string) func(*Config) {
	topic := func(w http.ResponseWriter, r *http.Request) {
		if hostadmin.Changes(r) {
			*changes = append(*changes, name)
			w.Header().Set(hostadmin.ChangeHeader, "thing saved")
		}
		_, _ = io.WriteString(w, name)
	}
	return func(c *Config) {
		c.Host, c.HostChanges = hostadmin.Topics{"thing": http.HandlerFunc(topic)}, true
	}
}

func hostOff(c *Config) { c.HostChanges = false }

const hostThing = "/host/thing"

// A gateway of one owner: only a signed-in browser of this origin, and only
// where the configuration has it on.
func TestTheOwnerChangesTheHostWhenItIsOn(t *testing.T) {
	said := captureLogs(t)
	state := t.TempDir()
	dir, err := hostaudit.Prepare(state)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                   string
		off, noHost, signedOut bool
		origin                 string
		get, put               int
		access                 string
	}{
		{name: "on", origin: identityOrigin, get: 200, put: 200, access: `{"changes":true,"host":"ready","topics":["thing"]}`},
		{name: "off", off: true, origin: identityOrigin, get: 200, put: 403, access: `{"changes":false,"host":"ready","topics":["thing"]}`},
		{name: "another origin", origin: "https://evil.example", get: 403, put: 403},
		{name: "no origin", get: 200, put: 403},
		{name: "signed out", signedOut: true, origin: identityOrigin, get: 401, put: 401},
		{name: "no helper", noHost: true, origin: identityOrigin, get: 503, put: 503, access: `{"changes":true,"host":"unavailable","topics":[]}`},
	} {
		var changed []string
		c := Config{Listen: "127.0.0.1:7350", Origin: identityOrigin, Token: identityToken}
		testHost("host", &changed)(&c)
		c.Audit = hostaudit.Open(dir)
		c.HostChanges = !tc.off
		if tc.noHost {
			c.Host = nil
		}
		h, stop, err := Handler(c, nil, fstest.MapFS{"index.html": {Data: []byte("shell")}}, http.NotFoundHandler())
		if err != nil {
			t.Fatal(err)
		}
		f := &identityFixture{handler: h}
		session := ""
		if !tc.signedOut {
			session = f.token(t)
		}
		for method, want := range map[string]int{http.MethodGet: tc.get, http.MethodPut: tc.put, http.MethodPost: tc.put, http.MethodDelete: tc.put} {
			if w := f.ask(method, hostThing, "{}", session, "Origin", tc.origin); w.Code != want {
				t.Errorf("%s: %s: %d %s", tc.name, method, w.Code, w.Body)
			}
		}
		if want := map[bool]int{true: 3}[tc.put == 200]; len(changed) != want {
			t.Errorf("%s: %d changes reached the host", tc.name, len(changed))
		}
		if tc.access != "" {
			if w := f.get(hostadmin.Prefix, session); strings.TrimSpace(w.Body.String()) != tc.access {
				t.Errorf("%s: %s", tc.name, w.Body)
			}
		}
		stop()
	}
	text := said.String()
	for _, want := range []string{`host change at this installation by its owner from 192.0.2.1:1234: PUT "/host/thing": 200 "thing saved"`, `"/host/thing": 403 ""`} {
		if !strings.Contains(text, want) {
			t.Errorf("no %s in %s", want, text)
		}
	}
	if strings.Contains(text, "GET") || strings.Contains(text, identityToken) {
		t.Error(text)
	}
	// Each gateway is gone by now, and its log with it.
	kept, err := hostaudit.Read(state, 1000)
	if err != nil || len(kept) != strings.Count(text, "host change at") {
		t.Fatal(kept, err)
	}
	e := kept[0]
	if e.At != "this installation" || e.Who != "its owner" || e.From != "192.0.2.1:1234" || e.Path != hostThing || e.Status != 200 || e.What != "thing saved" || e.Time.IsZero() {
		t.Error(e)
	}
	if e = kept[len(kept)-1]; e.Status != 503 || e.What != "" {
		t.Error(e)
	}
}

func TestHostAvailabilityRequiresAListOfTopics(t *testing.T) {
	for _, tc := range []struct {
		status     int
		body, want string
	}{
		{404, "not found", "unavailable"},
		{503, "not running", "unavailable"},
		{200, `{"changes":true,"host":"ready"}`, "unavailable"},
		{200, `{"changes":true,"topics":[]}`, "ready"},
	} {
		route := &hostRoute{host: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		})}
		access := route.access(httptest.NewRequest(http.MethodGet, hostadmin.Prefix, nil))
		if access.Host != tc.want || access.Changes || access.Topics == nil {
			t.Errorf("%d %q: %+v", tc.status, tc.body, access)
		}
	}
}

// At a hub its own host is its administrators', a node's host is the node's
// owner's and nobody else's, and a program has neither.
func TestWhoChangesAHostAtAHub(t *testing.T) {
	var changed []string
	f := newNodesFixture(t, testHost("hub", &changed))
	said := captureLogs(t)
	attached := func(name string, session string, configure ...func(*Config)) string {
		node := f.create(t, session, name)
		attachHost(t, f.url, name, f.join(t, node.Token).Token, http.NotFoundHandler(), configure...)
		f.waitState(t, session, node.ID, "attached")
		return "/c/" + node.ID + hostThing
	}
	box := attached("box", f.alice, testHost("box", &changed))
	closed := attached("closed", f.alice, testHost("closed", &changed), hostOff)
	plain := attached("plain", f.alice)
	for _, tc := range []struct {
		name, path, session string
		header              []string
		get, put            int
	}{
		{"administrator at the hub", hostThing, f.root, nil, 200, 200},
		{"member at the hub", hostThing, f.alice, nil, 403, 403},
		{"signed out at the hub", hostThing, "", nil, 401, 401},
		{"owner at a node", box, f.alice, nil, 200, 200},
		{"by name", "/c/@box" + hostThing, f.alice, nil, 200, 200},
		{"administrator at somebody's node", box, f.root, nil, 403, 403},
		{"by name for the administrator", "/c/@box" + hostThing, f.root, nil, 403, 403},
		{"another member at a node", box, f.bob, nil, 403, 403},
		{"signed out at a node", box, "", nil, 401, 401},
		{"another origin at a node", box, f.alice, []string{"Origin", "https://evil.example"}, 403, 403},
		{"no origin at a node", box, f.alice, []string{"Origin", ""}, 200, 403},
		// Each installation has its own say, whatever the hub's is.
		{"a node that has it off", closed, f.alice, nil, 200, 403},
		{"a node with no host to ask", plain, f.alice, nil, 503, 403},
	} {
		changed = nil
		if w := f.ask(http.MethodGet, tc.path, "", tc.session, tc.header...); w.Code != tc.get {
			t.Errorf("%s: GET %d %s", tc.name, w.Code, w.Body)
		}
		if w := f.ask(http.MethodPut, tc.path, "{}", tc.session, tc.header...); w.Code != tc.put {
			t.Errorf("%s: PUT %d %s", tc.name, w.Code, w.Body)
		}
		if (tc.put == 200) != (len(changed) == 1) {
			t.Errorf("%s: %v", tc.name, changed)
		}
	}
	changed = nil
	for path, session := range map[string]string{hostThing: f.root, box: f.alice} {
		token := f.makeToken(t, session, `{"name":"x"}`).Token
		for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodPost} {
			for _, at := range []string{path, strings.TrimSuffix(path, "thing")} {
				if w := f.program(context.Background(), method, at, token, "Origin", identityOrigin); w.Code != http.StatusForbidden {
					t.Errorf("a token at %s %s: %d %s", method, at, w.Code, w.Body)
				}
			}
		}
	}
	if len(changed) != 0 {
		t.Error(changed)
	}
	text := said.String()
	for _, want := range []string{"host change at this installation by user ", "host change at connection ", "host change at this installation by the hub it is attached to "} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in %s", want, text)
		}
	}
}

// attachHost is attachGateway for one that has a host.
func attachHost(t *testing.T, hub *url.URL, name, credential string, rpc http.Handler, configure ...func(*Config)) {
	t.Helper()
	attachManaged(t, hub, name, credential, nil, rpc, configure...)
}

// attachManaged is attachHost for one that reaches its Manager by itself too.
func attachManaged(t *testing.T, hub *url.URL, name, credential string, manager grpc.ClientConnInterface, rpc http.Handler, configure ...func(*Config)) (stop func()) {
	t.Helper()
	l := listenLoopback(t)
	address := l.Addr().String()
	c := Config{Listen: address, Origin: "http://" + address, Token: identityToken, Attach: &attach.Target{Origin: hub, Token: credential}}
	for _, edit := range configure {
		edit(&c)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := serve(ctx, c, manager, fstest.MapFS{"index.html": {Data: []byte("node shell")}}, rpc, func() (net.Listener, error) { return l, nil }); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}
