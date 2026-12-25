package server

import (
	"context"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
)

func (s *Server) Permission(ctx context.Context, r *api.PermissionInput) (*api.Receipt, error) {
	if s.manager != nil {
		conn, client, run, err := s.manager.ClientForInput(ctx, r.SessionId, r.RunId)
		if err != nil {
			return nil, err
		}
		defer conn.Close()
		r.RunId = run
		return client.Permission(ctx, r)
	}
	return s.command(ctx, r.SessionId, "permission", core.Command{RunID: r.RunId, ClientID: r.ClientId, Text: r.Mode})
}
