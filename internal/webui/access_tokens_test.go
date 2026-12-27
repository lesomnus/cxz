package webui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/resource"
)

type madeToken struct {
	ID, Name, Token string
	Created         time.Time  `json:"date_created"`
	Expires         time.Time  `json:"date_expires"`
	LastUsed        *time.Time `json:"date_last_used"`
}

func (f *identityFixture) makeToken(t *testing.T, session, body string) madeToken {
	t.Helper()
	w := f.ask(http.MethodPost, accessTokensPath, body, session)
	var v madeToken
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusCreated || !strings.HasPrefix(v.Token, hubstore.AccessTokenPrefix) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return v
}

func (f *identityFixture) tokens(t *testing.T, session string) []madeToken {
	t.Helper()
	w := f.get(accessTokensPath, session)
	var v struct{ Tokens []madeToken }
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK || strings.Contains(w.Body.String(), hubstore.AccessTokenPrefix) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return v.Tokens
}

// program asks as a client that is no browser does: with a token and neither a
// cookie nor an Origin.
func (f *identityFixture) program(ctx context.Context, method, path, token string, header ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, identityOrigin+path, strings.NewReader("{}")).WithContext(ctx)
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Connect-Protocol-Version", "1")
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}

const listRPC = "/cxz.SessionService/List"

