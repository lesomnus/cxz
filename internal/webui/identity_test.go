package webui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/lesomnus/cxz/internal/connectioncatalog"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/hubtest"
)

const (
	identityOrigin = "http://127.0.0.1:7350"
	identityToken  = "0123456789abcdef0123456789abcdef"
)

// identityFixture is a hub of several people in front of its own installation
// and one connection, far. Both answer a path under /stream only once the
// request is canceled.
type identityFixture struct {
	roster   *hubtest.Directory
	handler  http.Handler
	stop     func()
	dir      string
	streams  chan string // which one a stream was opened at
	canceled chan string
}

func newIdentityFixture(t *testing.T, identity Identity, dir string, configure ...func(*Config)) *identityFixture {
	t.Helper()
	f := &identityFixture{dir: dir, streams: make(chan string, 1), canceled: make(chan string, 1)}
	answer := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/auth/status" {
				w.Header().Set("Payday-Identity", "far-identity")
				w.WriteHeader(http.StatusNoContent)
				return
			}
			if strings.Contains(r.URL.Path, "Stream") {
				_ = http.NewResponseController(w).Flush()
				f.streams <- name
				<-r.Context().Done()
				f.canceled <- name
				return
			}
			_, _ = io.WriteString(w, name+" "+r.URL.Path)
		})
	}
	far := httptest.NewServer(answer("far"))
	t.Cleanup(far.Close)
	tokenFile := filepath.Join(t.TempDir(), "far-token")
	if err := os.WriteFile(tokenFile, []byte("far-token"), 0600); err != nil {
		t.Fatal(err)
	}
	identity.StateDir = dir
	if identity.OIDC != nil {
		f.roster = hubtest.New(t)
		people := []string{"alice", "bob", "carol"}
		roster := Roster{}
		if identity.Roster != nil {
			roster = *identity.Roster
		}
		if roster.Tenant != "" {
			people = strings.Fields(identity.Roster.Tenant)
		}
		for _, name := range people {
			f.roster.Allow(name, regularMethods...)
		}
		f.roster.Allow("root", "/*.*/*")
		roster.Address, roster.Key, roster.Tenant, roster.Insecure = f.roster.Address, hubtest.AppKey, "test", true
		identity.Roster = &roster
	}
	config := Config{
		Listen: "127.0.0.1:7350", Origin: identityOrigin, Token: identityToken, ConnectionAlias: "mine", Identity: &identity,
		Connections:         []connectioncatalog.Remote{{Name: "far", Origin: far.URL, TokenFile: tokenFile}},
		ConfigurationEditor: answer("host"),
	}
	for _, edit := range configure {
		edit(&config)
	}
	h, stop, err := Handler(config, nil, fstest.MapFS{"index.html": {Data: []byte("hub shell")}, "assets/app.js": {Data: []byte("app")}}, answer("manager"))
	if err != nil {
		t.Fatal(err)
	}
	f.handler, f.stop = h, stop
	t.Cleanup(stop)
	return f
}

// auth opens the hub's store a second time, as another process would.
func (f *identityFixture) auth(t *testing.T) *hubstore.Store {
	t.Helper()
	s, err := hubstore.Open(t.Context(), f.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func (f *identityFixture) ask(method, path, body, session string, header ...string) *httptest.ResponseRecorder {
	return f.askContext(context.Background(), method, path, body, session, header...)
}

func (f *identityFixture) askContext(ctx context.Context, method, path, body, session string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, identityOrigin+path, strings.NewReader(body)).WithContext(ctx)
	r.Header.Set("Origin", identityOrigin)
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	if session != "" {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}

func (f *identityFixture) get(path, session string) *httptest.ResponseRecorder {
	return f.ask(http.MethodGet, path, "", session)
}

func (f *identityFixture) token(t *testing.T) string {
	t.Helper()
	w := f.ask(http.MethodPost, "/auth/login", `{"token":"`+identityToken+`"}`, "")
	if w.Code != http.StatusNoContent || w.Header().Get("Payday-Identity") == "" {
		t.Fatalf("token login: %d %s", w.Code, w.Body)
	}
	return setCookie(w, cookieName).Value
}

func TestTheAccessTokenSignsInTheBuiltInAdministrator(t *testing.T) {
	f := newIdentityFixture(t, Identity{TokenLogin: true}, t.TempDir())
	one, two := f.get("/auth/status", f.token(t)), f.get("/auth/status", f.token(t))
	if one.Code != http.StatusOK || !strings.Contains(one.Body.String(), `"admin":true`) || one.Body.String() != two.Body.String() {
		t.Fatalf("%d %s %s", one.Code, one.Body, two.Body)
	}
	users, err := f.auth(t).Users(t.Context())
	if err != nil || len(users) != 1 || users[0].ID != hubstore.LocalOwner || users[0].Admin {
		t.Fatalf("%+v %v", users, err)
	}
	if w := f.get("/auth/status", ""); w.Code != http.StatusUnauthorized || w.Header().Get("Payday-Identity") != "" {
		t.Fatal(w.Code, w.Header())
	}
}

func TestSignInMethodsAreToldBeforeSignIn(t *testing.T) {
	p := newFakeProvider(t)
	for _, tc := range []struct {
		name     string
		identity Identity
		want     string
	}{
		{"token", Identity{TokenLogin: true}, `{"token":true,"oidc":false}`},
		{"both", Identity{TokenLogin: true, OIDC: p.config()}, `{"token":true,"oidc":true}`},
		{"provider", Identity{OIDC: p.config()}, `{"token":false,"oidc":true}`},
	} {
		f := newIdentityFixture(t, tc.identity, t.TempDir())
		if w := f.get("/auth/methods", ""); w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != tc.want {
			t.Fatalf("%s: %d %s", tc.name, w.Code, w.Body)
		}
		w := f.ask(http.MethodPost, "/auth/login", `{"token":"`+identityToken+`"}`, "")
		if minted := setCookie(w, cookieName) != nil; minted != tc.identity.TokenLogin {
			t.Fatalf("%s: token login answered %d", tc.name, w.Code)
		}
	}
	h, _, _ := hubFixture(t)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, identityOrigin+"/auth/methods", nil))
	if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != `{"token":true,"oidc":false}` {
		t.Fatalf("without identities: %d %s", w.Code, w.Body)
	}
}

