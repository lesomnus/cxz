//go:build !windows

package main

import (
	"crypto/tls"
	"encoding/json"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/lesomnus/payday/auth/authoidc/oidctest"
	"github.com/lesomnus/xli/xlitest"
	"google.golang.org/grpc"

	"github.com/lesomnus/cxz/internal/hubtest"
	"github.com/lesomnus/cxz/internal/webconfig"
	"github.com/lesomnus/cxz/internal/webui"
)

// joinFixture is a real hub, and what its owner does to have a node there.
type joinFixture struct {
	issuer *oidctest.Issuer
	roster *hubtest.Directory
	origin string
	cookie *http.Cookie
	names  int
	// manager is how the gateway of a node reaches its Manager by itself.
	manager grpc.ClientConnInterface
}

func newJoinFixture(t *testing.T) *joinFixture       { return startJoinFixture(t, false) }
func newRosterJoinFixture(t *testing.T) *joinFixture { return startJoinFixture(t, true) }
func startJoinFixture(t *testing.T, roster bool) *joinFixture {
	t.Helper()
	server := httptest.NewUnstartedServer(nil)
	f := &joinFixture{origin: "http://" + server.Listener.Addr().String()}
	token := strings.Repeat("t", 32)
	identity := &webui.Identity{StateDir: t.TempDir(), TokenLogin: true}
	if roster {
		f.roster = hubtest.New(t)
		f.roster.Allow("owner", "/*.*/*")
		issuer := oidctest.New(t)
		issuer.Register(oidctest.Client{Id: "cxz", Secret: "secret", Redirects: []string{f.origin + "/auth/oidc/callback"}})
		issuer.SignInAs(hubtest.ID("owner").String())
		identity.OIDC = &webui.OIDC{Issuer: issuer.URL, ClientID: "cxz", ClientSecret: "secret"}
		issuer.Claims(map[string]any{"name": "owner"})
		issuer.UntypedAccessToken(true) // Hydra
		issuer.Register(oidctest.Client{Id: "cxz-cli", Audiences: []string{"urn:example:cxz:api"}})
		f.issuer = issuer
		identity.Roster = &webui.Roster{Address: f.roster.Address, Tenant: "test", Key: hubtest.AppKey, Insecure: true, CLIClientID: "cxz-cli", Audience: "urn:example:cxz:api"}
	}
	h, stop, err := webui.Handler(webui.Config{Listen: "127.0.0.1:7350", Origin: f.origin, Token: token, Identity: identity},
		nil, fstest.MapFS{"index.html": {}}, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	server.Config.Handler = h
	server.Start()
	t.Cleanup(server.Close)
	if roster {
		client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		target := f.origin + "/auth/oidc/login"
		var flow *http.Cookie
		for step := range 3 {
			req, err := http.NewRequest(http.MethodGet, target, nil)
			if err != nil {
				t.Fatal(err)
			}
			if step == 2 {
				req.AddCookie(flow)
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			res.Body.Close()
			if res.StatusCode/100 != 3 {
				t.Fatalf("OIDC step %d: %d", step, res.StatusCode)
			}
			switch step {
			case 0:
				flow = res.Cookies()[0]
			case 2:
				for _, c := range res.Cookies() {
					if c.MaxAge >= 0 && c.Value != "" {
						f.cookie = c
					}
				}
			}
			target = res.Header.Get("Location")
		}
		if f.cookie == nil {
			t.Fatal("missing OIDC session")
		}
		return f
	}
	res, _ := f.post(t, "/auth/login", `{"token":"`+token+`"}`)
	f.cookie = res.Cookies()[0]
	return f
}

func (f *joinFixture) accessToken(t *testing.T) (string, string) {
	t.Helper()
	return f.roster.Key(hubtest.ID("owner"), "", time.Now().Add(time.Hour), "/*.*/*")
}

func (f *joinFixture) post(t *testing.T, path, body string) (*http.Response, []byte) {
	t.Helper()
	r, _ := http.NewRequest(http.MethodPost, f.origin+path, strings.NewReader(body))
	r.Header.Set("Origin", f.origin)
	if f.cookie != nil {
		r.AddCookie(f.cookie)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res, out
}

func (f *joinFixture) token(t *testing.T) string {
	t.Helper()
	f.names++
	_, body := f.post(t, "/hub/nodes", `{"name":"node`+strings.Repeat("x", f.names)+`"}`)
	var v struct {
		Token string `json:"join_token"`
	}
	if err := json.Unmarshal(body, &v); err != nil || v.Token == "" {
		t.Fatalf("%s %v", body, err)
	}
	return v.Token
}

func TestWebJoinWritesTheHub(t *testing.T) {
	f := newJoinFixture(t)
	root := t.TempDir()
	result := xlitest.Run(t, newRoot(root), "web", "join", "--token", f.token(t), f.origin+"/")
	if result.Err != nil {
		t.Fatal(result.Err, result.Stderr)
	}
	if !strings.Contains(result.Stdout, "cxz web up") || !strings.Contains(result.Stderr, "Generated") {
		t.Fatalf("%q %q", result.Stdout, result.Stderr)
	}
	credential, err := os.ReadFile(filepath.Join(root, "web-hub-token"))
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(filepath.Join(root, "web-hub-token")); info.Mode().Perm() != 0600 {
		t.Fatal(info.Mode())
	}
	if strings.Contains(result.Stdout+result.Stderr, strings.TrimSpace(string(credential))) {
		t.Fatal("the credential was printed")
	}
	cfg, err := webconfig.Load(filepath.Join(root, "web.json"), false)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Hub == nil || cfg.Hub.Origin != f.origin || cfg.Hub.TokenFile != filepath.Join(root, "web-hub-token") || cfg.Hub.CAFile != "" {
		t.Fatalf("%+v", cfg.Hub)
	}
	v, err := cfg.Runtime()
	if err != nil {
		t.Fatal(err)
	}
	// What was written attaches.
	conn, err := v.Attach.Dial(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
}

// A configuration somebody wrote keeps everything else, down to its order.
func TestWebJoinKeepsTheRestOfTheConfiguration(t *testing.T) {
	f := newJoinFixture(t)
	root, elsewhere := t.TempDir(), t.TempDir()
	path := filepath.Join(elsewhere, "mine.json")
	if err := os.WriteFile(path, []byte(`{
  "origin": "http://127.0.0.1:7443",
  "listen": "127.0.0.1:7443",
  "hub": {"origin": "https://old.example", "token_file": "old", "ca_file": "old.pem"},
  "access_token_file": "token"
}
`), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := newRoot(root)
	tokenFile := filepath.Join(elsewhere, "join")
	if err := os.WriteFile(tokenFile, []byte(f.token(t)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if result := xlitest.Run(t, cmd, "web", "join", "--config", path, "--token-file", tokenFile, f.origin); result.Err != nil {
		t.Fatal(result.Err)
	}
	body, _ := os.ReadFile(path)
	text := string(body)
	for _, want := range []string{`"access_token_file": "token"`, `"listen": "127.0.0.1:7443"`, f.origin, filepath.Join(root, "web-hub-token")} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %s in %s", want, text)
		}
	}
	if strings.Contains(text, "old") || strings.Index(text, `"origin"`) > strings.Index(text, `"listen"`) {
		t.Fatal(text)
	}
	if _, err := webconfig.Load(path, false); err != nil {
		t.Fatal(err, text)
	}
	if _, err := os.Stat(filepath.Join(root, "web.json")); !os.IsNotExist(err) {
		t.Fatal("a named configuration generated the default one", err)
	}
}

func TestWebJoinPrintsOnlyTheCredential(t *testing.T) {
	f := newJoinFixture(t)
	root := filepath.Join(t.TempDir(), "state")
	h := &xlitest.Harness{Cmd: newRoot(root), Stdin: f.token(t) + "\n"}
	result := h.Run(t, "web", "join", "--print", f.origin)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if credential := strings.TrimSuffix(result.Stdout, "\n"); len(credential) != 64 || strings.ContainsAny(credential, " \n") {
		t.Fatalf("%q", result.Stdout)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("the state directory was touched:", err)
	}
}

func TestWebJoinRefusals(t *testing.T) {
	f := newJoinFixture(t)
	used := f.token(t)
	if result := xlitest.Run(t, newRoot(t.TempDir()), "web", "join", "--print", "--token", used, f.origin); result.Err != nil {
		t.Fatal(result.Err)
	}
	good := f.token(t)
	broken := filepath.Join(t.TempDir(), "web.json")
	os.WriteFile(broken, []byte(`{"origin":`), 0600)
	for _, tc := range []struct {
		name string
		args []string
		says string
	}{
		{"used", []string{"--token", used, f.origin}, "invalid, expired or already used"},
		{"wrong", []string{"--token", "wrong", f.origin}, "invalid, expired or already used"},
		{"plaintext hub", []string{"--token", good, "http://cxz.example"}, "https"},
		{"hub with a path", []string{"--token", good, f.origin + "/hub"}, "without a path"},
		{"two tokens", []string{"--token", good, "--token-file", "x", f.origin}, "not both"},
		{"no token", []string{f.origin}, "one word"},
		{"CA that is not there", []string{"--token", good, "--hub-ca-file", "/absent.pem", f.origin}, "hub CA"},
		{"configuration that does not load", []string{"--token", good, "--config", broken, f.origin}, "web config"},
	} {
		root := t.TempDir()
		result := xlitest.Run(t, newRoot(root), append([]string{"web", "join"}, tc.args...)...)
		if result.Err == nil || !strings.Contains(result.Err.Error(), tc.says) {
			t.Errorf("%s: %v", tc.name, result.Err)
		}
		for _, name := range []string{"web.json", "web-hub-token"} {
			if _, err := os.Stat(filepath.Join(root, name)); !os.IsNotExist(err) {
				t.Errorf("%s left %s behind", tc.name, name)
			}
		}
	}
	// None of those used the token up.
	if result := xlitest.Run(t, newRoot(t.TempDir()), "web", "join", "--print", "--token", good, f.origin); result.Err != nil {
		t.Fatal(result.Err)
	}
}

// The hub's own page cannot tell that a machine does not know its CA, so what
// the machine says has to lead to the flag.
func TestWebJoinNamesTheFlagForAPrivateCA(t *testing.T) {
	asked := 0
	hub := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked++
		io.WriteString(w, `{"id":"1","name":"box","token":"credential-0123456789abcdef01234567"}`)
	}))
	hub.Config.ErrorLog = log.New(io.Discard, "", 0)
	dir := t.TempDir()
	ca, other := filepath.Join(dir, "ca.pem"), filepath.Join(dir, "other.pem")
	loopback := net.ParseIP("127.0.0.1")
	hub.TLS = &tls.Config{Certificates: []tls.Certificate{writeCertificate(t, ca, "hub.test", loopback)}}
	writeCertificate(t, other, "hub.test", loopback)
	hub.StartTLS()
	defer hub.Close()
	join := func(flags ...string) error {
		args := append([]string{"web", "join", "--print", "--token", "once"}, flags...)
		return xlitest.Run(t, newRoot(t.TempDir()), append(args, hub.URL)...).Err
	}
	if err := join(); err == nil || !strings.Contains(err.Error(), "with --hub-ca-file FILE") {
		t.Fatal(err)
	}
	if err := join("--hub-ca-file", other); err == nil || !strings.Contains(err.Error(), "not the one in --hub-ca-file "+other) {
		t.Fatal(err)
	}
	if asked != 0 {
		t.Fatal("an unverified hub was given the token")
	}
	if err := join("--hub-ca-file", ca); err != nil {
		t.Fatal(err)
	}
}
