package resourceclient

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
)

func (c *Client) HubUpdates(ctx context.Context, r *api.HubUpdate, opts ...grpc.CallOption) (*api.HubUpdate, error) {
	out, err := c.installation.HubUpdates(ctx, resource.HubUpdatesRequest_builder{Query: r.Message}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.HubUpdate{Message: out.GetReport()}, nil
}

func (c *Client) ChangeHubUpdate(ctx context.Context, r *api.HubUpdate, opts ...grpc.CallOption) (*api.HubUpdate, error) {
	out, err := c.installation.ChangeHubUpdate(ctx, resource.ChangeHubUpdateRequest_builder{Change: r.Message}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.HubUpdate{Message: out.GetAnswer()}, nil
}
