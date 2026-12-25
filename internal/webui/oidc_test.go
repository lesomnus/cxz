package webui

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"html"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeProvider is an identity provider: discovery, keys and a token endpoint.
// The authorization endpoint is never called: a test plays the person there, by
// taking the code the request it was sent with would be answered with.
type fakeProvider struct {
	server *httptest.Server
	key    *rsa.PrivateKey

	mu     sync.Mutex
	claims func(map[string]any) // changes the ID token of the next exchange
	signer *rsa.PrivateKey      // signs instead of key, when set
	nonce  string
	proof  string // the PKCE challenge the code is bound to
}

const (
	providerClient = "cxz"
	providerSecret = "provider-secret"
)

// newFakeProvider prepares a provider at a known address; it answers once
// started.
func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeProvider{key: key}
	mux := http.NewServeMux()
	p.server = httptest.NewUnstartedServer(mux)
	reply := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"issuer": p.issuer(), "authorization_endpoint": p.issuer() + "/authorize", "token_endpoint": p.issuer() + "/token", "jwks_uri": p.issuer() + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	})
	mux.HandleFunc("/keys", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"keys": []any{map[string]string{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "k",
			"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		defer p.mu.Unlock()
		id, secret, _ := r.BasicAuth()
		verifier := sha256.Sum256([]byte(r.FormValue("code_verifier")))
		if id != providerClient || secret != providerSecret || r.FormValue("code") != "good" || base64.RawURLEncoding.EncodeToString(verifier[:]) != p.proof {
			w.WriteHeader(http.StatusBadRequest)
			reply(w, map[string]string{"error": "invalid_grant"})
			return
		}
		claims := map[string]any{"iss": p.issuer(), "aud": providerClient, "sub": "alice", "email": "alice@example.com", "email_verified": true, "name": "Alice", "nonce": p.nonce,
			"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}
		if p.claims != nil {
			p.claims(claims)
		}
		signer := key
		if p.signer != nil {
			signer = p.signer
		}
		body, _ := json.Marshal(claims)
		signed := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","kid":"k"}`)) + "." + base64.RawURLEncoding.EncodeToString(body)
		digest := sha256.Sum256([]byte(signed))
		signature, _ := rsa.SignPKCS1v15(rand.Reader, signer, crypto.SHA256, digest[:])
		reply(w, map[string]any{"access_token": "access", "token_type": "Bearer", "id_token": signed + "." + base64.RawURLEncoding.EncodeToString(signature)})
	})
	t.Cleanup(p.server.Close)
	return p
}

func (p *fakeProvider) issuer() string {
	scheme := "http://"
	if p.server.TLS != nil {
		scheme = "https://"
	}
	return scheme + p.server.Listener.Addr().String()
}

func (p *fakeProvider) config() *OIDC {
	return &OIDC{Issuer: p.issuer(), ClientID: providerClient, ClientSecret: providerSecret}
}

func setCookie(w *httptest.ResponseRecorder, name string) *http.Cookie {
	for _, c := range w.Result().Cookies() {
		if c.Name == name && c.MaxAge >= 0 {
			return c
		}
	}
	return nil
}

// begin opens the hub's sign-in and answers what the provider would send the
// browser back to, with the cookie the browser holds meanwhile.
func (f *identityFixture) begin(t *testing.T, p *fakeProvider, query string) (string, *http.Cookie) {
	t.Helper()
	w := f.get("/auth/oidc/login"+query, "")
	if w.Code != http.StatusFound {
		t.Fatalf("sign-in: %d %s", w.Code, w.Body)
	}
	to, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	q := to.Query()
	if !strings.HasPrefix(to.String(), p.issuer()+"/authorize?") || q.Get("client_id") != providerClient || q.Get("response_type") != "code" ||
		q.Get("redirect_uri") != identityOrigin+"/auth/oidc/callback" || q.Get("code_challenge_method") != "S256" || q.Get("scope") != "openid email profile" {
		t.Fatalf("authorization request %s", to)
	}
	p.mu.Lock()
	p.nonce, p.proof = q.Get("nonce"), q.Get("code_challenge")
	p.mu.Unlock()
	c := setCookie(w, oidcCookieName)
	if c == nil || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.MaxAge > 600 {
		t.Fatalf("unsafe sign-in cookie %+v", c)
	}
	if strings.Contains(c.Value, q.Get("state")) {
		t.Fatal("the sign-in cookie is readable")
	}
	return "/auth/oidc/callback?code=good&state=" + url.QueryEscape(q.Get("state")), c
}

// refused checks the page a sign-in that failed ends on.
func refused(t *testing.T, w *httptest.ResponseRecorder, code int, says string) {
	t.Helper()
	body := w.Body.String()
	if w.Code != code || !strings.Contains(html.UnescapeString(body), "<p>"+says+"</p>") {
		t.Fatalf("%d %s, want %d %q", w.Code, body, code, says)
	}
	if h := w.Header(); h.Get("Content-Type") != "text/html; charset=utf-8" || h.Get("Cache-Control") != "no-store" || h.Get("Content-Security-Policy") == "" {
		t.Fatal("headers:", h)
	}
	if !strings.Contains(body, `<a href="/">Back to sign in</a>`) || strings.Contains(body, "<script") || strings.Contains(body, "style") {
		t.Fatal("page:", body)
	}
	if setCookie(w, cookieName) != nil {
		t.Fatal("a session was minted")
	}
}

func (f *identityFixture) callback(path string, c *http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, identityOrigin+path, nil)
	if c != nil {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}

// person signs somebody in through the provider and answers their session.
func (f *identityFixture) person(t *testing.T, p *fakeProvider, subject, email string) string {
	t.Helper()
	p.mu.Lock()
	p.claims = func(c map[string]any) { c["sub"], c["email"] = subject, email }
	p.mu.Unlock()
	path, cookie := f.begin(t, p, "")
	w := f.callback(path, cookie)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("callback: %d %s", w.Code, w.Body)
	}
	return setCookie(w, cookieName).Value
}

