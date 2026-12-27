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
	fresh := projectid.New()
	write(fresh, "old\nfresh\n")
	command, err := provisionLogCommand(root, fresh, 1)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(command[0], command[1:]...).CombinedOutput()
	if err != nil || string(out) != "fresh\n" {
		t.Errorf("%s: %q %v", fresh, out, err)
	}
	for _, id := range []string{"", "..", "../accounts", "$(id)", fresh + "/..", "0123456789abcdef01234567"} {
		if command, err := provisionLogCommand(root, id, 1); err == nil {
			t.Errorf("%q was put in a path: %q", id, command)
		}
	}
}
