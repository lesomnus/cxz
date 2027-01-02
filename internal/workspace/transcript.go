package workspace

import (
	"context"
	"errors"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/internal/transcripthistory"
)

// Transcript is the reading projection of a session's conversation, read from
// the session's own store. The rows are built by the writer: `sessionstore`
// syncs them on every append, which is why a reader needs no write access and
// why the project does not have to be running. See cxz#268.
func (m *Manager) Transcript(ctx context.Context, r *api.TranscriptRequest) (*api.TranscriptReply, error) {
	if m.kube != nil {
		conn, c, err := m.kubeSession(ctx, r.SessionId)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		return c.Transcript(ctx, r)
	}
	var out *api.TranscriptReply
	err := m.readConversation(ctx, r.SessionId, func(store *sessionstore.Store) (err error) {
		out, err = transcripthistory.Page(ctx, store.DB(), r, sessionstore.Decode)
		return err
	})
	if errors.Is(err, errNoConversation) {
		return &api.TranscriptReply{}, nil
	}
	return out, err
}

// EventDetails is one event's full record, read from the same store. A reader
// that asks for an event the session no longer retains is told so by the
// projection, as before. See cxz#268.
func (m *Manager) EventDetails(ctx context.Context, r *api.EventDetailsRequest) (*api.EventBatch, error) {
	if m.kube != nil {
		conn, c, err := m.kubeSession(ctx, r.SessionId)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		return c.EventDetails(ctx, r)
	}
	var out *api.EventBatch
	err := m.readConversation(ctx, r.SessionId, func(store *sessionstore.Store) (err error) {
		out, err = transcripthistory.Details(ctx, store.DB(), r, sessionstore.Decode)
		return err
	})
	return out, err
}
