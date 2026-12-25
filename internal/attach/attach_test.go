package attach

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const token = "0123456789abcdef0123456789abcdef"

// rig is a hub and a gateway that can only reach it outward: the gateway has
// no listener of its own, and the hub reaches it solely through the Slot.
type rig struct {
	hub     *httptest.Server
	slot    *Slot
	proxy   *httputil.ReverseProxy
	served  *http.Server
	listen  *Listener
	attachs atomic.Int32
}

func gatewayHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/hello", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "hello %s %s %s", r.Proto, r.Method, r.URL.Path)
	})
	mux.HandleFunc("/echo", func(w http.ResponseWriter, r *http.Request) {
		// Read whole before answering. The hub's own listener is HTTP/1.1,
		// which stops reading a request once its response has begun, so an
		// answer started early would cut the body short on a slow machine.
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_, _ = w.Write(body)
	})
	mux.HandleFunc("/stream", func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		for i := range 3 {
			fmt.Fprintf(w, "tick %d\n", i)
			_ = rc.Flush()
			time.Sleep(10 * time.Millisecond)
		}
	})
	mux.HandleFunc("/ws-greeting", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		_ = c.Write(r.Context(), websocket.MessageText, []byte("welcome"))
		_, _, _ = c.Read(r.Context())
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.CloseNow()
		for {
			kind, data, err := c.Read(r.Context())
			if err != nil {
				return
			}
			if err = c.Write(r.Context(), kind, append([]byte("echo "), data...)); err != nil {
				return
			}
		}
	})
	return mux
}

func newRig(t *testing.T, tlsHub bool, options ...func(*Target)) *rig {
	t.Helper()
	r := &rig{slot: &Slot{}}
	hub := http.NewServeMux()
	hub.HandleFunc(Path, func(w http.ResponseWriter, req *http.Request) {
		if !Equal(Bearer(req), token) {
			http.Error(w, "unknown attach credential", http.StatusUnauthorized)
			return
		}
		conn, err := Accept(w, req)
		if err != nil {
			return
		}
		if err = r.slot.Attach(conn); err == nil {
			r.attachs.Add(1)
		}
	})
	target := &url.URL{Scheme: "http", Host: "gateway"}
	r.proxy = &httputil.ReverseProxy{
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL.Scheme = target.Scheme
			p.Out.URL.Host = target.Host
			p.Out.Host = target.Host
		},
		Transport:     r.slot,
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, ErrNotAttached) {
				http.Error(w, "not attached", http.StatusServiceUnavailable)
				return
			}
			http.Error(w, err.Error(), http.StatusBadGateway)
		},
	}
	hub.Handle("/", r.proxy)
	if tlsHub {
		r.hub = httptest.NewUnstartedServer(hub)
		r.hub.EnableHTTP2 = true
		r.hub.StartTLS()
	} else {
		r.hub = httptest.NewServer(hub)
	}
	t.Cleanup(r.hub.Close)

	origin, _ := url.Parse(r.hub.URL)
	tgt := Target{Origin: origin, Token: token}
	if tlsHub {
		pool := x509.NewCertPool()
		pool.AddCert(r.hub.Certificate())
		tgt.TLS = &tls.Config{RootCAs: pool}
	}
	for _, option := range options {
		option(&tgt)
	}
	r.listen = Listen(tgt, func(err error) { t.Logf("dial: %v", err) })
	r.served = Server(gatewayHandler())
	go func() { _ = r.served.Serve(r.listen) }()
	t.Cleanup(func() {
		r.listen.Close()
		r.served.Close()
		r.slot.Close()
	})
	r.waitAttached(t, 1)
	return r
}

