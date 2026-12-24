package server

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/maintenance"
	"github.com/lesomnus/cxz/internal/workspace"
)

func TestUnreadableToolsSelectionOnlyPostponesARuntimesExecutables(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file whatever its mode")
	}
	root, tools := t.TempDir(), t.TempDir()
	now := time.Now()
	old := now.Add(-30 * 24 * time.Hour)
	staged := filepath.Join(root, "runtime-binaries", "0.1.0", "sum", ".pin-old")
	if err := os.MkdirAll(filepath.Dir(staged), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(staged, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, version := range []string{"0.2.0", "0.3.0"} {
		if err := os.Mkdir(filepath.Join(root, "runtime-binaries", version), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{staged, filepath.Join(root, "runtime-binaries", "0.1.0"), filepath.Join(root, "runtime-binaries", "0.2.0"), filepath.Join(root, "runtime-binaries", "0.3.0")} {
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	selection := filepath.Join(tools, "releases.json")
	if err := core.WriteJSON(selection, map[string]string{"codex": "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(selection, 0); err != nil {
		t.Fatal(err)
	}

	runtime := (&Server{root: root}).maintenanceCollector(tools)
	kinds := func() map[maintenance.Kind]int {
		t.Helper()
		cs, err := runtime(t.Context(), maintenance.Default(), now, false)
		if err != nil {
			t.Fatal("an unreadable selection failed the pass:", err)
		}
		out := map[maintenance.Kind]int{}
		for _, c := range cs {
			out[c.Kind]++
		}
		return out
	}
	if got := kinds(); got[maintenance.Temporary] != 1 || got[maintenance.Binaries] != 0 {
		t.Fatal(got)
	}

	manager := (&Server{root: root, manager: &workspace.Manager{}}).versionCollector(tools)
	if _, err := manager(t.Context(), maintenance.Default(), now, false); !errors.Is(err, maintenance.ErrSelectionUnreadable) || !errors.Is(err, os.ErrPermission) {
		t.Fatal("the manager guessed at an unreadable selection:", err)
	}

	// Readable again, the postponed executables are collected.
	if err := os.Chmod(selection, 0644); err != nil {
		t.Fatal(err)
	}
	if got := kinds(); got[maintenance.Temporary] != 1 || got[maintenance.Binaries] != 1 {
		t.Fatal(got)
	}
}
