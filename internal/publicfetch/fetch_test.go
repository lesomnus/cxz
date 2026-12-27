package publicfetch

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestWhatIsPublic(t *testing.T) {
	for _, a := range []string{"8.8.8.8", "140.82.112.3", "172.32.0.1", "100.128.0.1", "2606:50c0:8000::153", "::ffff:8.8.8.8", "64:ff9b::808:808"} {
		if !Public(netip.MustParseAddr(a)) {
			t.Error(a, "is public")
		}
	}
	for _, a := range []string{"127.0.0.1", "127.8.8.8", "0.0.0.0", "10.1.2.3", "172.16.0.1", "172.31.255.255", "192.168.1.1", "169.254.169.254", "100.64.0.1", "100.100.100.200",
		"192.0.0.192", "198.18.0.1", "224.0.0.1", "240.0.0.1", "255.255.255.255", "203.0.113.1",
		"::1", "::", "::127.0.0.1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "fe80::1", "fe80::1%eth0", "fd00:ec2::254", "fc00::1", "ff02::1", "64:ff9b::7f00:1", "64:ff9b::a9fe:a9fe", "64:ff9b:1::1", "2002:7f00:1::", "2001::1", "2001:db8::1"} {
		if Public(netip.MustParseAddr(a)) {
			t.Error(a, "is not public")
		}
	}
	if Public(netip.Addr{}) {
		t.Error("no address is public")
	}
}

// served is a server at a name that has a public address, as far as the fetcher
// can tell: only the last step, to a socket, is another.
func served(t *testing.T, h http.HandlerFunc) (*httptest.Server, Fetcher) {
	t.Helper()
	s := httptest.NewTLSServer(h)
	t.Cleanup(s.Close)
	pool := x509.NewCertPool()
	pool.AddCert(s.Certificate())
	names := map[string]string{"example.com": "93.184.216.34", "other.example.com": "93.184.216.35", "inside.example.com": "10.0.0.5", "both.example.com": "93.184.216.34 127.0.0.1", "none.example.com": ""}
	return s, Fetcher{
		TLS: &tls.Config{RootCAs: pool},
		Resolve: func(_ context.Context, host string) ([]netip.Addr, error) {
			var out []netip.Addr
			for _, a := range strings.Fields(names[host]) {
				out = append(out, netip.MustParseAddr(a))
			}
			return out, nil
		},
		Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
			if at := netip.MustParseAddrPort(address); !Public(at.Addr()) {
				t.Error("dialed", address)
			}
			return (&net.Dialer{}).DialContext(ctx, network, s.Listener.Addr().String())
		},
	}
}

func TestAFileIsFetched(t *testing.T) {
	_, f := served(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "https://other.example.com/file?x=1", http.StatusFound)
			return
		}
		for _, h := range []string{"Authorization", "Cookie", "Referer", "Accept-Encoding", "X-Forwarded-For"} {
			if v := r.Header.Get(h); v != "" {
				t.Errorf("sent %s: %s", h, v)
			}
		}
		w.Header().Set("Set-Cookie", "a=b")
		w.Write([]byte("body"))
	})
	for _, u := range []string{"https://example.com/file", "https://example.com/away?token=secret"} {
		if b, err := f.Get(t.Context(), u, 4); err != nil || string(b) != "body" {
			t.Fatal(string(b), err)
		}
	}
	if s := Shown("https://u:p@example.com/a%20b?token=secret#x"); s != "https://example.com/a%20b" {
		t.Fatal(s)
	}
}

