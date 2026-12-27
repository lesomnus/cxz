package resourceclient

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectref"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// The skill entities, as the runtime-shaped calls a CLI makes. A skill is
// named by its name; a decision by its skill and scope, or its id.

func skillRecordOf(v *resource.Skill) *api.SkillRecord {
	return &api.SkillRecord{
		Id: uuidString(v.GetId()), Name: v.GetName(), Description: v.GetDesc(), Digest: v.GetDigest(), Enabled: v.GetEnabled(), Hub: v.GetHub(), Source: archiveOf(v.GetSource(), v.GetSourcePath()), Dropped: v.GetDropped(),
		CreatedMs: v.GetDateCreated().AsTime().UnixMilli(), UpdatedMs: v.GetDateUpdated().AsTime().UnixMilli(),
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

// skillSource is an archive as a request has it, nil for none.
func skillSource(r *api.SkillArchive) *resource.SkillSource {
	switch {
	case r == nil:
		return nil
	case r.Url != "" || len(r.Data) == 0 && r.Digest != "":
		return resource.SkillSource_builder{Ref: resource.SkillSource_Ref_builder{Url: r.Url, Digest: r.Digest}.Build()}.Build()
	}
	return resource.SkillSource_builder{Embedded: append([]byte{}, r.Data...)}.Build()
}

func archiveOf(v *resource.SkillSource, path string) *api.SkillArchive {
	if v.GetRef() == nil {
		return nil
	}
	return &api.SkillArchive{Url: v.GetRef().GetUrl(), Digest: v.GetRef().GetDigest(), Size: v.GetRef().GetSize(), Path: path}
}

// UploadSkill sends an archive ahead of the call that names it, and answers how
// that call is to name it.
func (c *Client) UploadSkill(ctx context.Context, data []byte, opts ...grpc.CallOption) (*api.SkillArchive, error) {
	if n := int64(len(data)); n > skillconfig.MaxUpload {
		return nil, status.Error(codes.InvalidArgument, skillconfig.TooLongToSend(n).Error())
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := c.skills.Upload(ctx, opts...)
	if err == nil {
		size := int64(len(data))
		for left, first := data, true; err == nil && (first || len(left) > 0); first = false {
			n := min(len(left), skillconfig.MaxPiece)
			m := resource.SkillUpload_builder{Data: left[:n]}
			if first {
				m.Size = &size
			}
			err, left = stream.Send(m.Build()), left[n:]
		}
	}
	// An end is that the Manager has answered already, and it says why.
	var v *resource.SkillSource
	if err == nil || errors.Is(err, io.EOF) {
		v, err = stream.CloseAndRecv()
	}
	if status.Code(err) == codes.Unimplemented {
		return nil, status.Errorf(codes.FailedPrecondition, "the cxz there is too old for a skill this large: it takes archives of %s, and skills of %d files and %s; update it", skillconfig.SizeText(skillconfig.MaxInline), skillconfig.InlineFiles, skillconfig.SizeText(skillconfig.InlineBytes))
	}
	if err != nil {
		return nil, err
	}
	if v.GetRef().GetDigest() != skillconfig.ArchiveDigest(data) {
		return nil, status.Error(codes.DataLoss, "the archive did not arrive as it was sent; send it again")
	}
	return archiveOf(v, ""), nil
}

// ahead sends an archive that is too large for the call it belongs to.
func (c *Client) ahead(ctx context.Context, r *api.SkillArchive, opts ...grpc.CallOption) (*api.SkillArchive, error) {
	if len(r.GetData()) <= skillconfig.MaxInline {
		return r, nil
	}
	out, err := c.UploadSkill(ctx, r.Data, opts...)
	if err != nil {
		return nil, err
	}
	out.Path = r.Path
	return out, nil
}

func (c *Client) InspectSkill(ctx context.Context, r *api.SkillArchive, opts ...grpc.CallOption) (*api.SkillInspection, error) {
	r, err := c.ahead(ctx, r, opts...)
	if err != nil {
		return nil, err
	}
	v, err := c.skills.Inspect(ctx, resource.SkillInspectRequest_builder{Source: skillSource(r), SourcePath: &r.Path}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	out := &api.SkillInspection{Source: archiveOf(v.GetSource(), v.GetChosen().GetPath())}
	for _, e := range v.GetSkills() {
		out.Skills = append(out.Skills, foundOf(e))
	}
	if v.HasChosen() {
		out.Chosen = foundOf(v.GetChosen())
	}
	return out, nil
}

func foundOf(v *resource.SkillInspection_Entry) *api.SkillFound {
	out := &api.SkillFound{Path: v.GetPath(), Name: v.GetName(), Description: v.GetDesc(), Problem: v.GetProblem(), Digest: v.GetDigest(), Dropped: v.GetDropped()}
	for _, f := range v.GetFiles() {
		out.Files = append(out.Files, &api.SkillFileInfo{Path: f.GetPath(), Size: f.GetSize(), Executable: f.GetExecutable()})
	}
	return out
}

// PutSkill adds a skill, or replaces the contents of the one of that name. One
// without a name is added, or refused when its name is taken: the Manager alone
// knows it.
func (c *Client) PutSkill(ctx context.Context, r *api.SkillPutInput, opts ...grpc.CallOption) (*api.SkillPutReply, error) {
	archive, err := c.ahead(ctx, r.Archive, opts...)
	if err != nil {
		return nil, err
	}
	var contents []skillconfig.File
	for _, f := range r.Files {
		contents = append(contents, skillconfig.File{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	packed := r.Packed
	if !skillconfig.Inline(contents) {
		b, err := skillconfig.Pack(contents)
		if err != nil {
			return nil, err
		}
		if archive, err = c.UploadSkill(ctx, b, opts...); err != nil {
			return nil, err
		}
		contents, packed = nil, true
	}
	files := make([]*resource.SkillFile, 0, len(contents))
	for _, f := range contents {
		files = append(files, resource.SkillFile_builder{Path: &f.Path, Data: f.Data, Executable: &f.Executable}.Build())
	}
	if r.Name != "" && !r.Add {
		_, err = c.skills.Get(ctx, resource.SkillGetRequest_builder{Ref: skillName(r.Name)}.Build(), opts...)
	}
	if r.Name == "" || r.Add || status.Code(err) == codes.NotFound {
		v, err := c.skills.Add(ctx, resource.SkillAddRequest_builder{Name: r.Name, Files: files, Source: skillSource(archive), SourcePath: ptr(archive.GetPath()), ContentsDigest: &r.Digest, Packed: &packed}.Build(), opts...)
		if err != nil {
			return nil, err
		}
		return &api.SkillPutReply{Skill: skillRecordOf(v), Created: true}, nil
	}
	if err != nil {
		return nil, err
	}
	req := resource.SkillPatchRequest_builder{Ref: skillName(r.Name), Files: files, ContentsDigest: &r.Digest, Packed: &packed, DateUpdatedForce: ptr(true)}
	if archive != nil {
		req.Source, req.SourcePath = skillSource(archive), &archive.Path
	}
	v, err := c.skills.Patch(ctx, req.Build(), opts...)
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
	out := &api.SkillFiles{Name: r.Name, Digest: v.GetDigest()}
	for _, f := range v.GetFiles() {
		out.Files = append(out.Files, &api.SkillFile{Path: f.GetPath(), Data: f.GetData(), Executable: f.GetExecutable()})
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
		entry := &api.SkillEntry{Name: e.GetSkill().GetName(), Description: e.GetSkill().GetDesc(), Digest: e.GetSkill().GetDigest(), Hub: e.GetSkill().GetHub(), Source: archiveOf(e.GetSkill().GetSource(), e.GetSkill().GetSourcePath()), Dropped: e.GetSkill().GetDropped(), Effective: e.GetEffective()}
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

// OfferSkills and SendSkill are the same for a runtime that keeps skills by
// their digests; see [skillconfig.Deliverer].
func (c *Client) OfferSkills(ctx context.Context, offer skillconfig.Offer) ([]string, error) {
	r := resource.OfferSkillsRequest_builder{Plan: offer.Plan}
	for _, v := range offer.Skills {
		r.Skills = append(r.Skills, resource.OfferSkillsRequest_Offered_builder{Name: &v.Name, Digest: &v.Digest}.Build())
	}
	out, err := c.installation.OfferSkills(ctx, r.Build())
	return out.GetMissing(), err
}

func (c *Client) SendSkill(ctx context.Context, digest string, files []skillconfig.File) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := c.installation.SendSkill(ctx)
	if err != nil {
		return err
	}
	first := &digest
	err = skillconfig.Parts(files, func(p skillconfig.Part) error {
		m := resource.SkillPart_builder{Digest: first, Path: &p.Path, Executable: &p.Executable, Size: &p.Size, Data: p.Data}.Build()
		first = nil
		return stream.Send(m)
	})
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	_, err = stream.CloseAndRecv()
	return err
}

func (c *Client) RenderDevcontainer(ctx context.Context, r *api.RenderDevcontainerInput, opts ...grpc.CallOption) (*api.RenderDevcontainerReply, error) {
	v, err := c.installation.RenderDevcontainer(ctx, resource.RenderDevcontainerRequest_builder{
		Handle: &r.Handle, Brief: &r.Brief,
	}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	out := &api.RenderDevcontainerReply{
		Project: v.GetProject(), Name: v.GetName(), Workspace: v.GetWorkspace(), Note: v.GetNote(),
	}
	if v.HasDefaultTemplate() {
		out.DefaultTemplate = proto.Bool(v.GetDefaultTemplate())
	}
	if v.HasOutdated() {
		out.Outdated = proto.Bool(v.GetOutdated())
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
