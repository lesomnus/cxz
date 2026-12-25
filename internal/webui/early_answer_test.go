package webui

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/lesomnus/cxz/internal/configeditor"
	"github.com/lesomnus/cxz/internal/testwait"
	"github.com/lesomnus/cxz/internal/transport"
)

// early is more than a server holds back before it sends the head of an answer.
var early = strings.Repeat("early ", 4<<10)

// earlyAnswerer is a server that starts its answer once it has a request's head
// and ends it once it has the body.
func earlyAnswerer(t *testing.T, l net.Listener) (started <-chan struct{}) {
	t.Helper()
	answered := make(chan struct{}, 1)
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				r, err := http.ReadRequest(bufio.NewReader(conn))
				if err != nil {
					return
				}
				_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: "+strconv.Itoa(len(early+"late"))+"\r\n\r\n"+early)
				answered <- struct{}{}
				if _, err = io.Copy(io.Discard, r.Body); err == nil {
					_, _ = io.WriteString(conn, "late")
				}
			}()
		}
	}()
	return answered
}

// answersWhileSent sends a request over HTTP/1.1 slowly enough for the answer
// to start while it is still being sent, and wants the whole answer.
func answersWhileSent(t *testing.T, origin, path, session string, started <-chan struct{}) {
	t.Helper()
	host := strings.TrimPrefix(origin, "http://")
	conn, err := net.Dial("tcp", host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	stuck := testwait.Context(t)
	if at, ok := stuck.Deadline(); ok {
		_ = conn.SetDeadline(at)
	}
	_, _ = io.WriteString(conn, "POST "+path+" HTTP/1.1\r\nHost: "+host+"\r\nOrigin: "+origin+"\r\nCookie: "+cookieName+"="+session+"\r\nContent-Type: application/json\r\nContent-Length: 3\r\n\r\n{")
	select {
	case <-started:
	case <-stuck.Done():
		t.Fatal("the request was never sent on")
	}
	// Each for the gateway to get to what it does with what came before. Too
	// short hides the failure and does not make one.
	for _, rest := range []string{" ", "}"} {
		time.Sleep(100 * time.Millisecond)
		if _, err = io.WriteString(conn, rest); err != nil {
			t.Fatal(err)
		}
	}
	res, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if body, err := io.ReadAll(res.Body); err != nil || string(body) != early+"late" {
		t.Fatalf("the answer was cut short: %d, %d of %d bytes, %v", res.StatusCode, len(body), len(early+"late"), err)
	}
}

// The Manager's Connect listener is reached from the gateway's HTTP/1.1 one the
// way a remote is, and loses answers the same way. See cxz#454.
func TestTheManagersAnswerIsNotCutShort(t *testing.T) {
	root, err := os.MkdirTemp("", "cxz-early-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	path := transport.ConnectSocket(root)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	started := earlyAnswerer(t, l)
	h, stop := ManagerProxy(root)
	defer stop()
	server := httptest.NewServer(h)
	defer server.Close()
	answersWhileSent(t, server.URL, "/cxz.SessionService/List", "", started)
}

// The same of the installation's configuration editor, which is another server
// where the gateway is in a container.
func TestTheConfigurationEditorsAnswerIsNotCutShort(t *testing.T) {
	upstream := listenLoopback(t)
	started := earlyAnswerer(t, upstream)
	l := listenLoopback(t)
	origin, token := "http://"+l.Addr().String(), "early-0123456789abcdef0123456789ab"
	h, stop, err := Handler(Config{
		Listen: l.Addr().String(), Origin: origin, Token: token,
		ConfigurationEditor: httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: upstream.Addr().String()}),
	}, nil, fstest.MapFS{"index.html": {Data: []byte("shell")}}, http.NotFoundHandler())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	server := &http.Server{Handler: h}
	go func() { _ = server.Serve(l) }()
	defer server.Close()
	answersWhileSent(t, origin, configeditor.Prefix, signInAt(t, origin, token), started)
}
