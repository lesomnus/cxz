package webui

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/lesomnus/cxz/internal/connectioncatalog"
)

// upstream stands in for another installation's gateway: it refuses until a
// token is presented at /auth/login, then accepts the session it issued.
type upstream struct {
	server   *httptest.Server
	token    string
	session  atomic.Value // string
	logins   atomic.Int64
	logouts  atomic.Int64
	sawToken atomic.Value // string
	cookies  atomic.Value // string, the Cookie header of the last proxied call
	origins  atomic.Value // string, the Origin header of the last proxied call
}

func newUpstream(t *testing.T, token string) *upstream {
	t.Helper()
	u := &upstream{token: token}
	u.session.Store("")
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/login", func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		u.logins.Add(1)
		u.sawToken.Store(string(body))
		if !strings.Contains(string(body), token) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		u.session.Store("granted")
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "granted", Path: "/"})
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		u.logouts.Add(1)
		u.session.Store("")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/auth/status", func(w http.ResponseWriter, r *http.Request) {
		if !u.accepted(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		u.cookies.Store(r.Header.Get("Cookie"))
		u.origins.Store(r.Header.Get("Origin"))
		if !u.accepted(r) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// A gateway refreshing its session sets the cookie again, which must be
		// taken by the hub rather than reaching the browser.
		http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "refreshed", Path: "/"})
		w.Header().Set("Location", "/editor/project")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "upstream:"+r.URL.Path)
	})
	u.server = httptest.NewServer(mux)
	t.Cleanup(u.server.Close)
	return u
}

func (u *upstream) accepted(r *http.Request) bool {
	want, _ := u.session.Load().(string)
	if want == "" {
		return false
	}
	c, err := r.Cookie(cookieName)
	return err == nil && (c.Value == want || c.Value == "refreshed")
}

