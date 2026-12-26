package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/sessionfork"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/internal/supervisor"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Read here rather than asked of the project runtime: project state is in the
// Manager's own volume, which is how the conversation is read for a transcript
// too. A pod, or an installation that still keeps state in project volumes, has
// to be asked instead -- and is not yet.
func (m *Manager) ExportSession(ctx context.Context, session string, account *resource.ArchiveAccount, send sessionarchive.Sink) error {
	if m.kube != nil {
		return status.Error(codes.Unimplemented, "exporting a session from a Kubernetes project is not implemented")
	}
	p, err := m.sessionProject(ctx, session)
	if err != nil {
		return err
	}
	if m.StateVolume == "" {
		return fmt.Errorf("project state is not in the manager's volume; recreate the project to migrate it")
	}
	dir, _ := m.projectState(p.storageID())
	source := ArchiveSource{Root: filepath.Join(dir, "data"), Session: session, Installation: m.Owner}
	// A title given or generated after the session started is the Manager's; the
	// manifest still says what it was created with.
	if c, err := m.auxiliaryController(); err == nil {
		if title, err := c.Title(session); err == nil {
			source.Title = title.Text
		}
	}
	return source.Write(ctx, account, send)
}

// ArchiveSource is a session on this filesystem and what its own manifest does
// not say about it.
type ArchiveSource struct {
	Root, Session string
	Installation  string
	Title         string
}

func (a ArchiveSource) Write(ctx context.Context, account *resource.ArchiveAccount, send sessionarchive.Sink) error {
	raw, err := os.ReadFile(filepath.Join(core.Dir(a.Root, a.Session), "session.json"))
	if os.IsNotExist(err) {
		return status.Error(codes.FailedPrecondition, "this session has not started; it has no conversation to export")
	}
	if err != nil {
		return err
	}
	var manifest core.Session
	if err = json.Unmarshal(raw, &manifest); err != nil {
		return err
	}
	manifest.Installation = a.Installation
	if a.Title != "" {
		manifest.Title = a.Title
	}
	store, err := sessionstore.Open(ctx, sessionstore.Path(core.Dir(a.Root, a.Session)), a.Session, false)
	if err != nil {
		return err
	}
	events, err := store.Events(ctx)
	store.Close()
	if err != nil {
		return err
	}
	// The state an archive declares is the state its events reduce to, and the
	// archive is refused on arrival if the two disagree.
	snapshot := supervisor.Replay(events)
	if sessionfork.Settled(snapshot) != nil {
		// Said here, where it can still be acted on, rather than by the import
		// that would refuse the archive later and somewhere else.
		return status.Error(codes.FailedPrecondition, "only a settled conversation can be exported: wait for the turn to finish, and resolve pending questions and queued input")
	}
	// One that was forked or imported and has not run since has no provider
	// conversation of its own yet. Its first start goes on from this one.
	if snapshot.VendorID == "" && manifest.Fork != nil {
		snapshot.VendorID = manifest.Fork.VendorID
	}
	return sessionarchive.Write(ctx, a.Root, manifest, snapshot, events, account, send)
}
