package workspace

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A client offers to start a project only when it knows what its container is
// doing, and the answer to registering one is all it has until the next read.
func TestRegisterSaysWhatTheContainerIsDoing(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TABLE projects(id TEXT PRIMARY KEY,data BLOB NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	bin := t.TempDir()
	docker := func(script string) {
		if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	m := &Manager{DB: db, Root: t.TempDir(), WorkspaceRoot: root, Owner: strings.Repeat("o", 24)}
	path := filepath.Join(root, "project")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}

	docker("exit 0")
	for _, when := range []string{"new", "registered before"} {
		p, err := m.Register(t.Context(), path, "")
		if err != nil {
			t.Fatal(err)
		}
		if p.State != "absent" {
			t.Fatalf("%s: state %q, want absent", when, p.State)
		}
	}
	docker("exit 1")
	p, err := m.Register(t.Context(), path, "")
	if err != nil {
		t.Fatal(err)
	}
	if p.State != "unknown" {
		t.Fatalf("Docker did not answer: state %q, want unknown", p.State)
	}
}
