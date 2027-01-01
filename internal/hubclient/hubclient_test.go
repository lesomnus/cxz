//go:build !windows

package hubclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/webui"
	"github.com/lesomnus/cxz/resource"
)

const token = "rt_0123456789"

// signedIn is a login with a token kept for it.
func signedIn(t *testing.T, origin, caFile string) Login {
	t.Helper()
	l := Login{Origin: origin, CAFile: caFile, state: t.TempDir()}
	l.keepToken(t, token)
	return l
}

func (l Login) keepToken(t *testing.T, token string) {
	t.Helper()
	a, err := l.Auth()
	if err != nil {
		t.Fatal(err)
	}
	if err = a.Login().KeepToken(t.Context(), token); err != nil {
		t.Fatal(err)
	}
}

func TestLoginsAreKeptPrivately(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	if all, err := Logins(state); err != nil || len(all) != 0 {
		t.Fatal(all, err)
	}
	for _, l := range []Login{{Origin: "https://b.example"}, {Origin: "https://a.example"}, {Origin: "https://b.example", CAFile: "/ca"}} {
		l.state = state
		if err := l.Keep(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	all, err := Logins(state)
	if err != nil || len(all) != 2 || all[0].Origin != "https://a.example" || all[1].CAFile != "/ca" {
		t.Fatalf("%+v %v", all, err)
	}
	if l, err := Find(state, "B.example:443"); err != nil || !reflect.DeepEqual(l, all[1]) {
		t.Fatal(l, err)
	}
	if _, err := Find(state, "c.example"); !errors.Is(err, ErrNoLogin) {
		t.Fatal(err)
	}

	// What is kept for one hub is nothing to another.
	a := all[0]
	a.keepToken(t, token)
	if !a.Holds() || !a.SignedIn() || all[1].Holds() {
		t.Fatal("the token is not the hub's it was kept for")
	}
	_ = filepath.WalkDir(state, func(path string, e os.DirEntry, _ error) error {
		if info, err := e.Info(); err != nil || info.Mode().Perm()&0077 != 0 {
			t.Error(path, info.Mode())
		}
		if b, _ := os.ReadFile(path); strings.Contains(string(b), token) && filepath.Dir(path) != a.directory() {
			t.Error("the token is in", path)
		}
		return nil
	})
	for _, l := range all {
		if err := l.Forget(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if a.Holds() {
		t.Fatal("the token stayed")
	}
	if _, err = os.Stat(filepath.Join(state, loginsName)); !os.IsNotExist(err) {
		t.Fatal("an empty file of logins stayed", err)
	}
}

func TestParseOrigin(t *testing.T) {
	for raw, want := range map[string]string{
		"https://Hub.Example":        "https://hub.example",
		"https://hub.example:443/":   "https://hub.example",
		"https://hub.example:8443":   "https://hub.example:8443",
		"http://127.0.0.1:80":        "http://127.0.0.1",
		"http://hub.example":         "",
		"hub.example":                "",
		"https://hub.example/x":      "",
		"https://user:p@hub.example": "",
		"https://hub.example?x=1":    "",
	} {
		if got, err := ParseOrigin(raw); got != want || (err == nil) != (want != "") {
			t.Errorf("%s: %q %v", raw, got, err)
		}
	}
}

// node is a Manager as a hub reaches one, with what a call may do.
type node struct {
	resource.UnimplementedSessionServiceServer
	ended chan struct{}
}

func (n *node) Get(_ context.Context, r *resource.SessionGetRequest) (*resource.Session, error) {
	switch r.GetRef().GetRuntimeId() {
	case "big":
		return resource.Session_builder{Name: strings.Repeat("x", 6<<20)}.Build(), nil
	case "detailed":
		s, _ := status.New(codes.FailedPrecondition, "not now").WithDetails(&errdetails.ErrorInfo{Reason: "BUSY"})
		return nil, s.Err()
	}
	return resource.Session_builder{RuntimeId: r.GetRef().GetRuntimeId()}.Build(), nil
}

func (n *node) Import(s grpc.ClientStreamingServer[resource.Archive, resource.Session]) error {
	total := 0
	for {
		frame, err := s.Recv()
		if err == io.EOF {
			return s.SendAndClose(resource.Session_builder{Name: strconv.Itoa(total)}.Build())
		} else if err != nil {
			return err
		}
		if total += len(frame.GetChunk()); total > 16<<20 {
			return status.Error(codes.InvalidArgument, "too much")
		}
	}
}

func (n *node) Events(r *resource.SessionEventsRequest, s grpc.ServerStreamingServer[resource.SessionEvent]) error {
	switch r.GetRef().GetRuntimeId() {
	case "refused":
		return status.Error(codes.NotFound, "no such session")
	case "silent":
		<-s.Context().Done()
		close(n.ended)
		return s.Context().Err()
	}
	for seq := range uint64(3) {
		if err := s.Send(resource.SessionEvent_builder{Seq: seq}.Build()); err != nil {
			return err
		}
	}
	if r.GetRef().GetRuntimeId() == "broken" {
		return status.Error(codes.DataLoss, "journal ends")
	}
	return nil
}

// serve is a hub's answer for one node, box, to somebody with the token.
func serve(t *testing.T) (*node, Login) {
	t.Helper()
	root, err := os.MkdirTemp("", "cxz-hubclient-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	if err = os.Mkdir(filepath.Join(root, "run"), 0700); err != nil {
		t.Fatal(err)
	}
	n := &node{ended: make(chan struct{})}
	g := grpc.NewServer()
	resource.RegisterSessionServiceServer(g, n)
	stop, err := transport.StartConnect(t.Context(), root, g)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)
	manager, closeProxy := webui.ManagerProxy(root)
	t.Cleanup(closeProxy)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token || r.Header.Get("Cookie") != "" || r.Header.Get("Origin") != "" {
			http.Error(w, "access token refused", http.StatusUnauthorized)
			return
		}
		http.StripPrefix("/c/@box", manager).ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return n, signedIn(t, server.URL, "")
}

func (l Login) sessions(t *testing.T) resource.SessionServiceClient {
	t.Helper()
	conn, err := l.Dial("box")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return resource.NewSessionServiceClient(conn)
}

func ref(id string) *resource.SessionRef {
	return resource.SessionRef_builder{RuntimeId: &id}.Build()
}

func TestCallsReachTheNode(t *testing.T) {
	_, login := serve(t)
	client := login.sessions(t)
	get := func(id string) (*resource.Session, error) {
		return client.Get(t.Context(), resource.SessionGetRequest_builder{Ref: ref(id)}.Build())
	}
	if s, err := get("one"); err != nil || s.GetRuntimeId() != "one" {
		t.Fatal(s, err)
	}
	if s, err := get("big"); err != nil || len(s.GetName()) != 6<<20 {
		t.Fatal(err)
	}
	_, err := get("detailed")
	s := status.Convert(err)
	if s.Code() != codes.FailedPrecondition || s.Message() != "not now" || len(s.Details()) != 1 || s.Details()[0].(*errdetails.ErrorInfo).Reason != "BUSY" {
		t.Fatalf("%v %v", err, s.Details())
	}
	if _, err = client.List(t.Context(), &resource.SessionListRequest{}); status.Code(err) != codes.Unimplemented {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = client.Get(ctx, resource.SessionGetRequest_builder{Ref: ref("one")}.Build()); status.Code(err) != codes.Canceled {
		t.Fatal(err)
	}
}

func TestStreamsReachTheNode(t *testing.T) {
	n, login := serve(t)
	client := login.sessions(t)
	for _, tc := range []struct {
		id   string
		n    int
		code codes.Code
	}{{"whole", 3, codes.OK}, {"broken", 3, codes.DataLoss}, {"refused", 0, codes.NotFound}} {
		s, err := client.Events(t.Context(), resource.SessionEventsRequest_builder{Ref: ref(tc.id)}.Build())
		if err != nil {
			t.Fatal(err)
		}
		got := 0
		for {
			var e *resource.SessionEvent
			if e, err = s.Recv(); err != nil {
				break
			}
			if e.GetSeq() != uint64(got) {
				t.Fatal(e)
			}
			got++
		}
		if got != tc.n || (tc.code == codes.OK && err != io.EOF) || (tc.code != codes.OK && status.Code(err) != tc.code) {
			t.Fatalf("%s: %d %v", tc.id, got, err)
		}
	}

	// One that says nothing opens, and ends here when it is given up.
	ctx, cancel := context.WithCancel(t.Context())
	s, err := client.Events(ctx, resource.SessionEventsRequest_builder{Ref: ref("silent")}.Build())
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(50*time.Millisecond, cancel)
	if _, err = s.Recv(); status.Code(err) != codes.Canceled {
		t.Fatal(err)
	}
	select {
	case <-n.ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the node goes on")
	}
}

func TestAStreamIsSentToTheNode(t *testing.T) {
	_, login := serve(t)
	for name, tc := range map[string]struct {
		frames int
		code   codes.Code
	}{"taken": {12, codes.OK}, "refused": {500, codes.InvalidArgument}} {
		s, err := login.sessions(t).Import(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for i := range tc.frames {
			err = s.Send(resource.Archive_builder{Chunk: bytes.Repeat([]byte{byte(i)}, 1<<20)}.Build())
			if err == io.EOF && tc.code != codes.OK {
				break // answered already
			} else if err != nil {
				t.Fatal(name, i, err)
			}
		}
		v, err := s.CloseAndRecv()
		if status.Code(err) != tc.code || (err == nil && v.GetName() != "12582912") {
			t.Fatal(name, v, err)
		}
	}
	// Both ways at once is what a hub does not carry.
	conn, err := login.Dial("box")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err = resource.NewProjectServiceClient(conn).Terminal(t.Context()); status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "through a hub") {
		t.Fatal(err)
	}
}

// A hub that answers before it has the whole request reads no more of it, and
// closes the connection some time later. What it said is read by then, though
// the caller is still stuck in sending.
func TestAnAnswerIsReadWhileSending(t *testing.T) {
	const said = `{"error":{"code":"invalid_argument","message":"too much"}}`
	message := string([]byte{2, 0, 0, 0, byte(len(said))}) + said
	hub, here := net.Pipe() // a write ends when the other side has read it
	defer hub.Close()
	served := make(chan error, 1)
	go func() {
		defer hub.Close()
		if _, err := http.ReadRequest(bufio.NewReader(hub)); err != nil {
			served <- err
			return
		}
		_ = hub.SetWriteDeadline(time.Now().Add(10 * time.Second))
		var err error
		for _, part := range []string{
			"HTTP/1.1 200 OK\r\nContent-Type: application/connect+proto\r\nTransfer-Encoding: chunked\r\nConnection: close\r\n\r\n",
			fmt.Sprintf("%x\r\n%s\r\n", len(message), message),
			"0\r\n\r\n",
		} {
			if _, err = io.WriteString(hub, part); err != nil {
				break
			}
		}
		served <- err
	}()
	base := &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) { return here, nil }}
	conn := &Conn{client: &http.Client{Transport: &authorized{base: base, token: func(context.Context) (string, error) { return token, nil }}}, base: "http://hub"}
	defer conn.Close()
	s, err := resource.NewSessionServiceClient(conn).Import(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	chunk := resource.Archive_builder{Chunk: make([]byte, 1<<20)}.Build()
	for err == nil {
		err = s.Send(chunk)
	}
	if err != io.EOF {
		t.Error(err)
	}
	if err = <-served; err != nil {
		t.Error("the answer was not read:", err)
	}
	if _, err = s.CloseAndRecv(); status.Code(err) != codes.InvalidArgument || status.Convert(err).Message() != "too much" {
		t.Error(err)
	}
}

// An answer that has begun is not one that is complete: the node may still be
// taking the request.
func TestABegunAnswerDoesNotEndTheRequest(t *testing.T) {
	began := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := http.NewResponseController(w)
		_ = c.EnableFullDuplex()
		w.Header().Set("Content-Type", "text/plain")
		_ = c.Flush()
		n, err := io.Copy(io.Discard, r.Body)
		fmt.Fprintf(w, "%d %v", n, err)
	}))
	defer server.Close()
	client, err := Login{Origin: server.URL}.client(func(context.Context) (string, error) { return token, nil }, false)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	body, sender := io.Pipe()
	go func() {
		<-began
		for range 1000 { // time for whoever takes the beginning for the end
			_, _ = io.WriteString(sender, "x")
		}
		sender.Close()
	}()
	ctx := httptrace.WithClientTrace(t.Context(), &httptrace.ClientTrace{GotFirstResponseByte: func() { close(began) }})
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, server.URL, body)
	req.ContentLength = -1 // as Connect says it
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if b, err := io.ReadAll(res.Body); err != nil || string(b) != "1000 <nil>" {
		t.Fatalf("%q %v", b, err)
	}
}

