package integration

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/hostaudit"
	"github.com/lesomnus/cxz/internal/server"
	"github.com/lesomnus/cxz/internal/testwait"
	"github.com/lesomnus/cxz/internal/webui"
)

// source is the release source as every binary here finds it: a proxy that
// answers for the two names it is at, and for nothing else.
type source struct {
	mu     sync.Mutex
	edge   cxzupdate.Release
	asked  []string
	caFile string
	url    string
}

func newSource(t *testing.T, dir string) *source {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test releases"}, DNSNames: []string{"github.com", "api.github.com"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	s := &source{caFile: filepath.Join(dir, "ca.pem")}
	if err = os.WriteFile(s.caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0600); err != nil {
		t.Fatal(err)
	}
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	releases := &http.Server{Handler: s, TLSConfig: &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}}
	go releases.ServeTLS(inner, "", "")
	t.Cleanup(func() { releases.Close() })
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "github.com:443" && r.Host != "api.github.com:443" {
			http.Error(w, "not here", http.StatusForbidden)
			return
		}
		far, err := net.Dial("tcp", inner.Addr().String())
		if err != nil {
			http.Error(w, "gone", http.StatusBadGateway)
			return
		}
		near, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			far.Close()
			return
		}
		_, _ = io.WriteString(near, "HTTP/1.1 200 OK\r\n\r\n")
		go func() { _, _ = io.Copy(far, near); far.Close() }()
		_, _ = io.Copy(near, far)
		near.Close()
	}))
	t.Cleanup(proxy.Close)
	s.url = proxy.URL
	return s
}

func (s *source) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, r.Host+r.URL.Path)
	if r.Host == "github.com" && strings.HasSuffix(r.URL.Path, "/download/edge/cxz-update.json") {
		_ = json.NewEncoder(w).Encode(s.edge)
		return
	}
	http.NotFound(w, r)
}

func (s *source) publish(r cxzupdate.Release) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.edge = r
}

func buildOf(letter string, sequence int64, ancestors ...string) cxzupdate.Release {
	revision := strings.Repeat(letter, 40)
	r := cxzupdate.Release{Tag: "edge", Version: "source-" + revision[:12], Revision: revision, Sequence: sequence, Protocol: cxzupdate.Protocol, Schema: cxzupdate.Schema,
		Image: "ghcr.io/lesomnus/cxz@sha256:" + strings.Repeat(letter, 64), Assets: map[string]cxzupdate.Asset{}}
	for _, a := range ancestors {
		r.Ancestors = append(r.Ancestors, strings.Repeat(a, 40))
	}
	for _, p := range []string{"linux/amd64", "linux/arm64", "windows/amd64", "windows/arm64"} {
		name := "cxz-" + revision + "-" + strings.ReplaceAll(p, "/", "-")
		if strings.HasPrefix(p, "windows/") {
			name += ".exe"
		}
		r.Assets[p] = cxzupdate.Asset{Name: name, SHA256: strings.Repeat("0", 64)}
	}
	return r
}

// labHub is a hub that a test is signed in to as its administrator.
type labHub struct {
	t      *testing.T
	origin string
	cookie *http.Cookie
	state  string
}

