package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/assets"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/eventview"
	"github.com/lesomnus/cxz/internal/historypage"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// errNoConversation is a session with nothing written yet: a store is created
// by the supervisor at startup, so the window is small, and an empty page is a
// better answer than an error for a session that simply has no history.
var errNoConversation = errors.New("no conversation store")

// errSessionNotFound is what the project runtime says of a session it does not
// have.
var errSessionNotFound = status.Error(codes.NotFound, "session not found")

// sessionProject is the project a session belongs to, from the inventory the
// manager already keeps. One being erased belongs to none any more.
func (m *Manager) sessionProject(ctx context.Context, session string) (*Project, error) {
	// Before the inventory, which an erase leaves before it is over.
	if _, erasing := m.erasing.Load(session); erasing {
		return nil, errSessionNotFound
	}
	projects, err := m.all(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range projects {
		for _, s := range p.Sessions {
			if s.Id == session {
				return p, nil
			}
		}
	}
	return nil, errSessionNotFound
}

// conversationStore opens a session's own conversation database, read-only,
// where its project keeps state inside the manager's volume.
//
// This is what moving project state into the manager's volume was for. The
// conversation is a file the manager can read, so it keeps no copy of its own
// and can still read it when the project is not running at all. Before this
// there were three mechanisms for the same file: every page was mirrored into
// the manager's `events` table, a project's whole history was paged out before
// its containers were removed, and that mirror was served whenever the project
// could not answer. See cxz#268.
// ConversationStore is conversationStore for the server that runs beside this
// manager: it reads the same files to seed the searchable index.
func (m *Manager) ConversationStore(ctx context.Context, session string) (*sessionstore.Store, error) {
	return m.conversationStore(ctx, session)
}

func (m *Manager) conversationStore(ctx context.Context, session string) (*sessionstore.Store, error) {
	if !assets.ValidID(session) {
		return nil, fmt.Errorf("invalid session id")
	}
	if m.kube != nil {
		return nil, errPodConversation
	}
	// An installation that still keeps project state in project volumes cannot
	// be read this way, and saying so is better than serving an empty
	// conversation: the project has to be recreated once to migrate it.
	if m.StateVolume == "" {
		return nil, fmt.Errorf("project state is not in the manager's volume; recreate the project to migrate it")
	}
	p, err := m.sessionProject(ctx, session)
	if err != nil {
		return nil, err
	}
	dir, _ := m.projectState(p.ID)
	sessionDir := core.Dir(filepath.Join(dir, "data"), session)
	path := sessionstore.Path(sessionDir)
	if _, err = os.Stat(path); os.IsNotExist(err) {
		return nil, errNoConversation
	} else if err != nil {
		return nil, fmt.Errorf("session %s store: %w", session, withoutPath(err))
	}
	store, err := sessionstore.Open(ctx, path, session, false)
	if err != nil {
		return nil, err
	}
	// A read-only connection can create SQLite sidecars in the session directory.
	if err = ownLikeDir(sessionDir, storeFiles(path)...); err != nil {
		store.Close()
		return nil, fmt.Errorf("hand session %s store back to its runtime: %w", session, withoutPath(err))
	}
	return store, nil
}

// readConversation reads a session's store. Whether the session is still there is
// asked after the read, whatever came of it: an erase that began meanwhile may
// have taken the store, or only the part of it not yet checkpointed.
func (m *Manager) readConversation(ctx context.Context, session string, read func(*sessionstore.Store) error) error {
	store, err := m.conversationStore(ctx, session)
	if err == nil {
		err = read(store)
		store.Close()
	}
	if _, gone := m.sessionProject(ctx, session); status.Code(gone) == codes.NotFound {
		return gone
	}
	return err
}

// withoutPath is what went wrong with a file in the state directory, for a
// client that has no use for where that is. The log gets all of it.
func withoutPath(err error) error {
	var file *os.PathError
	if !errors.As(err, &file) {
		return err
	}
	fmt.Fprintln(os.Stderr, "session store:", err)
	return file.Err
}

// Seams, so the thing that broke can be tested without being root.
var (
	effectiveUID = os.Geteuid
	handOver     = os.Lchown
)

// ownLikeDir gives files the manager created in a project's state to whoever
// owns the directory they are in.
//
// The manager runs as root and the project runtime does not, and SQLite opens
// `-shm` for writing even for a read-only connection -- so a store left owned
// by root is one the runtime cannot open at all.
func ownLikeDir(dir string, paths ...string) error {
	if effectiveUID() != 0 {
		return nil
	}
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return fmt.Errorf("cannot read the owner of %s", dir)
	}
	for _, p := range paths {
		if err = handOver(p, int(owner.Uid), int(owner.Gid)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// storeFiles is the file a conversation lives in and the two SQLite keeps
// beside it. The `-shm` is the one that matters here: a reader needs to write
// it.
func storeFiles(path string) []string { return []string{path, path + "-wal", path + "-shm"} }

// storedHistory is one page of a session's conversation, read the way the
// project runtime reads its own: the rows are what the supervisor wrote.
func storedHistory(ctx context.Context, db *sql.DB, r *api.WatchRequest) (*api.EventBatch, error) {
	rows, err := db.QueryContext(ctx, "SELECT data FROM events WHERE session_id=? AND seq>? ORDER BY seq LIMIT ?", r.SessionId, r.AfterSeq, historypage.PageSize(r.Limit))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := &api.EventBatch{}
	for rows.Next() {
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		var v core.Event
		if err = json.Unmarshal(b, &v); err != nil {
			return nil, err
		}
		out.Events = append(out.Events, eventview.FromCore(v))
	}
	return out, rows.Err()
}