func TestManagingAccessTokens(t *testing.T) {
	f := newNodesFixture(t)
	said := captureLogs(t)
	laptop := f.makeToken(t, f.alice, `{"name":"  laptop "}`)
	if d := time.Until(laptop.Expires); laptop.Name != "laptop" || d > 90*24*time.Hour || d < 90*24*time.Hour-time.Minute || laptop.LastUsed != nil {
		t.Fatalf("%+v", laptop)
	}
	year := f.makeToken(t, f.alice, `{"name":"ci","days":365}`)
	if d := time.Until(year.Expires); d < 364*24*time.Hour {
		t.Fatal(d)
	}
	if got := f.tokens(t, f.alice); len(got) != 2 || got[0].ID != laptop.ID || got[1].Name != "ci" {
		t.Fatalf("%+v", got)
	}
	// Nobody else sees them or takes them away, whoever they are.
	for _, other := range []string{f.bob, f.root} {
		if got := f.tokens(t, other); len(got) != 0 {
			t.Fatalf("%+v", got)
		}
		if w := f.ask(http.MethodDelete, accessTokensPath+"/"+laptop.ID, "", other); w.Code != http.StatusNotFound {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
	for _, tc := range []struct {
		name, method, path, body, session string
		header                            []string
		code                              int
	}{
		{"signed out", http.MethodGet, "", "", "", nil, http.StatusUnauthorized},
		{"signed out making one", http.MethodPost, "", `{"name":"x"}`, "", nil, http.StatusUnauthorized},
		{"another origin", http.MethodPost, "", `{"name":"x"}`, f.alice, []string{"Origin", "https://evil.example"}, http.StatusForbidden},
		{"no origin", http.MethodPost, "", `{"name":"x"}`, f.alice, []string{"Origin", ""}, http.StatusForbidden},
		{"no name", http.MethodPost, "", `{"name":" "}`, f.alice, nil, http.StatusBadRequest},
		{"long name", http.MethodPost, "", `{"name":"` + strings.Repeat("x", 65) + `"}`, f.alice, nil, http.StatusBadRequest},
		{"control", http.MethodPost, "", `{"name":"a\u0007b"}`, f.alice, nil, http.StatusBadRequest},
		{"no end", http.MethodPost, "", `{"name":"x","days":0}`, f.alice, nil, http.StatusBadRequest},
		{"over a year", http.MethodPost, "", `{"name":"x","days":366}`, f.alice, nil, http.StatusBadRequest},
		{"unknown field", http.MethodPost, "", `{"name":"x","expires":"never"}`, f.alice, nil, http.StatusBadRequest},
		{"no such", http.MethodDelete, "/" + uuid.NewString(), "", f.alice, nil, http.StatusNotFound},
		{"no id", http.MethodDelete, "/x", "", f.alice, nil, http.StatusNotFound},
		{"put", http.MethodPut, "", "", f.alice, nil, http.StatusMethodNotAllowed},
	} {
		if w := f.ask(tc.method, accessTokensPath+tc.path, tc.body, tc.session, tc.header...); w.Code != tc.code {
			t.Errorf("%s: %d %s", tc.name, w.Code, w.Body)
		}
	}
	if w := f.ask(http.MethodDelete, accessTokensPath+"/"+laptop.ID, "", f.alice); w.Code != http.StatusNoContent {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for i := len(f.tokens(t, f.alice)); i < maxUserTokens; i++ {
		f.makeToken(t, f.alice, fmt.Sprintf(`{"name":"t%d"}`, i))
	}
	if w := f.ask(http.MethodPost, accessTokensPath, `{"name":"more"}`, f.alice); w.Code != http.StatusConflict {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if text := said.String(); !strings.Contains(text, laptop.ID) || strings.Contains(text, hubstore.AccessTokenPrefix) {
		t.Fatal(text)
	}
}

func TestWhatAnAccessTokenReaches(t *testing.T) {
	f := newNodesFixture(t)
	said := captureLogs(t)
	node := f.create(t, f.alice, "box")
	f.gateway(t, "alice-box", f.join(t, node.Token).Token)
	f.waitState(t, f.alice, node.ID, "attached")
	alice, bob, root := f.makeToken(t, f.alice, `{"name":"a"}`).Token, f.makeToken(t, f.bob, `{"name":"b"}`).Token, f.makeToken(t, f.root, `{"name":"r"}`).Token
	scoped := "/c/@box" + listRPC
	for _, tc := range []struct {
		name, method, path, token string
		header                    []string
		code                      int
		says                      string
	}{
		{"nodes", http.MethodGet, nodesPath, alice, nil, 200, node.ID},
		{"catalogue", http.MethodPost, connectionListPath, alice, nil, 200, node.ID},
		{"by name", http.MethodPost, scoped, alice, nil, 200, "alice-box " + listRPC},
		{"by id", http.MethodPost, "/c/" + node.ID + listRPC, alice, nil, 200, "alice-box"},
		{"with the origin", http.MethodPost, scoped, alice, []string{"Origin", identityOrigin}, 200, "alice-box"},
		{"another origin", http.MethodPost, scoped, alice, []string{"Origin", "https://evil.example"}, 403, "origin refused"},
		{"another's cookie changes nothing", http.MethodPost, scoped, alice, []string{"Cookie", cookieName + "=" + f.bob}, 200, "alice-box"},
		{"a cookie does not widen it", http.MethodPost, accessTokensPath, alice, []string{"Cookie", cookieName + "=" + f.alice, "Origin", identityOrigin}, 403, "use the browser"},

		{"another user", http.MethodPost, "/c/" + node.ID + listRPC, bob, nil, 403, "not yours"},
		{"another user by name", http.MethodPost, scoped, bob, nil, 403, "not yours"},
		{"administrator", http.MethodPost, "/c/" + node.ID + listRPC, root, nil, 403, ""},
		{"the hub's own, as a user", http.MethodPost, listRPC, alice, nil, 403, "administrator"},
		{"the hub's own, as an administrator", http.MethodPost, listRPC, root, nil, 200, "manager"},
		{"a configured connection, as an administrator", http.MethodPost, "/c/@far" + listRPC, root, nil, 200, "far"},
		{"a configured connection, as a user", http.MethodPost, "/c/@far" + listRPC, alice, nil, 403, ""},

		{"shell", http.MethodGet, "/", alice, nil, 403, "use the browser"},
		{"a node's shell", http.MethodGet, "/c/@box/", alice, nil, 403, "use the browser"},
		{"sign-in", http.MethodPost, "/auth/login", alice, nil, 403, "use the browser"},
		{"status", http.MethodGet, "/auth/status", alice, nil, 403, "use the browser"},
		{"tokens", http.MethodGet, accessTokensPath, alice, nil, 403, "use the browser"},
		{"making a token", http.MethodPost, accessTokensPath, root, nil, 403, "use the browser"},
		{"making a node", http.MethodPost, nodesPath, alice, nil, 403, "use the browser"},
		{"removing a node", http.MethodDelete, nodesPath + "/" + node.ID, alice, nil, 403, "use the browser"},
		{"skills", http.MethodGet, skillsPath, alice, nil, 403, "use the browser"},
		{"accounts", http.MethodGet, accountsPath, alice, nil, 403, "use the browser"},
		{"a file", http.MethodPost, "/c/@box/attachments/x", alice, nil, 403, "use the browser"},
		{"a nested connection", http.MethodPost, "/c/@box/c/@far" + listRPC, alice, nil, 403, "use the browser"},
		{"no call", http.MethodPost, scoped, alice, []string{"Connect-Protocol-Version", ""}, 403, "use the browser"},
		{"a call by GET", http.MethodGet, scoped, root, nil, 403, "use the browser"},
		{"a terminal", http.MethodPost, "/c/@box/cxz.ProjectService/Terminal", alice, nil, 403, "use the browser"},
		{"a terminal here", http.MethodPost, "/cxz.ProjectService/Terminal", root, nil, 403, "use the browser"},
		{"an editor", http.MethodPost, "/c/@box/cxz.ProjectService/Editor", alice, nil, 403, "use the browser"},
		{"a login", http.MethodPost, "/c/@box/cxz.ProjectService/SessionLogin", alice, nil, 403, "use the browser"},
	} {
		w := f.program(t.Context(), tc.method, tc.path, tc.token, tc.header...)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.says) || len(w.Result().Cookies()) != 0 {
			t.Errorf("%s: %d %s", tc.name, w.Code, w.Body)
		}
	}
	// Nowhere but in the header.
	for _, query := range []string{"access_token=" + alice, "token=" + alice, "authorization=Bearer%20" + alice} {
		if w := f.ask(http.MethodGet, nodesPath+"?"+query, "", ""); w.Code != http.StatusUnauthorized {
			t.Errorf("%d %s", w.Code, w.Body)
		}
	}
	// What a proxy in front adds for itself is not a token, and the browser is
	// still held to its rules.
	if w := f.ask(http.MethodPost, scoped, "{}", f.alice, "Connect-Protocol-Version", "1", "Authorization", "Bearer something"); w.Code != 200 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if w := f.ask(http.MethodPost, scoped, "{}", f.alice, "Connect-Protocol-Version", "1", "Origin", ""); w.Code != 403 || !strings.Contains(w.Body.String(), "origin required") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if strings.Contains(said.String(), hubstore.AccessTokenPrefix) {
		t.Fatal(said)
	}
	if got := f.tokens(t, f.alice); got[0].LastUsed == nil {
		t.Fatalf("%+v", got)
	}
}

// openTokenStream has a call under way with a token, and answers when it ended.
func (f *nodesFixture) openTokenStream(t *testing.T, path, token string) chan struct{} {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		f.program(context.Background(), http.MethodPost, path, token)
	}()
	select {
	case <-f.streams:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream did not open")
	}
	return done
}

func ended(t *testing.T, done <-chan struct{}) {
	t.Helper()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream outlived its token")
	}
}

func TestARevokedAccessTokenEndsWhatItOpened(t *testing.T) {
	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	f.gateway(t, "alice-box", f.join(t, node.Token).Token)
	f.waitState(t, f.alice, node.ID, "attached")
	token, other := f.makeToken(t, f.alice, `{"name":"a"}`), f.makeToken(t, f.alice, `{"name":"b"}`)
	done := f.openTokenStream(t, "/c/@box/cxz.SessionService/Stream", token.Token)
	if w := f.ask(http.MethodDelete, accessTokensPath+"/"+other.ID, "", f.alice); w.Code != http.StatusNoContent {
		t.Fatal(w.Code)
	}
	select {
	case <-done:
		t.Fatal("it ended with another token")
	case <-time.After(50 * time.Millisecond):
	}
	if w := f.ask(http.MethodDelete, accessTokensPath+"/"+token.ID, "", f.alice); w.Code != http.StatusNoContent {
		t.Fatal(w.Code)
	}
	ended(t, done)
	f.waitStreamEnd(t)
	if w := f.program(t.Context(), http.MethodGet, nodesPath, token.Token); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "revoked") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestAnAccessTokenEndsByItself(t *testing.T) {
	f := newNodesFixture(t)
	node := f.create(t, f.alice, "box")
	f.gateway(t, "alice-box", f.join(t, node.Token).Token)
	f.waitState(t, f.alice, node.ID, "attached")
	store := f.auth(t)
	made := f.makeToken(t, f.alice, `{"name":"a"}`)
	owner, _, err := store.UseAccessToken(t.Context(), made.Token)
	if err != nil {
		t.Fatal(err)
	}
	// Too short to be asked for, and long enough to open a stream in.
	_, value, err := store.CreateAccessToken(t.Context(), owner.Owner, "short", 2*time.Second, maxUserTokens)
	if err != nil {
		t.Fatal(err)
	}
	ended(t, f.openTokenStream(t, "/c/@box/cxz.SessionService/Stream", value))
	f.waitStreamEnd(t)
	if w := f.program(t.Context(), http.MethodGet, nodesPath, value); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), "expired") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestASuspendedUsersAccessTokensAreRefused(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	f := startNodesHub(t, only(p, "alice@example.com"), t.TempDir())
	f.alice, f.root = f.person(t, p, "alice", "alice@example.com"), f.token(t)
	node := f.create(t, f.alice, "box")
	f.gateway(t, "alice-box", f.join(t, node.Token).Token)
	f.waitState(t, f.alice, node.ID, "attached")
	token := f.makeToken(t, f.alice, `{"name":"a"}`).Token
	done := f.openTokenStream(t, "/c/@box/cxz.SessionService/Stream", token)
	f.tries(t, p, "alice", map[string]any{"email": "alice@left.example"})
	ended(t, done)
	f.waitStreamEnd(t)
	if w := f.program(t.Context(), http.MethodGet, nodesPath, token); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), errSuspended.Error()) {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	// It is good again when they are.
	f.person(t, p, "alice", "alice@example.com")
	if w := f.program(t.Context(), http.MethodGet, nodesPath, token); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

// Somebody who is no longer named an administrator is none with a token either,
// though they have not signed in since.
func TestAnAccessTokenOfAFormerAdministrator(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	dir := t.TempDir()
	identity := Identity{TokenLogin: true, OIDC: p.config(), Admins: []string{"alice@example.com"}}
	f := startNodesHub(t, identity, dir)
	token := f.makeToken(t, f.person(t, p, "alice", "alice@example.com"), `{"name":"a"}`).Token
	if w := f.program(t.Context(), http.MethodPost, listRPC, token); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	f.stop()
	identity.Admins = nil
	f = startNodesHub(t, identity, dir)
	if w := f.program(t.Context(), http.MethodPost, listRPC, token); w.Code != http.StatusForbidden {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	if w := f.program(t.Context(), http.MethodGet, nodesPath, token); w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
}

func TestGuessingAtAccessTokensIsSlowed(t *testing.T) {
	f := newNodesFixture(t)
	token := f.makeToken(t, f.alice, `{"name":"a"}`).Token
	wrong := func(i int) string { return fmt.Sprintf("%s%064d", hubstore.AccessTokenPrefix, i) }
	// One that was revoked, in a client that goes on, is no guess.
	for range 5 * failuresPerMinute {
		if w := f.program(t.Context(), http.MethodGet, nodesPath, wrong(0)); w.Code != http.StatusUnauthorized {
			t.Fatal(w.Code)
		}
	}
	for i := 1; i < failuresPerMinute; i++ {
		if w := f.program(t.Context(), http.MethodGet, nodesPath, wrong(i)); w.Code != http.StatusUnauthorized {
			t.Fatal(i, w.Code)
		}
	}
	if w := f.program(t.Context(), http.MethodGet, nodesPath, token); w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	// Signing in is counted apart.
	f.identityFixture.token(t)
}

// Whatever was let in just before a token was revoked ends with it.
func TestNothingSlipsPastARevocation(t *testing.T) {
	f := newNodesFixture(t)
	for range 20 {
		made := f.makeToken(t, f.root, `{"name":"a"}`)
		ctx, cancel := context.WithCancel(t.Context())
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				defer func() { _ = recover() }()
				f.program(ctx, http.MethodPost, "/cxz.SessionService/Stream", made.Token)
			})
		}
		stop := make(chan struct{})
		drained := make(chan struct{})
		go func() {
			defer close(drained)
			for {
				select {
				case <-f.identityFixture.streams:
				case <-f.canceled:
				case <-stop:
					return
				}
			}
		}()
		if w := f.ask(http.MethodDelete, accessTokensPath+"/"+made.ID, "", f.root); w.Code != http.StatusNoContent {
			t.Fatal(w.Code)
		}
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		ended(t, done)
		cancel()
		close(stop)
		<-drained
	}
}