func newLabHub(t *testing.T) *labHub {
	t.Helper()
	s := httptest.NewUnstartedServer(nil)
	h := &labHub{t: t, origin: "http://" + s.Listener.Addr().String(), state: t.TempDir()}
	dir, err := hostaudit.Prepare(h.state)
	if err != nil {
		t.Fatal(err)
	}
	token := strings.Repeat("t", 32)
	handler, stop, err := webui.Handler(webui.Config{Listen: "127.0.0.1:7350", Origin: h.origin, Token: token, Audit: hostaudit.Open(dir), Identity: &webui.Identity{StateDir: t.TempDir(), TokenLogin: true}},
		nil, fstest.MapFS{"index.html": {}}, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	s.Config.Handler = handler
	s.Start()
	t.Cleanup(s.Close)
	res, _ := h.ask(http.MethodPost, "/auth/login", `{"token":"`+token+`"}`)
	h.cookie = res.Cookies()[0]
	return h
}

func (h *labHub) ask(method, path, body string) (*http.Response, []byte) {
	h.t.Helper()
	r, _ := http.NewRequest(method, h.origin+path, strings.NewReader(body))
	r.Header.Set("Origin", h.origin)
	if h.cookie != nil {
		r.AddCookie(h.cookie)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	out, _ := io.ReadAll(res.Body)
	return res, out
}

type labUpdate struct {
	ID, State, From, To, Code, Reason string
	Turns                             int
}

type labView struct {
	ID, Name, State string
	Status          *struct {
		Mode, Refuses string
		Running       struct{ Version string }
	}
	Update *labUpdate
}

func (h *labHub) view(name string) labView {
	h.t.Helper()
	_, body := h.ask(http.MethodGet, "/hub/updates", "")
	var v struct{ Nodes []labView }
	if err := json.Unmarshal(body, &v); err != nil {
		h.t.Fatal(err, string(body))
	}
	for _, n := range v.Nodes {
		if n.Name == name {
			return n
		}
	}
	h.t.Fatalf("no %s in %s", name, body)
	return labView{}
}

// labNode is an installation attached to the hub.
type labNode struct {
	*engine
	name, id   string
	credential string
	detach     func()
}

func (h *labHub) node(name string, e *engine) *labNode {
	h.t.Helper()
	_, body := h.ask(http.MethodPost, "/hub/nodes", `{"name":"`+name+`"}`)
	var made struct {
		ID    string
		Token string `json:"join_token"`
	}
	if err := json.Unmarshal(body, &made); err != nil || made.Token == "" {
		h.t.Fatal(string(body), err)
	}
	at, _ := url.Parse(h.origin)
	joined, err := attach.Target{Origin: at, Token: made.Token}.Join(h.t.Context())
	if err != nil {
		h.t.Fatal(err)
	}
	n := &labNode{engine: e, name: name, id: made.ID, credential: joined.Token}
	n.attach(h)
	return n
}

// attach runs the installation's own gateway, which reaches its Manager as the
// real one does and stays while that is replaced.
func (n *labNode) attach(h *labHub) {
	n.t.Helper()
	dir, err := hostaudit.Prepare(n.state)
	if err != nil {
		n.t.Fatal(err)
	}
	conn, err := server.Dial(n.state)
	if err != nil {
		n.t.Fatal(err)
	}
	proxy, closeProxy := webui.ManagerProxy(n.state)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		n.t.Fatal(err)
	}
	address := l.Addr().String()
	l.Close()
	at, _ := url.Parse(h.origin)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := webui.Serve(ctx, webui.Config{Listen: address, Origin: "http://" + address, Token: strings.Repeat("n", 32), Attach: &attach.Target{Origin: at, Token: n.credential}, Audit: hostaudit.Open(dir)},
			conn, fstest.MapFS{"index.html": {}}, proxy); err != nil {
			n.t.Error(err)
		}
	}()
	n.detach = sync.OnceFunc(func() { cancel(); <-done; closeProxy(); conn.Close() })
	n.t.Cleanup(n.detach)
}

func (h *labHub) until(n *labNode, what string, is func(labView) bool) labView {
	h.t.Helper()
	var v labView
	if !testwait.Until(h.t, func() bool { v = h.view(n.name); return is(v) }) {
		h.t.Fatalf("%s is never %s: %+v %+v %+v\n%s", n.name, what, v, v.Status, v.Update, n.log())
	}
	return v
}

func (h *labHub) becomes(n *labNode, state string) labUpdate {
	h.t.Helper()
	return *h.until(n, state, func(v labView) bool { return v.Update != nil && v.Update.State == state }).Update
}

func (h *labHub) start(body string, want int) string {
	h.t.Helper()
	res, out := h.ask(http.MethodPost, "/hub/updates", body)
	if res.StatusCode != want {
		h.t.Fatalf("%s: %d %s", body, res.StatusCode, out)
	}
	return string(out)
}

