//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/xlitest"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// What a command does with --endpoint. Every command is in exactly one of these,
// and a new one fails the test below until it is: somebody who names another
// machine is not to have it done on this one, or be told of this one, unnoticed.
var (
	// asksThereWith are the commands that ask the machine that is named, with
	// arguments that get them as far as asking.
	asksThereWith = map[string]string{
		"chat": "lamp",

		"project ls": "", "project set": "--name x web", "project resources": "--limits cpu=2 web",

		"session new": "--account main far::web", "session get": "lamp", "session send": "lamp hello", "session cancel": "lamp",
		"session reply": "lamp request allow", "session interrupt": "lamp", "session resume": "lamp", "session stop": "lamp",
		"session events": "lamp", "session ls": "", "session rename": "lamp desk", "session logs": "lamp", "session erase": "--yes lamp",
		"session export": "lamp", "session import": "--project web --account main ARCHIVE", "session move": "lamp far::web",
		"conversation search": "word",

		"account add": "codex work", "account ls": "", "account get": "main", "account status": "main", "account unpin": "main",
		"account retire": "main", "account restore": "main", "account usage": "", "account logout": "main", "account set": "--auth-backend brokered-access-token main", "binding ls": "main",

		"ai list": "", "ai set": "summary", "ai disable": "summary", "ai models": "main", "ai login": "main", "ai status": "lamp", "ai cancel": "lamp", "ai title": "lamp",
		"mcp list": "", "mcp add": "name MCP", "mcp remove": "x", "mcp enable": "x", "mcp disable": "x", "mcp inherit": "--project web x", "mcp logs": "x", "mcp restart": "x",
		"skill list": "", "skill add": "SKILL", "skill get": "x", "skill remove": "x", "skill enable": "x", "skill disable": "x", "skill inherit": "--project web x", "skill repository": "--project web on",
		"devcontainer render": "web", "devcontainer docker-compose": "web",
		"docker up": "", "docker down": "", "docker status": "", "docker prune": "--yes",
		"manager records ls": "", "manager records set": "work_detail=16",
	}
	// refusesAnother are about the machine they run on, with the arguments that
	// they need to be understood.
	refusesAnother = map[string]string{
		"project up": "", "project recreate": "web", "project remove": "web", "project add": ".", "project erase": "--yes web", "project build": ".",
		"project stop": "web", "project start": "web", "project logs": "web", "project exec": "web -- true", "project shell": "web", "account login": "main",
		"up": "", "down": "web",
		"web up": "", "web down": "", "web status": "", "web serve": "", "web join": "https://hub.example", "web config-editor": "", "web audit": "",
		"expose": "", "expose up": "", "expose down": "", "expose status": "", "expose ca": "", "expose sign": "", "expose revoke": "x",
		"config files": "", "config files ls": "", "config files add": "/a /b", "config files remove": "/b", "config files sync": "",
		"edit share": "x", "edit docker-compose": "",
		"github sync": "", "gitconfig sync": "", "docker sync": "",
		"install": "", "uninstall": "", "purge": "", "use": "",
		"self-update": "", "self-update status": "", "self-update check": "", "self-update enable": "", "self-update disable": "", "self-update apply": "", "self-update retry": "", "self-update mode": "",
		"hub update start": "box", "hub update cancel": "box",
		"manager serve": "", "manager doctor": "", "manager logs": "", "manager update": "image:tag", "manager rollback": "",
		"diag stats": "", "diag calls": "", "diag capture": "",
	}
	// ofThisClient have nothing to do with an installation, so that the endpoint
	// says nothing to them. Why is in the value.
	ofThisClient = map[string]string{
		"connection ls":     "the connections this client has",
		"connection tunnel": "its connection is the argument",
		"connection enroll": "its connection is the argument",
		"connection check":  "its connection is the argument",
		"connection forget": "its connection is the argument",
		"auth login":        "its hub is the argument",
		"auth logout":       "its hub is the argument",
		"auth status":       "its hub is the argument",
		"hub nodes":         "its hub is the argument",
		"hub update status": "its hub is the argument",
		"config show":       "this client's preferences",
		"config set":        "this client's preferences",
		"config unset":      "this client's preferences",
		"edit":              "the file with this client's connections in it",
		"backend ls":        "what this program knows, without asking",
		"completion":        "text for this shell",
		"completion zsh":    "text for this shell",
		"completion bash":   "text for this shell",
		"completion fish":   "text for this shell",
		"version":           "this program",
		"terminal-info":     "this terminal",
	}
	// internal are run by cxz itself, in a container or beside one.
	internal = []string{"wisp", "internal"}
)

// commandsOf is every command under c by its path, but for those that only cxz
// runs.
func commandsOf(c *xli.Command, path ...string) map[string]*xli.Command {
	out := map[string]*xli.Command{}
	for _, sub := range c.Commands {
		if strings.HasPrefix(sub.Name, "_") || slices.Contains(internal, sub.Name) && len(path) == 0 {
			continue
		}
		at := append(slices.Clone(path), sub.Name)
		out[strings.Join(at, " ")] = sub
		maps.Copy(out, commandsOf(sub, at...))
	}
	return out
}