// What the commands of a client that has only a token need. A command that
// starts to need another call is to be decided on here, not found out about.
func TestCallsOfTheCommandLineThroughAHub(t *testing.T) {
	node := func(method string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "/c/@box"+method, nil)
		r.Header.Set("Connect-Protocol-Version", "1")
		return r
	}
	for method, allowed := range map[string]bool{
		// session rename, session logs
		resource.SessionService_Patch_FullMethodName: true,
		resource.SessionService_Logs_FullMethodName:  true,
		// docker prune
		resource.InstallationService_Engine_FullMethodName:      true,
		resource.InstallationService_PruneEngine_FullMethodName: true,
		// manager records
		resource.InstallationService_Retention_FullMethodName:     true,
		resource.InstallationService_SaveRetention_FullMethodName: true,
		// account ls/add, project set
		resource.AccountService_List_FullMethodName:  true,
		resource.AccountService_Add_FullMethodName:   true,
		resource.ProjectService_Patch_FullMethodName: true,
		// session new
		resource.ProjectService_Add_FullMethodName:   true,
		resource.ProjectService_Start_FullMethodName: true,
		resource.SessionService_Add_FullMethodName:   true,
		resource.SessionService_Start_FullMethodName: true,
		// session move. A token reads conversations with Events and removes them
		// with Erase, so these reveal and take nothing it did not already.
		resource.SessionService_Events_FullMethodName: true,
		resource.SessionService_Erase_FullMethodName:  true,
		resource.SessionService_Export_FullMethodName: true,
		resource.SessionService_Import_FullMethodName: true,
		// skill add, for what is larger than a message.
		resource.SkillService_Upload_FullMethodName: true,
		resource.SessionService_Move_FullMethodName: true,
		// The logins of session new and ai login.
		resource.ProjectService_SessionLogin_FullMethodName:   false,
		resource.ProjectService_AuxiliaryLogin_FullMethodName: false,
		// A token neither reads nor saves an account's login: AuxiliaryLogin is the
		// only way in, and Status says no more than that there is one. It can take
		// one away, or change how an account logs in, as it can retire an account.
		resource.AccountService_Status_FullMethodName: true,
		resource.AccountService_Logout_FullMethodName: true,
		resource.AccountService_Patch_FullMethodName:  true,
	} {
		if got := accessTokenRoute(node(method)); got != allowed {
			t.Errorf("%s: %v, want %v", method, got, allowed)
		}
	}
}
