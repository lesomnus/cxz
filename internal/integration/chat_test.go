//go:build !windows

package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
	"github.com/creack/pty"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/server"
	"github.com/lesomnus/cxz/internal/testwait"
)

// screen is cxz running on a terminal of its own.
type screen struct {
	t    *testing.T
	pty  *os.File
	view *vt.SafeEmulator
	done chan error
}

func openScreen(t *testing.T, ctx context.Context, bin string, args ...string) *screen {
	t.Helper()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "CXZ_ENDPOINT=",
		// A sound cut off by leaving stays behind as a file.
		"TMPDIR="+t.TempDir())
	file, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 40, Cols: 120})
	if err != nil {
		t.Fatal(err)
	}
	s := &screen{t: t, pty: file, view: vt.NewSafeEmulator(120, 40), done: make(chan error, 1)}
	// The emulator answers what a program asks a terminal; those go back in.
	go func() {
		b := make([]byte, 1024)
		for {
			n, err := s.view.Read(b)
			if err != nil {
				return
			}
			file.Write(b[:n])
		}
	}()
	go func() {
		b := make([]byte, 32<<10)
		for {
			n, err := file.Read(b)
			s.view.Write(b[:n])
			if err != nil {
				s.done <- cmd.Wait()
				return
			}
		}
	}()
	t.Cleanup(func() {
		cmd.Process.Kill()
		file.Close()
		// The emulator's own Close races with the reader above; ending what it
		// reads from stops it all the same.
		if replies, ok := s.view.InputPipe().(io.Closer); ok {
			replies.Close()
		}
	})
	return s
}
func (s *screen) text() string { return ansi.Strip(s.view.Render()) }
func (s *screen) wait(what string, ok func(string) bool) {
	s.t.Helper()
	if testwait.Until(s.t, func() bool { return ok(s.text()) }) {
		return
	}
	s.t.Fatalf("%s never came:\n%s", what, s.text())
}
func (s *screen) leave() {
	s.t.Helper()
	s.pty.Write([]byte{4})
	select {
	case err := <-s.done:
		if err != nil {
			s.t.Fatalf("left with %v:\n%s", err, s.text())
		}
	case <-testwait.Context(s.t).Done():
		s.t.Fatal("Ctrl-D did not leave the conversation:\n" + s.text())
	}
}

// daemon is an installation in a directory of its own, with an agent that is
// not a vendor's.
type daemon struct {
	root, state, work, bin, fake string
	client                       *resourceclient.Client
}

func startDaemon(t *testing.T, ctx context.Context) *daemon {
	t.Helper()
	t.Setenv("CXZ_PROJECT_ID", "")
	t.Setenv("CXZ_ENDPOINT", "")
	root := ownedRoot(t, "cxz-it-")
	d := &daemon{root: root, state: filepath.Join(root, "state"), work: filepath.Join(root, "shelf"), bin: filepath.Join(root, "cxz"), fake: filepath.Join(root, "fake")}
	for out, pkg := range map[string]string{d.bin: "./cmd/cxz", d.fake: "./internal/testagent"} {
		build := exec.Command("go", "build", "-o", out, pkg)
		build.Dir = "../.."
		if b, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build: %s %v", b, err)
		}
	}
	os.Mkdir(d.work, 0700)
	log, err := os.Create(filepath.Join(root, "daemon.log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	process := exec.Command(d.bin, "--state", d.state, "manager", "serve", "--agent", d.fake)
	process.Stdout, process.Stderr = log, log
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { process.Process.Kill(); process.Wait() })
	conn, err := server.Dial(d.state)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	d.client = resourceclient.New(conn)
	if !testwait.Until(t, func() bool { _, err = d.client.List(ctx, &api.Empty{}); return err == nil }) {
		b, _ := os.ReadFile(log.Name())
		t.Fatalf("daemon failed: %v %s", err, b)
	}
	if err := d.client.EnsureAccount(ctx, "test-claude", "claude", accounts.ProjectLocalOAuth); err != nil {
		t.Fatal(err)
	}
	return d
}

