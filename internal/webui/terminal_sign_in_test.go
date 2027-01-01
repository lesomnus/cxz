package webui

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/roster/relying"
	"github.com/lesomnus/roster/terminal"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubtest"
)

const cliAudience = "urn:example:cxz:api"

func TestWhereATerminalSignsIn(t *testing.T) {
	p := newFakeProvider(t)
	at := p.issuer()
	for name, tc := range map[string]struct {
		roster *Roster
		want   terminal.Way
	}{
		"no client at the issuer": {&Roster{Account: "https://account.example.com"}, terminal.Way{}},
		"at the issuer":           {&Roster{CLIClientID: "cxz-cli", Audience: cliAudience}, terminal.Way{Issuer: at, ClientId: "cxz-cli", Audience: cliAudience}},
		"narrowed at the account app": {&Roster{CLIClientID: "cxz-cli", Audience: cliAudience, Account: "https://account.example.com"},
			terminal.Way{Issuer: at, ClientId: "cxz-cli", Audience: cliAudience, Account: "https://account.example.com", App: "cxz"}},
	} {
		f := newIdentityFixture(t, Identity{TokenLogin: true, OIDC: p.config(), Roster: tc.roster}, t.TempDir())
		w := f.get(terminal.WayPath, "")
		if tc.want.Issuer == "" {
			if w.Code != http.StatusNotFound {
				t.Errorf("%s: %d %s", name, w.Code, w.Body)
			}
			continue
		}
		want, _ := json.Marshal(tc.want)
		if w.Code != http.StatusOK || strings.TrimSpace(w.Body.String()) != string(want) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	if w := newIdentityFixture(t, Identity{TokenLogin: true}, t.TempDir()).get(terminal.WayPath, ""); w.Code != http.StatusNotFound {
		t.Errorf("without roster: %d", w.Code)
	}

	identity := Identity{StateDir: t.TempDir(), OIDC: p.config(), Roster: &Roster{Address: "127.0.0.1:1", Key: hubtest.AppKey, Tenant: "test", Insecure: true, CLIClientID: providerClient, Audience: cliAudience}}
	if err := identity.validate(); err == nil || !strings.Contains(err.Error(), "cli_client_id") {
		t.Error("a terminal shares the browser's client:", err)
	}
}

// What the issuer signs for the command line is its person here, for as long
// as roster admits them.
func TestAnAccessTokenOfTheIssuer(t *testing.T) {
	is := oidctest.New(t)
	f := newIdentityFixture(t, Identity{TokenLogin: true,
		OIDC:   &OIDC{Issuer: is.URL, ClientID: providerClient, ClientSecret: providerSecret},
		Roster: &Roster{CLIClientID: "cxz-cli", Audience: cliAudience}}, t.TempDir())
	sign := func(edit func(map[string]any)) string {
		c := map[string]any{"iss": is.URL, "aud": []string{cliAudience}, "client_id": "cxz-cli", "jti": "one", "sub": hubtest.ID("alice").String(),
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}
		if edit != nil {
			edit(c)
		}
		return is.Sign("JWT", c)
	}
	good := sign(nil)
	// The hub has never seen them in a browser.
	if w := f.program(t.Context(), http.MethodGet, statusPath, good); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"alice"`) || !strings.Contains(w.Body.String(), `"admin":false`) {
		t.Fatal(w.Code, w.Body)
	}
	if w := f.program(t.Context(), http.MethodGet, nodesPath, good); w.Code != http.StatusOK {
		t.Fatal(w.Code, w.Body)
	}

	refused := func(name, token, reason string) {
		t.Helper()
		w := f.program(t.Context(), http.MethodGet, nodesPath, token)
		if w.Code != http.StatusUnauthorized || w.Header().Get(attach.ReasonHeader) != reason || strings.Contains(w.Body.String(), token) {
			t.Errorf("%s: %d %s %s", name, w.Code, w.Header().Get(attach.ReasonHeader), w.Body)
		}
	}
	unknown := pderr.Domain + "/" + string(pderr.UnknownToken)
	refused("of the browser's client", sign(func(c map[string]any) { c["client_id"] = providerClient }), unknown)
	refused("for another API", sign(func(c map[string]any) { c["aud"] = []string{"urn:example:other"} }), unknown)
	refused("an ID token", sign(func(c map[string]any) { c["aud"] = "cxz-cli"; delete(c, "client_id") }), unknown)
	refused("ended", sign(func(c map[string]any) {
		c["iat"], c["exp"] = time.Now().Add(-2*time.Hour).Unix(), time.Now().Add(-time.Hour).Unix()
	}), unknown)
	refused("of nobody here", sign(func(c map[string]any) { c["sub"] = hubtest.ID("stranger").String() }), relying.Domain+"/"+relying.ReasonNotAdmitted)

	becomes := func(reason string) {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); f.program(t.Context(), http.MethodGet, nodesPath, good).Code == http.StatusOK; time.Sleep(10 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("still taken, and not " + reason)
			}
		}
		refused(reason, good, relying.Domain+"/"+reason)
	}
	f.roster.Suspend("alice")
	becomes(relying.ReasonNotAdmitted)
	f.roster.Allow("alice", regularMethods...)
	for deadline := time.Now().Add(5 * time.Second); f.program(t.Context(), http.MethodGet, nodesPath, good).Code != http.StatusOK; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("not taken again")
		}
	}
	// A token's time is in whole seconds.
	time.Sleep(time.Second)
	f.roster.Invalidate("alice")
	becomes(relying.ReasonSignedOut)
	if w := f.program(t.Context(), http.MethodGet, nodesPath, sign(func(c map[string]any) { c["iat"] = time.Now().Add(2 * time.Second).Unix() })); w.Code != http.StatusOK {
		t.Error("a later sign-in:", w.Code, w.Body)
	}
}

// A key is asked about before its person is: a narrower one is not a person
// who may not come in.
func TestWhatAKeySaysOfItsPerson(t *testing.T) {
	f := newNodesFixture(t)
	alice := hubtest.ID("alice")
	_, narrow := f.roster.Key(alice, "", time.Now().Add(time.Hour), nodesMethod)
	_, empty := f.roster.Key(alice, "", time.Now().Add(time.Hour))
	for _, tc := range []struct {
		name, token, path string
		code              int
		reason            string
	}{
		{"a sign-in is its person", f.roster.SignIn(alice), statusPath, 200, ""},
		{"a narrowed sign-in", f.roster.SignIn(alice, nodesMethod), nodesPath, 200, ""},
		{"a narrowed sign-in, elsewhere", f.roster.SignIn(alice, nodesMethod), updatesPath, 403, pderr.Domain + "/" + string(pderr.MethodNotGranted)},
		{"a narrow key", narrow, nodesPath, 200, ""},
		{"a narrow key, asked whose it is", narrow, statusPath, 403, pderr.Domain + "/" + string(pderr.MethodNotGranted)},
		{"a script's key of no method", empty, nodesPath, 403, pderr.Domain + "/" + string(pderr.MethodNotGranted)},
	} {
		if w := f.program(t.Context(), http.MethodGet, tc.path, tc.token); w.Code != tc.code || w.Header().Get(attach.ReasonHeader) != tc.reason {
			t.Errorf("%s: %d %q %s", tc.name, w.Code, w.Header().Get(attach.ReasonHeader), w.Body)
		}
	}
	// The person's own no carries none.
	f.roster.Allow("bob", useMethod)
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if w := f.program(t.Context(), http.MethodGet, nodesPath, f.roster.SignIn(hubtest.ID("bob"))); w.Code == 403 {
			if v := w.Header().Get(attach.ReasonHeader); v != "" {
				t.Fatal(v)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still allowed")
		}
	}
}
