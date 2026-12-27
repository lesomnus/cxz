package server

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Updating is an installation's, and a project runtime follows its Manager.
var errNoHubUpdates = status.Error(codes.FailedPrecondition, "updates belong to the installation's manager")

func (s *Server) HubUpdates(ctx context.Context, r *api.HubUpdate) (*api.HubUpdate, error) {
	if s.manager == nil {
		return nil, errNoHubUpdates
	}
	return s.manager.HubUpdates(ctx, r)
}

func (s *Server) ChangeHubUpdate(ctx context.Context, r *api.HubUpdate) (*api.HubUpdate, error) {
	if s.manager == nil {
		return nil, errNoHubUpdates
	}
	return s.manager.ChangeHubUpdate(ctx, r)
}
