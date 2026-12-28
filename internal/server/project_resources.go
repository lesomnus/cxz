package server

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func (s *Server) GetProjectResources(ctx context.Context, r *api.ProjectResourcesInput) (*api.ProjectResources, error) {
	if s.manager == nil {
		return nil, status.Error(codes.PermissionDenied, "project lifecycle is not available in this runtime")
	}
	return s.manager.ProjectResources(ctx, r)
}

func (s *Server) SetProjectResources(ctx context.Context, r *api.ProjectResourcesChange) (*api.ProjectResources, error) {
	if s.manager == nil {
		return nil, status.Error(codes.PermissionDenied, "project lifecycle is not available in this runtime")
	}
	return s.manager.SetProjectResources(ctx, r)
}
