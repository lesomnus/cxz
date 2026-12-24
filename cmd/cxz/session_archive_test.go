//go:build !windows

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/server"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/internal/supervisor"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli/xlitest"
)

const syntheticToken = "synthetic-credential-token"

var movedID = strings.Repeat("a", 24)

// installation is a real server over a state directory of its own. There is no
// Docker behind it, so it holds sessions itself instead of relaying to a project
// runtime; everything between the command and the store is what ships.
type installation struct {
	state, work string
	client      *resourceclient.Client
}

func startInstallation(t *testing.T, prepare func(state, work string)) installation {
	t.Helper()
	t.Setenv("CXZ_PROJECT_ID", "")
	t.Setenv("CXZ_OWNER", "")
	// Short, because a Unix socket's path has to fit in 108 bytes.
	root, err := os.MkdirTemp("", "cxz-mv-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	in := installation{state: filepath.Join(root, "s"), work: filepath.Join(root, "work")}
	if err = os.Mkdir(in.work, 0700); err != nil {
		t.Fatal(err)
	}
	if err = core.Prepare(in.state); err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		prepare(in.state, in.work)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, in.state, "/destination/claude", "") }()
	conn, err := server.Dial(in.state)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn.Close()
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	in.client = resourceclient.New(conn)
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		q, stop := context.WithTimeout(t.Context(), time.Second)
		_, err = in.client.List(q, &api.Empty{})
		stop()
		if err == nil {
			return in
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
	}
}

