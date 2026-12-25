package server

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/historywire"
)

// A project runtime keeps the budgets it was given and applies them to its own
// journals. With a manager above it the manager owns the file and pushes it
// here, which is why both layers answer the same two calls.

func (s *Server) GetHistoryPolicy(ctx context.Context, in *api.Empty) (*api.HistoryPolicy, error) {
	if s.manager != nil {
		return s.manager.GetHistoryPolicy(ctx, in)
	}
	p, err := historypolicy.Load(s.root)
	if err != nil {
		return nil, err
	}
	return historywire.FromPolicy(p), nil
}

func (s *Server) SetHistoryPolicy(ctx context.Context, in *api.HistoryPolicy) (*api.HistoryPolicy, error) {
	if s.manager != nil {
		return s.manager.SetHistoryPolicy(ctx, in)
	}
	stored, err := historypolicy.Load(s.root)
	if err != nil && in.Records == nil {
		return nil, err
	}
	p := historywire.ToPolicy(in, stored)
	if err := historypolicy.Save(s.root, p); err != nil {
		return nil, err
	}
	return s.GetHistoryPolicy(ctx, &api.Empty{})
}

// GetHistoryFloor says how far this runtime has trimmed, so that a manager's
// cache stops offering history the journal no longer has. A manager does not
// hold the journal, so it asks the project runtime that does.
func (s *Server) GetHistoryFloor(ctx context.Context, r *api.SessionRef) (*api.HistoryFloorReply, error) {
	if s.manager != nil {
		return s.manager.GetHistoryFloor(ctx, r)
	}
	manifest, err := s.manifest(ctx, r.Id)
	if err != nil {
		return nil, err
	}
	p, err := s.lockProjection(ctx, manifest)
	if err != nil {
		return nil, err
	}
	through := p.floor
	p.mu.Unlock()
	return &api.HistoryFloorReply{Through: through}, nil
}
