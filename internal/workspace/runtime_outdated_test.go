package workspace

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/dockerx"
)

// A build that is not on the channel is not updated, and neither are the
// runtimes it finds: the state has to name them and what replaces them.
func TestRuntimesBehindACustomBuildAreNamed(t *testing.T) {
	previous := cxzupdate.Revision
	cxzupdate.Revision = strings.Repeat("a", 40)
	t.Cleanup(func() { cxzupdate.Revision = previous })
	root := t.TempDir()
	db, err := sql.Open("sqlite3", filepath.Join(root, "registry.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("CREATE TABLE projects(id TEXT PRIMARY KEY,data BLOB NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	m := &Manager{DB: db, Root: root, Owner: core.ID()}
	p := &Project{ID: "project", Workspace: "/workspace/project", ContainerID: "container", RemoteUser: "cxz"}
	if err := m.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	other := cxzupdate.Release{Revision: strings.Repeat("c", 40), Ancestors: []string{strings.Repeat("c", 40)}}
	if err := cxzupdate.Save(root, cxzupdate.State{Channel: "edge", CheckedAt: time.Now(), Release: &other}); err != nil {
		t.Fatal(err)
	}
	container := dockerx.Container{ID: p.ContainerID}
	container.State.Running = true
	container.Config.Labels = map[string]string{"cxz.owner": m.Owner, "cxz.project": p.ID}
	if err := core.WriteJSON(filepath.Join(root, "container.json"), []dockerx.Container{container}); err != nil {
		t.Fatal(err)
	}
	runs := func(revision string) {
		t.Helper()
		h := cxzupdate.Health{Build: cxzupdate.Build{Revision: revision, Dirty: cxzupdate.Current().Dirty}}
		if err := core.WriteJSON(filepath.Join(root, "health.json"), h); err != nil {
			t.Fatal(err)
		}
	}
	script := `#!/bin/sh
case "$1" in
inspect) cat "$CXZ_TEST_ROOT/container.json" ;;
exec) cat "$CXZ_TEST_ROOT/health.json" ;;
*) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(root, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CXZ_TEST_ROOT", root)

	step := func() cxzupdate.State {
		t.Helper()
		m.cxzUpdateStep(t.Context())
		s, err := cxzupdate.Load(root)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	runs(strings.Repeat("b", 40))
	// The agent updates start on the same clock, and have the lock for a moment.
	held, err := core.Lock(filepath.Join(root, "rollout.lock"))
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(300*time.Millisecond, func() { held.Close() })
	s := step()
	if s.State != "waiting" || !strings.Contains(s.Reason, "cxz project recreate") || !strings.Contains(s.Reason, p.Workspace) {
		t.Fatalf("%s: %s", s.State, s.Reason)
	}
	if len(s.Outdated) != 1 || s.Outdated[0].Project != p.ID || s.Outdated[0].Replace != "cxz project recreate "+p.ID {
		t.Fatalf("%+v", s.Outdated)
	}
	if !m.runtimeOutdated(p.ID) {
		t.Fatal("the project does not say so")
	}

	runs(cxzupdate.Revision)
	m.runtimeReplaced(p.ID)
	if s = step(); len(s.Outdated) != 0 || strings.Contains(s.Reason, "recreate") || m.runtimeOutdated(p.ID) {
		t.Fatalf("still outdated: %s %+v", s.Reason, s.Outdated)
	}
}

func TestSessionThatNeverRanIsNotInterrupted(t *testing.T) {
	p := &Project{Sessions: []*api.Session{{State: "created"}, {State: "idle"}, {State: "stopped"}}}
	interrupt(p)
	if a, b, c := p.Sessions[0].State, p.Sessions[1].State, p.Sessions[2].State; a != "created" || b != "interrupted" || c != "stopped" {
		t.Fatal(a, b, c)
	}
}