// What the installation answers and what the connection answers is an
// administrator's. What the UI is made of is everybody's.
func TestWhatEachUserReaches(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	f := newIdentityFixture(t, Identity{TokenLogin: true, OIDC: p.config()}, t.TempDir())
	sessions := []string{"", f.person(t, p, "alice", "alice@example.com"), f.person(t, p, "root", "root@example.com"), f.token(t)}
	rpc := []string{"Connect-Protocol-Version", "1", "Content-Type", "application/json"}
	page := []string{"Accept", "text/html"}
	const reached = 0 // whatever it answers, it is not a refusal
	for _, tc := range []struct {
		name, method, path string
		header             []string
		nobody, user, both int
	}{
		{"manager by path", "POST", "/cxz.SessionService/List", nil, 401, 403, reached},
		{"manager by protocol", "POST", "/cxz.SessionService/List", rpc, 401, 403, reached},
		{"payday", "POST", "/payday.AuditService/List", rpc, 401, 403, reached},
		{"rpc at a page's path", "POST", "/session", rpc, 401, 403, reached},
		{"connect GET", "GET", "/payday.AuditService/List?connect=v1", nil, 401, 403, reached},
		{"rpc stream", "GET", "/rpc-stream/cxz.SessionService/Events", nil, 401, 403, reached},
		{"terminal", "GET", "/terminal/project", nil, 401, 403, reached},
		{"editor", "POST", "/editor/connect", nil, 401, 403, reached},
		{"provider login", "GET", "/login/session", nil, 401, 403, reached},
		{"attachments", "POST", "/attachments/run", nil, 401, 403, reached},
		{"configuration editor", "GET", "/configuration/compose", nil, 401, 403, reached},
		{"itself by name", "POST", "/c/@mine/cxz.SessionService/List", rpc, 401, 403, reached},

		{"connection rpc", "POST", "/c/@far/cxz.SessionService/List", rpc, 401, 403, reached},
		{"connection terminal", "GET", "/c/@far/terminal/project", nil, 401, 403, reached},
		{"connection status", "GET", "/c/@far/auth/status", nil, 401, 403, reached},
		{"connection logout", "POST", "/c/@far/auth/logout", nil, 401, 403, reached},
		{"connection list", "POST", "/c/@far/cxz.ConnectionService/List", rpc, 401, 403, reached},
		{"connection outside the known paths", "GET", "/c/@far/anything.js", nil, 401, 403, reached},
		{"connection root", "GET", "/c/@far/", nil, 401, 403, reached},
		{"connection status as a page", "GET", "/c/@far/auth/status", page, 401, 403, reached},
		{"unknown connection", "GET", "/c/@absent/anything.js", nil, 401, 403, 403},
		{"unknown connection status", "GET", "/c/@absent/auth/status", nil, 401, 403, 403},
		{"unknown connection rpc", "POST", "/c/@absent/cxz.SessionService/List", rpc, 401, 403, 403},

		{"root", "GET", "/", nil, 200, 200, 200},
		{"asset", "GET", "/assets/app.js", nil, 200, 200, 200},
		{"page", "GET", "/session/oak", page, 200, 200, 200},
		{"bookmark naming a connection", "GET", "/session/oak?conn=%40far", page, 200, 200, 200},
		{"connection request with HTML Accept", "GET", "/c/@far/session/oak", page, 401, 403, reached},
		{"unknown connection with HTML Accept", "GET", "/c/@absent/setting/general", page, 401, 403, 403},
		{"methods", "GET", "/auth/methods", nil, 200, 200, 200},
		{"status", "GET", "/auth/status", nil, 401, 200, 200},
	} {
		for i, want := range []int{tc.nobody, tc.user, tc.both, tc.both} {
			w := func() (w *httptest.ResponseRecorder) {
				// The project bridges have no Manager to dial here. Getting as
				// far as needing one is having been let through.
				defer func() {
					if recover() != nil {
						w = httptest.NewRecorder()
						if want != reached {
							t.Errorf("%s as %d reached the Manager", tc.name, i)
						}
						w.Code = want
					}
				}()
				return f.ask(tc.method, tc.path, "{}", sessions[i], tc.header...)
			}()
			if want == reached {
				if w.Code == http.StatusUnauthorized || w.Code == http.StatusForbidden {
					t.Errorf("%s as %d: %d %s", tc.name, i, w.Code, w.Body)
				}
				continue
			}
			if w.Code != want {
				t.Errorf("%s as %d: %d %s, want %d", tc.name, i, w.Code, w.Body, want)
			}
			if body := w.Body.String(); want >= 400 && (strings.Contains(body, "far") || strings.Contains(body, "manager")) {
				t.Errorf("%s as %d: the refusal says %s", tc.name, i, body)
			}
			if body := w.Body.String(); want == 200 && strings.HasPrefix(body, "far ") {
				t.Errorf("%s as %d was answered by the connection", tc.name, i)
			}
		}
	}
	if w := f.ask("POST", "/c/@far/cxz.SessionService/List", "{}", sessions[2], rpc...); w.Body.String() != "far /cxz.SessionService/List" {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := f.ask("POST", "/c/@far/auth/login", "{}", sessions[2]); w.Code != http.StatusNotFound {
		t.Fatal("a connection offered sign-in to the browser:", w.Code)
	}
}

func TestIdentityChangesNoOriginRule(t *testing.T) {
	f := newIdentityFixture(t, Identity{TokenLogin: true}, t.TempDir())
	for name, change := range map[string]func(*http.Request){
		"another host":   func(r *http.Request) { r.Host = "evil.example" },
		"another origin": func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
	} {
		for _, path := range []string{"/auth/methods", "/auth/oidc/login", "/auth/oidc/callback", "/"} {
			r := httptest.NewRequest(http.MethodGet, identityOrigin+path, nil)
			change(r)
			w := httptest.NewRecorder()
			f.handler.ServeHTTP(w, r)
			if w.Code != http.StatusForbidden {
				t.Fatalf("%s at %s: %d", name, path, w.Code)
			}
		}
	}
	r := httptest.NewRequest(http.MethodPost, identityOrigin+"/auth/login", strings.NewReader(`{"token":"`+identityToken+`"}`))
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatal("a mutation without an origin was accepted:", w.Code)
	}
}

