package attach

import (
	"io"
	"net"
	"sync"
	"time"
)

// streamConn is one HTTP/2 stream seen as a net.Conn, the way the repo's
// pipeConn is a process's stdio seen as one. It exists because an HTTP/1.1
// server and a hijacking websocket library take a net.Conn and nothing else.
type streamConn struct {
	r     io.Reader
	w     io.Writer
	flush func() error
	stop  func() error

	mu     sync.Mutex
	closed bool
	done   chan struct{}
}

func newStreamConn(r io.Reader, w io.Writer, flush, stop func() error) *streamConn {
	return &streamConn{r: r, w: w, flush: flush, stop: stop, done: make(chan struct{})}
}

func (c *streamConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// Write is refused once closed: on the gateway side the writer is a handler's
// ResponseWriter, which must not be touched after the handler returns.
func (c *streamConn) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, net.ErrClosed
	}
	n, err := c.w.Write(p)
	if err == nil && c.flush != nil {
		err = c.flush()
	}
	return n, err
}

func (c *streamConn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	close(c.done)
	c.mu.Unlock()
	if c.stop != nil {
		return c.stop()
	}
	return nil
}

func (c *streamConn) LocalAddr() net.Addr  { return addr{} }
func (c *streamConn) RemoteAddr() net.Addr { return addr{} }

// Deadlines belong to the stream and the connection under it, which have
// their own; the servers that set them here only bound idle reads.
func (c *streamConn) SetDeadline(time.Time) error      { return nil }
func (c *streamConn) SetReadDeadline(time.Time) error  { return nil }
func (c *streamConn) SetWriteDeadline(time.Time) error { return nil }

type addr struct{}

func (addr) Network() string { return "attach" }
func (addr) String() string  { return "attach" }

// oneConn is a listener that yields one connection and then waits for it to
// close, which is what makes http.Server.Serve return when it is done.
type oneConn struct {
	conn *streamConn
	once sync.Once
}

func (l *oneConn) Accept() (net.Conn, error) {
	var c net.Conn
	l.once.Do(func() { c = l.conn })
	if c != nil {
		return c, nil
	}
	<-l.conn.done
	return nil, net.ErrClosed
}

func (l *oneConn) Close() error   { return nil }
func (l *oneConn) Addr() net.Addr { return addr{} }