// What the hub itself refuses is told in its words, and the token goes nowhere
// else.
func TestWhatTheHubRefuses(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		t.Errorf("%s was asked with %q", r.URL, r.Header.Get("Authorization"))
	}))
	defer elsewhere.Close()
	var answer http.HandlerFunc
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { answer(w, r) }))
	defer server.Close()
	login := signedIn(t, server.URL, "")
	for _, tc := range []struct {
		name   string
		answer http.HandlerFunc
		code   codes.Code
		says   string
	}{
		{"revoked", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "it was revoked", 401) }, codes.Unauthenticated, "it was revoked. Run cxz auth login http://127.0.0.1"},
		{"not theirs", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "not yours", 403) }, codes.PermissionDenied, "not yours"},
		{"detached", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "not attached", 503) }, codes.Unavailable, "not attached"},
		{"control characters", func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "a\x1b[2Jb", 403) }, codes.PermissionDenied, "a [2Jb"},
		{"a page", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(502)
			_, _ = io.WriteString(w, "<html>")
		}, codes.Unavailable, "Bad Gateway"},
		{"elsewhere", func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.URL, http.StatusTemporaryRedirect)
		}, codes.Unknown, "Temporary Redirect"},
	} {
		answer = tc.answer
		client := login.sessions(t)
		_, err := client.Get(t.Context(), resource.SessionGetRequest_builder{Ref: ref("x")}.Build())
		if status.Code(err) != tc.code || !strings.Contains(err.Error(), tc.says) || strings.Contains(err.Error(), token) {
			t.Errorf("%s: %v", tc.name, err)
		}
		s, err := client.Events(t.Context(), resource.SessionEventsRequest_builder{Ref: ref("x")}.Build())
		if err != nil {
			t.Fatal(err)
		}
		if _, err = s.Recv(); status.Code(err) != tc.code || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s, as a stream: %v", tc.name, err)
		}
		if _, err = login.Nodes(t.Context()); err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s, listing: %v", tc.name, err)
		}
	}
	// Signing in again is no help to somebody who is not admitted.
	answer = func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set(attach.ReasonHeader, notAdmitted.String())
		http.Error(w, "no access to it", http.StatusUnauthorized)
	}
	if _, err := login.Nodes(t.Context()); err == nil || !strings.Contains(err.Error(), "no access to it") || strings.Contains(err.Error(), "auth login") {
		t.Fatal(err)
	}
	// A gateway of one person answers any path with its page.
	answer = func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "<html></html>") }
	if _, err := login.Nodes(t.Context()); err == nil || !strings.Contains(err.Error(), "not a hub") {
		t.Fatal(err)
	}
	server.Close()
	if _, err := login.Nodes(t.Context()); err == nil || !strings.Contains(err.Error(), "reach hub") {
		t.Fatal(err)
	}
}

func caOf(t *testing.T, server *httptest.Server) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(file, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestAHubWithAPrivateCertificate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"nodes":[{"id":"1","name":"box","state":"attached"}]}`)
	}))
	defer server.Close()
	login := signedIn(t, server.URL, "")
	if _, err := login.Nodes(t.Context()); err == nil {
		t.Fatal("an unknown certificate was accepted")
	}
	login.CAFile = caOf(t, server)
	if nodes, err := login.Nodes(t.Context()); err != nil || len(nodes) != 1 || nodes[0].Name != "box" {
		t.Fatal(nodes, err)
	}
}
