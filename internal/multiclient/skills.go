package multiclient

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// A library belongs to one installation, so a skills call follows the
// connection its session or project names -- or the one being looked at, when
// it names neither, as every call about the library itself does.

// scoped routes by the session when there is one, else by the project, and
// hands the call the ids that connection knows them by.
func (c *Client) scoped(ctx context.Context, project, session string) (string, string, api.SessionsClient, error) {
	if session != "" {
		_, id, client, err := c.route(ctx, session)
		return "", id, client, err
	}
	_, id, client, err := c.route(ctx, project)
	return id, "", client, err
}

func (c *Client) ListSkills(ctx context.Context, r *api.Empty, opts ...grpc.CallOption) (*api.SkillRecords, error) {
	_, _, client, err := c.route(ctx, "")
	if err != nil {
		return nil, err
	}
	return client.ListSkills(ctx, r, opts...)
}

func (c *Client) ResolveSkills(ctx context.Context, r *api.SkillsInput, opts ...grpc.CallOption) (*api.SkillsReply, error) {
	project, session, client, err := c.scoped(ctx, r.Project, r.Session)
	if err != nil {
		return nil, err
	}
	return client.ResolveSkills(ctx, &api.SkillsInput{Project: project, Session: session}, opts...)
}

func (c *Client) PutSkill(ctx context.Context, r *api.SkillPutInput, opts ...grpc.CallOption) (*api.SkillPutReply, error) {
	_, _, client, err := c.route(ctx, "")
	if err != nil {
		return nil, err
	}
	out, err := client.PutSkill(ctx, r, opts...)
	if err == nil {
		c.refreshSource(ctx, "")
	}
	return out, err
}

// InspectSkill is asked of the installation that would store it: what a URL has
// is what that one is given.
func (c *Client) InspectSkill(ctx context.Context, r *api.SkillArchive, opts ...grpc.CallOption) (*api.SkillInspection, error) {
	_, _, client, err := c.route(ctx, "")
	if err != nil {
		return nil, err
	}
	return client.InspectSkill(ctx, r, opts...)
}

func (c *Client) SetSkillEnabled(ctx context.Context, r *api.SkillEnabledInput, opts ...grpc.CallOption) (*api.SkillRecord, error) {
	_, _, client, err := c.route(ctx, "")
	if err != nil {
		return nil, err
	}
	out, err := client.SetSkillEnabled(ctx, r, opts...)
	if err == nil {
		c.refreshSource(ctx, "")
	}
	return out, err
}

func (c *Client) EraseSkill(ctx context.Context, r *api.SkillNameInput, opts ...grpc.CallOption) (*api.SkillRecord, error) {
	_, _, client, err := c.route(ctx, "")
	if err != nil {
		return nil, err
	}
	out, err := client.EraseSkill(ctx, r, opts...)
	if err == nil {
		c.refreshSource(ctx, "")
	}
	return out, err
}

// GetSkill reads from the connection being looked at: a skill's name says
// nothing about which installation holds it.
func (c *Client) GetSkill(ctx context.Context, r *api.SkillGetInput, opts ...grpc.CallOption) (*api.SkillFiles, error) {
	_, _, client, err := c.route(ctx, "")
	if err != nil {
		return nil, err
	}
	return client.GetSkill(ctx, proto.Clone(r).(*api.SkillGetInput), opts...)
}

func (c *Client) SetSkillActivation(ctx context.Context, r *api.SkillActivationInput, opts ...grpc.CallOption) (*api.SkillActivationRecord, error) {
	project, session, client, err := c.scoped(ctx, r.Project, r.Session)
	if err != nil {
		return nil, err
	}
	in := proto.Clone(r).(*api.SkillActivationInput)
	in.Project, in.Session = project, session
	out, err := client.SetSkillActivation(ctx, in, opts...)
	if err == nil {
		c.refreshSource(ctx, r.Session+r.Project)
	}
	return out, err
}

func (c *Client) PatchSkillActivation(ctx context.Context, r *api.SkillActivationPatchInput, opts ...grpc.CallOption) (*api.SkillActivationRecord, error) {
	_, _, client, err := c.route(ctx, "")
	if err != nil {
		return nil, err
	}
	return client.PatchSkillActivation(ctx, r, opts...)
}

func (c *Client) EraseSkillActivation(ctx context.Context, r *api.SkillActivationEraseInput, opts ...grpc.CallOption) (*api.SkillActivationRecord, error) {
	project, session, client, err := c.scoped(ctx, r.Project, r.Session)
	if err != nil {
		return nil, err
	}
	in := proto.Clone(r).(*api.SkillActivationEraseInput)
	in.Project, in.Session = project, session
	out, err := client.EraseSkillActivation(ctx, in, opts...)
	if err == nil {
		c.refreshSource(ctx, r.Session+r.Project)
	}
	return out, err
}

// SyncSkills is the manager's call to a project container. A frontend
// connection is on the other side of that, so there is nothing here to deliver
// to.
func (c *Client) SyncSkills(context.Context, *api.SyncSkillsInput, ...grpc.CallOption) (*api.Receipt, error) {
	return nil, status.Error(codes.Unimplemented, "skills are delivered by a manager to a project, not through a frontend connection")
}

func (c *Client) RenderDevcontainer(ctx context.Context, r *api.RenderDevcontainerInput, opts ...grpc.CallOption) (*api.RenderDevcontainerReply, error) {
	in := proto.Clone(r).(*api.RenderDevcontainerInput)
	_, id, client, err := c.route(ctx, r.Handle)
	if err != nil {
		return nil, err
	}
	in.Handle = id
	return client.RenderDevcontainer(ctx, in, opts...)
}