// endWith stops a session's processes, which outlive the daemon, with the test.
func (d *daemon) endWith(t *testing.T, id string) {
	t.Cleanup(func() {
		var p map[string]int
		b, _ := os.ReadFile(filepath.Join(core.Dir(d.state, id), "pid.json"))
		json.Unmarshal(b, &p)
		if p["agent"] > 0 {
			syscall.Kill(-p["agent"], syscall.SIGKILL)
		}
		if p["supervisor"] > 0 {
			syscall.Kill(p["supervisor"], syscall.SIGKILL)
		}
	})
}

// From the list to a conversation and back, as a person at a terminal does it.
func TestChatOnATerminal(t *testing.T) {
	ctx := testwait.ContextFor(t, 9*time.Minute)
	d := startDaemon(t, ctx)
	bin, state, work, client := d.bin, d.state, d.work, d.client
	open := func(key string) *api.Session {
		t.Helper()
		if err := accounts.Install(accounts.SessionRoot(state, key), "test-claude", "claude", []byte(`{"claudeAiOauth":{"accessToken":"synthetic-test-only"}}`)); err != nil {
			t.Fatal(err)
		}
		s, err := client.Create(ctx, &api.CreateRequest{Workspace: work, ClientId: key, Account: "test-claude"})
		if err != nil {
			t.Fatal(err)
		}
		d.endWith(t, s.Id)
		return s
	}
	settled := func(id string, ok func(*api.Session) bool) {
		t.Helper()
		var s *api.Session
		var err error
		if !testwait.Until(t, func() bool {
			s, err = client.Get(ctx, &api.SessionRef{Id: id})
			return err == nil && ok(s)
		}) {
			t.Fatal("session never settled", s, err)
		}
	}
	say := func(s *api.Session, i int, text string) {
		t.Helper()
		if _, err := client.Send(ctx, &api.Input{SessionId: s.Id, RunId: s.RunId, ClientId: fmt.Sprint("say-", s.Id, i), Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	idle := func(s *api.Session) bool { return s.State == "idle" }
	talk, other := open("talk"), open("other")
	settled(talk.Id, idle)
	settled(other.Id, idle)
	for i := range 14 {
		say(talk, i, fmt.Sprintf("line-%02d", i))
		settled(talk.Id, idle)
	}
	var early uint64
	events, err := client.History(ctx, &api.WatchRequest{SessionId: talk.Id})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events.Events {
		if e.Kind == "assistant" && e.Text == "echo: line-03" {
			early = e.Seq
		}
	}
	if early == 0 {
		t.Fatal("no event to open at")
	}
	say(other, 0, "question")
	settled(other.Id, func(s *api.Session) bool { return len(s.Pending) > 0 })

	list := func(args ...string) [][]string {
		t.Helper()
		out, err := exec.CommandContext(ctx, bin, append([]string{"--state", state, "session", "ls", "--format", "tsv"}, args...)...).Output()
		if err != nil {
			t.Fatal(err)
		}
		var rows [][]string
		for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
			rows = append(rows, strings.Split(line, "\t"))
		}
		return rows
	}
	rows := list()
	if len(rows) != 2 || rows[0][0] != other.Id || rows[0][5] != "question" || rows[1][0] != talk.Id || rows[1][5] != "" || rows[1][2] != "shelf" {
		t.Fatalf("%q", rows)
	}

	// By the first column, at the end of the conversation.
	s := openScreen(t, ctx, bin, "--state", state, "chat", rows[1][0])
	s.wait("the conversation", func(v string) bool { return strings.Contains(v, "echo: line-13") })
	s.pty.Write([]byte("from the terminal"))
	s.wait("the draft", func(v string) bool { return strings.Contains(v, "from the terminal") })
	s.pty.Write([]byte("\x1b[13;5u")) // Ctrl+Enter
	s.wait("the answer", func(v string) bool { return strings.Contains(v, "echo: from the terminal") })
	s.leave()
	if s, err := client.Get(ctx, &api.SessionRef{Id: talk.Id}); err != nil || s.State != "idle" {
		t.Fatal("leaving the conversation ended it", s, err)
	}

	// What was not sent is there the next time, for this session alone.
	s = openScreen(t, ctx, bin, "--state", state, "chat", talk.Alias)
	s.wait("the conversation", func(v string) bool { return strings.Contains(v, "echo: from the terminal") })
	s.pty.Write([]byte("half a thought"))
	s.wait("the draft", func(v string) bool { return strings.Contains(v, "half a thought") })
	s.leave()
	s = openScreen(t, ctx, bin, "--state", state, "chat", other.Alias)
	s.wait("the other session", func(v string) bool { return strings.Contains(v, "question") })
	if strings.Contains(s.text(), "half a thought") {
		t.Fatal("a draft followed to another session:\n" + s.text())
	}
	s.leave()
	s = openScreen(t, ctx, bin, "--state", state, "chat", talk.Id)
	s.wait("the draft again", func(v string) bool { return strings.Contains(v, "half a thought") })
	s.pty.Write([]byte{24}) // Ctrl+X
	s.wait("an empty composer", func(v string) bool { return !strings.Contains(v, "half a thought") })
	s.leave()
	if left, _ := os.ReadDir(filepath.Join(state, "drafts")); len(left) != 0 {
		t.Fatal("a cleared draft was kept", left)
	}

	// By alias, at a position.
	s = openScreen(t, ctx, bin, "--state", state, "chat", "--at", fmt.Sprint(early), talk.Alias)
	s.wait("the position", func(v string) bool {
		return strings.Contains(v, "echo: line-03") && !strings.Contains(v, "echo: line-02") && !strings.Contains(v, "echo: line-13")
	})
	s.leave()

	// The root's own flag, without any configured connection.
	s = openScreen(t, ctx, bin, "--state", state, "--session", talk.Alias)
	s.wait("the session", func(v string) bool { return strings.Contains(v, "echo: from the terminal") })
	s.leave()

	// Without a command there is no screen: the list, and how to open one.
	s = openScreen(t, ctx, bin, "--state", state)
	if err := <-s.done; err != nil {
		t.Fatal(err, s.text())
	}
	if v := s.text(); !strings.Contains(v, talk.Alias) || !strings.Contains(v, other.Alias) || !strings.Contains(v, "cxz chat SESSION") {
		t.Fatal(v)
	}
	listing, err := exec.CommandContext(ctx, bin, "--state", state).CombinedOutput()
	if err != nil || !strings.Contains(string(listing), talk.Alias) || strings.Contains(string(listing), "cxz chat SESSION") {
		t.Fatalf("%v %s", err, listing)
	}

	// Keys and commands of the screens that are gone reach neither the agent
	// nor another session.
	before, err := client.Get(ctx, &api.SessionRef{Id: talk.Id})
	if err != nil {
		t.Fatal(err)
	}
	s = openScreen(t, ctx, bin, "--state", state, "chat", talk.Alias)
	s.wait("the conversation", func(v string) bool { return strings.Contains(v, "echo: from the terminal") })
	for _, gone := range []struct{ keys, notice string }{
		{"\x11", "cxz session ls"},           // Ctrl+Q
		{"\x0e", "cxz session new"},          // Ctrl+N
		{"\x1bOQ", "cxz project set --name"}, // F2
		{"/settings\x13", "cxz --help"},      // Ctrl+S sends
		{"/memory\x13", "shared memory"},
		{"/logs project\x13", "cxz session logs"},
	} {
		s.pty.Write([]byte(gone.keys))
		s.wait(gone.notice, func(v string) bool {
			return strings.Contains(v, gone.notice) && strings.Contains(v, "echo: from the terminal")
		})
		s.pty.Write([]byte{24}) // Ctrl+X
	}
	s.leave()
	if after, err := client.Get(ctx, &api.SessionRef{Id: talk.Id}); err != nil || after.LastSeq != before.LastSeq || after.State != "idle" {
		t.Fatal("a removed key did something", before, after, err)
	}

	s = openScreen(t, ctx, bin, "--state", state, "chat", "nope")
	if err := <-s.done; err == nil || !strings.Contains(s.text(), `no session "nope"`) {
		t.Fatal(err, s.text())
	}
}
