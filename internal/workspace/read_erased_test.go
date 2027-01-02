package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// An erase that begins during a read takes files from under it, so neither what
// was read nor the way it failed says anything about the conversation.
func TestAReadThatAnEraseOvertakesFindsTheSessionGone(t *testing.T) {
	for name, result := range map[string]error{"read": nil, "failed": errors.New("disk I/O error")} {
		t.Run(name, func(t *testing.T) {
			m, p, dir := backgroundFixture(t)
			id := p.Sessions[0].Id
			store, err := sessionstore.Open(t.Context(), sessionstore.Path(dir), id, true)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			read := func(erase bool) error {
				return m.readConversation(t.Context(), id, func(*sessionstore.Store) error {
					if erase {
						m.erasing.Store(id, true)
					}
					return result
				})
			}
			if err = read(false); err != result {
				t.Fatal("a session that is there was answered", err)
			}
			if err = read(true); status.Code(err) != codes.NotFound {
				t.Fatal("a session being erased was answered", err)
			}
		})
	}
}

// A runtime that let go of the session and then failed to take its files has no
// session any more, and the manager must not go on showing an empty one.
func TestAFailedEraseListsWhatTheRuntimeStillHas(t *testing.T) {
	kept, lost := strings.Repeat("a", 24), strings.Repeat("b", 24)
	m := sweepManager(t, nil)
	m.StateVolume = "volume"
	if err := m.save(t.Context(), &Project{ID: "project", Workspace: "/work", Sessions: []*api.Session{{Id: kept}, {Id: lost}}}); err != nil {
		t.Fatal(err)
	}
	state, _ := m.projectState("project")
	for _, id := range []string{kept, lost} {
		if err := os.MkdirAll(core.Dir(filepath.Join(state, "data"), id), 0700); err != nil {
			t.Fatal(err)
		}
	}
	m.relist(t.Context(), "project", &sweepRuntime{err: errors.New("no answer")})
	if _, err := m.History(t.Context(), &api.WatchRequest{SessionId: lost}); err != nil {
		t.Fatal("a runtime that did not answer changed the list", err)
	}
	m.relist(t.Context(), "project", &sweepRuntime{states: []string{"stopped"}})
	if _, err := m.History(t.Context(), &api.WatchRequest{SessionId: kept}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.History(t.Context(), &api.WatchRequest{SessionId: lost}); status.Code(err) != codes.NotFound {
		t.Fatal("a session the runtime let go of was answered", err)
	}
}

func TestAStoreTheManagerCannotUseIsAnsweredWithoutItsPath(t *testing.T) {
	m, p, dir := backgroundFixture(t)
	id := p.Sessions[0].Id
	store, err := sessionstore.Open(t.Context(), sessionstore.Path(dir), id, true)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	uid, chown := effectiveUID, handOver
	t.Cleanup(func() { effectiveUID, handOver = uid, chown })
	effectiveUID = func() int { return 0 }
	handOver = func(path string, _, _ int) error {
		return &os.PathError{Op: "lchown", Path: path, Err: os.ErrPermission}
	}
	_, err = m.History(t.Context(), &api.WatchRequest{SessionId: id})
	if !errors.Is(err, os.ErrPermission) || status.Code(err) == codes.NotFound || strings.Contains(err.Error(), m.Root) {
		t.Fatal("a store that is there and cannot be used was answered", err)
	}
}
