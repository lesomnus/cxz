package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/lesomnus/cxz/internal/assets"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionstore"
)

// Fork metadata survives display-history retention and project restarts.
func (m *Manager) NotificationBoundary(ctx context.Context, id string) (uint64, error) {
	if !assets.ValidID(id) {
		return 0, errors.New("invalid session ID")
	}
	p, err := m.sessionProject(ctx, id)
	if err != nil {
		return 0, err
	}
	if m.kube != nil {
		// The manifest is in the pod. A fork's boundary is only where its
		// notifications start; without it they start at the beginning.
		return 0, nil
	}
	dir, _ := m.projectState(p.ID)
	b, err := os.ReadFile(filepath.Join(core.Dir(filepath.Join(dir, "data"), id), "session.json"))
	if os.IsNotExist(err) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("session %s manifest: %w", id, withoutPath(err))
	}
	var session core.Session
	if err := json.Unmarshal(b, &session); err != nil {
		return 0, err
	}
	if session.Fork != nil {
		return session.Fork.ThroughSeq + 1, nil
	}
	return 0, nil
}

func (m *Manager) NotificationHead(ctx context.Context, id string) (uint64, error) {
	var head uint64
	err := m.readConversation(ctx, id, func(store *sessionstore.Store) error {
		return store.DB().QueryRowContext(ctx, `SELECT COALESCE(MAX(seq),0) FROM events WHERE session_id=?`, id).Scan(&head)
	})
	if errors.Is(err, errNoConversation) || errors.Is(err, errPodConversation) {
		return 0, nil
	}
	return head, err
}