// Two installations with Managers of their own behind a hub, from what the hub's
// administrator asks to what each host has on record: real binaries, a real hub
// and real gateways, with a release source and Docker that are the test's.
func TestUpdatesStartedFromTheHub(t *testing.T) {
	t.Setenv("CXZ_PROJECT_ID", "")
	root := ownedRoot(t, "cxz-hub-")
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	images := map[string]string{buildOf("c", 3).Image: ""} // One that does not start.
	for _, letter := range []string{"a", "b", "d"} {
		bin, r := filepath.Join(root, "cxz-"+letter), buildOf(letter, 1)
		args := []string{"build", "-buildvcs=false", "-o", bin, "-ldflags", "-X main.version=" + r.Version + " -X main.buildRevision=" + r.Revision +
			// Each in the directory of its own engine.
			" -X github.com/lesomnus/cxz/internal/accounts.BrokerSocket=auth-broker.sock" +
			" -X github.com/lesomnus/cxz/internal/conversation.Socket=conversation.sock"}
		if os.Getenv("CXZ_TEST_RACE") == "1" {
			args = append(args, "-race")
		}
		c := exec.Command("go", append(args, "./cmd/cxz")...)
		c.Dir = repo
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("build: %s %v", out, err)
		}
		images[r.Image] = bin
	}
	releases := newSource(t, root)
	releases.publish(buildOf("b", 2, "a"))
	hub := newLabHub(t)
	// crypto/x509 reads every file in SSL_CERT_DIR on the first handshake.
	// Scanning the three race binaries in root can take the entire handshake
	// timeout. Use just the test CA and an empty directory.
	env := []string{"HTTPS_PROXY=" + releases.url, "https_proxy=" + releases.url, "NO_PROXY=", "no_proxy=", "SSL_CERT_FILE=" + releases.caFile, "SSL_CERT_DIR=" + t.TempDir(),
		// Longer than a look takes, or the helper never finds the rollout free.
		"CXZ_UPDATE_TICK=1s", "CXZ_UPDATE_REFUSED_INTERVAL=1s", "CXZ_UPDATE_CHANNEL=edge", "CXZ_AUTO_UPDATE="}
	var nodes []*labNode
	for _, name := range []string{"one", "two"} {
		dir := filepath.Join(root, name)
		// By hand first, so that nothing updates by itself before the test looks.
		if err := os.MkdirAll(filepath.Join(dir, "state"), 0700); err != nil {
			t.Fatal(err)
		}
		if err := cxzupdate.SetPolicy(filepath.Join(dir, "state"), false); err != nil {
			t.Fatal(err)
		}
		nodes = append(nodes, hub.node(name, newEngine(t, dir, buildOf("a", 1).Image, images, env...)))
	}
	one, two := nodes[0], nodes[1]

	// Joined, and nothing is different: no request, no question to the source.
	for _, n := range nodes {
		v := hub.until(n, "known", func(v labView) bool { return v.Status != nil })
		if v.Status.Mode != "manual" || v.Status.Refuses != "not_consented" || v.Status.Running.Version != "source-aaaaaaaaaaaa" {
			t.Fatalf("%+v", v.Status)
		}
	}
	hub.start(`{"node":"`+one.id+`"}`, http.StatusConflict)
	// The hosts agree, as cxz self-update mode has them do it.
	for _, n := range nodes {
		if err := n.command(images[buildOf("a", 1).Image], nil, "_update-policy", n.state, "mode-hub="+hub.origin).Run(); err != nil {
			t.Fatal(err, n.log())
		}
		hub.until(n, "agreeing", func(v labView) bool { return v.Status.Mode == "hub" && v.Status.Refuses == "" })
	}

	// One waits for a turn, and its Manager dies meanwhile. The other waits for it.
	one.project(true)
	hub.start(`{"all":true}`, http.StatusCreated)
	hub.becomes(one, "waiting")
	if !testwait.Until(t, func() bool { return one.ran("run ") >= 1 }) {
		t.Fatal("it was not tried", one.log())
	}
	waiting := hub.until(one, "waiting for its agent", func(v labView) bool { return v.Update.State == "waiting" && v.Update.Code == "not_idle" })
	if text := waiting.Update.Reason; strings.Contains(text, "/home") || strings.Contains(text, "secret") {
		t.Fatal(text)
	}
	one.restart()
	time.Sleep(time.Second)
	if v := hub.view("two"); v.Update.State != "pending" || two.ran("run ") != 0 {
		t.Fatalf("two at once: %+v", v.Update)
	}
	if one.ran("stop ") != 0 {
		t.Fatal("a turn was cut off")
	}
	one.idle()
	for _, n := range nodes {
		done := hub.becomes(n, "succeeded")
		if done.From != "source-aaaaaaaaaaaa" || done.To != "source-bbbbbbbbbbbb" {
			t.Fatalf("%+v", done)
		}
		hub.until(n, "at the new version", func(v labView) bool { return v.Status.Running.Version == "source-bbbbbbbbbbbb" })
		if n.ran("stop ") != 1 {
			t.Fatalf("%s: its Manager was replaced %d times", n.name, n.ran("stop "))
		}
	}

	// One that does not start is taken back, and the next is left alone.
	releases.publish(buildOf("c", 3, "a", "b"))
	hub.start(`{"all":true}`, http.StatusCreated)
	failed := hub.becomes(one, "failed")
	if failed.Code != "rolled_back" || !strings.Contains(failed.Reason, "exec format error") || strings.Contains(failed.Reason, root) {
		t.Fatalf("%+v", failed)
	}
	if skipped := hub.becomes(two, "skipped"); skipped.Code != "stopped" || two.ran("stop ") != 1 {
		t.Fatalf("%+v", skipped)
	}
	hub.until(one, "back at what it had", func(v labView) bool { return v.Status.Running.Version == "source-bbbbbbbbbbbb" })

	// One that is away does it when it is back.
	releases.publish(buildOf("d", 4, "a", "b", "c"))
	two.detach()
	hub.until(two, "away", func(v labView) bool { return v.State == "detached" })
	hub.start(`{"node":"`+two.id+`","to":"@edge"}`, http.StatusCreated)
	time.Sleep(time.Second)
	if two.ran("stop ") != 1 {
		t.Fatal("it was reached without its gateway")
	}
	two.attach(hub)
	hub.becomes(two, "succeeded")
	hub.until(two, "at the newest", func(v labView) bool { return v.Status.Running.Version == "source-dddddddddddd" })

	// And back is no way from a hub, whatever the source has.
	releases.publish(buildOf("b", 2, "a"))
	hub.start(`{"node":"`+two.id+`"}`, http.StatusCreated)
	if skipped := hub.becomes(two, "skipped"); skipped.Code != "up_to_date" {
		t.Fatalf("%+v", skipped)
	}
	hub.start(`{"node":"`+two.id+`","to":"source-bbbbbbbbbbbb"}`, http.StatusCreated)
	if refused := hub.becomes(two, "refused"); refused.Code != "unknown_version" || two.ran("stop ") != 2 {
		t.Fatalf("%+v", refused)
	}

	for state, want := range map[string][]string{
		hub.state: {"asked for", "source-aaaaaaaaaaaa to source-bbbbbbbbbbbb succeeded", "source-bbbbbbbbbbbb to source-cccccccccccc failed", "skipped", "refused"},
		one.state: {"accepted", "source-aaaaaaaaaaaa to source-bbbbbbbbbbbb succeeded", "source-bbbbbbbbbbbb to source-cccccccccccc failed"},
		two.state: {"accepted", "source-aaaaaaaaaaaa to source-bbbbbbbbbbbb succeeded", "source-bbbbbbbbbbbb to source-dddddddddddd succeeded", "refused"},
	} {
		text := ""
		if !testwait.Until(t, func() bool {
			all, err := hostaudit.Read(state, 1000)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(all)
			text = string(b)
			for _, w := range want {
				if !strings.Contains(text, w) {
					return false
				}
			}
			return true
		}) {
			t.Errorf("not all of %q in %s", want, text)
		}
		for _, secret := range []string{one.credential, two.credential, strings.Repeat("t", 32), root} {
			if strings.Contains(text, secret) {
				t.Errorf("%s is in the record", secret)
			}
		}
	}
	releases.mu.Lock()
	defer releases.mu.Unlock()
	for _, u := range releases.asked {
		if u != "github.com/lesomnus/cxz/releases/download/edge/cxz-update.json" {
			t.Log("also asked for", u)
		}
	}
}
