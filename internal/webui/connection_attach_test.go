package webui

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"google.golang.org/grpc"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/connectioncatalog"
)

const attachToken = "attach-0123456789abcdef0123456789"

// attachFixture is a hub and a remote gateway that only dials out. The remote
// is reached solely over the connection it opens; its own listener is there
// to show it still refuses everything that does not come that way.
type attachFixture struct {
	hub, remote string // origins
	hubToken    string
	remoteToken string
	manager     grpc.ClientConnInterface // the remote's, to be set before start
	start       func()
}

func listenLoopback(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func newAttachFixture(t *testing.T) *attachFixture {
	t.Helper()
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "far-attach")
	if err := os.WriteFile(tokenFile, []byte(attachToken+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &attachFixture{hubToken: "hub-0123456789abcdef0123456789abcd", remoteToken: "remote-0123456789abcdef0123456789ab"}

	l := listenLoopback(t)
	f.hub = "http://" + l.Addr().String()
	h, stop, err := Handler(Config{
		Listen: l.Addr().String(), Origin: f.hub, Token: f.hubToken, ConnectionAlias: "hub",
		Connections: []connectioncatalog.Remote{{Name: "far", Attach: true, TokenFile: tokenFile}},
	}, nil, fstest.MapFS{"index.html": {Data: []byte("hub shell")}}, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	server := &http.Server{Handler: h}
	go func() { _ = server.Serve(l) }()
	t.Cleanup(func() { server.Close() })

	// The remote's own listener: opened first so its origin is known, and kept
	// so that nothing else takes the port.
	rl := listenLoopback(t)
	t.Cleanup(func() { rl.Close() })
	f.remote = "http://" + rl.Addr().String()
	hubURL, _ := url.Parse(f.hub)
	rpc := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "remote rpc "+r.URL.Path)
	})
	f.start = func() {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			err := serve(ctx, Config{
				Listen: rl.Addr().String(), Origin: f.remote, Token: f.remoteToken,
				Attach: &attach.Target{Origin: hubURL, Token: attachToken},
			}, f.manager, fstest.MapFS{"index.html": {Data: []byte("remote shell")}}, rpc, func() (net.Listener, error) { return rl, nil })
			if err != nil {
				t.Errorf("remote: %v", err)
			}
		}()
		t.Cleanup(func() {
			cancel()
			<-done
		})
	}
	return f
}

