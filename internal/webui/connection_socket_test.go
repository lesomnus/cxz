package webui

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/lesomnus/cxz/resource"
)

// socketManager is the Manager behind a remote: a terminal that echoes and a
// provider login that says who it is for. It counts what reached it.
type socketManager struct {
	resource.UnimplementedProjectServiceServer
	opened atomic.Int64
}

func (m *socketManager) Terminal(stream grpc.BidiStreamingServer[resource.ProjectTerminalRequest, resource.ProjectTerminalReply]) error {
	m.opened.Add(1)
	if _, err := stream.Recv(); err != nil {
		return err
	}
	if err := stream.Send(resource.ProjectTerminalReply_builder{Ready: boolPointer(true)}.Build()); err != nil {
		return err
	}
	for {
		r, err := stream.Recv()
		if err != nil {
			return err
		}
		if err = stream.Send(resource.ProjectTerminalReply_builder{Output: append([]byte("echo "), r.GetInput()...)}.Build()); err != nil {
			return err
		}
	}
}

func (m *socketManager) SessionLogin(stream grpc.BidiStreamingServer[resource.ProjectLoginRequest, resource.ProjectLoginOutput]) error {
	return m.login(stream)
}

func (m *socketManager) AuxiliaryLogin(stream grpc.BidiStreamingServer[resource.ProjectLoginRequest, resource.ProjectLoginOutput]) error {
	return m.login(stream)
}

func (m *socketManager) login(stream grpc.BidiStreamingServer[resource.ProjectLoginRequest, resource.ProjectLoginOutput]) error {
	m.opened.Add(1)
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	return stream.Send(resource.ProjectLoginOutput_builder{Output: []byte("login as " + first.GetAccount().GetAlias())}.Build())
}

func newSocketManager(t *testing.T) (*socketManager, *grpc.ClientConn) {
	t.Helper()
	m := &socketManager{}
	l := bufconn.Listen(1 << 20)
	g := grpc.NewServer()
	resource.RegisterProjectServiceServer(g, m)
	go func() { _ = g.Serve(l) }()
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient("passthrough:///manager", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return l.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return m, conn
}

// connectionSockets are the WebSockets a gateway answers itself, each with what
// using it once has to show.
var connectionSockets = []struct {
	path string
	use  func(context.Context, *testing.T, *websocket.Conn)
}{
	{"/terminal/project?columns=80&rows=20", func(ctx context.Context, t *testing.T, c *websocket.Conn) {
		var ready terminalStatus
		if err := wsjson.Read(ctx, c, &ready); err != nil || !ready.Ready {
			t.Fatalf("not ready: %+v %v", ready, err)
		}
		if err := c.Write(ctx, websocket.MessageBinary, []byte("ls")); err != nil {
			t.Fatal(err)
		}
		if _, data, err := c.Read(ctx); err != nil || string(data) != "echo ls" {
			t.Fatalf("%q %v", data, err)
		}
	}},
	{"/login/session?project=project&account=work&key=creation", useLoginSocket},
	{"/login/auxiliary?account=work", useLoginSocket},
	{"/rpc-stream/cxz.SessionService/Events", func(ctx context.Context, t *testing.T, c *websocket.Conn) {
		if err := wsjson.Write(ctx, c, map[string]any{"headers": map[string]string{"content-type": "application/connect+json"}}); err != nil {
			t.Fatal(err)
		}
		if err := c.Write(ctx, websocket.MessageBinary, []byte("{}")); err != nil {
			t.Fatal(err)
		}
		var head struct{ Status int }
		if err := wsjson.Read(ctx, c, &head); err != nil || head.Status != http.StatusOK {
			t.Fatalf("%+v %v", head, err)
		}
		if _, data, err := c.Read(ctx); err != nil || !strings.Contains(string(data), "/cxz.SessionService/Events") {
			t.Fatalf("%q %v", data, err)
		}
	}},
}

func useLoginSocket(ctx context.Context, t *testing.T, c *websocket.Conn) {
	_, data, err := c.Read(ctx)
	var frame loginFrame
	if err != nil || json.Unmarshal(data, &frame) != nil || frame.Output != "login as work" {
		t.Fatalf("%q %v", data, err)
	}
}

// dialSocket opens a WebSocket as a browser on a page of origin would. host is
// the gateway's own, where that is not the address dialed.
func dialSocket(ctx context.Context, address, host, path, origin, session string) (*websocket.Conn, int, string) {
	header := http.Header{}
	if origin != "" {
		header.Set("Origin", origin)
	}
	if session != "" {
		header.Set("Cookie", cookieName+"="+session)
	}
	c, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(address, "http")+path, &websocket.DialOptions{HTTPHeader: header, Host: host})
	if err == nil {
		return c, res.StatusCode, ""
	}
	if res == nil {
		return nil, 0, err.Error()
	}
	body, _ := io.ReadAll(res.Body)
	return nil, res.StatusCode, strings.TrimSpace(string(body))
}

func TestWebSocketsReachAnAttachedConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	f := newAttachFixture(t)
	manager, conn := newSocketManager(t)
	f.manager = conn
	f.start()
	session := f.signIn(t)
	f.waitAttached(t, session)

	// What the hub does not let through, the remote never hears of. Nobody
	// behind the hub checks an origin again.
	for _, socket := range connectionSockets {
		for _, tc := range []struct {
			name, origin, session string
			want                  int
		}{
			{"a page of another origin", "https://evil.example", session, http.StatusForbidden},
			{"a page of the remote's origin", f.remote, session, http.StatusForbidden},
			{"a page of no origin", "null", session, http.StatusForbidden},
			{"no origin told", "", session, http.StatusForbidden},
			{"nobody signed in", f.hub, "", http.StatusUnauthorized},
		} {
			c, code, body := dialSocket(ctx, f.hub, "", "/c/@far"+socket.path, tc.origin, tc.session)
			if c != nil {
				c.CloseNow()
			}
			if code != tc.want {
				t.Errorf("%s from %s: %d %q, want %d", socket.path, tc.name, code, body, tc.want)
			}
		}
	}
	if n := manager.opened.Load(); n != 0 {
		t.Fatalf("%d refused sockets reached the remote's Manager", n)
	}

	for _, socket := range connectionSockets {
		t.Run(socket.path, func(t *testing.T) {
			c, code, body := dialSocket(ctx, f.hub, "", "/c/@far"+socket.path, f.hub, session)
			if c == nil {
				t.Fatalf("%d %s", code, body)
			}
			defer c.CloseNow()
			socket.use(ctx, t, c)
		})
	}
}

// Only what arrives over the attachment is spared the origin. The same
// gateway's own listener asks for it as before.
func TestAnAttachedGatewaysOwnListenerStillRequiresAnOrigin(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	f := newAttachFixture(t)
	_, f.manager = newSocketManager(t)
	f.start()
	f.waitAttached(t, f.signIn(t))
	session := signInAt(t, f.remote, f.remoteToken)

	for _, socket := range connectionSockets {
		for _, tc := range []struct {
			name, origin string
			want         int
		}{
			{"no origin", "", http.StatusBadRequest},
			{"another origin", "https://evil.example", http.StatusForbidden},
			{"the hub's origin", f.hub, http.StatusForbidden},
			{"its own origin", f.remote, http.StatusSwitchingProtocols},
		} {
			c, code, body := dialSocket(ctx, f.remote, "", socket.path, tc.origin, session)
			if c != nil {
				c.CloseNow()
			}
			if code != tc.want {
				t.Errorf("%s with %s: %d %q, want %d", socket.path, tc.name, code, body, tc.want)
			}
		}
	}
}

func TestWebSocketsReachANodeForItsOwnerOnly(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	f := newNodesFixture(t)
	manager, conn := newSocketManager(t)
	f.manager = conn
	node := f.create(t, f.alice, "box")
	f.gateway(t, "alice-box", f.join(t, node.Token).Token)
	f.waitState(t, f.alice, node.ID, "attached")
	_, host, _ := strings.Cut(identityOrigin, "://")

	for _, socket := range connectionSockets {
		for _, tc := range []struct {
			name, origin, session string
			want                  int
		}{
			{"bob", identityOrigin, f.bob, http.StatusForbidden},
			{"an administrator", identityOrigin, f.root, http.StatusForbidden},
			{"nobody", identityOrigin, "", http.StatusUnauthorized},
			{"alice on a page of another origin", "https://evil.example", f.alice, http.StatusForbidden},
			{"alice with no origin told", "", f.alice, http.StatusForbidden},
		} {
			c, code, body := dialSocket(ctx, f.url.String(), host, "/c/"+node.ID+socket.path, tc.origin, tc.session)
			if c != nil {
				c.CloseNow()
			}
			if code != tc.want {
				t.Errorf("%s for %s: %d %q, want %d", socket.path, tc.name, code, body, tc.want)
			}
		}
	}
	if n := manager.opened.Load(); n != 0 {
		t.Fatalf("%d refused sockets reached the node's Manager", n)
	}

	for _, handle := range []string{node.ID, "@box"} {
		for _, socket := range connectionSockets {
			t.Run(handle+socket.path, func(t *testing.T) {
				c, code, body := dialSocket(ctx, f.url.String(), host, "/c/"+handle+socket.path, identityOrigin, f.alice)
				if c == nil {
					t.Fatalf("%d %s", code, body)
				}
				defer c.CloseNow()
				socket.use(ctx, t, c)
			})
		}
	}
}

// A hub attached to another gets upgrades with the origin already taken off:
// the first hub checked it, so passing them on needs none.
func TestAnUpgradeIsPassedOnWithoutAnOriginOnlyForTheHubAbove(t *testing.T) {
	f := newIdentityFixture(t, Identity{TokenLogin: true}, t.TempDir())
	ask := func(ctx context.Context, session string) int {
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, identityOrigin+"/c/@far/terminal/project", nil)
		r.Header.Set("Connection", "Upgrade")
		r.Header.Set("Upgrade", "websocket")
		if session != "" {
			r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
		}
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		return w.Code
	}
	if code := ask(context.WithValue(t.Context(), attachedKey{}, true), ""); code != http.StatusOK {
		t.Fatalf("from the hub above: %d", code)
	}
	if code := ask(t.Context(), f.token(t)); code != http.StatusForbidden {
		t.Fatalf("from a client: %d", code)
	}
}
