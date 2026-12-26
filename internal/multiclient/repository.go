package multiclient

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc"
)

func (c *Client) GetRepositoryInstructions(ctx context.Context, r *api.Empty, opts ...grpc.CallOption) (*api.RepositoryInstructions, error) {
	_, _, client, err := c.route(ctx, "")
	if err != nil {
		return nil, err
	}
	return client.GetRepositoryInstructions(ctx, r, opts...)
}

func (c *Client) SetRepositoryInstructions(ctx context.Context, r *api.RepositoryInstructionsInput, opts ...grpc.CallOption) (*api.RepositoryInstructions, error) {
	_, project, client, err := c.route(ctx, r.Project)
	if err != nil {
		return nil, err
	}
	return client.SetRepositoryInstructions(ctx, &api.RepositoryInstructionsInput{Project: project, Enabled: r.Enabled}, opts...)
}

func (c *Client) InspectRepository(ctx context.Context, r *api.SkillsInput, opts ...grpc.CallOption) (*api.RepositoryContents, error) {
	project, session, client, err := c.scoped(ctx, r.Project, r.Session)
	if err != nil {
		return nil, err
	}
	return client.InspectRepository(ctx, &api.SkillsInput{Project: project, Session: session}, opts...)
}
