//go:build !windows

package main

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/xlitest"
)

const longMessage = "account work is not logged in; make a token with claude setup-token on a computer with a browser, and give it to cxz account login work"

func statusRoot() *xli.Command {
	root := newRoot("unused")
	root.Commands.Get("account").Commands.Get("status").Handler = onRun(func(_ context.Context, c *xli.Command) error {
		return writeOutput(c, map[string]any{"message": longMessage, "state": "login_required"})
	})
	return root
}

func TestAMessageIsWrittenWhole(t *testing.T) {
	got := xlitest.Run(t, statusRoot(), "account", "status", "work")
	if got.Err != nil || !strings.Contains(got.Stdout, longMessage+"\n") {
		t.Fatal(got.Err, got.Stdout)
	}
	seen, err := onPty(t, func(ctx context.Context, tty *os.File) error {
		if err := pty.Setsize(tty, &pty.Winsize{Rows: 24, Cols: 60}); err != nil {
			return err
		}
		root := statusRoot()
		root.ReadCloser, root.Writer, root.ErrWriter = tty, tty, tty
		return root.Run(ctx, []string{"account", "status", "work"})
	}, func(*os.File, string) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if text := strings.Join(strings.Fields(seen), " "); !strings.Contains(text, longMessage) {
		t.Fatal(seen)
	}
	for line := range strings.SplitSeq(seen, "\n") {
		if len(strings.TrimRight(line, "\r")) > 60 {
			t.Fatalf("wider than the terminal: %q", line)
		}
	}
}

func TestATableIsCutOnlyForATerminal(t *testing.T) {
	var out strings.Builder
	if err := writeTable(&out, []string{"name", "note"}, [][]string{{"a", strings.Repeat("x", 300)}}); err != nil || !strings.Contains(out.String(), strings.Repeat("x", 300)) {
		t.Fatal(err, out.String())
	}
}