// The list and the routes agree for each user: what is listed is reachable, and
// what is not listed is not.
func TestTheCatalogueIsEachUsersOwn(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	f := newIdentityFixture(t, Identity{TokenLogin: true, OIDC: p.config()}, t.TempDir())
	for _, tc := range []struct {
		name, session string
		admin         bool
	}{{"nobody", "", false}, {"user", f.person(t, p, "alice", "alice@example.com"), false}, {"administrator", f.token(t), true}} {
		w := f.ask(http.MethodPost, connectionListPath, "{}", tc.session)
		body := w.Body.String()
		if w.Code != http.StatusOK || !strings.Contains(body, `"mine"`) || strings.Count(body, `"name"`) != map[bool]int{false: 1, true: 2}[tc.admin] {
			t.Fatalf("%s: %d %s", tc.name, w.Code, body)
		}
		if strings.Contains(body, `"hub"`) == tc.admin || strings.Contains(body, `"origin"`) != tc.admin || strings.Contains(body, `"far"`) != tc.admin {
			t.Fatalf("%s: %s", tc.name, body)
		}
		if got := f.get("/c/@far/x.js", tc.session); (got.Code == http.StatusOK) != tc.admin {
			t.Fatalf("%s: the connection answered %d", tc.name, got.Code)
		}
	}
}

