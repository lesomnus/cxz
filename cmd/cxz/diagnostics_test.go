//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/lesomnus/cxz/internal/projectid"
)

func TestProvisionLogOfAProject(t *testing.T) {
	root := t.TempDir()
	write := func(storage, text string) {
		t.Helper()
		dir := filepath.Join(root, "projects", storage)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "provision.log"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	exports := filepath.Join(root, "assets", "exports")
	fresh, exported := projectid.New(), projectid.New()
	legacy := "0123456789abcdef01234567"
	write(fresh, "old\nfresh\n")
	write(exported, "old\nexported\n")
	write(legacy, "old\nlegacy\n")
	if err := os.MkdirAll(filepath.Join(exports, exported), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(legacy, filepath.Join(exports, projectid.Canonical(legacy))); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{fresh: "fresh\n", exported: "exported\n", projectid.Canonical(legacy): "legacy\n"} {
		command, err := provisionLogCommand(root, id, 1)
		if err != nil {
			t.Fatal(id, err)
		}
		out, err := exec.Command(command[0], command[1:]...).CombinedOutput()
		if err != nil || string(out) != want {
			t.Errorf("%s: %q %v", id, out, err)
		}
	}
	for _, id := range []string{"", "..", "../accounts", "$(id)", fresh + "/..", legacy} {
		if command, err := provisionLogCommand(root, id, 1); err == nil {
			t.Errorf("%q was put in a path: %q", id, command)
		}
	}
}
