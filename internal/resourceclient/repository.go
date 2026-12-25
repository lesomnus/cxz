package resourceclient

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
)

func (c *Client) GetRepositoryInstructions(ctx context.Context, _ *api.Empty, opts ...grpc.CallOption) (*api.RepositoryInstructions, error) {
	return repositoryPolicy(c.installation.RepositoryInstructions(ctx, &resource.RepositoryInstructionsRequest{}, opts...))
}

func (c *Client) SetRepositoryInstructions(ctx context.Context, r *api.RepositoryInstructionsInput, opts ...grpc.CallOption) (*api.RepositoryInstructions, error) {
	project, err := c.projectHandle(ctx, r.Project, opts...)
	if err != nil {
		return nil, err
	}
	return repositoryPolicy(c.installation.SaveRepositoryInstructions(ctx, resource.SaveRepositoryInstructionsRequest_builder{Project: projectid.Bytes(project), Enabled: r.Enabled}.Build(), opts...))
}

func repositoryPolicy(v *resource.RepositoryInstructionsPolicy, err error) (*api.RepositoryInstructions, error) {
	if err != nil {
		return nil, err
	}
	out := &api.RepositoryInstructions{Enabled: v.GetEnabled()}
	for _, p := range v.GetProjects() {
		out.Projects = append(out.Projects, &api.RepositoryDecision{Project: projectid.String(p.GetProject()), Enabled: p.GetEnabled()})
	}
	return out, nil
}

func (c *Client) InspectRepository(ctx context.Context, r *api.SkillsInput, opts ...grpc.CallOption) (*api.RepositoryContents, error) {
	in := resource.InspectRepositoryRequest_builder{}
	if r.Session != "" {
		session, err := c.sessionHandle(ctx, r.Session, opts...)
		if err != nil {
			return nil, err
		}
		in.Session = &session
	} else {
		project, err := c.projectHandle(ctx, r.Project, opts...)
		if err != nil {
			return nil, err
		}
		in.Project = projectid.Bytes(project)
	}
	v, err := c.installation.InspectRepository(ctx, in.Build(), opts...)
	if err != nil {
		return nil, err
	}
	out := &api.RepositoryContents{State: v.GetState()}
	for _, i := range v.GetItems() {
		out.Items = append(out.Items, &api.RepositoryItem{
			Kind: i.GetKind(), Name: i.GetName(), Description: i.GetDescription(), Path: i.GetPath(), ShadowedBy: i.GetShadowedBy(), Note: i.GetNote(), Delivered: i.GetDelivered(),
		})
	}
	return out, nil
}
