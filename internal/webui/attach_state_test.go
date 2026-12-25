package webui

import (
	"bytes"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/attach"
)

type logCapture struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (c *logCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.Write(p)
}

func (c *logCapture) String() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.b.String()
}

func captureLog(t *testing.T) *logCapture {
	t.Helper()
	c, old := &logCapture{}, log.Writer()
	log.SetOutput(c)
	t.Cleanup(func() { log.SetOutput(old) })
	return c
}

func listenAt(t *testing.T, address string) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", address)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestAttachStateFollowsTheConnection(t *testing.T) {
	logged := captureLog(t)
	path := filepath.Join(t.TempDir(), "attach.json")
	l := listenLoopback(t)
	hub := "http://" + l.Addr().String()
	l.Close() // nothing answers there yet

	origin, err := url.Parse(hub)
	if err != nil {
		t.Fatal(err)
	}
	a := newAttachment(hub, path)
	listener := attach.Listen(attach.Target{Origin: origin, Token: attachToken}, a.failed)
	a.Listener = listener
	served := attach.Server(http.NotFoundHandler())
	go func() { _ = served.Serve(a) }()
	defer served.Close()
	defer listener.Close()

	wait := func(state string, more func(AttachState) bool) AttachState {
		t.Helper()
		var s AttachState
		for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			b, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			s = AttachState{}
			if err := json.Unmarshal(b, &s); err != nil {
				t.Fatal(err)
			}
			if s.State == state && s.Hub == hub && s.Since != nil && more(s) {
				return s
			}
		}
		t.Fatalf("never %s: %+v", state, s)
		return s
	}
	wait("retrying", func(s AttachState) bool { return strings.Contains(s.LastError, "refused") })

	l = listenAt(t, l.Addr().String())
	slot := &attach.Slot{}
	defer slot.Close()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if conn, err := attach.Accept(w, r); err == nil {
			_ = slot.Attach(conn)
		}
	})}
	go func() { _ = server.Serve(l) }()
	defer server.Close()
	wait("attached", func(s AttachState) bool { return s.LastError == "" })

	server.Close() // so that it cannot simply come back
	slot.Close()
	wait("retrying", func(s AttachState) bool { return s.LastError != "" })
	for _, want := range []string{"attach to " + hub + ": ", "attached to " + hub, "detached from " + hub + ": "} {
		if !strings.Contains(logged.String(), "cxz web: "+want) {
			t.Errorf("not logged: %q in\n%s", want, logged)
		}
	}
}
