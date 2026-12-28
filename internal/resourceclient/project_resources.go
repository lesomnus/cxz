package resourceclient

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

func (c *Client) GetProjectResources(ctx context.Context, r *api.ProjectResourcesInput, opts ...grpc.CallOption) (*api.ProjectResources, error) {
	p, err := c.ResolveProject(ctx, r.Workspace, opts...)
	if err != nil {
		return nil, err
	}
	return projectResources(c.projects.Resources(ctx, resource.ProjectResourcesRequest_builder{Ref: pr(p.Id)}.Build(), opts...))
}

func (c *Client) SetProjectResources(ctx context.Context, r *api.ProjectResourcesChange, opts ...grpc.CallOption) (*api.ProjectResources, error) {
	p, err := c.ResolveProject(ctx, r.Workspace, opts...)
	if err != nil {
		return nil, err
	}
	apply := resource.ProjectResourcesApply(r.Apply)
	return projectResources(c.projects.SetResources(ctx, resource.ProjectSetResourcesRequest_builder{
		Ref: pr(p.Id), ClientId: &r.ClientId, Requests: resourceMapChange(r.Requests), Limits: resourceMapChange(r.Limits), Apply: &apply,
	}.Build(), opts...))
}

func resourceMapChange(v *api.ProjectResourceMapChange) *resource.ProjectResourceMapChange {
	if v == nil {
		return nil
	}
	return resource.ProjectResourceMapChange_builder{Inherit: &v.Inherit, Values: v.Values}.Build()
}

// The two messages are the same on the wire, field for field.
func projectResources(v *resource.ProjectResources, err error) (*api.ProjectResources, error) {
	if err != nil {
		return nil, err
	}
	b, err := proto.Marshal(v)
	if err != nil {
		return nil, err
	}
	out := &api.ProjectResources{}
	return out, proto.Unmarshal(b, out)
}
