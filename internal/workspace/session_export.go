package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/internal/supervisor"
	"github.com/lesomnus/cxz/resource"
)

// Read here rather than asked of the project runtime: project state is in the
// Manager's own volume, which is how the conversation is read for a transcript
// too. A pod, or an installation that still keeps state in project volumes, has
// to be asked instead -- and is not yet.
func (m *Manager) ExportSession(ctx context.Context, session string, account *resource.ArchiveAccount, send sessionarchive.Sink) error {
	if m.kube != nil {
		return fmt.Errorf("exporting a session from a Kubernetes project is not implemented")
	}
	p, err := m.sessionProject(ctx, session)
	if err != nil {
		return err
	}
	if m.StateVolume == "" {
		return fmt.Errorf("project state is not in the manager's volume; recreate the project to migrate it")
	}
	dir, _ := m.projectState(p.storageID())
	root := filepath.Join(dir, "data")
	raw, err := os.ReadFile(filepath.Join(core.Dir(root, session), "session.json"))
	if err != nil {
		return err
	}
	var manifest core.Session
	if err = json.Unmarshal(raw, &manifest); err != nil {
		return err
	}
	store, err := sessionstore.Open(ctx, sessionstore.Path(core.Dir(root, session)), session, false)
	if err != nil {
		return err
	}
	events, err := store.Events(ctx)
	store.Close()
	if err != nil {
		return err
	}
	// The state an archive declares is the state its events reduce to, and the
	// archive is refused on arrival if the two disagree. There is nothing to
	// decide here beyond reading them in one pass.
	return sessionarchive.Write(ctx, root, manifest, supervisor.Replay(events), events, account, send)
}