func (f *attachFixture) ask(t *testing.T, session, method, path, body string) (int, string, http.Header) {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	r, _ := http.NewRequest(method, f.hub+path, reader)
	if method != http.MethodGet {
		r.Header.Set("Origin", f.hub)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Connect-Protocol-Version", "1")
	}
	if session != "" {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(out), res.Header
}

func (f *attachFixture) signIn(t *testing.T) string {
	t.Helper()
	return signInAt(t, f.hub, f.hubToken)
}

func signInAt(t *testing.T, origin, token string) string {
	t.Helper()
	r, _ := http.NewRequest(http.MethodPost, origin+"/auth/login", strings.NewReader(`{"token":"`+token+`"}`))
	r.Header.Set("Origin", origin)
	r.Header.Set("Content-Type", "application/json")
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	for _, c := range res.Cookies() {
		if c.Name == cookieName {
			return c.Value
		}
	}
	t.Fatalf("no session at %s: %d", origin, res.StatusCode)
	return ""
}

func (f *attachFixture) waitAttached(t *testing.T, session string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		code, _, _ := f.ask(t, session, http.MethodGet, "/c/@far/auth/status", "")
		if code == http.StatusNoContent {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("remote did not attach: %d", code)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// The remote starts on the port its origin was made from, so nothing else may
// take that port before it does.
func TestTheRemotesPortIsHeldUntilItStarts(t *testing.T) {
	f := newAttachFixture(t)
	if l, err := net.Listen("tcp", strings.TrimPrefix(f.remote, "http://")); err == nil {
		l.Close()
		t.Fatal("the port was free to take")
	}
	f.start()
	f.waitAttached(t, f.signIn(t))
}

func TestAnAttachedRemoteIsServedOverTheConnectionItOpened(t *testing.T) {
	f := newAttachFixture(t)
	session := f.signIn(t)

	// Known, but not there yet: a state, not a missing connection. Asking about
	// it and calling through it say the same.
	for _, call := range []struct{ method, path, body string }{
		{http.MethodGet, "/c/@far/auth/status", ""},
		{http.MethodPost, "/c/@far/cxz.SessionService/List", "{}"},
	} {
		code, body, header := f.ask(t, session, call.method, call.path, call.body)
		if code != http.StatusServiceUnavailable || !strings.Contains(body, "not attached") {
			t.Fatalf("%s before attach: %d %q", call.path, code, body)
		}
		if got := header.Get(connectionStateHeader); got != connectionDetached {
			t.Fatalf("%s before attach: state %q", call.path, got)
		}
		if header.Get("Retry-After") == "" {
			t.Fatalf("%s before attach: no Retry-After", call.path)
		}
	}

	f.start()
	f.waitAttached(t, session)

	// Signed in without this hub holding any credential for the remote, and
	// the identity is the remote's own, which partitions the browser's cache.
	code, body, header := f.ask(t, session, http.MethodGet, "/c/@far/auth/status", "")
	if state, retry := header.Get(connectionStateHeader), header.Get("Retry-After"); state != "" || retry != "" {
		t.Fatalf("attached, but state %q and Retry-After %q", state, retry)
	}
	if code != http.StatusNoContent || header.Get("Payday-Identity") == "" {
		t.Fatalf("status: %d identity %q", code, header.Get("Payday-Identity"))
	}
	hubIdentity := func() string {
		_, _, h := f.ask(t, session, http.MethodGet, "/auth/status", "")
		return h.Get("Payday-Identity")
	}()
	if header.Get("Payday-Identity") == hubIdentity {
		t.Fatal("the remote reported the hub's identity")
	}

	// A call reaches the remote's handler with the prefix stripped.
	code, body, header = f.ask(t, session, http.MethodPost, "/c/@far/cxz.SessionService/List", "{}")
	if code != http.StatusOK || body != "remote rpc /cxz.SessionService/List" || header.Get(connectionStateHeader) != "" {
		t.Fatalf("rpc: %d %q state %q", code, body, header.Get(connectionStateHeader))
	}
	// And the app shell is the remote's.
	if code, body, _ = f.ask(t, session, http.MethodGet, "/c/@far/", ""); code != http.StatusOK || !strings.Contains(body, "remote shell") {
		t.Fatalf("shell: %d %q", code, body)
	}
}

// A remote may start answering while its request is still being sent. The
// browser's side is HTTP/1.1 here, whose server would close the request at that
// point, and the transport sending it would then fail the answer too.
func TestAnAnswerThatStartsBeforeTheRequestIsSentIsNotCutShort(t *testing.T) {
	h, err := newHub([]connectioncatalog.Remote{{Name: "far", Origin: "http://far.test"}}, func(connectioncatalog.Remote) string { return "/c/far" })
	if err != nil {
		t.Fatal(err)
	}
	far := h.find("far")
	// As http.Transport does, the answer fails with the sending of the request.
	far.proxy.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusOK, Header: http.Header{}, ContentLength: -1,
			Body: io.NopCloser(io.MultiReader(strings.NewReader("early "), r.Body)),
		}, nil
	})
	server := httptest.NewServer(far)
	defer server.Close()

	res, err := http.Post(server.URL+"/cxz.SessionService/List", "application/json", strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, err := io.ReadAll(res.Body); err != nil || string(body) != "early {}" {
		t.Fatalf("%d %q, %v", res.StatusCode, body, err)
	}
	if res.Close {
		t.Fatal("a small request cost its connection")
	}
}

// A connection the server will close over a request nobody read is said to be
// closing, or the client's next request would be lost with it.
func TestALargeRequestThatIsNotReadEndsItsConnection(t *testing.T) {
	h, err := newHub([]connectioncatalog.Remote{{Name: "far", Origin: "http://far.test"}}, func(connectioncatalog.Remote) string { return "/c/far" })
	if err != nil {
		t.Fatal(err)
	}
	far := h.find("far")
	far.proxy.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusRequestEntityTooLarge, Header: http.Header{}, Body: http.NoBody}, nil
	})
	server := httptest.NewServer(far)
	defer server.Close()

	res, err := http.Post(server.URL+"/attachments/", "application/octet-stream", strings.NewReader(strings.Repeat("x", 600<<10)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusRequestEntityTooLarge || !res.Close {
		t.Fatalf("%d, closing %v", res.StatusCode, res.Close)
	}
}

// With nothing dialed in there is nothing to send a request over, so none is
// attempted: the answer does not wait on a transport.
func TestADetachedConnectionIsAnsweredWithoutARoundTrip(t *testing.T) {
	h, err := newHub([]connectioncatalog.Remote{{Name: "far", Attach: true}}, func(connectioncatalog.Remote) string { return "/c/far" })
	if err != nil {
		t.Fatal(err)
	}
	far := h.find("far")
	var trips atomic.Int64
	counted := roundTrip(func(*http.Request) (*http.Response, error) {
		trips.Add(1)
		return nil, attach.ErrNotAttached
	})
	far.proxy.Transport, far.client.Transport = counted, counted

	for name, answer := range map[string]func(http.ResponseWriter){
		"status": func(w http.ResponseWriter) { far.signIn(w, nil) },
		"proxy": func(w http.ResponseWriter) {
			far.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/cxz.SessionService/List", strings.NewReader("{}")))
		},
	} {
		w := httptest.NewRecorder()
		answer(w)
		if w.Code != http.StatusServiceUnavailable || w.Header().Get(connectionStateHeader) != connectionDetached {
			t.Fatalf("%s: %d state %q", name, w.Code, w.Header().Get(connectionStateHeader))
		}
	}
	if n := trips.Load(); n != 0 {
		t.Fatalf("attempted %d round trips", n)
	}
	// An attachment lost between that check and the call is told the same way.
	w := httptest.NewRecorder()
	far.proxy.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/cxz.SessionService/List", nil))
	if w.Code != http.StatusServiceUnavailable || w.Header().Get(connectionStateHeader) != connectionDetached || trips.Load() != 1 {
		t.Fatalf("lost mid-call: %d state %q trips %d", w.Code, w.Header().Get(connectionStateHeader), trips.Load())
	}
}

// 401 about a connection means one thing to the browser: its session with this
// gateway is gone. That holds with nothing attached, and no remote's own 401 may
// take its place.
func TestOnlyTheHubsOwnSessionAnswers401AboutAConnection(t *testing.T) {
	f := newAttachFixture(t)
	for name, session := range map[string]string{"no session": "", "a session from before a restart": strings.Repeat("0", 64)} {
		code, body, header := f.ask(t, session, http.MethodGet, "/c/@far/auth/status", "")
		if code != http.StatusUnauthorized || header.Get(connectionStateHeader) != "" {
			t.Fatalf("%s: %d %q state %q", name, code, body, header.Get(connectionStateHeader))
		}
	}

	// An attached remote that refuses this gateway outright. The dialed one is
	// TestAGatewayThatRefusesOurTokenIsNotTheBrowsersProblem.
	refuses, err := newHub([]connectioncatalog.Remote{{Name: "far", Attach: true}}, func(connectioncatalog.Remote) string { return "/c/far" })
	if err != nil {
		t.Fatal(err)
	}
	far := refuses.find("far")
	here, there := net.Pipe()
	defer there.Close()
	// A pipe holds nothing: what the hub opens the connection with has to be
	// read for Attach to return.
	go func() { _, _ = io.Copy(io.Discard, there) }()
	if err = far.slot.Attach(here); err != nil {
		t.Fatal(err)
	}
	defer far.slot.Close()
	far.client.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusUnauthorized, Header: http.Header{}, Body: http.NoBody}, nil
	})
	w := httptest.NewRecorder()
	far.signIn(w, nil)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("the remote's refusal reached the browser: %d %s", w.Code, w.Body)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Attaching does not open the remote: its own listener still wants a session,