// A conversation as a finished run leaves it: recorded, stopped, with the
// provider's transcript and a login in its profile.
func recordedSession(t testing.TB, state, work string, events []core.Event) {
	t.Helper()
	path, err := filepath.EvalSymlinks(work)
	if err != nil {
		t.Fatal(err)
	}
	project := projectOfPath(path)
	session := core.Session{
		ID: movedID, CreateID: "source-create", Kind: "claude", Agent: "/source/claude", Account: "work",
		ProjectID: project, Workspace: path, Title: "A conversation to move", CreatedAt: 1000,
		AuthBackend: accounts.ProjectLocalOAuth, AuthBinding: accounts.BindingID(project, "work", accounts.ProjectLocalOAuth),
	}
	if err = os.Mkdir(core.Dir(state, session.ID), 0700); err != nil {
		t.Fatal(err)
	}
	profile := accounts.SessionRoot(state, session.CreateID)
	if err = accounts.Install(profile, "work", "claude", []byte(`{"claudeAiOauth":{"accessToken":"`+syntheticToken+`"}}`)); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(accounts.Config(profile, "work"), "projects", "workspace", "vendor-one.jsonl")
	if err = os.MkdirAll(filepath.Dir(transcript), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(transcript, []byte("the provider's transcript\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for i := range events {
		events[i].SessionID, events[i].Seq, events[i].TimeMS = session.ID, uint64(i+1), int64(1000+i)
	}
	store, err := sessionstore.Open(t.Context(), sessionstore.Path(core.Dir(state, session.ID)), session.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.BulkFill(t.Context(), events, 0); err != nil {
		t.Fatal(err)
	}
	if err = store.SetState(t.Context(), supervisor.Replay(events)); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	if err = core.WriteJSON(filepath.Join(core.Dir(state, session.ID), "session.json"), session); err != nil {
		t.Fatal(err)
	}
}

func conversationOf(last string) []core.Event {
	events := []core.Event{
		{Kind: "state", Text: "idle", RunID: "run"},
		{Kind: "vendor", Text: "vendor-one", RunID: "run"},
		{Kind: "input", Text: "remember this", RunID: "run"},
		{Kind: "assistant", Text: "remembered", RunID: "run", Response: &core.ResponseMetadata{Model: "a-model"}},
	}
	// Past what travels in one frame, so that the order across frames is tested.
	for i := range 5000 {
		events = append(events, core.Event{Kind: "assistant", Text: fmt.Sprintf("part %d", i), RunID: "run"})
	}
	return append(events, core.Event{Kind: "state", Text: last, RunID: "run"})
}

func storedEvents(t *testing.T, state, id string) []core.Event {
	t.Helper()
	store, err := sessionstore.Open(t.Context(), sessionstore.Path(core.Dir(state, id)), id, false)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	events, err := store.Events(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// What an import could leave: a session's directory, a staging directory beside
// it, a profile and a session record.
func leftovers(t *testing.T, in installation) []string {
	t.Helper()
	var found []string
	for _, folder := range []string{"sessions", "session-profiles"} {
		entries, err := os.ReadDir(filepath.Join(in.state, folder))
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		for _, e := range entries {
			found = append(found, folder+"/"+e.Name())
		}
	}
	list, err := in.client.List(t.Context(), &api.Empty{})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list.Sessions {
		found = append(found, "session "+s.Id)
	}
	return found
}

func addProject(t *testing.T, in installation) {
	t.Helper()
	if _, err := in.client.AddProject(t.Context(), in.work, "Destination", "dest", ""); err != nil {
		t.Fatal(err)
	}
}

func TestSessionMovesBetweenInstallations(t *testing.T) {
	a := startInstallation(t, func(state, work string) { recordedSession(t, state, work, conversationOf("stopped")) })
	b := startInstallation(t, nil)
	addProject(t, b)
	file := filepath.Join(t.TempDir(), "moved.cxz-session")

	got := xlitest.Run(t, newRoot(a.state), "session", "export", "-o", file, movedID)
	if got.Err != nil {
		t.Fatal(got.Err, got.Stderr)
	}
	if !strings.Contains(got.Stdout, "Exported session "+movedID+" to "+file) {
		t.Fatal(got.Stdout)
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(raw, []byte(syntheticToken)) || bytes.Contains(raw, []byte("accessToken")) {
		t.Fatal("the login left in the archive")
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("a conversation was written where others can read it", info.Mode(), err)
	}

	t.Run("an existing file is not replaced", func(t *testing.T) {
		if err := os.WriteFile(file, []byte("something else"), 0600); err != nil {
			t.Fatal(err)
		}
		got := xlitest.Run(t, newRoot(a.state), "session", "export", "-o", file, movedID)
		if got.Err == nil || !strings.Contains(got.Err.Error(), "--force") {
			t.Fatal("an existing file was not refused", got.Err)
		}
		if kept, _ := os.ReadFile(file); string(kept) != "something else" {
			t.Fatal("a refused export changed the file")
		}
		if got = xlitest.Run(t, newRoot(a.state), "session", "export", "--force", "-o", file, movedID); got.Err != nil {
			t.Fatal(got.Err)
		}
		if again, _ := os.ReadFile(file); !bytes.Equal(again, raw) {
			t.Fatal("exporting an unchanged session again wrote something else")
		}
	})

	// The other installation is named the way any command names one.
	remote := "unix://" + filepath.Join(b.state, "run", "daemon.sock")
	got = xlitest.Run(t, newRoot(a.state), "--endpoint", remote, "session", "import", "--project", "dest", "--alias", "moved-here", "--format", "json", file)
	if got.Err != nil {
		t.Fatal(got.Err, got.Stderr)
	}
	var child api.Session
	if err = json.Unmarshal([]byte(got.Stdout), &child); err != nil {
		t.Fatal(got.Stdout, err)
	}
	if child.Alias != "moved-here" || child.Id == movedID || child.State != "stopped" || child.Account != "work" || child.Title != "A conversation to move" {
		t.Fatal("the session did not arrive as it was asked for", &child)
	}
	if !strings.Contains(got.Stderr, "cxz account login --session moved-here work") {
		t.Fatal("the login it needs was not said", got.Stderr)
	}

	source, arrived := storedEvents(t, a.state, movedID), storedEvents(t, b.state, child.Id)
	if len(arrived) <= len(source) {
		t.Fatal("events were lost", len(source), len(arrived))
	}
	for i, want := range source {
		have := arrived[i]
		if have.SessionID != child.Id {
			t.Fatal("an event still belongs to the source", have.SessionID)
		}
		have.SessionID = want.SessionID
		if want.Kind == "vendor" {
			// The child gets a provider conversation of its own.
			want.Text = ""
		}
		if !reflect.DeepEqual(want, have) {
			t.Fatalf("event %d changed on the way:\n%+v\n%+v", i, want, have)
		}
	}
	var manifest core.Session
	b1, err := os.ReadFile(filepath.Join(core.Dir(b.state, child.Id), "session.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b1, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.Fork == nil || manifest.Fork.SessionID != movedID || manifest.Fork.ProjectID == "" || manifest.Fork.ProjectID == manifest.ProjectID {
		t.Fatal("the session does not say where it came from", manifest.Fork)
	}
	if manifest.Agent != "/destination/claude" {
		t.Fatal("the session would run the source installation's executable", manifest.Agent)
	}
	// And says so to a person, not only on the destination's disk.
	batch, err := b.client.History(t.Context(), &api.WatchRequest{SessionId: child.Id, AfterSeq: uint64(len(source))})
	if err != nil || len(batch.Events) == 0 || batch.Events[0].Kind != core.ForkBoundaryKind || !strings.Contains(string(batch.Events[0].Payload), movedID) {
		t.Fatal("the origin cannot be read from the session's events", batch, err)
	}
	if text, err := os.ReadFile(manifest.Fork.NativePath); err != nil || string(text) != "the provider's transcript\n" {
		t.Fatal("the transcript did not arrive", string(text), err)
	}
	if _, err = accounts.Credential(accounts.SessionRoot(b.state, manifest.CreateID), "work", "claude"); err == nil {
		t.Fatal("a login arrived with the session")
	}

	t.Run("standard streams", func(t *testing.T) {
		got := xlitest.Run(t, newRoot(a.state), "session", "export", "-o", "-", movedID)
		if got.Err != nil || got.Stdout != string(raw) {
			t.Fatal("standard output is not the archive alone", got.Err, len(got.Stdout), len(raw))
		}
		in := xlitest.Harness{Cmd: newRoot(b.state), Stdin: got.Stdout}.Run(t, "session", "import", "--project", "dest", "-")
		if in.Err != nil || !strings.HasPrefix(in.Stdout, "Imported session ") {
			t.Fatal(in.Err, in.Stdout)
		}
	})
	t.Run("the same command again makes no second session", func(t *testing.T) {
		run := func(flags ...string) string {
			t.Helper()
			got := xlitest.Run(t, newRoot(b.state), append(append([]string{"session", "import", "--project", "dest", "--format", "json"}, flags...), file)...)
			if got.Err != nil {
				t.Fatal(got.Err, got.Stderr)
			}
			var v api.Session
			if err := json.Unmarshal([]byte(got.Stdout), &v); err != nil {
				t.Fatal(got.Stdout, err)
			}
			return v.Id
		}
		before := leftovers(t, b)
		if id := run("--alias", "moved-here"); id != child.Id {
			t.Fatal("answered with another session", id, child.Id)
		}
		if after := leftovers(t, b); !reflect.DeepEqual(before, after) {
			t.Fatal("something was made", before, after)
		}
		second := run("--name", "A copy")
		if second == child.Id {
			t.Fatal("a session asked for under another name was not made")
		}
		// Erased, it is free to be imported again.
		if got := xlitest.Run(t, newRoot(b.state), "session", "erase", "--yes", second); got.Err != nil {
			t.Fatal(got.Err)
		}
		if id := run("--name", "A copy"); id != second {
			t.Fatal(id, second)
		}
		if events := storedEvents(t, b.state, second); len(events) != len(arrived) {
			t.Fatal("a session imported again after it was erased lost events", len(events), len(arrived))
		}
	})
	t.Run("a taken alias is refused", func(t *testing.T) {
		before := leftovers(t, b)
		got := xlitest.Run(t, newRoot(b.state), "session", "import", "--project", "dest", "--name", "Another", "--alias", "moved-here", file)
		if got.Err == nil || !strings.Contains(got.Err.Error(), "already in use") {
			t.Fatal(got.Err)
		}
		if after := leftovers(t, b); !reflect.DeepEqual(before, after) {
			t.Fatal("a refused import left something", before, after)
		}
	})
	t.Run("the source is erased separately", func(t *testing.T) {
		if events := storedEvents(t, a.state, movedID); len(events) != len(source) {
			t.Fatal("moving changed the source")
		}
		if got := xlitest.Run(t, newRoot(a.state), "session", "erase", "--yes", movedID); got.Err != nil {
			t.Fatal(got.Err)
		}
		if left := leftovers(t, a); len(left) != 0 {
			t.Fatal("the erased session's profile or record remains", left)
		}
	})
}

func TestSessionExportLeavesNoFileBehind(t *testing.T) {
	a := startInstallation(t, func(state, work string) { recordedSession(t, state, work, conversationOf("working")) })
	dir := t.TempDir()
	for name, session := range map[string]string{"unsettled": movedID, "unknown": "no-such-session"} {
		got := xlitest.Run(t, newRoot(a.state), "session", "export", "-o", filepath.Join(dir, "x"), session)
		if got.Err == nil {
			t.Fatal("exported an", name, "session")
		}
		if name == "unsettled" && !strings.Contains(got.Err.Error(), "settled") {
			t.Fatal(got.Err)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatal("a failed export left a file", entries)
	}
}

func TestSessionImportThatFailsLeavesNothing(t *testing.T) {
	a := startInstallation(t, func(state, work string) { recordedSession(t, state, work, conversationOf("stopped")) })
	b := startInstallation(t, nil)
	addProject(t, b)
	dir := t.TempDir()
	whole := filepath.Join(dir, "whole")
	if got := xlitest.Run(t, newRoot(a.state), "session", "export", "-o", whole, movedID); got.Err != nil {
		t.Fatal(got.Err)
	}
	raw, err := os.ReadFile(whole)
	if err != nil {
		t.Fatal(err)
	}
	damaged := bytes.Replace(raw, []byte("part 2500"), []byte("part 9999"), 1)
	if bytes.Equal(damaged, raw) {
		t.Fatal("nothing was damaged")
	}
	for name, c := range map[string]struct {
		body []byte
		says string
	}{
		"cut in the conversation": {raw[:len(raw)/2], "incomplete"},
		"cut before the trailer":  {raw[:len(raw)-8], "incomplete"},
		"damaged":                 {damaged, "damaged"},
		"something else":          {[]byte("PK\x03\x04 not an archive at all"), "not a cxz session archive"},
		"empty":                   {nil, "not a cxz session archive"},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(dir, "bad")
			if err := os.WriteFile(file, c.body, 0600); err != nil {
				t.Fatal(err)
			}
			got := xlitest.Run(t, newRoot(b.state), "session", "import", "--project", "dest", file)
			if got.Err == nil || !strings.Contains(got.Err.Error(), c.says) {
				t.Fatal("not refused for what is wrong with it:", got.Err)
			}
			// The server hears of a client that gave up a moment after it did.
			var left []string
			for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				if left = leftovers(t, b); len(left) == 0 {
					return
				}
			}
			t.Fatal("a failed import left something behind", left)
		})
	}
	got := xlitest.Run(t, newRoot(b.state), "session", "import", whole)
	if got.Err == nil || !strings.Contains(got.Err.Error(), "--project") {
		t.Fatal("imported without being told where", got.Err)
	}
	if events := storedEvents(t, a.state, movedID); len(events) == 0 {
		t.Fatal("the source did not survive a failed import")
	}
}

// Two installations may both call an account "work" and mean different provider
// accounts. That is refused by default, and settled by naming this one's.
func TestSessionImportUnderTheDestinationsAccount(t *testing.T) {
	a := startInstallation(t, func(state, work string) { recordedSession(t, state, work, conversationOf("stopped")) })
	b := startInstallation(t, nil)
	addProject(t, b)
	pin := func(in installation, identity string) {
		t.Helper()
		account, err := in.client.Account(t.Context(), "work")
		if err != nil {
			if account, err = in.client.Accounts.Add(t.Context(), resource.AccountAddRequest_builder{Alias: "work", Agent: "claude"}.Build()); err != nil {
				t.Fatal(err)
			}
		}
		if _, err = in.client.Accounts.Patch(t.Context(), resource.AccountPatchRequest_builder{Ref: resource.AccountRef_builder{Id: account.GetId()}.Build(), LoginIdentity: ptr(identity), DateUpdated: account.GetDateUpdated()}.Build()); err != nil {
			t.Fatal(err)
		}
	}
	pin(a, "provider-account-one")
	pin(b, "provider-account-two")
	file := filepath.Join(t.TempDir(), "x")
	if got := xlitest.Run(t, newRoot(a.state), "session", "export", "-o", file, movedID); got.Err != nil {
		t.Fatal(got.Err)
	}
	got := xlitest.Run(t, newRoot(b.state), "session", "import", "--project", "dest", file)
	if got.Err == nil || !strings.Contains(got.Err.Error(), "different provider account") {
		t.Fatal(got.Err)
	}
	if left := leftovers(t, b); len(left) != 0 {
		t.Fatal(left)
	}
	if got = xlitest.Run(t, newRoot(b.state), "session", "import", "--project", "dest", "--account", "work", file); got.Err != nil {
		t.Fatal("the destination's own account was refused", got.Err)
	}
	account, err := b.client.Account(t.Context(), "work")
	if err != nil || account.GetLoginIdentity() != "provider-account-two" {
		t.Fatal("importing changed which provider account the destination's is", account.GetLoginIdentity(), err)
	}
}

// Retiring is asked of a real server: the conversation the account has can still
// be read out of it, and a new one cannot be put on it until it is restored.
func TestAccountRetireAndRestore(t *testing.T) {
	in := startInstallation(t, func(state, work string) { recordedSession(t, state, work, conversationOf("stopped")) })
	run := func(args ...string) xlitest.Result {
		t.Helper()
		return xlitest.Run(t, newRoot(in.state), args...)
	}
	file := filepath.Join(t.TempDir(), "x")
	if got := run("account", "ls"); got.Err != nil || strings.Contains(got.Stdout, "RETIRED") {
		t.Fatal("an account in use is told as something else", got.Stdout, got.Err)
	}
	for range 2 { // Asking twice is asking once.
		if got := run("account", "retire", "work"); got.Err != nil {
			t.Fatal(got.Err)
		}
	}
	if got := run("account", "ls"); got.Err != nil || !strings.Contains(got.Stdout, "RETIRED") || !strings.Contains(got.Stdout, "true") {
		t.Fatal("not listed as retired", got.Stdout, got.Err)
	}
	if got := run("session", "export", "-o", file, movedID); got.Err != nil {
		t.Fatal("a session of a retired account cannot be read", got.Err)
	}
	addProject(t, in)
	place := func() error {
		return run("session", "import", "--project", "dest", "--account", "work", file).Err
	}
	if err := place(); err == nil || !strings.Contains(err.Error(), "account work is retired") {
		t.Fatal("a session was put on a retired account", err)
	}
	if got := run("account", "restore", "work"); got.Err != nil {
		t.Fatal(got.Err)
	}
	if err := place(); err != nil {
		t.Fatal("not usable after it was restored", err)
	}
}

// The identity a server without a manager gives the project at a path.
func projectOfPath(path string) string {
	sum := sha256.Sum256([]byte(path))
	return projectid.Canonical(hex.EncodeToString(sum[:12]))
}
