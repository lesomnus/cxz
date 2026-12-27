package lifecycle

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
)

func (s InstallationServer) HubUpdates(ctx context.Context, r *resource.HubUpdatesRequest) (*resource.HubUpdatesReply, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	out, err := s.shared.runtime.HubUpdates(ctx, &api.HubUpdate{Message: r.GetQuery()})
	if err != nil {
		return nil, err
	}
	return resource.HubUpdatesReply_builder{Report: out.Message}.Build(), nil
}

func (s InstallationServer) ChangeHubUpdate(ctx context.Context, r *resource.ChangeHubUpdateRequest) (*resource.ChangeHubUpdateReply, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	out, err := s.shared.runtime.ChangeHubUpdate(ctx, &api.HubUpdate{Message: r.GetChange()})
	if err != nil {
		return nil, err
	}
	return resource.ChangeHubUpdateReply_builder{Answer: out.Message}.Build(), nil
}