func TestEachUserHasTheirOwnCacheThatOutlivesTheGateway(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	identity := Identity{TokenLogin: true, OIDC: p.config()}
	dir := t.TempDir()
	partitions := func() map[string]string {
		f := newIdentityFixture(t, identity, dir)
		defer f.stop()
		out := map[string]string{}
		for name, session := range map[string]string{"token": f.token(t), "root": f.person(t, p, "root", "root@example.com"), "alice": f.person(t, p, "alice", "alice@example.com")} {
			out[name] = f.get("/auth/status", session).Header().Get("Payday-Identity")
			if name != "alice" {
				out[name+" at far"] = f.get("/c/@far/auth/status", session).Header().Get("Payday-Identity")
			}
		}
		return out
	}
	first, second := partitions(), partitions()
	seen := map[string]string{}
	for name, identity := range first {
		if len(identity) != 32 || seen[identity] != "" {
			t.Fatalf("%s shares %q with %q", name, identity, seen[identity])
		}
		seen[identity] = name
		if second[name] != identity {
			t.Fatalf("%s: %q became %q", name, identity, second[name])
		}
	}
}

func TestSigningOutEndsWhatIsStillOpen(t *testing.T) {
	f := newIdentityFixture(t, Identity{TokenLogin: true}, t.TempDir())
	for path, name := range map[string]string{"/cxz.SessionService/Stream": "manager", "/c/@far/cxz.SessionService/Stream": "far", "/c/@far/Stream.bin": "far"} {
		session, other := f.token(t), f.token(t)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		done := make(chan struct{})
		go func() {
			defer close(done)
			// The proxy gives up a response cut short by panicking, which a
			// server recovers from.
			defer func() { _ = recover() }()
			f.askContext(ctx, http.MethodPost, path, "", session, "Connect-Protocol-Version", "1")
		}()
		select {
		case got := <-f.streams:
			if got != name {
				t.Fatalf("%s was opened at %s", path, got)
			}
		case <-done:
			t.Fatalf("%s did not stay open", path)
		}
		if w := f.ask(http.MethodPost, "/auth/logout", "", session); w.Code != http.StatusNoContent {
			t.Fatal(w.Code)
		}
		select {
		case <-f.canceled:
		case <-ctx.Done():
			t.Fatalf("%s outlived the session", path)
		}
		<-done
		if ctx.Err() != nil {
			t.Fatalf("%s was ended by the test", path)
		}
		if f.get("/auth/status", session).Code != http.StatusUnauthorized || f.get("/auth/status", other).Code != http.StatusOK {
			t.Fatal("signing out ended the wrong session")
		}
	}
}

func TestGuessingAtTheTokenIsSlowed(t *testing.T) {
	f := newIdentityFixture(t, Identity{TokenLogin: true}, t.TempDir())
	attempt := func(address, token string) int {
		r := httptest.NewRequest(http.MethodPost, identityOrigin+"/auth/login", strings.NewReader(`{"token":"`+token+`"}`))
		r.Header.Set("Origin", identityOrigin)
		r.RemoteAddr = address
		w := httptest.NewRecorder()
		f.handler.ServeHTTP(w, r)
		return w.Code
	}
	for range failuresPerMinute {
		if code := attempt("192.0.2.1:1000", "wrong"); code != http.StatusUnauthorized {
			t.Fatal(code)
		}
	}
	if code := attempt("192.0.2.1:2000", identityToken); code != http.StatusTooManyRequests {
		t.Fatal(code)
	}
	if code := attempt("192.0.2.2:1000", identityToken); code != http.StatusNoContent {
		t.Fatal("somebody else was made to wait:", code)
	}
}

// One person filling their own allowance leaves the hub open to others.
func TestSessionsAreCountedPerUser(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	f := newIdentityFixture(t, Identity{TokenLogin: true, OIDC: p.config()}, t.TempDir())
	for range maxUserSessions {
		f.token(t)
	}
	if w := f.ask(http.MethodPost, "/auth/login", `{"token":"`+identityToken+`"}`, ""); w.Code != http.StatusTooManyRequests {
		t.Fatal(w.Code)
	}
	f.person(t, p, "alice", "alice@example.com")
}

// A hub that is itself attached to another serves that one whole, as any
// attached gateway does: who the person is was settled there.
func TestAHubServesTheHubItIsAttachedTo(t *testing.T) {
	f := newIdentityFixture(t, Identity{TokenLogin: true}, t.TempDir())
	ctx := context.WithValue(t.Context(), attachedKey{}, true)
	for path, want := range map[string]string{
		"/cxz.SessionService/List":        "manager /cxz.SessionService/List",
		"/c/@far/cxz.SessionService/List": "far /cxz.SessionService/List",
	} {
		w := f.askContext(ctx, http.MethodPost, path, "{}", "", "Connect-Protocol-Version", "1")
		if w.Code != http.StatusOK || w.Body.String() != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if w := f.askContext(ctx, http.MethodPost, connectionListPath, "{}", ""); !strings.Contains(w.Body.String(), `"origin"`) || !strings.Contains(w.Body.String(), `"far"`) {
		t.Fatal(w.Body)
	}
}
