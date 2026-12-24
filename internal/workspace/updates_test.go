package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
)

func TestPublishedReleasesAreReadableByProjects(t *testing.T) {
	path := filepath.Join(t.TempDir(), "releases.json")
	mode := func() os.FileMode {
		t.Helper()
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return st.Mode().Perm()
	}
	if err := repairReleases(path); err != nil {
		t.Fatal("nothing published yet is not a failure:", err)
	}
	if err := publishReleases(path, map[string]string{"codex": "1.2.3"}); err != nil {
		t.Fatal(err)
	}
	if mode() != 0644 {
		t.Fatal(mode())
	}
	// What an older manager left behind.
	if err := core.WriteJSON(path, map[string]string{"codex": "1.2.3"}); err != nil {
		t.Fatal(err)
	}
	if mode() != 0600 {
		t.Fatal("WriteJSON no longer writes private files", mode())
	}
	if err := repairReleases(path); err != nil {
		t.Fatal(err)
	}
	if mode() != 0644 {
		t.Fatal(mode())
	}
}

func TestAutomaticUpdatesOptOut(t *testing.T) {
	for _, value := range []string{"false", "0", "FALSE"} {
		t.Setenv("CXZ_AUTO_UPDATE", value)
		// A disabled worker must not even access the registry or network.
		var m *Manager
		m.RunUpdates(context.Background())
	}
}

func TestUpdateVersionOrdering(t *testing.T) {
	for _, v := range [][2]string{{"2.10.0", "2.9.9"}, {"1.0.0", "0.154.0"}, {"2.1.300", "2.1.267"}} {
		if !newerVersion(v[0], v[1]) {
			t.Fatal(v)
		}
	}
	for _, v := range [][2]string{{"2.9.9", "2.10.0"}, {"1.0.0", "1.0.0"}, {"1.0.0-beta", "0.0.0"}, {"1.0.0", ""}} {
		if newerVersion(v[0], v[1]) {
			t.Fatal(v)
		}
	}
	if binaryVersion("codex", "/cxz/tools/codex/0.154.0/x86_64-unknown-linux-musl/bin/codex") != "0.154.0" {
		t.Fatal("version missing")
	}
	if binaryVersion("codex", "/tmp/codex") != "" {
		t.Fatal("adopted unmanaged executable")
	}
}