func hubFixture(t *testing.T) (http.Handler, *upstream, string) {
	t.Helper()
	up := newUpstream(t, "upstream-token-0123456789abcdef")
	dir := t.TempDir()
	tokenFile := filepath.Join(dir, "remote-token")
	if err := os.WriteFile(tokenFile, []byte(up.token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	own := "0123456789abcdef0123456789abcdef"
	c := Config{
		Listen: "127.0.0.1:7350", Origin: "http://127.0.0.1:7350",
		Token: own, ConnectionAlias: "mine",
		Connections: []connectioncatalog.Remote{{
			Name: "far", Origin: up.server.URL, TokenFile: tokenFile,
		}},
	}
	h, stop, err := Handler(c, nil, fstest.MapFS{"index.html": {Data: []byte("app shell")}}, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	return h, up, own
}

// signIn gets a session with the hub itself, which a connection behind it
// requires: reaching this origin must not be reaching every installation it
// fronts.
func hubSession(t *testing.T, h http.Handler, token string) string {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7350/auth/login", strings.NewReader(`{"token":"`+token+`"}`))
	r.Header.Set("Origin", "http://127.0.0.1:7350")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			return c.Value
		}
	}
	t.Fatalf("no hub session: %d %s", w.Code, w.Body)
	return ""
}

func TestHubHoldsEachConnectionsSessionAndNeverHandsItToTheBrowser(t *testing.T) {
	h, up, token := hubFixture(t)
	session := hubSession(t, h, token)
	ask := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:7350"+path, nil)
		r.Header.Set("Origin", "http://127.0.0.1:7350")
		r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// Asking about the connection signs this gateway in to it.
	if got := ask(http.MethodGet, "/c/@far/auth/status"); got.Code != http.StatusNoContent {
		t.Fatalf("connection sign-in: %d %s", got.Code, got.Body)
	}
	if up.logins.Load() != 1 {
		t.Fatalf("logins = %d", up.logins.Load())
	}
	// The token went upstream and nowhere else.
	if saw, _ := up.sawToken.Load().(string); !strings.Contains(saw, up.token) {
		t.Fatalf("upstream never saw the token: %q", saw)
	}
	// A call through the connection reaches it with the session held here.
	got := ask(http.MethodGet, "/c/@far/cxz.SessionService/Get")
	if got.Code != http.StatusOK || got.Body.String() != "upstream:/cxz.SessionService/Get" {
		t.Fatalf("proxied call: %d %s", got.Code, got.Body)
	}
	if cookie, _ := up.cookies.Load().(string); !strings.Contains(cookie, "granted") && !strings.Contains(cookie, "refreshed") {
		t.Fatalf("upstream saw cookie %q", cookie)
	}
	// The browser's own session is not what went upstream.
	if cookie, _ := up.cookies.Load().(string); strings.Contains(cookie, session) {
		t.Fatal("the browser's session reached the upstream gateway")
	}
	// The upstream serves its own origin, and that is what it was told.
	if origin, _ := up.origins.Load().(string); origin != up.server.URL {
		t.Fatalf("upstream saw origin %q", origin)
	}
	// Its Set-Cookie stays here.
	for _, c := range got.Result().Cookies() {
		if c.Name == cookieName && c.Value == "refreshed" {
			t.Fatal("the upstream session was handed to the browser")
		}
	}
	// A redirect is rewritten so following it stays on the connection.
	if location := got.Header().Get("Location"); location != "/c/far/editor/project" {
		t.Fatalf("Location = %q", location)
	}
	// A second status call reuses the held session rather than signing in again.
	if again := ask(http.MethodGet, "/c/@far/auth/status"); again.Code != http.StatusNoContent {
		t.Fatalf("second status: %d", again.Code)
	}
	if up.logins.Load() != 1 {
		t.Fatalf("signed in again: logins = %d", up.logins.Load())
	}
	// Signing out of a connection drops only that session.
	if out := ask(http.MethodPost, "/c/@far/auth/logout"); out.Code != http.StatusNoContent {
		t.Fatalf("connection logout: %d", out.Code)
	}
	if up.logouts.Load() != 1 {
		t.Fatalf("upstream was not told: logouts = %d", up.logouts.Load())
	}
	// The hub session survives it.
	if mine := ask(http.MethodGet, "/auth/status"); mine.Code != http.StatusNoContent {
		t.Fatalf("hub session was dropped too: %d", mine.Code)
	}
}

func TestAConnectionIsNotReachableWithoutASessionWithTheGatewayItself(t *testing.T) {
	h, up, _ := hubFixture(t)
	ask := func(path string) int {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7350"+path, nil)
		r.Header.Set("Origin", "http://127.0.0.1:7350")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	if code := ask("/c/@far/cxz.SessionService/Get"); code != http.StatusUnauthorized {
		t.Fatalf("reached a connection unauthenticated: %d", code)
	}
	if code := ask("/c/@far/auth/status"); code != http.StatusUnauthorized {
		t.Fatalf("asked about a connection unauthenticated: %d", code)
	}
	if up.logins.Load() != 0 {
		t.Fatal("signed in to an upstream for an unauthenticated browser")
	}
}

// The browser never signs in to a connection: the gateway does, with a token
// the browser is not given.
func TestABrowserCannotSignInToAConnection(t *testing.T) {
	h, _, token := hubFixture(t)
	session := hubSession(t, h, token)
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7350/c/@far/auth/login", strings.NewReader(`{"token":"x"}`))
	r.Header.Set("Origin", "http://127.0.0.1:7350")
	r.Header.Set("Content-Type", "application/json")
	r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusNotFound {
		t.Fatalf("a connection offered sign-in to the browser: %d %s", w.Code, w.Body)
	}
}

func TestTheCatalogueListsTheGatewayAndWhatItFronts(t *testing.T) {
	h, _, _ := hubFixture(t)
	r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7350"+connectionListPath, strings.NewReader("{}"))
	r.Header.Set("Origin", "http://127.0.0.1:7350")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("catalogue: %d %s", w.Code, w.Body)
	}
	body := w.Body.String()
	for _, want := range []string{`"mine"`, `"far"`, `"origin"`, `"gateway"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("catalogue missing %s: %s", want, body)
		}
	}
	// A token path is not a fact about where a client is attached.
	for _, secret := range []string{"remote-token", "upstream-token"} {
		if strings.Contains(body, secret) {
			t.Fatalf("catalogue leaked %s: %s", secret, body)
		}
	}
}

func TestAnUnreachableConnectionIsSaidSoRatherThanServed(t *testing.T) {
	up := newUpstream(t, "token")
	up.server.Close()
	own := "0123456789abcdef0123456789abcdef"
	c := Config{
		Listen: "127.0.0.1:7350", Origin: "http://127.0.0.1:7350", Token: own,
		Connections: []connectioncatalog.Remote{{Name: "gone", Origin: up.server.URL, TokenFile: filepath.Join(t.TempDir(), "absent")}},
	}
	h, stop, err := Handler(c, nil, fstest.MapFS{"index.html": {Data: []byte("shell")}}, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	session := hubSession(t, h, own)
	r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:7350/c/@gone/auth/status", nil)
	r.Header.Set("Origin", "http://127.0.0.1:7350")
	r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("expected a bad gateway, got %d %s", w.Code, w.Body)
	}
}

func TestAConnectionWithAnUnusableOriginIsRefusedAtStartup(t *testing.T) {
	c := Config{
		Listen: "127.0.0.1:7350", Origin: "http://127.0.0.1:7350",
		Token:       "0123456789abcdef0123456789abcdef",
		Connections: []connectioncatalog.Remote{{Name: "bad", Origin: "https://host/with/path"}},
	}
	if _, _, err := Handler(c, nil, fstest.MapFS{"index.html": {Data: []byte("s")}}, http.NotFoundHandler()); err == nil {
		t.Fatal("a connection with a path in its origin was accepted")
	}
}
