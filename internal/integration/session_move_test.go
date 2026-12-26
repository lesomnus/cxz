//go:build !windows

package integration

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/testwait"
)

// A conversation held at one installation goes on at another, which has the
// agent's own memory of it and not its login.
func TestSessionMovesToAnotherDaemon(t *testing.T) {
	ctx := testwait.ContextFor(t, 9*time.Minute)
	office, home := startDaemon(t, ctx), startDaemon(t, ctx)
	if _, err := home.client.AddProject(ctx, home.work, "", "garden", ""); err != nil {
		t.Fatal(err)
	}
	client := filepath.Join(office.root, "client")
	os.Mkdir(client, 0700)
	os.WriteFile(filepath.Join(client, "token"), []byte(strings.Repeat("t", 32)), 0600)
	settings, _ := json.Marshal(map[string]any{"connections": map[string]any{
		"office": map[string]string{"target": office.listen(t), "token_file": "token"},
		"home":   map[string]string{"target": home.listen(t), "token_file": "token"},
	}})
	if err := os.WriteFile(filepath.Join(client, "settings.jsonc"), settings, 0600); err != nil {
		t.Fatal(err)
	}
	cxz := func(args ...string) (string, error) {
		out, err := exec.CommandContext(ctx, office.bin, append([]string{"--state", client}, args...)...).CombinedOutput()
		return string(out), err
	}
	login := func(d *daemon, key, secret string) {
		t.Helper()
		if err := accounts.Install(accounts.SessionRoot(d.state, key), "test-claude", "claude", []byte(`{"claudeAiOauth":{"accessToken":"`+secret+`"}}`)); err != nil {
			t.Fatal(err)
		}
	}
	ask := func(d *daemon, id, text, want string) {
		t.Helper()
		var s *api.Session
		var err error
		idle := func() bool {
			s, err = d.client.Get(ctx, &api.SessionRef{Id: id})
			return err == nil && s.State == "idle"
		}
		if !testwait.Until(t, idle) {
			t.Fatal("never idle", s, err)
		}
		before := s.LastSeq
		if _, err = d.client.Send(ctx, &api.Input{SessionId: id, RunId: s.RunId, ClientId: "say-" + text, Text: text}); err != nil {
			t.Fatal(err)
		}
		if !testwait.Until(t, func() bool {
			batch, err := d.client.History(ctx, &api.WatchRequest{SessionId: id, AfterSeq: before})
			if err != nil {
				return false
			}
			for _, e := range batch.Events {
				if e.Kind == "assistant" && e.Text == want {
					return true
				}
			}
			return false
		}) || !testwait.Until(t, idle) {
			t.Fatalf("%q was not answered with %q", text, want)
		}
	}

	login(office, "talk", "synthetic-office")
	talk, err := office.client.Create(ctx, &api.CreateRequest{Workspace: office.work, ClientId: "talk", Account: "test-claude"})
	if err != nil {
		t.Fatal(err)
	}
	office.endWith(t, talk.Id)
	ask(office, talk.Id, "hello", "echo: hello")

	// It runs, and is told how to be stopped.
	out, err := cxz("session", "move", "office::"+talk.Alias, "home")
	if err == nil || !strings.Contains(out, "cxz session stop office::"+talk.Alias) {
		t.Fatal(err, out)
	}
	if list, err := home.client.List(ctx, &api.Empty{}); err != nil || len(list.Sessions) != 0 {
		t.Fatal("a refused move left something", list, err)
	}
	if out, err = cxz("session", "stop", "office::"+talk.Alias); err != nil {
		t.Fatal(err, out)
	}
	if !testwait.Until(t, func() bool {
		s, err := office.client.Get(ctx, &api.SessionRef{Id: talk.Id})
		return err == nil && s.State == "stopped"
	}) {
		t.Fatal("it did not stop")
	}
	if out, err = cxz("session", "move", "office::"+talk.Alias, "home::garden"); err != nil {
		t.Fatal(err, out)
	}
	list, err := home.client.List(ctx, &api.Empty{})
	if err != nil || len(list.Sessions) != 1 || list.Sessions[0].Move != "arrived" || !strings.Contains(out, "Moved session office::"+talk.Alias+" to home::"+list.Sessions[0].Alias) {
		t.Fatal(list, err, out)
	}
	moved := list.Sessions[0]
	home.endWith(t, moved.Id)
	if out, err = cxz("session", "resume", "office::"+talk.Alias); err == nil || !strings.Contains(out, "was moved to home::"+moved.Alias) {
		t.Fatal("the record it left was started", err, out)
	}

	// Nothing of the login is there, so it asks for one of its own.
	filepath.WalkDir(home.state, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.Type().IsRegular() {
			if b, _ := os.ReadFile(path); strings.Contains(string(b), "synthetic-office") {
				t.Error("the login moved, in", path)
			}
		}
		return nil
	})
	control := &api.Control{SessionId: moved.Id, RunId: moved.RunId, ClientId: "first"}
	if _, err = home.client.Resume(ctx, control); !accounts.IsLoginRequired(err) {
		t.Fatal("started without a login of its own", err)
	}
	login(home, moved.CreateId, "synthetic-home")
	control.ClientId = "second"
	if _, err = home.client.Resume(ctx, control); err != nil {
		t.Fatal(err)
	}
	ask(home, moved.Id, "fork-context", "inherited hello=true")

	// The record goes when it is asked to, by the same command.
	if out, err = cxz("session", "move", "--erase-source", "office::"+talk.Alias, "home::garden"); err != nil {
		t.Fatal(err, out)
	}
	if _, err = os.Stat(core.Dir(office.state, talk.Id)); !os.IsNotExist(err) {
		t.Fatal("the conversation was kept", err)
	}
	if _, err = os.Stat(accounts.SessionRoot(office.state, "talk")); !os.IsNotExist(err) {
		t.Fatal("the login was kept", err)
	}
	if context.Cause(ctx) != nil {
		t.Fatal(context.Cause(ctx))
	}
}
