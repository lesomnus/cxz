package attach

import (
	"bufio"
	"context"
	"crypto/subtle"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Accept takes an attaching gateway's connection off a hub request: it
// answers the Upgrade and returns the connection, on which the hub is now the
// HTTP/2 client. The caller has already decided the request may attach.
func Accept(w http.ResponseWriter, r *http.Request) (net.Conn, error) {
	if r.Method != http.MethodGet || !strings.EqualFold(r.Header.Get("Upgrade"), protocol) || !headerHas(r.Header, "Connection", "upgrade") {
		http.Error(w, "attach requires Upgrade: "+protocol, http.StatusBadRequest)
		return nil, fmt.Errorf("not an attach upgrade")
	}
	conn, brw, err := http.NewResponseController(w).Hijack()
	if err != nil {
		// Only an HTTP/1.1 connection can be taken over.
		http.Error(w, "attach requires HTTP/1.1", http.StatusHTTPVersionNotSupported)
		return nil, err
	}
	// The server's own deadlines would otherwise still apply to a connection
	// it no longer manages.
	_ = conn.SetDeadline(time.Time{})
	if _, err = brw.WriteString("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: " + protocol + "\r\n\r\n"); err == nil {
		err = brw.Flush()
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return hidden(conn, brw.Reader), nil
}

// Bearer is the attach credential a request presents.
func Bearer(r *http.Request) string {
	v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return strings.TrimSpace(v)
}

// Equal compares credentials without saying where they differ.
func Equal(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func headerHas(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

// Slot is where a hub keeps one connection's attachment. It is an
// http.RoundTripper: a reverse proxy uses it as its Transport and does not
// otherwise know the connection was opened from the other end.
type Slot struct {
	mu sync.Mutex
	cc *http.ClientConn
	// gone is closed when cc is no longer the attachment.
	gone chan struct{}
}

// Attach makes conn this slot's attachment. A gateway that dials again has
// lost the previous connection, whether or not this side has noticed yet, so
// the new one replaces it.
func (s *Slot) Attach(conn net.Conn) error {
	handed := make(chan net.Conn, 1)
	handed <- conn
	t := &http.Transport{
		// The connection exists already; it can be handed over once. A second
		// dial is a reconnect, and only the gateway can make one.
		DialContext: func(context.Context, string, string) (net.Conn, error) {
			select {
			case c := <-handed:
				return c, nil
			default:
				return nil, ErrNotAttached
			}
		},
		Protocols: http2Only(),
		HTTP2:     http2Config(),
	}
	cc, err := t.NewClientConn(context.Background(), "http", "attach:80")
	if err != nil {
		conn.Close()
		return err
	}
	gone := make(chan struct{})
	var once sync.Once
	cc.SetStateHook(func(cc *http.ClientConn) {
		if cc.Err() != nil {
			once.Do(func() { close(gone) })
		}
	})
	s.mu.Lock()
	old := s.cc
	s.cc, s.gone = cc, gone
	s.mu.Unlock()
	if old != nil {
		old.Close()
	}
	return nil
}

// Gone is closed once the attachment there is now has ended, whichever side
// ended it and also when another took its place. With none it is closed
// already.
func (s *Slot) Gone() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.gone == nil {
		gone := make(chan struct{})
		close(gone)
		return gone
	}
	return s.gone
}

// Attached reports a live attachment.
func (s *Slot) Attached() bool { return s.current() != nil }

func (s *Slot) current() *http.ClientConn {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cc != nil && s.cc.Err() != nil {
		s.cc = nil
	}
	return s.cc
}

// Close drops the attachment. The gateway will dial again.
func (s *Slot) Close() {
	s.mu.Lock()
	cc := s.cc
	s.cc = nil
	s.mu.Unlock()
	if cc != nil {
		cc.Close()
	}
}

func (s *Slot) RoundTrip(req *http.Request) (*http.Response, error) {
	cc := s.current()
	if cc == nil {
		if req.Body != nil {
			req.Body.Close()
		}
		return nil, ErrNotAttached
	}
	var res *http.Response
	var err error
	if headerHas(req.Header, "Connection", "upgrade") {
		res, err = upgrade(cc, req)
	} else {
		res, err = cc.RoundTrip(req)
	}
	if err != nil && cc.Err() != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotAttached, err)
	}
	return res, err
}

// upgrade sends an HTTP/1.1 upgrade inside a CONNECT stream and returns the
// answer the way http.Transport would: a 101 whose Body is the connection,
// which is what httputil.ReverseProxy copies a websocket over.
func upgrade(cc *http.ClientConn, req *http.Request) (*http.Response, error) {
	pr, pw := io.Pipe()
	connect := (&http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Host: tunnelAuthority},
		Host:   tunnelAuthority,
		Header: http.Header{},
		Body:   pr,
	}).WithContext(req.Context())
	res, err := cc.RoundTrip(connect)
	if err != nil {
		pw.Close()
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		res.Body.Close()
		pw.Close()
		return nil, fmt.Errorf("attach tunnel refused: %s", res.Status)
	}
	stream := newStreamConn(res.Body, pw, nil, func() error {
		pw.Close()
		return res.Body.Close()
	})
	if err = req.Write(stream); err != nil {
		stream.Close()
		return nil, err
	}
	br := bufio.NewReader(stream)
	answer, err := http.ReadResponse(br, req)
	if err != nil {
		stream.Close()
		return nil, err
	}
	if answer.StatusCode == http.StatusSwitchingProtocols {
		answer.Body = &upgraded{Reader: br, Writer: stream, Closer: stream}
		return answer, nil
	}
	answer.Body = &closing{ReadCloser: answer.Body, stream: stream}
	return answer, nil
}

type upgraded struct {
	io.Reader
	io.Writer
	io.Closer
}

type closing struct {
	io.ReadCloser
	stream *streamConn
}

func (c *closing) Close() error {
	err := c.ReadCloser.Close()
	c.stream.Close()
	return err
}
