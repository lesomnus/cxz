package server

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The defaults are an installation's, and a project runtime is not told them:
// it is given sessions that have their model already.
func (s *Server) requireModelDefaults() error {
	if s.manager == nil {
		return status.Error(codes.FailedPrecondition, "default models belong to the installation's manager")
	}
	return nil
}

func (s *Server) GetModelDefaults(ctx context.Context, r *api.Empty) (*api.ModelDefaults, error) {
	if err := s.requireModelDefaults(); err != nil {
		return nil, err
	}
	return s.manager.GetModelDefaults(ctx, r)
}

func (s *Server) SetModelDefault(ctx context.Context, r *api.ModelDefault) (*api.ModelDefaults, error) {
	if err := s.requireModelDefaults(); err != nil {
		return nil, err
	}
	return s.manager.SetModelDefault(ctx, r)
}
