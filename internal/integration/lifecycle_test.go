package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/memoryview"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/server"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/internal/testwait"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestLifecycle(t *testing.T) {
	// The daemon inherits this environment. Running inside a cxz session would
	// otherwise start it as a project runtime and look for a runtime.json.
	t.Setenv("CXZ_PROJECT_ID", "")
	root := ownedRoot(t, "cxz-it-")
	repo, e := filepath.Abs("../..")
	if e != nil {
		t.Fatal(e)
	}
	bin := filepath.Join(root, "cxz")
	fake := filepath.Join(root, "fake")
	for _, v := range [][2]string{{bin, "./cmd/cxz"}, {fake, "./internal/testagent"}} {
		args := []string{"build", "-o", v[0]}
		if os.Getenv("CXZ_TEST_RACE") == "1" {
			args = append(args, "-race")
		}
		args = append(args, v[1])
		c := exec.Command("go", args...)
		c.Dir = repo
		if b, e := c.CombinedOutput(); e != nil {
			t.Fatalf("build: %s %v", b, e)
		}
	}
	state := filepath.Join(root, "state")
	work := filepath.Join(root, "work")
	os.Mkdir(work, 0700)
	// Every wait below has its own limit; this one is for the whole.
	ctx := testwait.ContextFor(t, 9*time.Minute)
	conn, e := server.Dial(state)
	if e != nil {
		t.Fatal(e)
	}
	defer conn.Close()
	client := resourceclient.New(conn)
	var daemon *exec.Cmd
	var reap func()
	var log *os.File
	start := func() {
		var e error
		log, e = os.OpenFile(filepath.Join(root, "daemon.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		daemon = exec.Command(bin, "--state", state, "manager", "serve", "--agent", fake)
		daemon.Stdout = log
		daemon.Stderr = log
		if e = daemon.Start(); e != nil {
			t.Fatal(e)
		}
		exited := make(chan error, 1)
		go func(d *exec.Cmd) { exited <- d.Wait() }(daemon)
		reap = func() { daemon.Process.Kill(); <-exited }
		// Up when it answers, and not coming up once it has exited. It opens its
		// databases and syncs a copy of itself first.
		ended := false
		if testwait.Until(t, func() bool {
			select {
			case err := <-exited:
				exited <- err
				ended = true
				return true
			default:
			}
			_, e = client.List(ctx, &api.Empty{})
			return e == nil
		}) && !ended {
			return
		}
		b, _ := os.ReadFile(filepath.Join(root, "daemon.log"))
		t.Fatalf("daemon failed: exited=%v %v %s", ended, e, b)
	}
	killDaemon := func() {
		if daemon != nil {
			reap()
			daemon = nil
			log.Close()
		}
	}
	defer killDaemon()
	start()
	source := filepath.Join(root, "CLAUDE.md")
	initialInstructions := strings.Repeat("shared instructions\n", 60000)
	if err := os.WriteFile(source, []byte(initialInstructions), 0600); err != nil {
		t.Fatal(err)
	}
	filesCommand := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(ctx, bin, append([]string{"--state", state, "config", "files"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("file mapping CLI: %v %s", err, out)
		}
	}
	editor := filepath.Join(root, "editor")
	if err := os.WriteFile(editor, []byte("#!/bin/sh\ncat \"$CXZ_EDIT_FIXTURE\" > \"$1\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	editedConfig, err := json.Marshal(map[string]any{"files": []map[string]string{{"src": source, "dst": "${AGENT_CONFIG_DIR}/CLAUDE.md", "agent": "claude"}}})
	if err != nil {
		t.Fatal(err)
	}
	fixture := filepath.Join(root, "edited-settings.json")
	if err = os.WriteFile(fixture, editedConfig, 0600); err != nil {
		t.Fatal(err)
	}
	editCmd := exec.CommandContext(ctx, bin, "--state", state, "edit")
	editCmd.Env = append(os.Environ(), "VISUAL="+editor, "CXZ_EDIT_FIXTURE="+fixture)
	if out, err := editCmd.CombinedOutput(); err != nil {
		t.Fatalf("edit and sync: %v %s", err, out)
	}
	checkInstructions := func(key, want string) {
		t.Helper()
		target := filepath.Join(accounts.Config(accounts.SessionRoot(state, key), "test-claude"), "CLAUDE.md")
		data, err := os.ReadFile(target)
		if err != nil || string(data) != want {
			t.Fatalf("mapped instructions missing or stale for %s: %v", key, err)
		}
		// Claude does not read that file itself; this is the one it is given.
		data, err = os.ReadFile(filepath.Join(accounts.Dir(accounts.SessionRoot(state, key), "test-claude"), "delivery", "instructions.md"))
		if err != nil || !strings.Contains(string(data), strings.TrimSpace(want)) {
			t.Fatalf("mapped instructions not handed to the agent for %s: %v %s", key, err, data)
		}
	}
	repository := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(work, "CLAUDE.md"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	checkRepository := func(key, want string) {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(accounts.Dir(accounts.SessionRoot(state, key), "test-claude"), "delivery", "instructions.md"))
		if err != nil || strings.Count(string(data), "REPOSITORY-") != 1 || !strings.Contains(string(data), want) {
			t.Fatalf("not handed %s of the repository: %v %.2000s", want, err, data[max(0, len(data)-2000):])
		}
	}
	repository("REPOSITORY-FIRST\n")
	if e = client.EnsureAccount(ctx, "test-claude", "claude", accounts.ProjectLocalOAuth); e != nil {
		t.Fatal(e)
	}
	create := &api.CreateRequest{Workspace: work, ClientId: "create-1", Model: "fixture-model", Account: "test-claude"}
	if _, err := client.Create(ctx, create); err == nil {
		t.Fatal("unauthenticated session started")
	} else {
		details := status.Convert(err).Details()
		if len(details) != 1 {
			t.Fatalf("login details lost across RPC: %v", err)
		}
		info, ok := details[0].(*errdetails.ErrorInfo)
		if !ok || info.Reason != "PROJECT_LOGIN_REQUIRED" || info.Metadata["account"] != "test-claude" {
			t.Fatal(details)
		}
	}
	beforeLogin, err := client.List(ctx, &api.Empty{})
	if err != nil || len(beforeLogin.Sessions) != 1 || beforeLogin.Sessions[0].State != "created" || beforeLogin.Sessions[0].RunId != "" {
		t.Fatal("a start refused for its login did not leave the session not started", beforeLogin, err)
	}
	if _, err := os.Stat(core.Dir(state, beforeLogin.Sessions[0].Id)); !os.IsNotExist(err) {
		t.Fatal("runtime manifest created before login", err)
	}
	if e = accounts.Install(accounts.SessionRoot(state, create.ClientId), "test-claude", "claude", []byte(`{"claudeAiOauth":{"accessToken":"synthetic-test-only"}}`)); e != nil {
		t.Fatal(e)
	}
	s, e := client.Create(ctx, create)
	if e != nil {
		t.Fatal(e)
	}
	if s.Model != "fixture-model" || s.Account != "test-claude" {
		t.Fatal("model missing from session")
	}
	if s.Id != beforeLogin.Sessions[0].Id || s.Alias != beforeLogin.Sessions[0].Alias {
		t.Fatal("login retry replaced the registered session", s)
	}
	checkInstructions(create.ClientId, initialInstructions)
	checkRepository(create.ClientId, "REPOSITORY-FIRST")
	binding := s.AuthBinding
	// Exercise generated Payday maintenance RPCs through the real runtime and
	// fixture supervisor. An ineligible update must not restart this run.
	if _, err := client.Activity(ctx, &api.ActivityInput{SessionId: s.Id, RunId: s.RunId, ClientId: "fixture-ui", Busy: true}); err != nil {
		t.Fatal(err)
	}
	maintenance, err := client.UpdateAgent(ctx, &api.AgentUpdateInput{SessionId: s.Id, RunId: s.RunId, Binary: "/cxz/tools/claude/9.0.0/linux-x64/claude", Apply: true})
	if err != nil || maintenance.Ready || maintenance.Binary != fake {
		t.Fatal("busy fixture allowed maintenance", maintenance, err)
	}
	if _, err := client.Activity(ctx, &api.ActivityInput{SessionId: s.Id, RunId: "stale", ClientId: "fixture-ui"}); err == nil {
		t.Fatal("stale activity accepted")
	}
	if _, err := client.Activity(ctx, &api.ActivityInput{SessionId: s.Id, RunId: s.RunId, ClientId: "fixture-ui"}); err != nil {
		t.Fatal(err)
	}
	if binding == "" || s.AuthBackend != accounts.ProjectLocalOAuth {
		t.Fatal("missing auth binding/backend", s)
	}
	listed, e := client.List(ctx, &api.Empty{})
	if e != nil || len(listed.GetSessions()) != 1 || listed.Sessions[0].Id != s.Id || listed.Sessions[0].Workspace != work {
		t.Fatalf("resource list lost session or project edge: %v %v", listed, e)
	}
	id := s.Id
	defer func() {
		var p map[string]int
		b, _ := os.ReadFile(filepath.Join(core.Dir(state, id), "pid.json"))
		json.Unmarshal(b, &p)
		if p["agent"] > 0 {
			syscall.Kill(-p["agent"], syscall.SIGKILL)
		}
		if p["supervisor"] > 0 {
			syscall.Kill(p["supervisor"], syscall.SIGKILL)
		}
	}()
	attachment, err := client.Attach(ctx, &api.AttachmentInput{SessionId: id, RunId: s.RunId, Content: []byte("synthetic attachment\nline two\n")})
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(attachment.Path)
	if err != nil || string(data) != "synthetic attachment\nline two\n" {
		t.Fatal("attachment RPC did not persist source", err)
	}
	if _, err := client.Attach(ctx, &api.AttachmentInput{SessionId: id, RunId: "stale", Content: []byte("reject")}); err == nil {
		t.Fatal("stale attachment accepted")
	}
	same, e := client.Create(ctx, create)
	if e != nil || same.Id != id {
		t.Fatalf("create idempotency: %v", e)
	}
	if _, e = client.Create(ctx, &api.CreateRequest{Workspace: work, ClientId: "second", Account: "test-claude"}); e == nil {
		t.Fatal("new session reused another session's authentication")
	}
	if e = accounts.Install(accounts.SessionRoot(state, "second"), "test-claude", "claude", []byte(`{"claudeAiOauth":{"accessToken":"second-independent-login"}}`)); e != nil {
		t.Fatal(e)
	}
	second, e := client.Create(ctx, &api.CreateRequest{Workspace: work, ClientId: "second", Account: "test-claude"})
	if e != nil {
		t.Fatalf("concurrent session: %v", e)
	}
	defer client.Stop(context.Background(), &api.Control{SessionId: second.Id, RunId: second.RunId, ClientId: "cleanup-second"})
	if second.Id == id {
		t.Fatal("concurrent sessions merged")
	}
	checkInstructions("second", initialInstructions)
	duplicateProcess := exec.CommandContext(ctx, bin, "--state", state, "_supervise", id)
	if err := duplicateProcess.Run(); err == nil {
		t.Fatal("same session started twice")
	}
	if _, e = client.Stop(ctx, &api.Control{SessionId: second.Id, RunId: second.RunId, ClientId: "stop-second"}); e != nil {
		t.Fatal(e)
	}
	if first, err := client.Get(ctx, &api.SessionRef{Id: id}); err != nil || first.State != "idle" {
		t.Fatalf("stopping second affected first: %v %v", first, err)
	}
	if err := os.WriteFile(source, []byte("updated instructions"), 0600); err != nil {
		t.Fatal(err)
	}
	filesCommand("sync")
	// Publishing does not mutate a running session's instructions.
	checkInstructions(create.ClientId, initialInstructions)
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	// One a newer cxz recorded is refused with what to use instead, not an exit code.
	{
		store, err := sessionstore.Open(ctx, sessionstore.Path(core.Dir(state, second.Id)), second.Id, true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = store.DB().ExecContext(ctx, `UPDATE meta SET value=CASE key WHEN 'compat' THEN ? ELSE ? END WHERE key IN ('compat','writer')`, "99", "v9.8.0"); err != nil {
			t.Fatal(err)
		}
		store.Close()
	}
	if _, err := client.Resume(ctx, &api.Control{SessionId: second.Id, RunId: second.RunId, ClientId: "resume-newer"}); status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "use cxz v9.8.0 or newer") {
		t.Fatal(err)
	}
	restoreFormat(t, core.Dir(state, second.Id))
	second, e = client.Resume(ctx, &api.Control{SessionId: second.Id, RunId: second.RunId, ClientId: "resume-second"})
	if e != nil {
		t.Fatalf("resume alongside first: %v", e)
	}
	checkInstructions("second", "updated instructions")
	if _, e = client.Stop(ctx, &api.Control{SessionId: second.Id, RunId: second.RunId, ClientId: "stop-second-again"}); e != nil {
		t.Fatal(e)
	}
	get := func() *api.Session {
		t.Helper()
		v, e := client.Get(ctx, &api.SessionRef{Id: id})
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	await := func(state string) *api.Session {
		t.Helper()
		var v *api.Session
		if !testwait.Until(t, func() bool { v = get(); return v.State == state }) {
			t.Fatalf("expected %s got %s", state, v.State)
		}
		return v
	}
	// The state get reports comes from the resource projection, which trails the
	// supervisor and is not a progress clock either: sessionStatus deliberately
	// carries the previous sequence forward so output fragments do not invalidate
	// the resource list. So an idle it reports can predate the last send, leaving
	// await to return at once and this send to arrive mid-turn. Only the
	// supervisor knows when a turn is over, so let it be the judge: a message
	// that arrives mid-turn is queued rather than refused, and goes out when
	// the turn ends. Retrying the same client id returns the same receipt, so
	// neither answer can duplicate a prompt.
	send := func(text string) *api.Input {
		t.Helper()
		var r *api.Input
		var v *api.Receipt
		var e error
		testwait.Until(t, func() bool {
			s = get()
			r = &api.Input{SessionId: id, RunId: s.RunId, ClientId: core.ID(), Text: text}
			v, e = client.Send(ctx, r)
			return e == nil || !strings.Contains(e.Error(), "already waiting")
		})
		if e != nil || (v.GetStatus() != "accepted" && v.GetStatus() != "queued") {
			t.Fatalf("send: %v %v", v, e)
		}
		return r
	}
	readUntil := func(after uint64, predicate func(*api.Event) bool) []*api.Event {
		t.Helper()
		c, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		stream, e := client.Watch(c, &api.WatchRequest{SessionId: id, AfterSeq: after})
		if e != nil {
			t.Fatal(e)
		}
		var events []*api.Event
		for {
			v, e := stream.Recv()
			if e != nil {
				t.Fatal(e)
			}
			if len(events) > 0 && v.Seq <= events[len(events)-1].Seq {
				// Not every number is there: a value another replaced is not kept.
				t.Fatal("replay out of order")
			}
			events = append(events, v)
			if predicate(v) {
				return events
			}
		}
	}
	r := send("hello")
	readUntil(0, func(v *api.Event) bool { return v.Kind == "turn_end" })
	await("idle")
	t.Run("fork conversation", func(t *testing.T) {
		source := get()
		request := &api.SessionForkInput{SessionId: source.Id, RunId: source.RunId, ClientId: core.ID()}
		child, err := client.ForkSession(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		if child.State != "stopped" || child.RunId != "" || child.VendorId != "" || child.CreateId != request.ClientId {
			t.Fatal("fork started a run or inherited its parent's identity", child)
		}
		if child.Id == source.Id || child.Alias == source.Alias || child.ProjectId != source.ProjectId || child.Workspace != source.Workspace || child.Account != source.Account || child.AuthBinding != source.AuthBinding || child.Agent != source.Agent || child.Model != source.Model || child.Title != source.Title {
			t.Fatal("fork did not preserve settings with a new identity", child, source)
		}
		repeated, err := client.ForkSession(ctx, request)
		if err != nil || repeated.Id != child.Id || repeated.State != "stopped" || repeated.RunId != "" {
			t.Fatal("fork retry created another session", repeated, err)
		}
		history, err := client.History(ctx, &api.WatchRequest{SessionId: child.Id, Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		inherited := false
		for _, event := range history.Events {
			if event.Kind == "input" && event.Text == "hello" {
				inherited = true
			}
		}
		if !inherited {
			t.Fatal("child lost the conversation history")
		}
		start := &api.Control{SessionId: child.Id, ClientId: core.ID()}
		if _, err = client.Resume(ctx, start); status.Code(err) != codes.FailedPrecondition {
			t.Fatal("starting the child must require its own login", err)
		}
		details := status.Convert(err).Details()
		if len(details) != 1 {
			t.Fatal("start lost the login challenge", err)
		}
		info, ok := details[0].(*errdetails.ErrorInfo)
		if !ok || info.Reason != "PROJECT_LOGIN_REQUIRED" || info.Metadata["session_key"] != child.CreateId {
			t.Fatal("start login challenge used the wrong creation key", err)
		}
		if err := accounts.Install(accounts.SessionRoot(state, child.CreateId), child.Account, child.Agent, []byte(`{"claudeAiOauth":{"accessToken":"synthetic-independent-child"}}`)); err != nil {
			t.Fatal(err)
		}
		child, err = client.Resume(ctx, start)
		if err != nil {
			t.Fatal(err)
		}
		defer client.Stop(context.Background(), &api.Control{SessionId: child.Id, RunId: child.RunId, ClientId: "cleanup-fork"})
		if child.RunId == "" || child.RunId == source.RunId || child.Id != start.SessionId {
			t.Fatal("start did not launch the saved child", child)
		}
		repeated, err = client.ForkSession(ctx, request)
		if err != nil || repeated.Id != child.Id || repeated.RunId != child.RunId {
			t.Fatal("fork retry replaced the started child", repeated, err)
		}
		if _, err := client.Send(ctx, &api.Input{SessionId: child.Id, RunId: child.RunId, ClientId: "child-input", Text: "fork-context"}); err != nil {
			t.Fatal(err)
		}
		streamCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		stream, err := client.Watch(streamCtx, &api.WatchRequest{SessionId: child.Id, AfterSeq: child.LastSeq})
		if err != nil {
			t.Fatal(err)
		}
		for {
			event, err := stream.Recv()
			if err != nil {
				t.Fatal(err)
			}
			if event.Kind == "assistant" {
				if event.Text != "inherited hello=true" {
					t.Fatal("native provider context was not forked", event.Text)
				}
				break
			}
		}
		// The resource API is a projection of the journal, caught up by the
		// journal observer rather than by this read. The fork's provider
		// identity is journaled before the reply waited for above
		// (internal/supervisor/supervisor.go:568 emits vendor, then the
		// message's own events), so it is on its way; asking for it in the
		// same instant is asking a projection to be synchronous. See cxz#212.
		if !testwait.Until(t, func() bool {
			var got *api.Session
			if got, err = client.Get(ctx, &api.SessionRef{Id: child.Id}); err == nil {
				child = got
			}
			return err == nil && child.VendorId != "" && child.VendorId != source.VendorId
		}) {
			t.Fatal("child reused provider identity", child, err)
		}
		parent, err := client.History(ctx, &api.WatchRequest{SessionId: source.Id, Limit: 1000})
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range parent.Events {
			if event.Kind == "input" && event.Text == "fork-context" {
				t.Fatal("child input leaked into parent")
			}
		}
		if _, err := client.Stop(ctx, &api.Control{SessionId: child.Id, RunId: child.RunId, ClientId: "stop-fork"}); err != nil {
			t.Fatal(err)
		}
		resumed, err := client.Resume(ctx, &api.Control{SessionId: child.Id, RunId: child.RunId, ClientId: "resume-fork"})
		if err != nil {
			t.Fatal(err)
		}
		if resumed.VendorId != child.VendorId {
			t.Fatal("resume forked again", resumed)
		}
		child = resumed
		if _, err := client.EraseSession(ctx, &api.SessionEraseInput{SessionId: child.Id}); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("switch account keeps the conversation", func(t *testing.T) {
		source := get()
		child, err := client.ForkSession(ctx, &api.SessionForkInput{SessionId: source.Id, RunId: source.RunId, ClientId: core.ID()})
		if err != nil {
			t.Fatal(err)
		}
		defer client.EraseSession(context.Background(), &api.SessionEraseInput{SessionId: child.Id})
		if err = client.EnsureAccount(ctx, "test-claude-2", "claude", accounts.ProjectLocalOAuth); err != nil {
			t.Fatal(err)
		}
		// The answer, and the cursor after it. A session's own LastSeq moves with
		// its state, not with every event, so right after an answer it can still
		// be from before it, and a watch from there would answer with it again.
		ask := func(session *api.Session, after uint64, text string) (string, uint64) {
			t.Helper()
			streamCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
			defer cancel()
			stream, err := client.Watch(streamCtx, &api.WatchRequest{SessionId: session.Id, AfterSeq: after})
			if err != nil {
				t.Fatal(err)
			}
			if _, err = client.Send(ctx, &api.Input{SessionId: session.Id, RunId: session.RunId, ClientId: core.ID(), Text: text}); err != nil {
				t.Fatal(err)
			}
			for {
				event, err := stream.Recv()
				if err != nil {
					t.Fatal(err)
				}
				if event.Kind == "assistant" {
					return event.Text, event.Seq
				}
			}
		}
		// Switch, then start under the new account's own login.
		run := func(alias string) *api.Session {
			t.Helper()
			switched, err := client.SwitchSessionAccount(ctx, &api.SessionAccountInput{SessionId: child.Id, Account: alias})
			if err != nil {
				t.Fatal(err)
			}
			if switched.Account != alias || switched.AuthBinding == "" {
				t.Fatal("switch did not rebind the session", switched)
			}
			start := &api.Control{SessionId: child.Id, RunId: switched.RunId, ClientId: core.ID()}
			_, err = client.Resume(ctx, start)
			details := status.Convert(err).Details()
			if status.Code(err) != codes.FailedPrecondition || len(details) != 1 {
				t.Fatal("the new account must ask for its own login", err)
			}
			if info, ok := details[0].(*errdetails.ErrorInfo); !ok || info.Reason != "PROJECT_LOGIN_REQUIRED" || info.Metadata["account"] != alias || info.Metadata["session_key"] != child.CreateId {
				t.Fatal("login challenge named the wrong account", err)
			}
			if err = accounts.Install(accounts.SessionRoot(state, child.CreateId), alias, "claude", []byte(`{"claudeAiOauth":{"accessToken":"synthetic-`+alias+`"}}`)); err != nil {
				t.Fatal(err)
			}
			started, err := client.Resume(ctx, start)
			if err != nil {
				t.Fatal(err)
			}
			text, seq := ask(started, started.LastSeq, "account-context")
			if !strings.HasPrefix(text, "profile="+alias+" ") {
				t.Fatal("agent did not run under the new account", text)
			}
			current, err := client.Get(ctx, &api.SessionRef{Id: child.Id})
			if err != nil {
				t.Fatal(err)
			}
			if text, _ = ask(current, seq, "fork-context"); text != "inherited hello=true" {
				t.Fatal("native conversation did not follow the account", text)
			}
			return current
		}
		// A fork that never ran carries its snapshot of the parent's transcript.
		running := run("test-claude-2")
		if _, err = client.SwitchSessionAccount(ctx, &api.SessionAccountInput{SessionId: child.Id, Account: "test-claude"}); status.Code(err) != codes.FailedPrecondition {
			t.Fatal("switched a running session", err)
		}
		if _, err = client.Stop(ctx, &api.Control{SessionId: child.Id, RunId: running.RunId, ClientId: core.ID()}); err != nil {
			t.Fatal(err)
		}
		// A session that ran carries its own provider identity back.
		running = run("test-claude")
		client.Stop(ctx, &api.Control{SessionId: child.Id, RunId: running.RunId, ClientId: core.ID()})
	})
	if v, e := client.Send(ctx, r); e != nil || v.Status != "accepted" {
		t.Fatalf("retry: %v %v", v, e)
	}
	r.Text = "different"
	if _, e = client.Send(ctx, r); e == nil {
		t.Fatal("conflicting retry accepted")
	}
	// Native context/compaction traverse payday Send, runtime RPC and the
	// supervisor protocol; compaction must never erase the cxz journal.
	beforeContext := get().LastSeq
	send("/context")
	readUntil(beforeContext, func(v *api.Event) bool { return v.Kind == "assistant" && strings.Contains(v.Text, "Context fixture") })
	await("idle")
	beforeCompact := get().LastSeq
	send("/compact")
	readUntil(beforeCompact, func(v *api.Event) bool { return v.Kind == "compact" })
	await("idle")
	postCompact, err := client.History(ctx, &api.WatchRequest{SessionId: id})
	if err != nil {
		t.Fatal(err)
	}
	background, err := client.Background(ctx, &api.SessionRef{Id: id})
	if err != nil || background.LastSeq < beforeCompact || !json.Valid(background.Data) {
		t.Fatal("background snapshot RPC", background, err)
	}
	hello, quota := false, false
	for _, event := range postCompact.Events {
		if event.Kind == "input" && event.Text == "hello" {
			hello = true
		}
		if event.Kind == "usage" && event.Text == "get_usage" {
			quota = true
		}
	}
	if !hello || !quota {
		t.Fatal("journal or quota missing after compaction")
	}
	if get().PermissionMode != "full" {
		t.Fatal("new session must default to full")
	}
	beforeDefaultApproval := get().LastSeq
	send("approval default-full")
	readUntil(beforeDefaultApproval, func(v *api.Event) bool { return v.Kind == "turn_end" })
	s = await("idle")
	if _, err := client.Permission(ctx, &api.PermissionInput{SessionId: id, RunId: s.RunId, ClientId: core.ID(), Mode: "ask"}); err != nil {
		t.Fatal(err)
	}
	send("approval allow")
	s = await("waiting_input")
	if len(s.Pending) != 1 {
		t.Fatal("missing approval")
	}
	reply := &api.Answer{SessionId: id, RunId: s.RunId, ClientId: core.ID(), RequestId: s.Pending[0].RequestId, Allow: true}
	if _, e = client.Reply(ctx, reply); e != nil {
		t.Fatal(e)
	}
	await("idle")
	if _, e = client.Reply(ctx, reply); e != nil {
		t.Fatal("idempotent approval retry", e)
	}
	reply.ClientId = core.ID()
	if _, e = client.Reply(ctx, reply); e == nil {
		t.Fatal("stale approval accepted")
	}
	send("approval deny")
	s = await("waiting_input")
	if _, e = client.Reply(ctx, &api.Answer{SessionId: id, RunId: s.RunId, ClientId: core.ID(), RequestId: s.Pending[0].RequestId}); e != nil {
		t.Fatal(e)
	}
	await("idle")
	send("question")
	s = await("waiting_input")
	a := &api.Answer{SessionId: id, RunId: s.RunId, ClientId: core.ID(), RequestId: s.Pending[0].RequestId, Allow: true}
	if _, e = client.Reply(ctx, a); e == nil {
		t.Fatal("empty question answer accepted")
	}
	a.AnswersJson = `{"Choose a color":"Blue"}`
	if _, e = client.Reply(ctx, a); e != nil {
		t.Fatal(e)
	}
	await("idle")
	send("question")
	s = await("waiting_input")
	structured := &api.Answer{SessionId: id, RunId: s.RunId, ClientId: core.ID(), RequestId: s.Pending[0].RequestId, Allow: true, AnswersJson: `{"Choose a color":{"selected":[],"other":"  custom, color  "}}`}
	if _, err := client.Reply(ctx, structured); err != nil {
		t.Fatal("structured reply through server/runtime", err)
	}
	await("idle")
	if _, err := client.Reply(ctx, structured); err != nil {
		t.Fatal("structured reply retry", err)
	}
	// A message sent into a running turn waits in cxz until the agent can take
	// it. The slot belongs to the session, not to a frontend, so it comes back
	// over the resource API and any client sees the same one waiting.
	beforeQueue := get().LastSeq
	release := filepath.Join(work, "release")
	send("hold") // until release is there, so the turn outlasts what is asked of it
	s = await("working")
	queued := &api.Input{SessionId: id, RunId: s.RunId, ClientId: core.ID(), Text: "sent mid turn"}
	if v, e := client.Send(ctx, queued); e != nil || v.GetStatus() != "queued" {
		t.Fatalf("mid-turn send: %v %v", v, e)
	}
	awaitQueued := func(want string) {
		t.Helper()
		if !testwait.Until(t, func() bool { return get().Queued == want }) {
			t.Fatalf("the waiting message is %q, want %q", get().Queued, want)
		}
	}
	awaitQueued("sent mid turn")
	// One slot, so the second message is refused rather than silently dropped.
	if _, e = client.Send(ctx, &api.Input{SessionId: id, RunId: s.RunId, ClientId: core.ID(), Text: "and another"}); e == nil {
		t.Fatal("a second message was accepted into a full slot")
	}
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	readUntil(beforeQueue, func(v *api.Event) bool { return v.Kind == "input" && v.Text == "sent mid turn" })
	await("idle")
	awaitQueued("")
	send("wait")
	s = await("working")
	// Cancelling takes the message back before the agent ever sees it.
	if v, e := client.Send(ctx, &api.Input{SessionId: id, RunId: s.RunId, ClientId: core.ID(), Text: "never sent"}); e != nil || v.GetStatus() != "queued" {
		t.Fatalf("queueing before cancel: %v %v", v, e)
	}
	if v, e := client.Send(ctx, &api.Input{SessionId: id, RunId: s.RunId, ClientId: core.ID(), Cancel: true}); e != nil || v.GetStatus() != "accepted" {
		t.Fatalf("cancel: %v %v", v, e)
	}
	awaitQueued("")
	if _, e = client.Send(ctx, &api.Input{SessionId: id, RunId: s.RunId, ClientId: core.ID(), Cancel: true}); e == nil {
		t.Fatal("cancelling nothing reported success")
	}
	if _, e = client.Interrupt(ctx, &api.Control{SessionId: id, RunId: s.RunId, ClientId: core.ID()}); e != nil {
		t.Fatal(e)
	}
	await("idle")
	before := get()
	send("slow")
	killDaemon()
	time.Sleep(2200 * time.Millisecond)
	start()
	s = await("idle")
	if s.RunId != before.RunId {
		t.Fatal("daemon restart replaced agent")
	}
	events := readUntil(before.LastSeq, func(v *api.Event) bool { return v.Kind == "turn_end" })
	found := false
	for _, v := range events {
		if v.Kind == "assistant" && v.Text == "slow complete" {
			found = true
		}
	}
	if !found {
		t.Fatal("lost detached output")
	}
	send("approval recovery")
	s = await("waiting_input")
	old := s
	var p map[string]int
	b, _ := os.ReadFile(filepath.Join(core.Dir(state, id), "pid.json"))
	json.Unmarshal(b, &p)
	syscall.Kill(p["supervisor"], syscall.SIGKILL)
	await("interrupted")
	// As when an idle project's pod was deleted and is started by using it: a
	// new runtime over the same volume, which is asked to resume. What it hands
	// the agent is what the repository has by then.
	killDaemon()
	checkRepository(create.ClientId, "REPOSITORY-FIRST")
	repository("REPOSITORY-SECOND\n")
	start()
	s, e = client.Resume(ctx, &api.Control{SessionId: id, RunId: old.RunId, ClientId: core.ID()})
	if e != nil {
		t.Fatal(e)
	}
	checkInstructions(create.ClientId, "updated instructions")
	checkRepository(create.ClientId, "REPOSITORY-SECOND")
	if s.RunId == old.RunId || s.VendorId != old.VendorId || len(s.Pending) != 0 || s.Model != "fixture-model" || s.Account != "test-claude" {
		t.Fatalf("bad resumed snapshot: %v", s)
	}
	if _, e = client.Reply(ctx, &api.Answer{SessionId: id, RunId: old.RunId, ClientId: core.ID(), RequestId: old.Pending[0].RequestId, Allow: true}); e == nil {
		t.Fatal("prior-run approval accepted")
	}
	time.Sleep(200 * time.Millisecond)
	if get().State != "idle" {
		t.Fatal("auto-replayed old prompt")
	}
	send("after resume")
	await("idle")

	// No TUI or event watcher participates in these approvals. Policy travels
	// through payday and is owned by the independently running supervisor.
	send("approval full-pending")
	s = await("waiting_input")
	enable := &api.PermissionInput{SessionId: id, RunId: s.RunId, ClientId: core.ID(), Mode: "full"}
	if r, err := client.Permission(ctx, enable); err != nil || r.Status != "accepted" {
		t.Fatal("permission RPC", r, err)
	}
	s = await("idle")
	if s.PermissionMode != "full" {
		t.Fatal("policy missing from resource projection")
	}
	if _, err := client.Permission(ctx, enable); err != nil {
		t.Fatal("permission retry", err)
	}
	// Another session can use manual approval independently, even with the same account.
	second, e = client.Resume(ctx, &api.Control{SessionId: second.Id, RunId: second.RunId, ClientId: core.ID()})
	if e != nil {
		t.Fatal(e)
	}
	defer func() {
		var processes map[string]int
		raw, _ := os.ReadFile(filepath.Join(core.Dir(state, second.Id), "pid.json"))
		_ = json.Unmarshal(raw, &processes)
		if processes["agent"] > 0 {
			_ = syscall.Kill(-processes["agent"], syscall.SIGKILL)
		}
		if processes["supervisor"] > 0 {
			_ = syscall.Kill(processes["supervisor"], syscall.SIGKILL)
		}
	}()
	if _, err := client.Permission(ctx, &api.PermissionInput{SessionId: second.Id, RunId: second.RunId, ClientId: core.ID(), Mode: "ask"}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Send(ctx, &api.Input{SessionId: second.Id, RunId: second.RunId, ClientId: core.ID(), Text: "approval isolated"}); err != nil {
		t.Fatal(err)
	}
	var other *api.Session
	testwait.Until(t, func() bool {
		other, _ = client.Get(ctx, &api.SessionRef{Id: second.Id})
		return other != nil && other.State == "waiting_input"
	})
	if other == nil || other.State != "waiting_input" || other.PermissionMode == "full" || len(other.Pending) != 1 {
		t.Fatal("session policy leaked", other)
	}
	if _, err := client.Reply(ctx, &api.Answer{SessionId: other.Id, RunId: other.RunId, ClientId: core.ID(), RequestId: other.Pending[0].RequestId}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Stop(ctx, &api.Control{SessionId: second.Id, RunId: second.RunId, ClientId: core.ID()}); err != nil {
		t.Fatal(err)
	}
	before = get()
	send("approval delayed")
	killDaemon()
	time.Sleep(1100 * time.Millisecond)
	start()
	s = await("idle")
	if s.RunId != before.RunId || s.PermissionMode != "full" {
		t.Fatal("detached policy or process lost")
	}
	detached := readUntil(before.LastSeq, func(e *api.Event) bool { return e.Kind == "turn_end" })
	allowed := false
	for _, e := range detached {
		if e.Kind == "assistant" && e.Text == "approval delayed: allow" {
			allowed = true
		}
	}
	if !allowed {
		t.Fatal("supervisor did not approve with manager and client disconnected")
	}
	// SIGKILL of the supervisor must also cancel a shell grandchild, not only
	// the agent itself. The liveness guardian owns the same process-group boundary.
	before = get()
	send("spawn-child")
	readUntil(before.LastSeq, func(v *api.Event) bool { return v.Kind == "assistant" && v.Text == "child started" })
	s = get()
	b, _ = os.ReadFile(filepath.Join(core.Dir(state, id), "pid.json"))
	json.Unmarshal(b, &p)
	syscall.Kill(p["supervisor"], syscall.SIGKILL)
	await("interrupted")
	time.Sleep(2300 * time.Millisecond)
	if _, e = os.Stat(filepath.Join(work, "orphan.txt")); !os.IsNotExist(e) {
		t.Fatal("shell descendant survived supervisor death")
	}
	if _, e = client.Resume(ctx, &api.Control{SessionId: id, RunId: s.RunId, ClientId: core.ID()}); e != nil {
		t.Fatal(e)
	}
	s = get()
	if s.PermissionMode != "full" {
		t.Fatal("supervisor restart lost permission")
	}
	send("approval after-policy-resume")
	s = await("idle")
	s = get()
	if _, e = client.Stop(ctx, &api.Control{SessionId: id, RunId: s.RunId, ClientId: core.ID()}); e != nil {
		t.Fatal(e)
	}
	stopped := await("stopped")
	// Rebuild SQLite from manifests + journal without losing the transcript.
	killDaemon()
	for _, name := range []string{"cxz.db", "cxz.db-wal", "cxz.db-shm", "resources.db", "resources.db-wal", "resources.db-shm"} {
		path := filepath.Join(state, name)
		if _, e = os.Stat(path); e == nil {
			if e = os.Rename(path, path+".backup"); e != nil {
				t.Fatal(e)
			}
		}
	}
	start()
	restored := get()
	if restored.PermissionMode != "full" {
		t.Fatal("SQLite rebuild lost permission policy")
	}
	if restored.AuthBinding != binding || restored.AuthBackend != accounts.ProjectLocalOAuth {
		t.Fatal("auth strategy lost on reconstruction", restored)
	}
	if restored.LastSeq != stopped.LastSeq || restored.VendorId == "" || !strings.Contains(restored.Workspace, "work") || restored.Account != "test-claude" {
		t.Fatal("bad database reconstruction")
	}
	if duplicate, e := client.Create(ctx, create); e != nil || duplicate.Id != id {
		t.Fatal("create idempotency lost after SQLite reconstruction", e)
	}
	for _, name := range []string{filepath.Join(root, "daemon.log"), filepath.Join(core.Dir(state, id), "supervisor.log"), filepath.Join(core.Dir(state, id), "agent.stderr.log")} {
		b, _ := os.ReadFile(name)
		if strings.Contains(string(b), "WARNING: DATA RACE") {
			t.Fatalf("child process race in %s", name)
		}
	}
	// Logs traverse the public payday API, including on a stopped session.
	for _, project := range []bool{false, true} {
		report, err := client.Logs(ctx, &api.LogsRequest{SessionId: id, Project: project})
		if err != nil || !strings.Contains(report.Text, "supervisor") || !strings.Contains(report.Text, "[permission]") {
			t.Fatalf("logs unavailable: %v %v", report, err)
		}
	}
	if get().LastSeq != restored.LastSeq {
		t.Fatal("reading logs mutated the journal")
	}
	// Retained profiles remain accessible through the public resource API while
	// agents are stopped. Alias resolution must preserve source/target identity.
	memoryPath := "projects/old/memory/MEMORY.md"
	memoryFile := filepath.Join(accounts.Config(accounts.SessionRoot(state, restored.CreateId), restored.Account), memoryPath)
	if e = os.MkdirAll(filepath.Dir(memoryFile), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(memoryFile, []byte("retained note"), 0600); e != nil {
		t.Fatal(e)
	}
	memory, e := client.Memory(ctx, &api.MemoryRequest{SessionId: restored.Alias, Path: memoryPath})
	if e != nil {
		t.Fatal(e)
	}
	var memoryPage memoryview.Page
	if e = json.Unmarshal(memory.Data, &memoryPage); e != nil || memoryPage.Content != "retained note" {
		t.Fatal(memoryPage, e)
	}
	if _, e = client.CopyMemory(ctx, &api.CopyMemoryRequest{SessionId: restored.Alias, Path: memoryPath, TargetId: second.Id, TargetPath: "projects/renamed/memory/MEMORY.md"}); e != nil {
		t.Fatal(e)
	}
	memory, e = client.Memory(ctx, &api.MemoryRequest{SessionId: second.Id, Path: "projects/renamed/memory/MEMORY.md"})
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(memory.Data, &memoryPage); e != nil || memoryPage.Content != "retained note" {
		t.Fatal(memoryPage, e)
	}
	if get().LastSeq != restored.LastSeq || get().VendorId != restored.VendorId {
		t.Fatal("memory browsing/copy changed conversation identity")
	}
	// Delete a live session through payday, then restart without resurrecting it.
	if _, e = client.Resume(ctx, &api.Control{SessionId: id, RunId: restored.RunId, ClientId: core.ID()}); e != nil {
		t.Fatal(e)
	}
	// Size-based retention runs in the real supervisor after completed turns,
	// without stopping the provider. A runtime and supervisor restart must retain
	// provider identity, profile data and deduplication of a now-pruned command.
	await("idle")
	one := 1
	if e = historypolicy.Save(state, historypolicy.Policy{Categories: map[historypolicy.Category]historypolicy.CategoryPolicy{historypolicy.CategoryConversation: {MiB: &one}}}); e != nil {
		t.Fatal(e)
	}
	var prunedRequest *api.Input
	runBeforeRetention := get().RunId
	for i := range 16 {
		request := send("retention " + strings.Repeat("x", 40000))
		if i == 0 {
			prunedRequest = request
		}
		await("idle")
	}
	retained := get()
	if retained.RunId != runBeforeRetention || retained.VendorId != restored.VendorId {
		t.Fatal("pruning restarted or replaced provider", retained)
	}
	history, err := client.History(ctx, &api.WatchRequest{SessionId: id})
	if err != nil || len(history.Events) == 0 || history.Events[0].Kind != core.HistoryTrimmedKind {
		t.Fatal("retention not applied via public RPC", err)
	}
	// Every history boundary marker stands for one trim, so two of them never
	// name the same floor. Counting them would be a different claim and a
	// flaky one: a trim that genuinely happens while the session restarts is
	// allowed to add a marker, and did under load. What is not allowed is the
	// same floor being announced again. See cxz#286.
	boundaries := func() []uint64 {
		t.Helper()
		page, e := client.History(ctx, &api.WatchRequest{SessionId: id, Limit: 1000})
		if e != nil {
			t.Fatal(e)
		}
		var floors []uint64
		seen := map[uint64]bool{}
		for _, v := range page.Events {
			floor := core.HistoryFloor(v.Kind, v.Payload)
			if v.Kind != core.HistoryTrimmedKind {
				continue
			}
			if seen[floor] {
				t.Fatalf("the floor %d is announced more than once: %v", floor, floors)
			}
			seen[floor] = true
			floors = append(floors, floor)
		}
		return floors
	}
	trimmedFloors := boundaries()
	// Idle is visible to projections before the supervisor finishes the atomic
	// checkpoint replacement. Wait for that maintenance transaction to finish.
	//
	// What has to shrink is the records the session keeps, and not the file:
	// SQLite does not hand freed pages back to the filesystem. See cxz#286.
	stored := func() int64 {
		store, err := sessionstore.Open(ctx, sessionstore.Path(core.Dir(state, id)), id, false)
		if err != nil {
			return -1
		}
		defer store.Close()
		events, err := store.Events(ctx)
		if err != nil {
			return -1
		}
		var n int64
		for _, e := range events {
			// The provider's own lines have a budget of their own.
			if c := sessionstore.CategoryOf(e); c == historypolicy.CategoryConversation || c == historypolicy.CategoryControl {
				n += sessionstore.Size(e)
			}
		}
		return n
	}
	var n int64
	if !testwait.Until(t, func() bool { n = stored(); return n >= 0 && n <= 1<<20 }) {
		logs, _ := os.ReadFile(filepath.Join(core.Dir(state, id), "supervisor.log"))
		var failures []string
		for _, line := range strings.Split(string(logs), "\n") {
			if strings.Contains(line, "history retention") {
				failures = append(failures, line)
			}
		}
		t.Fatal("the conversation did not shrink:", n, failures)
	}
	if _, e = client.Stop(ctx, &api.Control{SessionId: id, RunId: retained.RunId, ClientId: core.ID()}); e != nil {
		t.Fatal(e)
	}
	retained = await("stopped")
	killDaemon()
	start()
	if _, e = client.Resume(ctx, &api.Control{SessionId: id, RunId: retained.RunId, ClientId: core.ID()}); e != nil {
		t.Fatal(e)
	}
	afterRetention := await("idle")
	if afterRetention.VendorId != retained.VendorId || afterRetention.PermissionMode != retained.PermissionMode {
		t.Fatal("checkpoint lost resume state")
	}
	// Coming back says nothing new about the floor. The head checkpoint is the
	// boundary every reader renders, and announcing it again on each start
	// appended one more marker to the conversation every time -- thirteen for
	// one floor in a session that had restarted that often, stacked among the
	// newest messages. See cxz#286.
	floors := boundaries()
	if len(floors) < len(trimmedFloors) {
		t.Fatalf("a restart lost a history boundary: %v then %v", trimmedFloors, floors)
	}
	if receipt, e := client.Send(ctx, prunedRequest); e != nil || receipt.Status != "accepted" {
		t.Fatal("pruned request duplicate was not recognized", receipt, e)
	}
	if contents, e := os.ReadFile(memoryFile); e != nil || string(contents) != "retained note" {
		t.Fatal("provider profile changed", e)
	}
	if e = client.DeleteSession(ctx, id); e != nil {
		t.Fatal("delete live session", e)
	}
	if e = client.DeleteSession(ctx, second.Id); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(core.Dir(state, id), "session.json")); !os.IsNotExist(e) {
		t.Fatal("permanent erase retained the session manifest", e)
	}
	killDaemon()
	start()
	remaining, e := client.List(ctx, &api.Empty{})
	if e != nil || len(remaining.Sessions) != 0 {
		t.Fatal("deleted session resurrected after restart", remaining, e)
	}
	if _, e = client.Get(ctx, &api.SessionRef{Id: id}); e == nil {
		t.Fatal("deleted session accessible")
	}
	t.Log("create, conversation, allow/deny/question, interrupt, replay, daemon/supervisor recovery, SQLite rebuild passed")
}

// restoreFormat makes a file this build refuses to write its own again.
func restoreFormat(t *testing.T, dir string) {
	t.Helper()
	db, err := sql.Open("sqlite3", "file:"+sessionstore.Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`UPDATE meta SET value=? WHERE key='compat'`, sessionstore.Compat); err != nil {
		t.Fatal(err)
	}
}
