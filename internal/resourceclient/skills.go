package resourceclient

import (
	"bytes"
	"context"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectref"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/pdpb"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The skill entities, as the runtime-shaped calls a CLI makes. A skill is
// named by its name; a decision by its skill and scope, or its id.

func skillRecordOf(v *resource.Skill) *api.SkillRecord {
	return &api.SkillRecord{
		Id: uuidString(v.GetId()), Name: v.GetName(), Description: v.GetDesc(), Digest: v.GetDigest(), Enabled: v.GetEnabled(),
		CreatedMs: v.GetDateCreated().AsTime().UnixMilli(), UpdatedMs: v.GetDateUpdated().AsTime().UnixMilli(),
		ArchiveDigest: v.GetSource().GetRef().GetDigest(), ArchiveSize: v.GetSource().GetRef().GetSize(),
	}
}

func uuidString(b []byte) string {
	u, err := uuid.FromBytes(b)
	if err != nil {
		return ""
	}
	return u.String()
}

func skillName(name string) *resource.SkillRef {
	return resource.SkillRef_builder{Name: &name}.Build()
}

func (c *Client) ListSkills(ctx context.Context, _ *api.Empty, opts ...grpc.CallOption) (*api.SkillRecords, error) {
	out := &api.SkillRecords{}
	for after := ""; ; {
		page, err := c.skills.List(ctx, resource.SkillListRequest_builder{After: after}.Build(), opts...)
		if err != nil {
			return nil, err
		}
		for _, v := range page.GetItems() {
			out.Skills = append(out.Skills, skillRecordOf(v))
		}
		if after = page.GetNext(); after == "" {
			break
		}
	}
	activations, err := c.listActivations(ctx, opts...)
	if err != nil {
		return nil, err
	}
	for _, a := range activations {
		r := &api.SkillActivationRecord{
			Id: uuidString(a.GetId()), Skill: a.GetSkill().GetName(), Enabled: a.GetEnabled(),
			CreatedMs: a.GetDateCreated().AsTime().UnixMilli(), UpdatedMs: a.GetDateUpdated().AsTime().UnixMilli(),
		}
		if a.GetSession() != nil {
			s, err := c.sessions.Get(ctx, resource.SessionGetRequest_builder{Ref: resource.SessionRef_builder{Id: a.GetSession().GetId()}.Build()}.Build(), opts...)
			if err != nil {
				return nil, err
			}
			r.Session = s.GetRuntimeId()
		} else {
			r.Project = uuidString(a.GetProject().GetId())
		}
		out.Activations = append(out.Activations, r)
	}
	return out, nil
}

func (c *Client) listActivations(ctx context.Context, opts ...grpc.CallOption) ([]*resource.SkillActivation, error) {
	var out []*resource.SkillActivation
	for after := ""; ; {
		page, err := c.activations.List(ctx, resource.SkillActivationListRequest_builder{After: after}.Build(), opts...)
		if err != nil {
			return nil, err
		}
		out = append(out, page.GetItems()...)
		if after = page.GetNext(); after == "" {
			return out, nil
		}
	}
}

// skillSource is what a put sends as the skill's source: files are packed and
// sent as the archive's bytes, as an archive is, and a URL is passed on for the
// manager to fetch.
func skillSource(r *api.SkillPutInput) (*pdpb.Asset, error) {
	switch {
	case r.ArchiveUrl != "":
		return pdpb.Asset_builder{Ref: pdpb.Asset_Ref_builder{Url: r.ArchiveUrl, Digest: r.ArchiveDigest}.Build()}.Build(), nil
	case len(r.Archive) > 0:
		return pdpb.Asset_builder{Embedded: r.Archive}.Build(), nil
	}
	files := make([]skillconfig.File, 0, len(r.Files))
	for _, f := range r.Files {
		files = append(files, skillconfig.File{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	b, err := skillconfig.Pack(files)
	if err != nil {
		return nil, err
	}
	return pdpb.Asset_builder{Embedded: b}.Build(), nil
}

// PutSkill adds a skill, or replaces the contents of the one of that name. A
// put without a name is an Add, named by what the skill declares: which skill
// it replaces is not known until the manager has read it.
func (c *Client) PutSkill(ctx context.Context, r *api.SkillPutInput, opts ...grpc.CallOption) (*api.SkillPutReply, error) {
	source, err := skillSource(r)
	if err != nil {
		return nil, err
	}
	add := func() (*api.SkillPutReply, error) {
		v, err := c.skills.Add(ctx, resource.SkillAddRequest_builder{Name: r.Name, Source: source, SourcePath: r.ArchivePath}.Build(), opts...)
		if err != nil {
			return nil, err
		}
		return &api.SkillPutReply{Skill: skillRecordOf(v), Created: true}, nil
	}
	if r.Name == "" {
		return add()
	}
	_, err = c.skills.Get(ctx, resource.SkillGetRequest_builder{Ref: skillName(r.Name)}.Build(), opts...)
	if status.Code(err) == codes.NotFound {
		return add()
	}
	if err != nil {
		return nil, err
	}
	v, err := c.skills.Patch(ctx, resource.SkillPatchRequest_builder{Ref: skillName(r.Name), Source: source, SourcePath: &r.ArchivePath, DateUpdatedForce: ptr(true)}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.SkillPutReply{Skill: skillRecordOf(v)}, nil
}

func (c *Client) SetSkillEnabled(ctx context.Context, r *api.SkillEnabledInput, opts ...grpc.CallOption) (*api.SkillRecord, error) {
	v, err := c.skills.Patch(ctx, resource.SkillPatchRequest_builder{Ref: skillName(r.Name), Enabled: &r.Enabled, DateUpdatedForce: ptr(true)}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return skillRecordOf(v), nil
}

func (c *Client) EraseSkill(ctx context.Context, r *api.SkillNameInput, opts ...grpc.CallOption) (*api.SkillRecord, error) {
	v, err := c.skills.Get(ctx, resource.SkillGetRequest_builder{Ref: skillName(r.Name)}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	if _, err = c.skills.Erase(ctx, skillName(r.Name), opts...); err != nil {
		return nil, err
	}
	return skillRecordOf(v), nil
}

func (c *Client) GetSkill(ctx context.Context, r *api.SkillGetInput, opts ...grpc.CallOption) (*api.SkillFiles, error) {
	v, err := c.skills.Download(ctx, skillName(r.Name), opts...)
	if err != nil {
		return nil, err
	}
	files, err := skillconfig.Unpack(v.GetEmbedded(), skillconfig.MediaZip, "")
	if err != nil {
		return nil, err
	}
	out := &api.SkillFiles{Name: r.Name, Digest: skillconfig.Digest(files)}
	for _, f := range files {
		out.Files = append(out.Files, &api.SkillFile{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	return out, nil
}

// scopeRefs turns a project and a session handle into the references the
// entities take. A session names its own project.
func (c *Client) scopeRefs(ctx context.Context, project, session string, opts ...grpc.CallOption) (*resource.ProjectRef, *resource.SessionRef, error) {
	if session != "" {
		id, err := c.sessionHandle(ctx, session, opts...)
		if err != nil {
			return nil, nil, err
		}
		return nil, resource.SessionRef_builder{RuntimeId: &id}.Build(), nil
	}
	if project == "" {
		return nil, nil, nil
	}
	id, err := c.projectHandle(ctx, project, opts...)
	if err != nil {
		return nil, nil, err
	}
	return resource.ProjectRef_builder{Id: uuidBytes(id)}.Build(), nil, nil
}

func uuidBytes(id string) []byte {
	u, err := uuid.Parse(id)
	if err != nil {
		return nil
	}
	return u[:]
}

// decision finds the scope's own decision about a skill, if it made one.
func (c *Client) decision(ctx context.Context, skill string, project *resource.ProjectRef, session *resource.SessionRef, opts ...grpc.CallOption) (*resource.SkillActivation, error) {
	var sessionID []byte
	if session != nil {
		s, err := c.sessions.Get(ctx, resource.SessionGetRequest_builder{Ref: session}.Build(), opts...)
		if err != nil {
			return nil, err
		}
		sessionID = s.GetId()
	}
	all, err := c.listActivations(ctx, opts...)
	if err != nil {
		return nil, err
	}
	for _, a := range all {
		if a.GetSkill().GetName() != skill {
			continue
		}
		if session != nil && a.GetSession() != nil && bytes.Equal(a.GetSession().GetId(), sessionID) {
			return a, nil
		}
		if session == nil && project != nil && a.GetSession() == nil && bytes.Equal(a.GetProject().GetId(), project.GetId()) {
			return a, nil
		}
	}
	return nil, nil
}

func activationRecordOf(a *resource.SkillActivation, skill, project, session string) *api.SkillActivationRecord {
	return &api.SkillActivationRecord{
		Id: uuidString(a.GetId()), Skill: skill, Project: project, Session: session, Enabled: a.GetEnabled(),
		CreatedMs: a.GetDateCreated().AsTime().UnixMilli(), UpdatedMs: a.GetDateUpdated().AsTime().UnixMilli(),
	}
}

// SetSkillActivation decides for a project or a session, changing the decision
// it already has.
func (c *Client) SetSkillActivation(ctx context.Context, r *api.SkillActivationInput, opts ...grpc.CallOption) (*api.SkillActivationRecord, error) {
	project, session, err := c.scopeRefs(ctx, r.Project, r.Session, opts...)
	if err != nil {
		return nil, err
	}
	if project == nil && session == nil {
		return nil, status.Error(codes.InvalidArgument, "a skill decision needs a project or a session")
	}
	existing, err := c.decision(ctx, r.Skill, project, session, opts...)
	if err != nil {
		return nil, err
	}
	var v *resource.SkillActivation
	if existing != nil {
		v, err = c.activations.Patch(ctx, resource.SkillActivationPatchRequest_builder{Ref: resource.SkillActivationRef_builder{Id: existing.GetId()}.Build(), Enabled: &r.Enabled, DateUpdatedForce: ptr(true)}.Build(), opts...)
	} else {
		v, err = c.activations.Add(ctx, resource.SkillActivationAddRequest_builder{Skill: skillName(r.Skill), Project: project, Session: session, Enabled: r.Enabled}.Build(), opts...)
	}
	if err != nil {
		return nil, err
	}
	return activationRecordOf(v, r.Skill, r.Project, r.Session), nil
}

func (c *Client) PatchSkillActivation(ctx context.Context, r *api.SkillActivationPatchInput, opts ...grpc.CallOption) (*api.SkillActivationRecord, error) {
	v, err := c.activations.Patch(ctx, resource.SkillActivationPatchRequest_builder{Ref: resource.SkillActivationRef_builder{Id: uuidBytes(r.Id)}.Build(), Enabled: &r.Enabled, DateUpdatedForce: ptr(true)}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return activationRecordOf(v, v.GetSkill().GetName(), "", ""), nil
}

// EraseSkillActivation drops a decision -- by id, or by skill and scope -- so
// its project or session inherits again.
func (c *Client) EraseSkillActivation(ctx context.Context, r *api.SkillActivationEraseInput, opts ...grpc.CallOption) (*api.SkillActivationRecord, error) {
	id := uuidBytes(r.Id)
	if r.Id == "" {
		project, session, err := c.scopeRefs(ctx, r.Project, r.Session, opts...)
		if err != nil {
			return nil, err
		}
		existing, err := c.decision(ctx, r.Skill, project, session, opts...)
		if err != nil {
			return nil, err
		}
		if existing == nil {
			return nil, status.Error(codes.NotFound, "this scope has no decision about the skill")
		}
		id = existing.GetId()
	}
	if _, err := c.activations.Erase(ctx, resource.SkillActivationRef_builder{Id: id}.Build(), opts...); err != nil {
		return nil, err
	}
	return &api.SkillActivationRecord{Id: uuidString(id), Skill: r.Skill, Project: r.Project, Session: r.Session}, nil
}

func (c *Client) ResolveSkills(ctx context.Context, r *api.SkillsInput, opts ...grpc.CallOption) (*api.SkillsReply, error) {
	project, session, err := c.scopeRefs(ctx, r.Project, r.Session, opts...)
	if err != nil {
		return nil, err
	}
	v, err := c.skills.Resolve(ctx, resource.SkillResolveRequest_builder{Project: project, Session: session}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	out := &api.SkillsReply{}
	for _, e := range v.GetEntries() {
		entry := &api.SkillEntry{Name: e.GetSkill().GetName(), Description: e.GetSkill().GetDesc(), Digest: e.GetSkill().GetDigest(), Effective: e.GetEffective()}
		on := e.GetEffective()
		switch e.GetSource() {
		case "session":
			entry.SessionOverride = &on
		case "project":
			entry.Override = &on
		}
		out.Entries = append(out.Entries, entry)
	}
	return out, nil
}

// sessionHandle resolves an alias or id to the session's runtime id. Empty
// stays empty.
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
