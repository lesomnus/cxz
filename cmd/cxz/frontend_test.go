package main

import (
	"encoding/json"
	"testing"

	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/xlitest"
)

type rootFunc func(state string) *xli.Command

// forEachRoot runs a test against this platform's cxz and against the frontend
// that is all of it on Windows. The body's newRoot is the one under test.
func forEachRoot(t *testing.T, test func(t *testing.T, newRoot rootFunc)) {
	t.Run("platform", func(t *testing.T) { test(t, newRoot) })
	t.Run("frontend", func(t *testing.T) {
		test(t, func(state string) *xli.Command { return frontendRoot(state) })
	})
}

func TestFrontendCommands(t *testing.T) {
	root := frontendRoot(t.TempDir())
	for _, path := range [][]string{{"chat"}, {"session", "ls"}, {"connection", "ls"}, {"hub", "nodes"}, {"completion"}} {
		c := root
		for _, name := range path {
			if c = c.Commands.Get(name); c == nil {
				t.Fatal("the frontend lost", path)
			}
		}
	}
	// What needs an installation here is not offered.
	for _, name := range []string{"project", "manager", "install"} {
		if root.Commands.Get(name) != nil {
			t.Error("the frontend has", name)
		}
	}
	if n := len(root.Commands.Get("session").Commands); n != 1 {
		t.Error("the frontend has", n, "session commands")
	}
	if account := root.Commands.Get("account").Commands; len(account) != 1 || account.Get("usage") == nil {
		t.Error("the frontend has", len(account), "account commands")
	}
}

// --format is spelled before or after a command wherever cxz runs.
func TestFormatIsARootOption(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		for _, args := range [][]string{{"--format", "json", "version"}, {"--format", "json", "connection", "ls"}} {
			if got := xlitest.Run(t, newRoot(connectionTestState(t)), args...); got.Err != nil || !json.Valid([]byte(got.Stdout)) {
				t.Errorf("%v: %+v", args, got)
			}
		}
	})
}