func TestWhatIsNotFetched(t *testing.T) {
	var asked atomic.Bool
	_, f := served(t, func(w http.ResponseWriter, r *http.Request) {
		asked.Store(true)
		to := map[string]string{"/http": "http://example.com/", "/file": "file:///etc/passwd", "/loopback": "https://127.0.0.1/", "/inside": "https://inside.example.com/", "/metadata": "https://169.254.169.254/latest", "/user": "https://u:p@example.com/ok", "/loop": "https://example.com/loop"}[r.URL.Path]
		switch {
		case to != "":
			http.Redirect(w, r, to, http.StatusFound)
		case r.URL.Path == "/missing":
			http.NotFound(w, r)
		case r.URL.Path == "/chunked":
			w.(http.Flusher).Flush()
			w.Write(make([]byte, 100))
		case r.URL.Path == "/slow":
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			w.Write(make([]byte, 100))
		}
	})
	f.Timeout = 2 * time.Second
	for u, want := range map[string]codes.Code{
		"http://example.com/ok":                              codes.InvalidArgument,
		"file:///etc/passwd":                                 codes.InvalidArgument,
		"example.com/ok":                                     codes.InvalidArgument,
		"https:///ok":                                        codes.InvalidArgument,
		"https://u:p@example.com/ok":                         codes.InvalidArgument,
		"https://127.0.0.1/ok":                               codes.InvalidArgument,
		"https://[::1]/ok":                                   codes.InvalidArgument,
		"https://[::ffff:10.0.0.1]/ok":                       codes.InvalidArgument,
		"https://inside.example.com/ok":                      codes.InvalidArgument,
		"https://both.example.com/ok":                        codes.InvalidArgument,
		"https://none.example.com/ok":                        codes.Unavailable,
		"https://example.com/loopback":                       codes.InvalidArgument,
		"https://example.com/inside":                         codes.InvalidArgument,
		"https://example.com/metadata":                       codes.InvalidArgument,
		"https://example.com/http":                           codes.FailedPrecondition,
		"https://example.com/file":                           codes.FailedPrecondition,
		"https://example.com/user":                           codes.FailedPrecondition,
		"https://example.com/loop":                           codes.FailedPrecondition,
		"https://example.com/missing":                        codes.FailedPrecondition,
		"https://example.com/large":                          codes.FailedPrecondition,
		"https://example.com/chunked":                        codes.FailedPrecondition,
		"https://example.com/slow":                           codes.DeadlineExceeded,
		"https://example.com/" + strings.Repeat("a", maxURL): codes.InvalidArgument,
	} {
		b, err := f.Get(t.Context(), u, 99)
		if status.Code(err) != want {
			t.Errorf("%s: %d bytes, %v", u, len(b), err)
		}
		if err != nil && (strings.Contains(err.Error(), "10.0.0.5") || strings.Contains(err.Error(), "p@")) {
			t.Error("says too much:", err)
		}
	}
	if !asked.Load() {
		t.Fatal("nothing was asked")
	}
	f.TLS = nil
	if _, err := f.Get(t.Context(), "https://example.com/ok", 1000); status.Code(err) != codes.Unavailable || !strings.Contains(err.Error(), "certificate") {
		t.Error(err)
	}
}

// The guard as it is used, with nothing in its place: no socket is opened to
// this machine, by its address or by a name of it.
func TestThisMachineIsNotReached(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if conn, err := l.Accept(); err == nil {
			conn.Close()
			t.Error("reached")
		}
	}()
	defer func() { l.Close(); <-done }()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	for _, host := range []string{"127.0.0.1", "localhost", "0.0.0.0", "[::ffff:127.0.0.1]"} {
		if _, err := (Fetcher{}).Get(t.Context(), "https://"+host+":"+port+"/", 10); status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "public address") {
			t.Error(host, err)
		}
	}
	// A resolver that lies is caught by the socket.
	conn, err := (&net.Dialer{Control: control}).DialContext(t.Context(), "tcp", l.Addr().String())
	if !errors.Is(err, errNotPublic) {
		conn.Close()
		t.Error(err)
	}
}

// Writing the last byte can take us past the caller's deadline. The body may
// already be at EOF when net/http observes cancellation.
type cancelWriter struct{ cancel context.CancelFunc }

func (w cancelWriter) Write(p []byte) (int, error) {
	w.cancel()
	return len(p), nil
}

func TestCancellationAtTheLastWriteIsNotSuccess(t *testing.T) {
	_, f := served(t, func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("file")) })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	n, err := f.Fetch(ctx, "https://example.com/file", cancelWriter{cancel}, 4)
	if n != 0 || status.Code(err) != codes.Canceled {
		t.Fatalf("accepted cancelled download: %d bytes, %v", n, err)
	}
}

func TestInterruptedChunkAtTheLimitIsNotACompleteFile(t *testing.T) {
	_, f := served(t, func(w http.ResponseWriter, r *http.Request) {
		w.(http.Flusher).Flush()
		w.Write([]byte("file"))
		w.(http.Flusher).Flush()
		// Close without a final chunk, after sending exactly the allowed size.
		panic(http.ErrAbortHandler)
	})
	b, err := f.Get(t.Context(), "https://example.com/file", 4)
	if b != nil || status.Code(err) != codes.Unavailable {
		t.Fatalf("accepted truncated response: %d bytes, %v", len(b), err)
	}
}
