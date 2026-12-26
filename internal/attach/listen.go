package attach

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Target is the hub a gateway attaches to.
type Target struct {
	// Origin is the hub's browser origin, https://host[:port].
	Origin *url.URL
	// Token is this gateway's attach credential, issued by the hub. It says
	// which connection this gateway is there.
	Token string
	// TLS verifies the hub. Nil uses the system roots.
	TLS *tls.Config
	// Proxy returns the forward proxy to reach the hub through, or nil to dial
	// it directly. It is given Origin. Nil uses the environment: HTTPS_PROXY,
	// HTTP_PROXY and NO_PROXY, as net/http reads them.
	Proxy func(*url.URL) (*url.URL, error)
	// ProxyTLS verifies a proxy whose own scheme is https. It is apart from
	// TLS, which may trust nothing but the hub's private CA. Nil uses the
	// system roots.
	ProxyTLS *tls.Config
}

// Dial opens one attachment: a connection to the hub, upgraded, on which this
// side is now the HTTP/2 server.
func (t Target) Dial(ctx context.Context) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	conn, err := t.open(ctx)
	if err != nil {
		return nil, err
	}
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	req := &http.Request{
		Method: http.MethodGet,
		URL:    &url.URL{Path: Path},
		Host:   t.Origin.Host,
		Header: http.Header{
			"Connection":    {"Upgrade"},
			"Upgrade":       {protocol},
			"Authorization": {"Bearer " + t.Token},
		},
	}
	if err = req.Write(conn); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, req)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if res.StatusCode != http.StatusSwitchingProtocols {
		body, _ := io.ReadAll(io.LimitReader(res.Body, 512))
		res.Body.Close()
		conn.Close()
		said := strings.TrimSpace(string(body))
		err = fmt.Errorf("hub refused attach: %s: %s", res.Status, said)
		if res.StatusCode == http.StatusUnauthorized && said == UnknownCredential {
			err = refusal{err}
		}
		return nil, err
	}
	_ = conn.SetDeadline(time.Time{})
	return hidden(conn, br), nil
}

// refusal reads as the answer it is, and is [ErrUnknownCredential].
type refusal struct{ error }

func (refusal) Is(target error) bool { return target == ErrUnknownCredential }

// open connects to the hub, ready for an HTTP/1.1 request to its origin.
func (t Target) open(ctx context.Context) (net.Conn, error) {
	conn, err := t.reach(ctx, t.address())
	if err != nil {
		return nil, err
	}
	if t.Origin.Scheme == "https" {
		cfg := &tls.Config{}
		if t.TLS != nil {
			cfg = t.TLS.Clone()
		}
		cfg.ServerName = t.Origin.Hostname()
		// An Upgrade is an HTTP/1.1 exchange. Offering h2 would let the hub
		// choose it, and an HTTP/2 connection cannot be handed over.
		cfg.NextProtos = []string{"http/1.1"}
		tc := tls.Client(conn, cfg)
		if err = tc.HandshakeContext(ctx); err != nil {
			conn.Close()
			if unknown := (x509.UnknownAuthorityError{}); errors.As(err, &unknown) {
				err = fmt.Errorf("%w: %w", ErrHubUntrusted, err)
			}
			return nil, err
		}
		conn = tc
	}
	return conn, nil
}

// hidden returns conn with any bytes already buffered from it put back in
// front, and with its concrete type hidden. The type matters: http.Server
// treats a *tls.Conn as TLS it must negotiate a protocol on, and this one was
// negotiated as HTTP/1.1 for the Upgrade. Above it, the protocol is HTTP/2 by
// prior knowledge.
func hidden(conn net.Conn, br *bufio.Reader) net.Conn {
	if br != nil && br.Buffered() > 0 {
		return &buffered{Conn: conn, r: br}
	}
	return struct{ net.Conn }{conn}
}

type buffered struct {
	net.Conn
	r *bufio.Reader
}

func (b *buffered) Read(p []byte) (int, error) { return b.r.Read(p) }

// Listener is a net.Listener whose Accept dials out. It holds one attachment
// at a time: Accept returns when the hub has taken a connection, and the next
// Accept waits until that one closes, then dials again.
type Listener struct {
	dial func(context.Context) (net.Conn, error)
	log  func(error)

	ctx    context.Context
	cancel context.CancelFunc
	free   chan struct{}
}

// Listen attaches to the hub for as long as the listener is open. log hears
// each failed dial; the listener keeps retrying with backoff regardless.
func Listen(t Target, log func(error)) *Listener {
	return listen(t.Dial, log)
}

func listen(dial func(context.Context) (net.Conn, error), log func(error)) *Listener {
	ctx, cancel := context.WithCancel(context.Background())
	l := &Listener{dial: dial, log: log, ctx: ctx, cancel: cancel, free: make(chan struct{}, 1)}
	l.free <- struct{}{}
	return l
}

func (l *Listener) Accept() (net.Conn, error) {
	select {
	case <-l.free:
	case <-l.ctx.Done():
		return nil, net.ErrClosed
	}
	wait := time.Second
	for {
		conn, err := l.dial(l.ctx)
		if err == nil {
			c := &held{Conn: conn}
			c.release = func() { l.free <- struct{}{} }
			return c, nil
		}
		if l.ctx.Err() != nil {
			return nil, net.ErrClosed
		}
		if l.log != nil {
			l.log(err)
		}
		// Jittered so a hub coming back is not met by every gateway at once.
		t := time.NewTimer(wait/2 + rand.N(wait/2))
		select {
		case <-t.C:
		case <-l.ctx.Done():
			t.Stop()
			return nil, net.ErrClosed
		}
		wait = min(wait*2, time.Minute)
	}
}

func (l *Listener) Close() error {
	l.cancel()
	return nil
}

func (l *Listener) Addr() net.Addr { return addr{} }

type held struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *held) Close() error {
	err := c.Conn.Close()
	c.once.Do(c.release)
	return err
}

// Server serves h on attachments: HTTP/2 by prior knowledge, with pings, and
// with HTTP/1.1 exchanges carried in CONNECT streams served as HTTP/1.1.
func Server(h http.Handler) *http.Server {
	s := &http.Server{
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    32 << 10,
		Protocols:         http2Only(),
		HTTP2:             http2Config(),
	}
	s.Handler = tunnels(h)
	return s
}

// tunnels serves an HTTP/1.1 exchange the hub sent inside a CONNECT stream,
// with the same handler, so an upgrade reaches it the way it would from a
// browser.
func tunnels(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != tunnelAuthority {
			h.ServeHTTP(w, r)
			return
		}
		rc := http.NewResponseController(w)
		w.WriteHeader(http.StatusOK)
		if err := rc.Flush(); err != nil {
			return
		}
		conn := newStreamConn(r.Body, w, rc.Flush, r.Body.Close)
		// A deadline that has passed resets the stream.
		conn.abort = func() error { return rc.SetWriteDeadline(time.Unix(1, 0)) }
		inner := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, MaxHeaderBytes: 32 << 10,
			BaseContext: func(net.Listener) context.Context { return r.Context() }}
		_ = inner.Serve(&oneConn{conn: conn})
		conn.settle()
	})
}
