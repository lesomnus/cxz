package workspace

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/agentview"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionstore"
)

func (m *Manager) Background(ctx context.Context, r *api.SessionRef) (*api.BackgroundReply, error) {
	if m.kube != nil {
		conn, c, err := m.kubeSession(ctx, r.Id)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		return c.Background(ctx, r)
	}
	var snapshot core.Snapshot
	var background map[string]*agentview.BackgroundState
	err := m.readConversation(ctx, r.Id, func(store *sessionstore.Store) (err error) {
		// Read the saved fence first: newly appended records may not have been
		// reduced yet, so the events table's highest sequence is not a safe fence.
		if snapshot, _, err = store.State(ctx); err == nil {
			background, err = store.Background(ctx)
		}
		return err
	})
	if errors.Is(err, errNoConversation) {
		return &api.BackgroundReply{Data: []byte(`{}`)}, nil
	}
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(background)
	return &api.BackgroundReply{LastSeq: snapshot.LastSeq, Data: data}, err
}
