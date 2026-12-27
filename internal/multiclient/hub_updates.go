package multiclient

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc"
)

func (c *Client) HubUpdates(ctx context.Context, r *api.HubUpdate, opts ...grpc.CallOption) (*api.HubUpdate, error) {
	_, _, client, err := c.route(ctx, "")
	if err != nil {
		return nil, err
	}
	return client.HubUpdates(ctx, r, opts...)
}

func (c *Client) ChangeHubUpdate(ctx context.Context, r *api.HubUpdate, opts ...grpc.CallOption) (*api.HubUpdate, error) {
	_, _, client, err := c.route(ctx, "")
	if err != nil {
		return nil, err
	}
	return client.ChangeHubUpdate(ctx, r, opts...)
}
