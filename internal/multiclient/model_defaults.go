package multiclient

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc"
)

// Each installation has its own defaults, so they follow the connection the
// session is made on.
func (c *Client) GetModelDefaults(ctx context.Context, r *api.Empty, opts ...grpc.CallOption) (*api.ModelDefaults, error) {
	_, _, client, err := c.route(ctx, "")
	if err != nil {
		return nil, err
	}
	return client.GetModelDefaults(ctx, r, opts...)
}

func (c *Client) SetModelDefault(ctx context.Context, r *api.ModelDefault, opts ...grpc.CallOption) (*api.ModelDefaults, error) {
	_, _, client, err := c.route(ctx, "")
	if err != nil {
		return nil, err
	}
	return client.SetModelDefault(ctx, r, opts...)
}
