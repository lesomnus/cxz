package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/internal/connectioncatalog"
)

func TestSplitConnectionTakesOneSegment(t *testing.T) {
	for _, tc := range []struct {
		path, handle, rest string
		ok                 bool
	}{
		{"/c/@local/cxz.SessionService/Get", "@local", "/cxz.SessionService/Get", true},
		{"/c/@local/", "@local", "/", true},
		{"/c/@local", "@local", "/", true},
		{"/c/3f1a232d-563f-416d-aea4-844b3a39ec4f/auth/status", "3f1a232d-563f-416d-aea4-844b3a39ec4f", "/auth/status", true},
		// A path outside the prefix is the default connection's, untouched.
		{"/cxz.SessionService/Get", "", "", false},
		{"/sessions", "", "", false},
		{"/c/", "", "", false},
		{"/c", "", "", false},
		{"/c//cxz.SessionService/Get", "", "", false},
	} {
		handle, rest, ok := splitConnection(tc.path)
		if ok != tc.ok || handle != tc.handle || rest != tc.rest {
			t.Errorf("%s: got (%q, %q, %v), want (%q, %q, %v)", tc.path, handle, rest, ok, tc.handle, tc.rest, tc.ok)
		}
	}
}

func TestScopeConnectionStripsItsOwnHandleAndLeavesOthersAlone(t *testing.T) {
	id := uuid.MustParse("3f1a232d-563f-416d-aea4-844b3a39ec4f")
	catalog := connectioncatalog.Origin{Alias: "mine", ID: id, Target: "https://cxz.example"}
	var seen string
	handler := scopeConnection(catalog, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	for _, tc := range []struct{ path, want string }{
		// Both forms of this gateway's own handle reach the same path, which is
		// what lets every connection answer the same catalogue.
		{"/c/@mine/cxz.ConnectionService/List", "/cxz.ConnectionService/List"},
		{"/c/3f1a232d-563f-416d-aea4-844b3a39ec4f/cxz.ConnectionService/List", "/cxz.ConnectionService/List"},
		{"/c/@mine/auth/status", "/auth/status"},
		{"/c/@mine/rpc-stream/cxz.SessionService/Events", "/rpc-stream/cxz.SessionService/Events"},
		{"/c/@mine", "/"},
		// Unprefixed is the default connection's, already correct.
		{"/cxz.SessionService/Get", "/cxz.SessionService/Get"},
		// A handle this gateway does not serve arrives untouched: the app shell
		// is what says the bookmark names a connection that is not here.
		{"/c/@elsewhere/session/oak", "/c/@elsewhere/session/oak"},
		{"/c/00000000-0000-8000-800c-000000000001/session/oak", "/c/00000000-0000-8000-800c-000000000001/session/oak"},
		// The alias of another installation that happens to be "local" is not
		// this one, which is named.
		{"/c/@local/session/oak", "/c/@local/session/oak"},
	} {
		seen = ""
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if seen != tc.want {
			t.Errorf("%s: handler saw %q, want %q", tc.path, seen, tc.want)
		}
	}
}

func TestScopeConnectionAcceptsTheDefaultAliasWhenUnnamed(t *testing.T) {
	// An installation that was never given a name is "local", which is the
	// handle the browser's own fallback uses.
	catalog := connectioncatalog.Origin{Target: "https://cxz.example"}
	var seen string
	handler := scopeConnection(catalog, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.URL.Path
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/c/@local/auth/status", nil))
	if seen != "/auth/status" {
		t.Fatalf("handler saw %q", seen)
	}
}

// An escaped @ is decoded by net/http before routing, so a client may write
// either form.
func TestScopeConnectionAcceptsAnEscapedAlias(t *testing.T) {
	catalog := connectioncatalog.Origin{Alias: "mine", Target: "https://cxz.example"}
	var seen string
	handler := scopeConnection(catalog, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = r.URL.Path
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/c/%40mine/auth/status", nil))
	if seen != "/auth/status" {
		t.Fatalf("handler saw %q", seen)
	}
}

// The gap this closes: with the prefix in the base URL, a browser's calls carry
// it on every request. Before the gateway knew the rule, those reached the file
// server and a POST was refused -- the UI's one-Connection-per-row model only
// worked against the development hub.
func TestScopedPathsReachTheGatewayThroughTheFullHandler(t *testing.T) {
	c := Config{
		Listen: "127.0.0.1:7350", Origin: "http://127.0.0.1:7350",
		Token: "0123456789abcdef0123456789abcdef", ConnectionAlias: "mine",
	}
	h, stop, err := Handler(c, nil, fstest.MapFS{"index.html": {Data: []byte("app shell")}}, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	ask := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7350"+path, strings.NewReader("{}"))
		r.Header.Set("Origin", c.Origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	// Asking through this connection answers the same catalogue as asking
	// without a prefix, which is the contract: one list, whichever way in.
	plain := ask(connectionListPath)
	scoped := ask(connectionPrefix + "@mine" + connectionListPath)
	if plain.Code != http.StatusOK {
		t.Fatalf("unprefixed catalogue: %d %s", plain.Code, plain.Body)
	}
	if scoped.Code != plain.Code || scoped.Body.String() != plain.Body.String() {
		t.Fatalf("scoped catalogue differs: %d %s", scoped.Code, scoped.Body)
	}
	// A connection this gateway does not serve is not answered for.
	if other := ask(connectionPrefix + "@elsewhere" + connectionListPath); other.Code == http.StatusOK {
		t.Fatalf("answered for another connection: %s", other.Body)
	}
	// Authentication still applies behind the prefix: a scoped RPC without a
	// session is refused rather than served.
	if guarded := ask(connectionPrefix + "@mine" + "/cxz.SessionService/Get"); guarded.Code != http.StatusUnauthorized {
		t.Fatalf("scoped RPC bypassed sign-in: %d %s", guarded.Code, guarded.Body)
	}
}
