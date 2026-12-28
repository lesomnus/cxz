package multiclient

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc"
)

func (c *Client) GetProjectResources(ctx context.Context, in *api.ProjectResourcesInput, opts ...grpc.CallOption) (*api.ProjectResources, error) {
	_, id, client, err := c.route(ctx, in.Workspace)
	if err != nil {
		return nil, err
	}
	return client.GetProjectResources(ctx, &api.ProjectResourcesInput{Workspace: id}, opts...)
}

func (c *Client) SetProjectResources(ctx context.Context, in *api.ProjectResourcesChange, opts ...grpc.CallOption) (*api.ProjectResources, error) {
	_, id, client, err := c.route(ctx, in.Workspace)
	if err != nil {
		return nil, err
	}
	return client.SetProjectResources(ctx, &api.ProjectResourcesChange{Workspace: id, ClientId: in.ClientId, Requests: in.Requests, Limits: in.Limits, Apply: in.Apply}, opts...)
}
