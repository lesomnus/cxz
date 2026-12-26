package resourceclient

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
)

func (c *Client) GetModelDefaults(ctx context.Context, _ *api.Empty, opts ...grpc.CallOption) (*api.ModelDefaults, error) {
	return modelDefaults(c.installation.ModelDefaults(ctx, resource.ModelDefaultsRequest_builder{}.Build(), opts...))
}

func (c *Client) SetModelDefault(ctx context.Context, r *api.ModelDefault, opts ...grpc.CallOption) (*api.ModelDefaults, error) {
	return modelDefaults(c.installation.SaveModelDefault(ctx, resource.SaveModelDefaultRequest_builder{Agent: &r.Agent, Model: &r.Model}.Build(), opts...))
}

func modelDefaults(v *resource.InstallationModelDefaults, err error) (*api.ModelDefaults, error) {
	if err != nil {
		return nil, err
	}
	out := &api.ModelDefaults{}
	for _, d := range v.GetItems() {
		out.Items = append(out.Items, &api.ModelDefault{Agent: d.GetAgent(), Model: d.GetModel()})
	}
	return out, nil
}