func (r *rig) waitAttached(t *testing.T, n int32) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !(r.slot.Attached() && r.attachs.Load() >= n) {
		if time.Now().After(deadline) {
			t.Fatalf("gateway did not attach (%d attachments)", r.attachs.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (r *rig) get(t *testing.T, path string) (int, string) {
	t.Helper()
	res, err := r.hub.Client().Get(r.hub.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(body)
}

func TestRequestsFlowAgainstTheDial(t *testing.T) {
	for _, tlsHub := range []bool{false, true} {
		t.Run(fmt.Sprintf("tls=%v", tlsHub), func(t *testing.T) {
			r := newRig(t, tlsHub)
			if code, body := r.get(t, "/hello"); code != 200 || body != "hello HTTP/2.0 GET /hello" {
				t.Fatalf("got %d %q", code, body)
			}
			if code, body := r.get(t, "/stream"); code != 200 || body != "tick 0\ntick 1\ntick 2\n" {
				t.Fatalf("stream got %d %q", code, body)
			}
			res, err := r.hub.Client().Post(r.hub.URL+"/echo", "text/plain", strings.NewReader(strings.Repeat("x", 1<<20)))
			if err != nil {
				t.Fatal(err)
			}
			body, err := io.ReadAll(res.Body)
			res.Body.Close()
			if len(body) != 1<<20 {
				t.Fatalf("echo returned %d bytes: %v", len(body), err)
			}
		})
	}
}

// Many concurrent requests share the one connection the gateway opened.
func TestOneConnectionMultiplexes(t *testing.T) {
	r := newRig(t, false)
	errs := make(chan error, 32)
	for range 32 {
		go func() {
			res, err := r.hub.Client().Get(r.hub.URL + "/stream")
			if err == nil {
				_, err = io.Copy(io.Discard, res.Body)
				res.Body.Close()
			}
			errs <- err
		}()
	}
	for range 32 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if n := r.attachs.Load(); n != 1 {
		t.Fatalf("%d attachments for concurrent requests, want 1", n)
	}
}

// A websocket upgrade crosses as HTTP/1.1 inside a CONNECT stream and reaches
// a handler that upgrades by hijacking.
func TestWebsocketCrossesTheAttachment(t *testing.T) {
	for _, tlsHub := range []bool{false, true} {
		t.Run(fmt.Sprintf("tls=%v", tlsHub), func(t *testing.T) {
			r := newRig(t, tlsHub)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			u := strings.Replace(r.hub.URL, "http", "ws", 1) + "/ws"
			c, _, err := websocket.Dial(ctx, u, &websocket.DialOptions{HTTPClient: r.hub.Client()})
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseNow()
			for i := range 3 {
				msg := fmt.Sprintf("m%d", i)
				if err = c.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
					t.Fatal(err)
				}
				_, data, err := c.Read(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if string(data) != "echo "+msg {
					t.Fatalf("got %q", data)
				}
			}
			// Ordinary requests still flow beside an open websocket.
			if code, _ := r.get(t, "/hello"); code != 200 {
				t.Fatalf("hello beside websocket: %d", code)
			}
			c.Close(websocket.StatusNormalClosure, "")
		})
	}
}

// Losing the connection is "not attached", and the gateway comes back by
// itself.
func TestGatewayReattaches(t *testing.T) {
	r := newRig(t, false)
	r.slot.Close()
	r.waitAttached(t, 2)
	if code, body := r.get(t, "/hello"); code != 200 {
		t.Fatalf("after reattach: %d %q", code, body)
	}
}

// Gone is told whichever end it was, and with nothing being asked over it.
func TestTheEndOfAnAttachmentIsTold(t *testing.T) {
	r := newRig(t, false)
	ended := func(name string, gone <-chan struct{}) {
		t.Helper()
		select {
		case <-gone:
		case <-time.After(5 * time.Second):
			t.Fatal("never told:", name)
		}
	}
	ended("nothing attached", (&Slot{}).Gone())
	r.waitAttached(t, 1)
	for n, end := range []struct {
		name string
		by   func()
	}{{"this side", r.slot.Close}, {"the gateway", func() { r.slot.current().Close() }}} {
		gone := r.slot.Gone()
		r.get(t, "/hello")
		select {
		case <-gone:
			t.Fatal("told while attached")
		case <-time.After(20 * time.Millisecond):
		}
		end.by()
		ended(end.name, gone)
		r.waitAttached(t, int32(n)+2)
	}
	gone := r.slot.Gone()
	r.listen.Close()
	r.served.Close()
	ended("the gateway for good", gone)
}

func TestNotAttachedIsSaid(t *testing.T) {
	r := newRig(t, false)
	r.listen.Close()
	r.slot.Close()
	if code, body := r.get(t, "/hello"); code != http.StatusServiceUnavailable || !strings.Contains(body, "not attached") {
		t.Fatalf("got %d %q", code, body)
	}
}

func TestWrongCredentialIsRefused(t *testing.T) {
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if !Equal(Bearer(req), token) {
			http.Error(w, "unknown attach credential", http.StatusUnauthorized)
			return
		}
		_, _ = Accept(w, req)
	}))
	defer hub.Close()
	origin, _ := url.Parse(hub.URL)
	_, err := Target{Origin: origin, Token: "wrong"}.Dial(context.Background())
	if err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("got %v", err)
	}
}

