//go:build !windows

package integration

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/server"
	"github.com/lesomnus/cxz/internal/testwait"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

// listen makes the daemon reachable the way another machine's is. It passes on
// every call but the one that starts a project's container, which a daemon with
// a stand-in agent has none of.
func (d *daemon) listen(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := server.Dial(d.state)
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer(grpc.ForceServerCodec(rawCodec{}), grpc.UnknownServiceHandler(func(_ any, in grpc.ServerStream) error {
		method, _ := grpc.MethodFromServerStream(in)
		if method == resource.ProjectService_Start_FullMethodName {
			var b []byte
			if err := in.RecvMsg(&b); err != nil {
				return err
			}
			r := &resource.ProjectStartRequest{}
			if err := proto.Unmarshal(b, r); err != nil {
				return err
			}
			all := true
			p, err := resource.NewProjectServiceClient(conn).Get(in.Context(), resource.ProjectGetRequest_builder{Ref: r.GetRef(), Select: resource.ProjectSelect_builder{All: &all}.Build()}.Build())
			if err != nil {
				return err
			}
			if b, err = proto.Marshal(p); err != nil {
				return err
			}
			return in.SendMsg(&b)
		}
		ctx, cancel := context.WithCancel(in.Context())
		defer cancel()
		out, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true, ClientStreams: true}, method, grpc.ForceCodec(rawCodec{}))
		if err != nil {
			return err
		}
		go func() {
			for {
				var b []byte
				if err := in.RecvMsg(&b); err == io.EOF {
					out.CloseSend()
					return
				} else if err != nil {
					cancel()
					return
				}
				if out.SendMsg(&b) != nil {
					return
				}
			}
		}()
		for {
			var b []byte
			if err := out.RecvMsg(&b); err == io.EOF {
				return nil
			} else if err != nil {
				return err
			}
			if err := in.SendMsg(&b); err != nil {
				return err
			}
		}
	}))
	go g.Serve(l)
	t.Cleanup(func() { g.Stop(); conn.Close() })
	return "tcp://" + l.Addr().String()
}

// rawCodec carries messages as they are.
type rawCodec struct{}

func (rawCodec) Marshal(v any) ([]byte, error) { return *v.(*[]byte), nil }
func (rawCodec) Unmarshal(b []byte, v any) error {
	*v.(*[]byte) = append([]byte(nil), b...)
	return nil
}
func (rawCodec) Name() string { return "proto" }

