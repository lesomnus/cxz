package attach

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// forwardProxy is an in-process proxy that only knows CONNECT.
type forwardProxy struct {
	*httptest.Server

	mu       sync.Mutex
	refusals []int // statuses to answer before starting to accept
	connects []string
	auths    []string
}

func newForwardProxy(t *testing.T, tlsProxy bool, refusals ...int) *forwardProxy {
	t.Helper()
	p := &forwardProxy{refusals: refusals}
	p.Server = httptest.NewUnstartedServer(p)
	if tlsProxy {
		p.StartTLS()
	} else {
		p.Start()
	}
	t.Cleanup(p.Close)
	return p
}

func (p *forwardProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodConnect {
		http.Error(w, "CONNECT only", http.StatusMethodNotAllowed)
		return
	}
	p.mu.Lock()
	p.connects = append(p.connects, r.RequestURI)
	p.auths = append(p.auths, r.Header.Get("Proxy-Authorization"))
	status := 0
	if len(p.refusals) > 0 {
		status, p.refusals = p.refusals[0], p.refusals[1:]
	}
	p.mu.Unlock()
	if status != 0 {
		http.Error(w, "refused", status)
		return
	}
	up, err := net.Dial("tcp", r.RequestURI)
	if err != nil {
		http.Error(w, "unreachable", http.StatusBadGateway)
		return
	}
	defer up.Close()
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection established\r\n\r\n")
	go func() {
		_, _ = io.Copy(up, brw)
		up.Close()
	}()
	_, _ = io.Copy(conn, up)
}

func (p *forwardProxy) seen() (connects, auths []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.connects...), append([]string(nil), p.auths...)
}

// use points a target at the proxy, whatever the hub's host: the environment's
// lookup never proxies loopback, where these hubs are.
func (p *forwardProxy) use(user *url.Userinfo) func(*Target) {
	u, _ := url.Parse(p.URL)
	u.User = user
	return func(t *Target) {
		t.Proxy = func(*url.URL) (*url.URL, error) { return u, nil }
		if p.Certificate() != nil {
			pool := x509.NewCertPool()
			pool.AddCert(p.Certificate())
			t.ProxyTLS = &tls.Config{RootCAs: pool}
		}
	}
}

func TestAttachesThroughAProxy(t *testing.T) {
	for _, tlsProxy := range []bool{false, true} {
		for _, tlsHub := range []bool{false, true} {
			t.Run(fmt.Sprintf("tlsProxy=%v/tlsHub=%v", tlsProxy, tlsHub), func(t *testing.T) {
				p := newForwardProxy(t, tlsProxy)
				r := newRig(t, tlsHub, p.use(nil))
				if code, body := r.get(t, "/hello"); code != 200 || body != "hello HTTP/2.0 GET /hello" {
					t.Fatalf("got %d %q", code, body)
				}
				connects, auths := p.seen()
				if len(connects) != 1 || connects[0] != r.hub.Listener.Addr().String() {
					t.Fatalf("proxy saw CONNECT %q", connects)
				}
				if auths[0] != "" {
					t.Fatal("credentials sent to a proxy configured with none")
				}
			})
		}
	}
}

func TestProxyCredentialsAreSent(t *testing.T) {
	p := newForwardProxy(t, false)
	newRig(t, true, p.use(url.UserPassword("alice", "s3cr3t:/@")))
	_, auths := p.seen()
	req := &http.Request{Header: http.Header{"Authorization": {auths[0]}}}
	if user, password, ok := req.BasicAuth(); !ok || user != "alice" || password != "s3cr3t:/@" {
		t.Fatalf("proxy was sent %q", auths[0])
	}
}

