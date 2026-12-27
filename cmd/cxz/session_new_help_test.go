//go:build !windows

package main

import (
	"strings"
	"testing"

	"github.com/lesomnus/xli/xlitest"
)

// An account logs in once unless it was set otherwise, so the help must not
// promise a login at every new session.
func TestSessionNewHelpTellsWhichSessionsLogIn(t *testing.T) {
	got := xlitest.Run(t, newRoot(t.TempDir()), "session", "new", "--help")
	text := strings.Join(strings.Fields(got.Stdout+got.Stderr), " ")
	if strings.Contains(text, "A new Claude session has a login of its own") || !strings.Contains(text, "cxz account login ACCOUNT") || !strings.Contains(text, "set to log in with each session") {
		t.Fatal(got.Err, text)
	}
}
