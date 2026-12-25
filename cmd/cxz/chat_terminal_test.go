//go:build !windows

package main

import (
	"io"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/lesomnus/xli/xlitest"
)

// On a terminal the next thing to go wrong is the name.
func TestChatNamesItCannotFind(t *testing.T) {
	forEachRoot(t, func(t *testing.T, newRoot rootFunc) {
		state := remoteState(t)
		for want, args := range map[string][]string{
			`no session "nope"; list them`:                {"chat", "nope"},
			`unknown connection "mars"`:                   {"chat", "mars::lamp"},
			`no session "work::lamp"`:                     {"chat", "work::lamp"},
			`no session "home::desk"`:                     {"--endpoint", "home", "chat", "desk"},
			`no session "work::nope"`:                     {"--endpoint", "home", "chat", "work::nope"},
			"cxz hub login":                               {"--endpoint", "hub://hub.invalid/box", "chat", "lamp"},
			"unsupported":                                 {"--endpoint", "https://host", "chat", "lamp"},
			`no session "ffffffffffffffffffffffff"; list`: {"chat", "ffffffffffffffffffffffff"},
		} {
			screen, terminal, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			go io.Copy(io.Discard, screen)
			root := newRoot(state)
			root.ReadCloser, root.Writer, root.ErrWriter = terminal, terminal, io.Discard
			if err := root.Run(t.Context(), args); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%v: %v", args, err)
			}
			terminal.Close()
			screen.Close()
		}
		missing := newRoot(t.TempDir())
		screen, terminal, err := pty.Open()
		if err != nil {
			t.Fatal(err)
		}
		defer screen.Close()
		defer terminal.Close()
		missing.ReadCloser, missing.Writer, missing.ErrWriter = terminal, terminal, io.Discard
		if err := missing.Run(t.Context(), []string{"chat", "lamp"}); err == nil || !strings.Contains(err.Error(), "cxz is not installed") {
			t.Error(err)
		}
	})
}

// Every session command that takes one completes it, not only chat.
func TestSessionCommandsCompleteSessions(t *testing.T) {
	state := remoteState(t)
	for _, name := range []string{"get", "send", "stop", "erase", "export"} {
		if got := xlitest.Complete(t, newRoot(state), "session "+name+" "); got.Err != nil || !got.Has("lamp") {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