func TestOIDCSignIn(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	f := newIdentityFixture(t, Identity{TokenLogin: true, OIDC: p.config()}, t.TempDir())
	path, cookie := f.begin(t, p, "?return="+url.QueryEscape("/session/oak?seq=120"))
	w := f.callback(path, cookie)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/session/oak?seq=120" {
		t.Fatalf("%d %q %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	session := setCookie(w, cookieName)
	if session == nil || !session.Secure || !session.HttpOnly || session.SameSite != http.SameSiteStrictMode {
		t.Fatalf("unsafe session cookie %+v", session)
	}
	if setCookie(w, oidcCookieName) != nil {
		t.Fatal("the sign-in cookie was left behind")
	}
	status := f.get("/auth/status", session.Value)
	var who struct {
		ID, Email, Name string
		Admin           bool
	}
	if err := json.Unmarshal(status.Body.Bytes(), &who); err != nil || status.Code != http.StatusOK {
		t.Fatal(status.Code, status.Body, err)
	}
	if who.ID == "" || who.Email != "alice@example.com" || who.Name != "Alice" || who.Admin {
		t.Fatalf("%+v", who)
	}
}

func TestOIDCRefusesWhatItCannotVerify(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	stranger, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	config := p.config()
	config.AllowedEmails, config.AllowedDomains = []string{"Bob@other.example"}, []string{"example.com"}
	f := newIdentityFixture(t, Identity{OIDC: config}, t.TempDir())
	claim := func(name string, v any) func(map[string]any) {
		return func(c map[string]any) { c[name] = v }
	}
	for _, tc := range []struct {
		name   string
		claims func(map[string]any)
		path   func(string) string
		cookie func(*http.Cookie) *http.Cookie
		signer *rsa.PrivateKey
		code   int
		says   string
	}{
		{name: "allowed domain", code: 303},
		{name: "allowed email, in another case", claims: claim("email", "bob@OTHER.example"), code: 303},
		{name: "verified as a string", claims: claim("email_verified", "true"), code: 303},
		{name: "several audiences and this party", claims: func(c map[string]any) { c["aud"], c["azp"] = []string{"cxz", "other"}, "cxz" }, code: 303},

		{name: "bad state", path: func(p string) string { return p + "x" }, code: 400, says: "This sign-in has expired or was not started in this browser. Start again from the hub."},
		{name: "no cookie", cookie: func(*http.Cookie) *http.Cookie { return nil }, code: 400, says: "This sign-in has expired or was not started in this browser. Start again from the hub."},
		{name: "altered cookie", cookie: func(c *http.Cookie) *http.Cookie { c.Value = "A" + c.Value[1:] + "A"; return c }, code: 400, says: "This sign-in has expired or was not started in this browser. Start again from the hub."},
		{name: "code that is not the browser's", path: func(p string) string { return strings.Replace(p, "good", "bad", 1) }, code: 502, says: "The identity provider did not complete the sign-in."},
		{name: "refused at the provider", path: func(p string) string {
			return p + "&error=access_denied&error_description=%3Cb%3Echosen+by+the+provider%3C%2Fb%3E"
		}, code: 403, says: "The identity provider refused the sign-in."},
		{name: "bad nonce", claims: claim("nonce", "other"), code: 401, says: "The identity provider's answer is not valid for this hub."},
		{name: "no nonce", claims: func(c map[string]any) { delete(c, "nonce") }, code: 401, says: "The identity provider's answer is not valid for this hub."},
		{name: "wrong audience", claims: claim("aud", "other"), code: 401, says: "The identity provider's answer is not valid for this hub."},
		{name: "several audiences and no party", claims: claim("aud", []string{"cxz", "other"}), code: 401, says: "The identity provider's answer is not valid for this hub."},
		{name: "issued to another party", claims: claim("azp", "other"), code: 401, says: "The identity provider's answer is not valid for this hub."},
		{name: "wrong issuer", claims: claim("iss", "https://other.example"), code: 401, says: "The identity provider's answer is not valid for this hub."},
		{name: "expired", claims: claim("exp", time.Now().Add(-time.Hour).Unix()), code: 401, says: "The identity provider's answer is not valid for this hub."},
		{name: "another key", signer: stranger, code: 401, says: "The identity provider's answer is not valid for this hub."},
		{name: "nobody", claims: claim("sub", ""), code: 401, says: "The identity provider's answer is not valid for this hub."},
		{name: "unverified email", claims: claim("email_verified", false), code: 403, says: "Your email address is not verified by the identity provider."},
		{name: "unverified as a string", claims: claim("email_verified", "false"), code: 403, says: "Your email address is not verified by the identity provider."},
		{name: "silent about verification", claims: func(c map[string]any) { delete(c, "email_verified") }, code: 403, says: "The identity provider did not state that your email address is verified."},
		{name: "disallowed email", claims: claim("email", "eve@other.example"), code: 403, says: "This account may not sign in to this hub."},
		{name: "domain that only ends alike", claims: claim("email", "eve@notexample.com"), code: 403, says: "This account may not sign in to this hub."},
		{name: "no email", claims: func(c map[string]any) { delete(c, "email") }, code: 403, says: "This account may not sign in to this hub."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p.mu.Lock()
			p.claims, p.signer = tc.claims, tc.signer
			p.mu.Unlock()
			path, cookie := f.begin(t, p, "")
			if tc.path != nil {
				path = tc.path(path)
			}
			if tc.cookie != nil {
				cookie = tc.cookie(cookie)
			}
			w := f.callback(path, cookie)
			if w.Code != tc.code {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if minted := setCookie(w, cookieName) != nil; minted != (tc.code == 303) {
				t.Fatalf("session minted: %v", minted)
			}
			if tc.code != 303 {
				refused(t, w, tc.code, tc.says)
			}
			if body := w.Body.String(); strings.Contains(body, "access_denied") || strings.Contains(body, "chosen by") {
				t.Fatal("the page repeats the address:", body)
			}
		})
	}
	// Nobody who was refused is known here.
	users, err := f.auth(t).Users(t.Context())
	if err != nil || len(users) != 1 {
		t.Fatalf("%+v %v", users, err)
	}
}

// Accepting a provider that is silent is not accepting what it denies.
func TestOIDCAcceptsAnUnstatedEmailOnlyWhenTold(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	for _, tc := range []struct {
		name     string
		accept   bool
		verified any // nil is a token without the claim
		code     int
		says     string
	}{
		{"absent", false, nil, 403, "did not state"},
		{"absent and accepted", true, nil, 303, ""},
		{"false though accepted", true, false, 403, "not verified"},
		{"true though accepted", true, true, 303, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logged strings.Builder
			log.SetOutput(&logged)
			defer log.SetOutput(os.Stderr)
			config := p.config()
			config.AcceptUnverifiedEmail = tc.accept
			f := newIdentityFixture(t, Identity{OIDC: config, Admins: []string{"alice@example.com"}}, t.TempDir())
			p.mu.Lock()
			p.claims = func(c map[string]any) {
				if c["email_verified"] = tc.verified; tc.verified == nil {
					delete(c, "email_verified")
				}
			}
			p.mu.Unlock()
			path, cookie := f.begin(t, p, "")
			w := f.callback(path, cookie)
			if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.says) || (setCookie(w, cookieName) != nil) != (tc.code == 303) {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			if named := strings.Contains(logged.String(), "identity.oidc.accept_unverified_email"); named != (tc.name == "absent") {
				t.Fatalf("log: %s", logged.String())
			}
		})
	}
}