// A session on another machine, from nothing: the project by its path there,
// the login by the person at this terminal, and the conversation after it.
func TestSessionNewWithALoginOnATerminal(t *testing.T) {
	ctx := testwait.ContextFor(t, 9*time.Minute)
	d := startDaemon(t, ctx)
	p, err := d.client.AddProject(ctx, d.work, "", "shelf", "")
	if err != nil {
		t.Fatal(err)
	}
	// The provider's login: a URL to open and a code to bring back.
	provider := filepath.Join(d.root, "provider")
	script := "#!/bin/sh\nset -eu\nprintf 'Visit https://example.invalid/login\\nPaste code > '\nIFS= read -r code\n" +
		"test \"$code\" = 'fixture#state' || { echo 'wrong code'; exit 1; }\nexec '" + d.fake + "' \"$@\"\n"
	if err := os.WriteFile(provider, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if err := core.WriteJSON(filepath.Join(d.root, "runtime.json"), workspace.Runtime{ProjectID: p.Id, Workspace: d.work, Claude: provider}); err != nil {
		t.Fatal(err)
	}

	// The client has a state directory of its own, and nothing installed.
	here := filepath.Join(d.root, "client")
	os.Mkdir(here, 0700)
	os.WriteFile(filepath.Join(here, "token"), []byte(strings.Repeat("t", 32)), 0600)
	settings, _ := json.Marshal(map[string]any{"connections": map[string]any{"far": map[string]string{"target": d.listen(t), "token_file": "token"}}})
	if err := os.WriteFile(filepath.Join(here, "settings.jsonc"), settings, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"--state", here, "session", "new", "--account", "test-claude", "far::shelf"}

	// A script is told what to do, and nothing is made.
	cmd := exec.CommandContext(ctx, d.bin, args...)
	if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "run the same command on a terminal") {
		t.Fatalf("%v %s", err, out)
	}
	// Those whose login is given up are kept, not started, and one is said how
	// to go on with.
	left := func(n int) []*api.Session {
		t.Helper()
		list, err := d.client.List(ctx, &api.Empty{})
		if err != nil || len(list.Sessions) != n {
			t.Fatal(n, "sessions expected:", list, err)
		}
		for _, s := range list.Sessions {
			if s.State != "created" {
				t.Fatal("not as it was left", s)
			}
		}
		return list.Sessions
	}
	left(0)

	prompt := func(v string) bool {
		return strings.Contains(v, "https://example.invalid/login") && strings.Contains(v, "Paste code >")
	}
	// The wrong code is the provider's to refuse, and Ctrl+C is the person's.
	abandoned := 0
	for typed, want := range map[string]string{"nonsense\n": "wrong code", "\x03": "login canceled"} {
		s := openScreen(t, ctx, d.bin, args...)
		s.wait("the login", prompt)
		s.pty.Write([]byte(typed))
		select {
		case err := <-s.done:
			if err == nil || !strings.Contains(s.text(), want) {
				t.Fatalf("%q: %v\n%s", typed, err, s.text())
			}
		case <-testwait.Context(t).Done():
			t.Fatalf("%q did not end the login:\n%s", typed, s.text())
		}
		abandoned++
		if !slices.ContainsFunc(left(abandoned), func(v *api.Session) bool { return strings.Contains(s.text(), "session resume far::"+v.Alias) }) {
			t.Fatal("not told how to go on:\n" + s.text())
		}
	}
	first, second := left(2)[0], left(2)[1]

	s := openScreen(t, ctx, d.bin, args...)
	s.wait("the login", prompt)
	s.pty.Write([]byte("fixture#state\n"))
	select {
	case err = <-s.done:
	case <-testwait.Context(t).Done():
		t.Fatal("the session never came:\n" + s.text())
	}
	list, listErr := d.client.List(ctx, &api.Empty{})
	if err != nil || listErr != nil || len(list.Sessions) != 3 {
		t.Fatal(err, listErr, list, s.text())
	}
	made := list.Sessions[slices.IndexFunc(list.Sessions, func(v *api.Session) bool { return v.State != "created" })]
	d.endWith(t, made.Id)
	if made.Account != "test-claude" || made.Workspace != d.work || strings.Contains(s.text(), "fixture#state") || !strings.Contains(s.text(), "cxz chat far::"+made.Alias) {
		t.Fatalf("%+v\n%s", made, s.text())
	}
	// The first one is gone on with where it was left.
	s = openScreen(t, ctx, d.bin, "--state", here, "session", "resume", "far::"+first.Alias)
	s.wait("the login again", prompt)
	s.pty.Write([]byte("fixture#state\n"))
	select {
	case err = <-s.done:
	case <-testwait.Context(t).Done():
		t.Fatal("the session never came:\n" + s.text())
	}
	d.endWith(t, first.Id)
	if again, e := d.client.Get(ctx, &api.SessionRef{Id: first.Id}); err != nil || e != nil || again.RunId == "" {
		t.Fatal(err, e, again, s.text())
	}

	// The other is removed as it was told.
	if out, err := exec.CommandContext(ctx, d.bin, "--state", here, "session", "erase", "--yes", "far::"+second.Alias).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if list, err := d.client.List(ctx, &api.Empty{}); err != nil || slices.ContainsFunc(list.Sessions, func(v *api.Session) bool { return v.Id == second.Id }) {
		t.Fatal("the erased session is still there", list, err)
	}

	// The command it ends with leads into the conversation.
	s = openScreen(t, ctx, d.bin, "--state", here, "chat", "far::"+made.Alias)
	s.wait("the conversation", func(v string) bool { return strings.Contains(v, "shelf") })
	s.leave()
}
