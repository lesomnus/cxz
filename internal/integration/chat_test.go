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
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "CXZ_ENDPOINT=")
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
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(30 * time.Millisecond) {
		if ok(s.text()) {
			return
		}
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
	case <-time.After(10 * time.Second):
		s.t.Fatal("Ctrl-D did not leave the conversation:\n" + s.text())
	}
}

// From the list to a conversation and back, as a person at a terminal does it.
func TestChatOnATerminal(t *testing.T) {
	t.Setenv("CXZ_PROJECT_ID", "")
	t.Setenv("CXZ_ENDPOINT", "")
	root, err := os.MkdirTemp("", "cxz-it-")
	if err != nil {
		t.Fatal(err)
	}
	// Cleanups run last first, and stopping the sessions needs what is in here.
	t.Cleanup(func() { os.RemoveAll(root) })
	bin, fake := filepath.Join(root, "cxz"), filepath.Join(root, "fake")
	for out, pkg := range map[string]string{bin: "./cmd/cxz", fake: "./internal/testagent"} {
		build := exec.Command("go", "build", "-o", out, pkg)
		build.Dir = "../.."
		if b, err := build.CombinedOutput(); err != nil {
			t.Fatalf("build: %s %v", b, err)
		}
	}
	state, work := filepath.Join(root, "state"), filepath.Join(root, "shelf")
	os.Mkdir(work, 0700)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Minute)
	defer cancel()

	log, err := os.Create(filepath.Join(root, "daemon.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	daemon := exec.Command(bin, "--state", state, "manager", "serve", "--agent", fake)
	daemon.Stdout, daemon.Stderr = log, log
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { daemon.Process.Kill(); daemon.Wait() })
	conn, err := server.Dial(state)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := resourceclient.New(conn)
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
		if _, err = client.List(ctx, &api.Empty{}); err == nil {
			break
		}
		if time.Now().After(deadline) {
			b, _ := os.ReadFile(log.Name())
			t.Fatalf("daemon failed: %v %s", err, b)
		}
	}
	if err := client.EnsureAccount(ctx, "test-claude", "claude"); err != nil {
		t.Fatal(err)
	}
	open := func(key string) *api.Session {
		t.Helper()
		if err := accounts.Install(accounts.SessionRoot(state, key), "test-claude", "claude", []byte(`{"claudeAiOauth":{"accessToken":"synthetic-test-only"}}`)); err != nil {
			t.Fatal(err)
		}
		s, err := client.Create(ctx, &api.CreateRequest{Workspace: work, ClientId: key, Account: "test-claude"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			var p map[string]int
			b, _ := os.ReadFile(filepath.Join(core.Dir(state, s.Id), "pid.json"))
			json.Unmarshal(b, &p)
			if p["agent"] > 0 {
				syscall.Kill(-p["agent"], syscall.SIGKILL)
			}
			if p["supervisor"] > 0 {
				syscall.Kill(p["supervisor"], syscall.SIGKILL)
			}
		})
		return s
	}
	settled := func(id string, ok func(*api.Session) bool) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			s, err := client.Get(ctx, &api.SessionRef{Id: id})
			if err == nil && ok(s) {
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("session never settled", s, err)
			}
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

	s = openScreen(t, ctx, bin, "--state", state, "chat", "nope")
	if err := <-s.done; err == nil || !strings.Contains(s.text(), `no session "nope"`) {
		t.Fatal(err, s.text())
	}
}
