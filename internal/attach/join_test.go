package attach

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const joinToken = "join-0123456789abcdef"

// joinHub is a hub that takes one join token. Its certificate, when it has one,
// is signed by nobody else's CA: a proxy's here is another.
type joinHub struct {
	*httptest.Server
	origin *url.URL
	pool   *x509.CertPool
	asked  atomic.Int32
}

func newJoinHub(t *testing.T, tlsHub bool) *joinHub {
	t.Helper()
	h := &joinHub{}
	h.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.asked.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != JoinPath || r.Host != h.origin.Host || r.Header.Get("Proxy-Authorization") != "" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		if Bearer(r) != joinToken {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		fmt.Fprintf(w, `{"id":"1","name":"box","token":%q}`, token)
	}))
	if tlsHub {
		cert := selfSigned(t)
		h.pool = x509.NewCertPool()
		h.pool.AddCert(cert.Leaf)
		h.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
		h.StartTLS()
	} else {
		h.Start()
	}
	t.Cleanup(h.Close)
	h.origin, _ = url.Parse(h.URL)
	return h
}

func selfSigned(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key, Leaf: leaf}
}

// target is what join has of the hub: its origin, a join token and its CA.
func (h *joinHub) target(options ...func(*Target)) Target {
	t := Target{Origin: h.origin, Token: joinToken}
	if h.pool != nil {
		t.TLS = &tls.Config{RootCAs: h.pool}
	}
	for _, option := range options {
		option(&t)
	}
	return t
}

func TestJoinsThroughAProxy(t *testing.T) {
	for _, tlsProxy := range []bool{false, true} {
		for _, tlsHub := range []bool{false, true} {
			for _, user := range []*url.Userinfo{nil, url.UserPassword("alice", "s3cr3t:/@")} {
				t.Run(fmt.Sprintf("tlsProxy=%v/tlsHub=%v/auth=%v", tlsProxy, tlsHub, user != nil), func(t *testing.T) {
					p, h := newForwardProxy(t, tlsProxy), newJoinHub(t, tlsHub)
					joined, err := h.target(p.use(user)).Join(t.Context())
					if err != nil || joined.Token != token || joined.Name != "box" {
						t.Fatalf("%+v %v", joined, err)
					}
					connects, auths := p.seen()
					if len(connects) != 1 || connects[0] != h.origin.Host {
						t.Fatalf("proxy saw CONNECT %q", connects)
					}
					req := &http.Request{Header: http.Header{"Authorization": {auths[0]}}}
					name, password, ok := req.BasicAuth()
					if ok != (user != nil) || ok && (name != "alice" || password != "s3cr3t:/@") {
						t.Fatalf("proxy was sent %q", auths[0])
					}
				})
			}
		}
	}
}

func TestJoinDialsDirectWhereNoProxyApplies(t *testing.T) {
	h := newJoinHub(t, true)
	var asked []string
	_, err := h.target(func(t *Target) {
		t.Proxy = func(u *url.URL) (*url.URL, error) {
			asked = append(asked, u.String())
			return nil, nil
		}
	}).Join(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	// About the origin, as attaching asks, so that both get one answer.
	if len(asked) != 1 || asked[0] != h.URL {
		t.Fatalf("lookup was asked about %q", asked)
	}
}

// Trusting a hub's private CA is not trusting it to vouch for a proxy, nor the
// other way around.
func TestJoinKeepsTheHubsCAApartFromTheProxys(t *testing.T) {
	p, h := newForwardProxy(t, true), newJoinHub(t, true)
	both := h.pool.Clone()
	both.AddCert(p.Certificate())
	for _, tc := range []struct {
		name   string
		change func(*Target)
		says   string
	}{
		{"the proxy by the hub's", func(t *Target) { t.TLS.RootCAs, t.ProxyTLS = both, nil }, "proxy " + p.URL},
		{"the hub by the proxy's", func(t *Target) { t.TLS, t.ProxyTLS.RootCAs = nil, both }, "reach hub"},
	} {
		_, err := h.target(p.use(url.UserPassword("alice", "s3cr3t")), tc.change).Join(t.Context())
		if _, unverified := errors.AsType[*tls.CertificateVerificationError](err); !unverified || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	if n := h.asked.Load(); n != 0 {
		t.Fatalf("the hub was asked %d times", n)
	}
}

// What stops a gateway from attaching stops it from joining, in the same words.
func TestJoinIsRefusedAProxyAsAttachingIs(t *testing.T) {
	refusing := newForwardProxy(t, false, http.StatusProxyAuthRequired, http.StatusProxyAuthRequired)
	for name, proxy := range map[string]func(*Target){
		"socks": func(t *Target) {
			t.Proxy = func(*url.URL) (*url.URL, error) { return url.Parse("socks5://alice:s3cr3t@127.0.0.1:1080") }
		},
		"invalid": func(t *Target) {
			t.Proxy = func(*url.URL) (*url.URL, error) { return nil, errors.New(`invalid "alice:s3cr3t@%zz"`) }
		},
		"refusing": refusing.use(url.UserPassword("alice", "s3cr3t")),
	} {
		h := newJoinHub(t, false)
		target := h.target(proxy)
		_, attaching := target.Dial(t.Context())
		_, err := target.Join(t.Context())
		if err == nil || attaching == nil || err.Error() != "reach hub: "+attaching.Error() {
			t.Errorf("%s: join says %v, attach %v", name, err, attaching)
			continue
		}
		for _, secret := range []string{joinToken, "alice", "s3cr3t"} {
			if strings.Contains(err.Error(), secret) {
				t.Errorf("%q leaks %q", err, secret)
			}
		}
		if h.asked.Load() != 0 {
			t.Errorf("%s: reached the hub anyway", name)
		}
	}
}

// A hub that takes the request and then says nothing does not outlast the
// context.
func TestJoinEndsWithItsContext(t *testing.T) {
	l := listenSilent(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	_, err := Target{Origin: &url.URL{Scheme: "http", Host: l}, Token: joinToken}.Join(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("got %v", err)
	}
}

func listenSilent(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		if conn, err := l.Accept(); err == nil {
			_, _ = io.Copy(io.Discard, conn)
			conn.Close()
		}
	}()
	return l.Addr().String()
}
