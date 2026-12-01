package resourceclient

import (
	"context"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
)

func (c *Client) ForkSession(ctx context.Context, r *api.SessionForkInput, opts ...grpc.CallOption) (*api.Session, error) {
	request := resource.SessionForkRequest_builder{Ref: sr(r.SessionId), RunId: &r.RunId, ClientId: &r.ClientId, Name: &r.Title}
	if r.ProjectId != "" {
		if err := c.ensureAccount(ctx, r.Account, r.Agent, r.AuthBackend, opts...); err != nil {
			return nil, err
		}
		request.Project = pr(r.ProjectId)
		request.Account = ar(r.Account)
	}
	child, err := c.sessions.Fork(ctx, request.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return c.view(ctx, child)
}