// The gateway's dial keeps being retried while the hub is away.
func TestListenerRetries(t *testing.T) {
	var calls atomic.Int32
	l := listen(func(context.Context) (net.Conn, error) {
		if calls.Add(1) < 3 {
			return nil, errors.New("hub away")
		}
		a, b := net.Pipe()
		go func() { _, _ = io.Copy(io.Discard, b) }()
		return a, nil
	}, nil)
	defer l.Close()
	start := time.Now()
	c, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("%d dials", calls.Load())
	}
	t.Logf("attached after %v", time.Since(start))
	done := make(chan struct{})
	go func() {
		_, _ = l.Accept()
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("second Accept did not wait for the first attachment to close")
	case <-time.After(50 * time.Millisecond):
	}
	c.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Accept did not redial after close")
	}
}

// Taking a connection over from net/http interrupts the read it keeps on it.
// Were that read to end only with the next byte, a gateway that speaks first,
// as a terminal does, and a browser waiting for it would wait for each other.
func TestTheGatewayCanSpeakFirstOnAWebSocket(t *testing.T) {
	r := newRig(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(r.hub.URL, "http")+"/ws-greeting", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if _, data, err := c.Read(ctx); err != nil || string(data) != "welcome" {
		t.Fatalf("got %q, %v", data, err)
	}
}

// A browser that stops reading its WebSocket fills the stream under it, and the
// gateway's write waits. Closing the WebSocket does not, and lets the handler
// the stream belongs to return.
func TestAGatewayClosesAWebSocketNobodyReads(t *testing.T) {
	gateway, hub := net.Pipe()
	stalled, closed, returned := make(chan struct{}), make(chan struct{}), make(chan struct{})
	served := Server(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		var written atomic.Int64
		failed := make(chan struct{})
		go func() {
			defer close(failed)
			for c.Write(context.Background(), websocket.MessageBinary, make([]byte, 64<<10)) == nil {
				written.Add(1)
			}
		}()
		// It has stalled once a while goes by without a message getting through.
		for last := int64(-1); last != written.Load(); time.Sleep(200 * time.Millisecond) {
			last = written.Load()
		}
		close(stalled)
		c.CloseNow()
		<-failed
		close(closed)
	}))
	inner := served.Handler
	served.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(returned)
		inner.ServeHTTP(w, r)
	})
	listener := listen(func(ctx context.Context) (net.Conn, error) {
		if gateway == nil {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		c := gateway
		gateway = nil
		return c, nil
	}, nil)
	defer listener.Close()
	defer served.Close()
	go func() { _ = served.Serve(listener) }()
	slot := &Slot{}
	defer slot.Close()
	if err := slot.Attach(hub); err != nil {
		t.Fatal(err)
	}

	r, _ := http.NewRequest(http.MethodGet, "http://gateway/ws", nil)
	for k, v := range map[string]string{"Connection": "Upgrade", "Upgrade": "websocket", "Sec-WebSocket-Version": "13", "Sec-WebSocket-Key": "dGhlIHNhbXBsZSBub25jZQ=="} {
		r.Header.Set(k, v)
	}
	res, err := slot.RoundTrip(r)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusSwitchingProtocols {
		t.Fatal(res.Status)
	}
	for _, step := range []struct {
		name string
		done chan struct{}
	}{{"stall", stalled}, {"close", closed}, {"return", returned}} {
		select {
		case <-step.done:
		case <-time.After(10 * time.Second):
			t.Fatalf("the handler did not %s", step.name)
		}
	}
	// Only that stream ended.
	if !slot.Attached() {
		t.Fatal("the attachment was lost with it")
	}
}