// beginningOfAnArchive is what is read of one before asking where it goes.
func beginningOfAnArchive(t *testing.T) string {
	t.Helper()
	var out strings.Builder
	w := sessionarchive.NewFileWriter(&out)
	// The last one is long enough for the ones before it not to be held back.
	for _, frame := range []*resource.Archive{
		resource.Archive_builder{Header: resource.ArchiveHeader_builder{Version: ptr(uint32(sessionarchive.Version)), Manifest: []byte(`{"kind":"claude"}`)}.Build()}.Build(),
		resource.Archive_builder{Account: resource.ArchiveAccount_builder{Alias: ptr("main")}.Build()}.Build(),
		resource.Archive_builder{Account: resource.ArchiveAccount_builder{Name: ptr(strings.Repeat("x", 8<<10))}.Build()}.Build(),
	} {
		if err := w.Write(frame); err != nil {
			t.Fatal(err)
		}
	}
	return out.String()
}

func TestEveryCommandHonoursAnEndpointOrRefusesIt(t *testing.T) {
	t.Setenv("CXZ_ENDPOINT", "")
	t.Setenv("CXZ_TOKEN_FILE", "")
	t.Setenv("CXZ_PROJECT_ID", "")
	// One that does neither gets nowhere here: no Docker, no agent, no editor.
	t.Setenv("PATH", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	work := t.TempDir()
	t.Chdir(work)
	skill := filepath.Join(work, "skill")
	if err := os.Mkdir(skill, 0700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{
		filepath.Join(skill, "SKILL.md"): "---\nname: skill\ndescription: x\n---\n",
		filepath.Join(work, "mcp.json"):  `{"command":"x"}`,
		filepath.Join(work, "archive"):   beginningOfAnArchive(t),
	} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files := strings.NewReplacer("SKILL", skill, "MCP", filepath.Join(work, "mcp.json"), "ARCHIVE", filepath.Join(work, "archive"))

	seen := map[string]bool{}
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		var mu sync.Mutex
		var calls []string
		take := func() []string {
			mu.Lock()
			defer mu.Unlock()
			out := calls
			calls = nil
			return out
		}
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		g := grpc.NewServer(grpc.UnknownServiceHandler(func(_ any, s grpc.ServerStream) error {
			method, _ := grpc.MethodFromServerStream(s)
			mu.Lock()
			calls = append(calls, method)
			mu.Unlock()
			return status.Error(codes.PermissionDenied, "asked")
		}))
		go g.Serve(l)
		t.Cleanup(g.Stop)
		state := t.TempDir()
		if err = os.WriteFile(filepath.Join(state, "token"), []byte(strings.Repeat("t", 32)), 0600); err != nil {
			t.Fatal(err)
		}
		body, _ := json.Marshal(map[string]any{"connections": map[string]any{"far": map[string]string{"target": "tcp://" + l.Addr().String(), "token_file": "token"}}})
		if err = os.WriteFile(settings.Path(state), body, 0600); err != nil {
			t.Fatal(err)
		}
		run := func(args ...string) error {
			args = append([]string{"--endpoint", "far"}, args...)
			if args[2] != "chat" {
				return xlitest.Run(t, newRoot(state), args...).Err
			}
			_, err := onPty(t, func(ctx context.Context, tty *os.File) error {
				ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
				defer cancel()
				root := newRoot(state)
				root.ReadCloser, root.Writer, root.ErrWriter = tty, tty, tty
				return root.Run(ctx, args)
			}, func(*os.File, string) bool { return true })
			return err
		}
		for path, c := range commandsOf(newRoot(state)) {
			seen[path] = true
			there, asks := asksThereWith[path]
			here, refuses := refusesAnother[path]
			_, client := ofThisClient[path]
			switch n := len(slices.DeleteFunc([]bool{asks, refuses, client}, func(is bool) bool { return !is })); {
			case n > 1:
				t.Errorf("cxz %s is in %d of the lists", path, n)
			case n == 0 && len(c.Commands) > 0:
				// A group of commands of its own accord only prints its help.
				if got := xlitest.Run(t, newRoot(state), append([]string{"--endpoint", "far"}, strings.Fields(path)...)...); got.Err != nil || !strings.Contains(got.Stdout, "Usage:") || len(take()) != 0 {
					t.Errorf("cxz %s does something of itself; say what it does with --endpoint: %v", path, got.Err)
				}
			case n == 0:
				t.Errorf("cxz %s is new: does it ask the machine that --endpoint names, or refuse it (see guardHere)?", path)
			case asks:
				err := run(append(strings.Fields(path), strings.Fields(files.Replace(there))...)...)
				if len(take()) == 0 {
					t.Errorf("cxz %s asked nothing of the machine that was named: %v", path, err)
				}
			case refuses:
				err := run(append(strings.Fields(path), strings.Fields(here)...)...)
				if asked := take(); err == nil || !strings.Contains(err.Error(), "CXZ_ENDPOINT) names far") || len(asked) != 0 {
					t.Errorf("cxz %s did not refuse another machine: %v, %v", path, err, asked)
				}
			}
		}
	})
	for _, list := range []map[string]string{asksThereWith, refusesAnother, ofThisClient} {
		for path := range list {
			if !seen[path] {
				t.Errorf("there is no cxz %s", path)
			}
		}
	}
}