// A refusal is reported as the proxy's, says nothing secret, and does not stop
// the gateway from trying again.
func TestProxyRefusalIsSaidAndRetried(t *testing.T) {
	for _, status := range []int{http.StatusProxyAuthRequired, http.StatusForbidden} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			p := newForwardProxy(t, false, status, status)
			use := p.use(url.UserPassword("alice", "s3cr3t"))

			tgt := Target{Origin: &url.URL{Scheme: "https", Host: "hub.example"}, Token: token}
			use(&tgt)
			_, err := tgt.Dial(context.Background())
			if err == nil {
				t.Fatal("dial succeeded")
			}
			for _, want := range []string{"proxy " + p.URL, "hub.example:443", fmt.Sprint(status), http.StatusText(status)} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q does not say %q", err, want)
				}
			}
			for _, secret := range []string{token, "alice", "s3cr3t"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("%q leaks %q", err, secret)
				}
			}

			// One refusal is left for the listener to meet.
			r := newRig(t, false, use)
			if code, _ := r.get(t, "/hello"); code != 200 {
				t.Fatalf("got %d", code)
			}
			if connects, _ := p.seen(); len(connects) != 3 {
				t.Fatalf("proxy saw %d CONNECTs, want 3", len(connects))
			}
		})
	}
}

func TestBypassedProxyDialsDirect(t *testing.T) {
	var asked []string
	r := newRig(t, true, func(t *Target) {
		t.Proxy = func(u *url.URL) (*url.URL, error) {
			asked = append(asked, u.String())
			return nil, nil
		}
	})
	if code, _ := r.get(t, "/hello"); code != 200 {
		t.Fatalf("got %d", code)
	}
	if len(asked) != 1 || asked[0] != r.hub.URL {
		t.Fatalf("lookup was asked about %q", asked)
	}
}

func TestUnusableProxyIsRefused(t *testing.T) {
	origin := &url.URL{Scheme: "https", Host: "hub.example"}
	_, err := Target{Origin: origin, Token: token, Proxy: func(*url.URL) (*url.URL, error) {
		return url.Parse("socks5://alice:s3cr3t@127.0.0.1:1080")
	}}.Dial(context.Background())
	if err == nil || !strings.Contains(err.Error(), "unsupported scheme") || strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("socks5: got %v", err)
	}
	// net/http's own lookup quotes the setting it could not parse.
	_, err = Target{Origin: origin, Token: token, Proxy: func(*url.URL) (*url.URL, error) {
		return nil, errors.New(`invalid proxy address "alice:s3cr3t@%zz"`)
	}}.Dial(context.Background())
	if err == nil || !strings.Contains(err.Error(), "HTTPS_PROXY") || strings.Contains(err.Error(), "s3cr3t") {
		t.Fatalf("invalid: got %v", err)
	}
}

// rawProxy answers the first CONNECT with exactly answer and keeps the
// connection open.
func rawProxy(t *testing.T, answer string) func(*url.URL) (*url.URL, error) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		conn, err := l.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		if _, err = http.ReadRequest(bufio.NewReader(conn)); err != nil {
			return
		}
		_, _ = io.WriteString(conn, answer)
		_, _ = io.Copy(io.Discard, conn)
	}()
	return func(*url.URL) (*url.URL, error) {
		return &url.URL{Scheme: "http", Host: l.Addr().String()}, nil
	}
}

// What follows the proxy's answer in the same segment is the hub's.
func TestBytesBehindTheProxyAnswerAreKept(t *testing.T) {
	tgt := Target{
		Origin: &url.URL{Scheme: "http", Host: "hub.example"},
		Proxy:  rawProxy(t, "HTTP/1.1 200 OK\r\n\r\nearly"),
	}
	conn, err := tgt.reach(context.Background(), "hub.example:80")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	got := make([]byte, 5)
	if _, err = io.ReadFull(conn, got); err != nil || string(got) != "early" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestSilentProxyIsGivenUp(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := Target{
		Origin: &url.URL{Scheme: "https", Host: "hub.example"},
		Proxy:  rawProxy(t, ""),
	}.Dial(ctx)
	if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "proxy") {
		t.Fatalf("got %v", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("gave up after %v", d)
	}
}
