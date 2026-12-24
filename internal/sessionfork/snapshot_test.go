package sessionfork

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestATranscriptIsCopiedAsFarAsItWasScanned(t *testing.T) {
	base := t.TempDir()
	source := filepath.Join(base, "source")
	files := map[string]string{"w/v.jsonl": "one\n", "w/v/subagents/a.jsonl": "sub\n", "w/memory/notes.md": "old"}
	write := func(relative, content string) {
		t.Helper()
		path := filepath.Join(source, filepath.FromSlash(relative))
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for relative, content := range files {
		write(relative, content)
	}
	scanned, err := scanHistory(source, "v")
	if err != nil {
		t.Fatal(err)
	}
	// Appended to, begun, and replaced after the scan.
	write("w/v.jsonl", "one\ntwo\n")
	write("w/v/subagents/a.jsonl", "sub\nmore\n")
	write("w/v/subagents/late.jsonl", "late\n")
	write("w/memory/notes.md", "new and longer")
	target := filepath.Join(base, "target")
	if _, err = copyHistory(context.Background(), scanned, target, "v", nil); err != nil {
		t.Fatal(err)
	}
	files["w/memory/notes.md"] = "new and longer"
	for relative, content := range files {
		if b, err := os.ReadFile(filepath.Join(target, filepath.FromSlash(relative))); err != nil || string(b) != content {
			t.Fatalf("%s: %q %v", relative, b, err)
		}
	}
	if _, err = os.Stat(filepath.Join(target, "w", "v", "subagents", "late.jsonl")); !os.IsNotExist(err) {
		t.Fatal("a file begun after the scan was copied:", err)
	}

	write("w/v.jsonl", "")
	if _, err = copyHistory(context.Background(), scanned, filepath.Join(base, "again"), "v", nil); err == nil {
		t.Fatal("a transcript that was rewritten was taken for the snapshot")
	}
}

func TestTimingNamesThePhasesOfAFailedFork(t *testing.T) {
	timing := NewTiming()
	timing.Phase("copy")()
	line := timing.Line("parent", "child", errors.New("disk is full"))
	for _, want := range []string{"parent -> child", "failed", "copy=", "total=", "disk is full"} {
		if !strings.Contains(line, want) {
			t.Fatal(want, "is missing from", line)
		}
	}
	var none *Timing
	none.Phase("copy")()
}
