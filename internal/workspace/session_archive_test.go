package workspace

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// An imported session has to be one the Manager can find at once: the rest of
// its calls look a session's project up in the project's own list. Exporting it
// again is one of those calls.
func TestImportedSessionIsFoundByTheManager(t *testing.T) {
	id := strings.Repeat("a", 24)
	m := sweepManager(t, nil)
	m.StateVolume = "volume"
	if err := m.save(t.Context(), &Project{ID: "project", Workspace: "/work"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.sessionProject(t.Context(), id); err == nil {
		t.Fatal("the session is known before it was imported")
	}
	child, err := m.recordImported(t.Context(), "project", &api.Session{Id: id, Title: "Said elsewhere"}, &sweepRuntime{states: []string{"stopped"}})
	if err != nil || child.ProjectId != "project" {
		t.Fatal(child, err)
	}
	if p, err := m.sessionProject(t.Context(), id); err != nil || p.ID != "project" {
		t.Fatal(p, err)
	}

	// The same request again, after the session was given a title of its own, and
	// after it was erased and imported anew.
	if _, err = m.SetSessionTitle(t.Context(), id, "Called this here"); err != nil {
		t.Fatal(err)
	}
	m.removedSessions = map[string]bool{id: true}
	child, err = m.recordImported(t.Context(), "project", &api.Session{Id: id, Title: "Said elsewhere"}, &sweepRuntime{states: []string{"stopped"}})
	if err != nil || child.Title != "Called this here" {
		t.Fatal("importing again took the session's title away", child, err)
	}
	if m.removedSessions[id] {
		t.Fatal("events of a session imported again are dropped as an erased one's")
	}

	state, _ := m.projectState("project")
	root := filepath.Join(state, "data")
	export := func() (core.Session, error) {
		var manifest core.Session
		err := m.ExportSession(t.Context(), id, nil, func(f *resource.Archive) error {
			if f.WhichPart() == resource.Archive_Header_case {
				return json.Unmarshal(f.GetHeader().GetManifest(), &manifest)
			}
			return nil
		})
		return manifest, err
	}
	if _, err = export(); status.Code(err) != codes.FailedPrecondition {
		t.Fatal("a session that never started was exported", err)
	}
	if err = os.MkdirAll(core.Dir(root, id), 0700); err != nil {
		t.Fatal(err)
	}
	if err = core.WriteJSON(filepath.Join(core.Dir(root, id), "session.json"), core.Session{ID: id, CreateID: "create", Kind: "claude", Account: "work"}); err != nil {
		t.Fatal(err)
	}
	store, err := sessionstore.Open(t.Context(), sessionstore.Path(core.Dir(root, id)), id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err = store.BulkFill(t.Context(), []core.Event{{SessionID: id, Seq: 1, Kind: "state", Text: "stopped"}}, 0); err != nil {
		t.Fatal(err)
	}
	manifest, err := export()
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Title != "Called this here" || manifest.Installation != m.Owner {
		t.Fatal("the archive does not say what the Manager knows of the session", manifest.Title, manifest.Installation)
	}
}