// and the hub still wants one of the browser before reaching anything behind it.
func TestAttachingTrustsOnlyTheConnectionTheRemoteOpened(t *testing.T) {
	f := newAttachFixture(t)
	f.start()
	f.waitAttached(t, f.signIn(t))

	r, _ := http.NewRequest(http.MethodPost, f.remote+"/cxz.SessionService/List", strings.NewReader("{}"))
	r.Header.Set("Origin", f.remote)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Connect-Protocol-Version", "1")
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("remote's own listener answered %d without a session", res.StatusCode)
	}

	if code, _, _ := f.ask(t, "", http.MethodPost, "/c/@far/cxz.SessionService/List", "{}"); code != http.StatusUnauthorized {
		t.Fatalf("hub forwarded without a browser session: %d", code)
	}
}

func TestAnUnknownAttachCredentialIsRefused(t *testing.T) {
	f := newAttachFixture(t)
	hubURL, _ := url.Parse(f.hub)
	_, err := attach.Target{Origin: hubURL, Token: "not-the-token-0123456789abcdef0123"}.Dial(context.Background())
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("got %v", err)
	}
}

func TestTheCatalogueListsAnAttachedConnection(t *testing.T) {
	f := newAttachFixture(t)
	code, body, _ := f.ask(t, f.signIn(t), http.MethodPost, connectionListPath, "{}")
	if code != http.StatusOK || !strings.Contains(body, `"attach://far"`) {
		t.Fatalf("%d %s", code, body)
	}
}
