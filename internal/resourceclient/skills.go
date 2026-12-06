package resourceclient

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectref"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
)

func (c *Client) GetSkills(ctx context.Context, r *api.SkillsInput, opts ...grpc.CallOption) (*api.SkillsReply, error) {
	in, err := c.projectHandle(ctx, r.Project, opts...)
	if err != nil {
		return nil, err
	}
	session, err := c.sessionHandle(ctx, r.Session, opts...)
	if err != nil {
		return nil, err
	}
	return skillsReply(c.skills.List(ctx, resource.SkillListRequest_builder{In: &in, Session: &session}.Build(), opts...))
}

func (c *Client) PutSkill(ctx context.Context, r *api.SkillPutInput, opts ...grpc.CallOption) (*api.SkillsReply, error) {
	in, err := c.projectHandle(ctx, r.Project, opts...)
	if err != nil {
		return nil, err
	}
	req := resource.SkillPutRequest_builder{Name: &r.Name, In: &in}
	for _, f := range r.Files {
		req.Files = append(req.Files, resource.SkillFile_builder{Path: &f.Path, Data: f.Data, Executable: &f.Executable}.Build())
	}
	return skillsReply(c.skills.Put(ctx, req.Build(), opts...))
}

func (c *Client) GetSkill(ctx context.Context, r *api.SkillGetInput, opts ...grpc.CallOption) (*api.SkillFiles, error) {
	v, err := c.skills.Get(ctx, resource.SkillGetRequest_builder{Name: &r.Name}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	out := &api.SkillFiles{Name: v.GetName(), Digest: v.GetDigest()}
	for _, f := range v.GetFiles() {
		out.Files = append(out.Files, &api.SkillFile{Path: f.GetPath(), Data: f.GetData(), Executable: f.GetExecutable()})
	}
	return out, nil
}

func (c *Client) SetSessionSkill(ctx context.Context, r *api.SessionSkillInput, opts ...grpc.CallOption) (*api.SkillsReply, error) {
	session, err := c.sessionHandle(ctx, r.Session, opts...)
	if err != nil {
		return nil, err
	}
	return skillsReply(c.skills.EnableSession(ctx, resource.SkillSessionEnableRequest_builder{
		Name: &r.Name, Session: &session, Enabled: &r.Enabled,
	}.Build(), opts...))
}

func (c *Client) ClearSessionSkill(ctx context.Context, r *api.ClearSessionSkillInput, opts ...grpc.CallOption) (*api.SkillsReply, error) {
	session, err := c.sessionHandle(ctx, r.Session, opts...)
	if err != nil {
		return nil, err
	}
	return skillsReply(c.skills.ClearSession(ctx, resource.SkillSessionClearRequest_builder{
		Name: &r.Name, Session: &session,
	}.Build(), opts...))
}

// sessionHandle resolves an alias or id to the session's runtime id, which is
// what the skills service keys a session's decisions by. Empty stays empty.
func (c *Client) sessionHandle(ctx context.Context, handle string, opts ...grpc.CallOption) (string, error) {
	if handle == "" {
		return "", nil
	}
	s, err := c.Get(ctx, &api.SessionRef{Id: handle}, opts...)
	if err != nil {
		return "", err
	}
	return s.Id, nil
}

func (c *Client) AddSkill(ctx context.Context, r *api.SkillInput, opts ...grpc.CallOption) (*api.SkillsReply, error) {
	in, err := c.projectHandle(ctx, r.Project, opts...)
	if err != nil {
		return nil, err
	}
	return skillsReply(c.skills.Add(ctx, resource.SkillAddRequest_builder{
		Name: &r.Name, In: &in,
	}.Build(), opts...))
}

func (c *Client) RemoveSkill(ctx context.Context, r *api.SkillInput, opts ...grpc.CallOption) (*api.SkillsReply, error) {
	in, err := c.projectHandle(ctx, r.Project, opts...)
	if err != nil {
		return nil, err
	}
	return skillsReply(c.skills.Remove(ctx, resource.SkillRemoveRequest_builder{
		Name: &r.Name, In: &in,
	}.Build(), opts...))
}

func (c *Client) SetSkillDefault(ctx context.Context, r *api.SkillDefaultInput, opts ...grpc.CallOption) (*api.SkillsReply, error) {
	return skillsReply(c.skills.SetDefault(ctx, resource.SkillDefaultRequest_builder{
		Name: &r.Name, Enabled: &r.Enabled,
	}.Build(), opts...))
}

func (c *Client) SetProjectSkill(ctx context.Context, r *api.ProjectSkillInput, opts ...grpc.CallOption) (*api.SkillsReply, error) {
	in, err := c.projectHandle(ctx, r.Project, opts...)
	if err != nil {
		return nil, err
	}
	return skillsReply(c.skills.Enable(ctx, resource.SkillEnableRequest_builder{
		Name: &r.Name, In: &in, Enabled: &r.Enabled,
	}.Build(), opts...))
}

func (c *Client) ClearProjectSkill(ctx context.Context, r *api.ClearProjectSkillInput, opts ...grpc.CallOption) (*api.SkillsReply, error) {
	in, err := c.projectHandle(ctx, r.Project, opts...)
	if err != nil {
		return nil, err
	}
	return skillsReply(c.skills.Clear(ctx, resource.SkillClearRequest_builder{
		Name: &r.Name, In: &in,
	}.Build(), opts...))
}

// SyncSkills is the manager's call to a project container, over the runtime
// API. This client talks to a manager's resource API, and a manager does not
// deliver to itself -- so there is nothing here to deliver to, and the resource
// API no longer carries the call at all.
// See docs/plans/service-boundaries.md.
// SyncSkills is a manager delivering to a project, whose runtime it reaches
// through this client: the project's installation service takes it.
func (c *Client) SyncSkills(ctx context.Context, r *api.SyncSkillsInput, opts ...grpc.CallOption) (*api.Receipt, error) {
	out, err := c.installation.SaveSkills(ctx, resource.SaveSkillsRequest_builder{Bundle: r.Bundle, Plan: r.Plan}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.Receipt{Status: out.GetStatus()}, nil
}

func (c *Client) RenderDevcontainer(ctx context.Context, r *api.RenderDevcontainerInput, opts ...grpc.CallOption) (*api.RenderDevcontainerReply, error) {
	v, err := c.installation.RenderDevcontainer(ctx, resource.RenderDevcontainerRequest_builder{
		Handle: &r.Handle,
	}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	out := &api.RenderDevcontainerReply{
		Project: v.GetProject(), Name: v.GetName(), Workspace: v.GetWorkspace(), Note: v.GetNote(),
	}
	for _, f := range v.GetFiles() {
		out.Files = append(out.Files, &api.RenderedFile{
			Name: f.GetName(), Source: f.GetSource(), Role: f.GetRole(), Data: f.GetData(),
		})
	}
	return out, nil
}

// projectRef turns the handle a caller used -- an id, a path, an alias or a
// display name -- into a ref. A ref is a key to a row and a handle is not, so
// the translation happens here, against the same list the CLI prints, rather
// than being pushed onto the server as another string to guess at. An empty
// handle leaves the ref unset: the installation's own scope is a scope, not a
// project named "".
func (c *Client) projectRef(ctx context.Context, handle string, opts ...grpc.CallOption) (*resource.ProjectRef, error) {
	id, err := c.projectHandle(ctx, handle, opts...)
	if err != nil || id == "" {
		return nil, err
	}
	return pr(id), nil
}

// projectHandle resolves what a person typed to the project's runtime id, which
// is what the services scoped by a project take. Resolving here is not new: the
// ref this used to build was resolved the same way, and the server turned it
// straight back into this id. An empty handle stays empty -- it is the
// installation's own scope and not a missing argument.
func (c *Client) projectHandle(ctx context.Context, handle string, opts ...grpc.CallOption) (string, error) {
	if handle == "" {
		return "", nil
	}
	ps, err := c.Projects(ctx, &api.Empty{}, opts...)
	if err != nil {
		return "", err
	}
	p, err := projectref.Resolve(ps.Projects, handle)
	if err != nil {
		return "", err
	}
	return p.Id, nil
}

func skillsReply(v *resource.SkillList, err error) (*api.SkillsReply, error) {
	if err != nil {
		return nil, err
	}
	out := &api.SkillsReply{Message: v.GetMessage()}
	for _, e := range v.GetEntries() {
		entry := &api.SkillEntry{
			Name: e.GetName(), Description: e.GetDescription(), Effective: e.GetEffective(), Digest: e.GetDigest(),
		}
		if e.HasOverride() {
			override := e.GetOverride()
			entry.Override = &override
		}
		if e.HasSessionOverride() {
			override := e.GetSessionOverride()
			entry.SessionOverride = &override
		}
		out.Entries = append(out.Entries, entry)
	}
	return out, nil
}
