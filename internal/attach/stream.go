package attach

import (
	"io"
	"net"
	"os"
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
	// abort makes a Write that is under way return, where stop does not. It
	// may cost what that Write had left to say.
	abort func() error

	writing sync.Mutex // held through each write
	closing sync.Mutex // held while Close decides
	done    chan struct{}

	in inbound
}

// inbound is what a streamConn has read and not yet handed out. The stream is
// read apart from Read, since a read of it cannot be interrupted without ending
// it, and Read has to be: that is what a read deadline is.
type inbound struct {
	mu       sync.Mutex
	changed  sync.Cond // any of the below
	buf      []byte
	rest     []byte // of buf, not handed out yet
	err      error  // comes after rest
	reading  bool   // fill is running, and buf is its
	deadline time.Time
	timer    *time.Timer // wakes Read at deadline
}

func newStreamConn(r io.Reader, w io.Writer, flush, stop func() error) *streamConn {
	c := &streamConn{r: r, w: w, flush: flush, stop: stop, done: make(chan struct{})}
	c.in.changed.L = &c.in.mu
	return c
}

// Read is refused once closed, whatever is left to hand out, and a Read that is
// waiting returns then, as net.Conn asks.
func (c *streamConn) Read(p []byte) (int, error) {
	in := &c.in
	in.mu.Lock()
	defer in.mu.Unlock()
	for {
		switch {
		case c.closed():
			return 0, net.ErrClosed
		case !in.deadline.IsZero() && !time.Now().Before(in.deadline):
			return 0, os.ErrDeadlineExceeded
		case len(p) == 0:
			return 0, nil
		case len(in.rest) > 0:
			n := copy(p, in.rest)
			in.rest = in.rest[n:]
			return n, nil
		case in.err != nil:
			return 0, in.err
		case !in.reading:
			in.reading = true
			go c.fill()
		}
		in.changed.Wait()
	}
}

// fill reads the stream once. It outlives a Read that gave up, and what it
// reads is then the next one's. Closing the stream ends it.
func (c *streamConn) fill() {
	in := &c.in
	if in.buf == nil {
		in.buf = make([]byte, 32<<10)
	}
	n, err := c.r.Read(in.buf)
	in.mu.Lock()
	defer in.mu.Unlock()
	in.rest, in.err, in.reading = in.buf[:n], err, false
	in.changed.Broadcast()
}

// Write is refused once closed: on the gateway side the writer is a handler's
// ResponseWriter, which must not be touched after the handler returns. See
// settle.
func (c *streamConn) Write(p []byte) (int, error) {
	c.writing.Lock()
	defer c.writing.Unlock()
	if c.closed() {
		return 0, net.ErrClosed
	}
	n, err := c.w.Write(p)
	if err == nil && c.flush != nil {
		err = c.flush()
	}
	return n, err
}

func (c *streamConn) closed() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}

// Close does not wait for a Write under way, which ends only when the peer
// reads and may never: it makes that Write fail, as closing a socket does.
func (c *streamConn) Close() error {
	if !c.close() {
		return nil
	}
	if c.stop != nil {
		return c.stop()
	}
	return nil
}

func (c *streamConn) close() bool {
	c.closing.Lock()
	defer c.closing.Unlock()
	if c.closed() {
		return false
	}
	close(c.done)
	// Under the lock a Read checks with, or it could miss this and wait on.
	c.in.mu.Lock()
	c.in.changed.Broadcast()
	c.in.mu.Unlock()
	// A Write that takes the lock from here on sees that it is closed.
	if c.writing.TryLock() {
		c.writing.Unlock()
	} else if c.abort != nil {
		_ = c.abort()
	}
	return true
}

// settle waits, after Close, until neither a Write nor Close touches the writer
// any more.
func (c *streamConn) settle() {
	c.closing.Lock()
	c.closing.Unlock()
	c.writing.Lock()
	c.writing.Unlock()
}

func (c *streamConn) LocalAddr() net.Addr  { return addr{} }
func (c *streamConn) RemoteAddr() net.Addr { return addr{} }

// SetReadDeadline interrupts a Read that is waiting, as net.Conn asks.
// http.Server depends on it to hand a connection over: it keeps a read going
// beside the handler, and a hijack ends that read this way and waits for it.
func (c *streamConn) SetReadDeadline(t time.Time) error {
	in := &c.in
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.timer != nil {
		in.timer.Stop()
		in.timer = nil
	}
	in.deadline = t
	if d := time.Until(t); !t.IsZero() && d > 0 {
		in.timer = time.AfterFunc(d, func() {
			in.mu.Lock()
			defer in.mu.Unlock()
			in.changed.Broadcast()
		})
	}
	in.changed.Broadcast()
	return nil
}

func (c *streamConn) SetDeadline(t time.Time) error { return c.SetReadDeadline(t) }

// SetWriteDeadline does nothing. Nothing here asks for one: a stalled write ends
// when the connection is closed, or the one under the stream dies.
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