// The hub starts, and says so plainly, while its provider is down; and needs no
// restart once the provider is back.
func TestOIDCProviderThatIsDownAtStartup(t *testing.T) {
	p := newFakeProvider(t)
	address := p.server.Listener.Addr().String()
	p.server.Listener.Close()
	f := newIdentityFixture(t, Identity{TokenLogin: true, OIDC: p.config()}, t.TempDir())
	refused(t, f.get("/auth/oidc/login", ""), http.StatusServiceUnavailable, "The identity provider cannot be reached. Try again shortly.")
	if f.token(t) == "" {
		t.Fatal("the token no longer signs in")
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	p.server.Listener = listener
	p.server.Start()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		w := f.get("/auth/oidc/login", "")
		if w.Code == http.StatusFound {
			break
		}
		if w.Code != http.StatusServiceUnavailable || time.Now().After(deadline) {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
	}
}

// What fails after the provider agreed is still a page with a way back.
func TestOIDCSignInTheHubCannotFinish(t *testing.T) {
	p := newFakeProvider(t)
	p.server.Start()
	f := newIdentityFixture(t, Identity{OIDC: p.config()}, t.TempDir())
	for range maxUserSessions {
		f.person(t, p, "alice", "alice@example.com")
	}
	path, cookie := f.begin(t, p, "")
	refused(t, f.callback(path, cookie), http.StatusTooManyRequests, "too many browser sessions; sign out or wait for expiry")

	path, cookie = f.begin(t, p, "")
	f.stop()
	refused(t, f.callback(path, cookie), http.StatusServiceUnavailable, "sign-in unavailable")
}

// Every call to the provider, not only discovery, has to trust its authority.
func TestOIDCProviderBehindAPrivateCA(t *testing.T) {
	p := newFakeProvider(t)
	p.server.StartTLS()
	f := newIdentityFixture(t, Identity{OIDC: p.config()}, t.TempDir())
	refused(t, f.get("/auth/oidc/login", ""), http.StatusServiceUnavailable, "The identity provider cannot be reached. Try again shortly.")

	c := p.config()
	c.RootCAs = x509.NewCertPool()
	c.RootCAs.AddCert(p.server.Certificate())
	f = newIdentityFixture(t, Identity{OIDC: c}, t.TempDir())
	if f.person(t, p, "alice", "alice@example.com") == "" {
		t.Fatal("not signed in")
	}
	// The transport is the default one but for whom it trusts.
	login, err := newOIDCLogin(*c, identityOrigin)
	if err != nil {
		t.Fatal(err)
	}
	if transport := login.client.Transport.(providerTransport).next.(*http.Transport); transport.Proxy == nil || transport == http.DefaultTransport {
		t.Fatal("proxy settings do not apply, or the default transport was changed")
	}
}

func TestOIDCReturnsOnlyToAPageOfThisOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"": "/", "/": "/", "/session/oak": "/session/oak", "/project/a%2Fb?x=1": "/project/a%2Fb?x=1", "/c/@far/session": "/c/@far/session",
		"//evil.example": "/", "https://evil.example/": "/", `/\evil.example`: "/", "/\t/evil.example": "/", "session": "/",
		"/auth/oidc/login": "/", "/cxz.SessionService/List": "/", "/editor/p/": "/", "/session/" + strings.Repeat("a", 2000): "/",
	} {
		if got := returnPath(in); got != want {
			t.Errorf("returnPath(%.40q) = %q, want %q", in, got, want)
		}
	}
}
