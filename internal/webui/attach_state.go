package webui

import (
	"cmp"
	"errors"
	"log"
	"net"
	"os"
	"sync"
	"time"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/core"
)

const (
	// AttachStateEnv names the file a gateway keeps its [AttachState] in. Set by
	// the installer, whose container has nothing else that can be written.
	AttachStateEnv  = "CXZ_ATTACH_STATE"
	AttachStateDir  = "/run/cxz-web"
	AttachStatePath = AttachStateDir + "/attach.json"
)

// AttachState is how it stands between a gateway and the hub it dials.
type AttachState struct {
	Hub string `json:"hub,omitempty"`
	// State is "attached" or "retrying"; [installer.WebStatus] has its own words
	// for a gateway that has nothing to say.
	State string `json:"state"`
	// Since is when it came to be so, not when it was last tried.
	Since     *time.Time `json:"since,omitempty"`
	LastError string     `json:"last_error,omitempty"`
}

// attachment is the listener a hub is served on, telling the log and the state
// file when there is a connection on it and when there is none.
type attachment struct {
	net.Listener
	path string
	// removed is told each time the hub says it does not know this gateway,
	// until it reports that it did what follows from that.
	removed  func() bool
	released bool // only the listener's own goroutine reads and writes it

	mu    sync.Mutex
	state AttachState
	stuck bool
}

func newAttachment(hub, path string) *attachment {
	a := &attachment{path: path, state: AttachState{Hub: hub}}
	a.become("retrying", "")
	return a
}

func (a *attachment) become(state, lastError string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.state.State != state {
		now := time.Now().UTC().Truncate(time.Second)
		a.state.State, a.state.Since = state, &now
	}
	a.state.LastError = lastError
	if a.path == "" {
		return
	}
	err := core.WriteJSON(a.path, a.state)
	if err != nil && !a.stuck {
		log.Printf("cxz web: attach state: %v", err)
	}
	a.stuck = err != nil
}

func (a *attachment) failed(err error) {
	log.Printf("cxz web: attach to %s: %v", a.state.Hub, err)
	a.become("retrying", err.Error())
	if errors.Is(err, attach.ErrUnknownCredential) && a.removed != nil && !a.released {
		a.released = a.removed()
	}
}

func (a *attachment) Accept() (net.Conn, error) {
	conn, err := a.Listener.Accept()
	if err != nil {
		return nil, err
	}
	log.Printf("cxz web: attached to %s", a.state.Hub)
	a.become("attached", "")
	a.released = false
	return &attachedConn{Conn: conn, to: a}, nil
}

type attachedConn struct {
	net.Conn
	to   *attachment
	once sync.Once

	mu    sync.Mutex
	cause error
}

func (c *attachedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if err != nil && !os.IsTimeout(err) {
		c.mu.Lock()
		c.cause = cmp.Or(c.cause, err)
		c.mu.Unlock()
	}
	return n, err
}

// Close says the hub is gone before the connection is given back, since that is
// what lets the listener dial, and attach, again.
func (c *attachedConn) Close() error {
	c.once.Do(func() {
		c.mu.Lock()
		reason := "closed by this gateway"
		if c.cause != nil {
			reason = c.cause.Error()
		}
		c.mu.Unlock()
		log.Printf("cxz web: detached from %s: %s", c.to.state.Hub, reason)
		c.to.become("retrying", "connection lost: "+reason)
	})
	return c.Conn.Close()
}
