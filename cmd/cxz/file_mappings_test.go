//go:build !windows

package main

import (
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/xli/xlitest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFileMappingsOfflineValidation(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(t.TempDir(), "CLAUDE.md")
	if err := os.WriteFile(src, []byte("instructions"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", src, "relative"}, {"add", "--agent", "unknown", src, "${AGENT_CONFIG_DIR}/CLAUDE.md"}, {"add", src + "-missing", "${AGENT_CONFIG_DIR}/CLAUDE.md"}} {
		got := xlitest.Run(t, newRoot(root), append([]string{"config", "files"}, args...)...)
		if got.Err == nil {
			t.Fatal("accepted", args)
		}
	}
	cfg, err := settings.Load(root)
	if err != nil || len(cfg.Files) != 0 {
		t.Fatal("invalid mapping changed settings", err)
	}
	got := xlitest.Run(t, newRoot(root), "config", "files", "ls")
	if got.Err != nil {
		t.Fatal(got.Err)
	}
	// Help documents the variables without opening a connection.
	got = xlitest.Run(t, newRoot(root), "config", "files", "add", "--help")
	if got.Err != nil || !strings.Contains(got.Stdout, "DST") {
		t.Fatal(got)
	}
}

func TestFileMappingsListAndRemove(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(t.TempDir(), "CLAUDE.md")
	if err := os.WriteFile(src, []byte("instructions"), 0600); err != nil {
		t.Fatal(err)
	}
	const dst = "${AGENT_CONFIG_DIR}/CLAUDE.md"
	run := func(args ...string) xlitest.Result {
		return xlitest.Run(t, newRoot(root), append([]string{"config", "files"}, args...)...)
	}
	mappings := func() int {
		cfg, err := settings.Load(root)
		if err != nil {
			t.Fatal(err)
		}
		return len(cfg.Files)
	}
	// Saved here; publishing fails without a manager.
	run("add", "--agent", "claude", src, dst)
	run("add", "--agent", "codex", src, dst)
	if got := run("ls"); got.Err != nil || !strings.Contains(got.Stdout, "SRC") || !strings.Contains(got.Stdout, dst) || !strings.Contains(got.Stdout, "claude") {
		t.Fatal(got)
	}
	if run("remove", "--agent", "codex", dst); mappings() != 1 {
		t.Fatal("removed", 2-mappings())
	}
	if run("remove", dst); mappings() != 0 {
		t.Fatal("a mapping for one agent was not removed")
	}
	if got := run("ls"); got.Err != nil || !strings.Contains(got.Stdout, "No results.") {
		t.Fatal(got)
	}
	if got := run("remove", dst); got.Err == nil || !strings.Contains(got.Err.Error(), "not found") {
		t.Fatal(got)
	}
}
