package integration

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/authview"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/testwait"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/status"
)

// An account's token reaches the agent of its sessions and nothing else: no
// other process has it, and nothing that is written down does.
func TestClaudeTokenOfAnAccount(t *testing.T) {
	ctx := testwait.ContextFor(t, 9*time.Minute)
	const token = "sk-ant-oat01-fixture_only-0123456789abcdefghijklmnopqrstuvwxyz"
	d := startDaemon(t, ctx)
	// The Manager's side, which is another place than the sessions' state.
	manager := t.TempDir()
	if err := accounts.CentralLogin(ctx, "claude", accounts.LoginRequest{Root: manager, Account: "kept", Input: strings.NewReader(token + "\n"), Output: &bytes.Buffer{}}); err != nil {
		t.Fatal(err)
	}
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.Addr().String()
	free.Close()
	broker, err := accounts.StartBrokerTCP(manager, address, func(context.Context, string) error { return fmt.Errorf("nothing to refresh") })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { broker.Close() })
	previous := accounts.BrokerAddress
	accounts.BrokerAddress = "tcp://" + address
	t.Cleanup(func() { accounts.BrokerAddress = previous })

	p, err := d.client.AddProject(ctx, d.work, "", "shelf", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.client.EnsureAccount(ctx, "kept", "claude"); err != nil {
		t.Fatal(err)
	}
	grant, err := accounts.IssueGrant(manager, "claude", p.Id, "kept")
	if err != nil {
		t.Fatal(err)
	}
	if err := accounts.InstallGrant(d.state, grant); err != nil {
		t.Fatal(err)
	}
	s, err := d.client.Create(ctx, &api.CreateRequest{Workspace: d.work, Title: "token", Agent: "claude", Account: "kept", ClientId: "token-create"})
	if err != nil {
		t.Fatal(err)
	}
	d.endWith(t, s.Id)
	if s.AuthBackend != accounts.BrokeredAccessToken {
		t.Fatal("not the default", s)
	}
	events := func() []*api.Event {
		t.Helper()
		out, err := d.client.History(ctx, &api.WatchRequest{SessionId: s.Id})
		if err != nil {
			t.Fatal(err)
		}
		return out.Events
	}
	said := func(want string) {
		t.Helper()
		if !testwait.Until(t, func() bool {
			return slices.ContainsFunc(events(), func(e *api.Event) bool { return strings.Contains(e.Text+string(e.Payload), want) })
		}) {
			t.Fatalf("%q was not said: %v", want, events())
		}
	}
	settled := func() {
		t.Helper()
		if !testwait.Until(t, func() bool {
			v, err := d.client.Get(ctx, &api.SessionRef{Id: s.Id})
			if err == nil {
				s = v
			}
			return err == nil && s.State == "idle"
		}) {
			t.Fatal("not settled", s)
		}
	}
	send := func(text string) {
		t.Helper()
		settled()
		if _, err := d.client.Send(ctx, &api.Input{SessionId: s.Id, RunId: s.RunId, ClientId: core.ID(), Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	hash := func(v string) string { return fmt.Sprintf("token=%x", sha256.Sum256([]byte(v))) }
	send("token-context")
	said(hash(token))
	// What the agent prints of its environment is kept without it.
	send("print-token")
	said("printed [token removed by cxz] here")

	// Only the agent. Those that a project starts beside it come of the daemon.
	with := 0
	for _, pid := range owned(d.root) {
		env, _ := os.ReadFile(fmt.Sprintf("/proc/%d/environ", pid))
		argv, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if bytes.Contains(argv, []byte(token)) {
			t.Errorf("in the arguments of %q", argv)
		}
		if bytes.Contains(env, []byte(token)) {
			with++
			if !bytes.HasPrefix(argv, []byte(d.fake)) {
				t.Errorf("%q has the token", argv)
			}
		}
	}
	if with != 1 {
		t.Error(with, "processes have the token")
	}
	nowhere := func() {
		t.Helper()
		if err := filepath.WalkDir(d.root, func(path string, e fs.DirEntry, err error) error {
			if err != nil || !e.Type().IsRegular() {
				return nil // Sockets, and what is gone by now.
			}
			b, err := os.ReadFile(path)
			// The stand-in keeps a transcript of its own, as Claude does, and no one
			// else writes there.
			if err == nil && bytes.Contains(b, []byte(token)) && !strings.Contains(path, "/projects/fixture/") {
				t.Error("the token is in", path)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	nowhere()

	// Refused, the session says that a login is needed, and stays as it is.
	send("reject-token")
	if !testwait.Until(t, func() bool { return slices.ContainsFunc(events(), authview.AuthenticationFailed) }) {
		t.Fatal("not told of the login:", events())
	}
	settled()
	run := s.RunId
	time.Sleep(500 * time.Millisecond)
	if settled(); s.RunId != run {
		t.Fatal("started again by itself")
	}

	// Gone from the account, a running session keeps it, and none starts.
	if err := accounts.CentralLogout(ctx, manager, "kept"); err != nil {
		t.Fatal(err)
	}
	send("token-context")
	stop := func() {
		t.Helper()
		if _, err := d.client.Stop(ctx, &api.Control{SessionId: s.Id, RunId: s.RunId, ClientId: core.ID()}); err != nil {
			t.Fatal(err)
		}
		if !testwait.Until(t, func() bool {
			v, err := d.client.Get(ctx, &api.SessionRef{Id: s.Id})
			if err == nil {
				s = v
			}
			return err == nil && s.State == "stopped"
		}) {
			t.Fatal("not stopped", s)
		}
	}
	settled()
	stop()
	resume := func() error {
		t.Helper()
		var err error
		testwait.Until(t, func() bool {
			var out *api.Session
			if out, err = d.client.Resume(ctx, &api.Control{SessionId: s.Id, RunId: s.RunId, ClientId: core.ID()}); err == nil {
				s = out
				return true
			}
			// A start that was refused was a run too, and is on record a moment later.
			if status.Convert(err).Message() != "stale run_id" {
				return true
			}
			if v, e := d.client.Get(ctx, &api.SessionRef{Id: s.Id}); e == nil {
				s = v
			}
			return false
		})
		return err
	}
	if err := resume(); err == nil {
		t.Fatal("started without a token")
	}

	// The account goes to a login for each session, and the session with it.
	a, err := d.client.Account(ctx, "kept")
	if err != nil {
		t.Fatal(err)
	}
	backend := accounts.ProjectLocalOAuth
	if _, err := d.client.Accounts.Patch(ctx, resource.AccountPatchRequest_builder{Ref: resource.AccountRef_builder{Id: a.GetId()}.Build(), AuthBackend: &backend, DateUpdated: a.GetDateUpdated()}.Build()); err != nil {
		t.Fatal(err)
	}
	err = resume()
	if _, key, required := accounts.RequiredProjectLogin(err, "kept", "token-create"); !required || key != "token-create" {
		t.Fatal("not asked for a login of its own", err, s)
	}
	if err := accounts.Install(accounts.SessionRoot(d.state, "token-create"), "kept", "claude", []byte(`{"claudeAiOauth":{"accessToken":"its own"}}`)); err != nil {
		t.Fatal(err)
	}
	if err := resume(); err != nil {
		t.Fatal(err)
	}
	if s.AuthBackend != accounts.ProjectLocalOAuth {
		t.Fatal("the session did not follow its account", s)
	}
	send("token-context")
	said(hash(""))
	nowhere()
}
