package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillsource"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Skill and SkillActivation are entities with no table behind them. The
// library is the manager's own files -- the contents under its state and the
// index beside them -- because delivery reads that whether a change came
// through this API or not. So both servers here are written by hand over the
// runtime's record calls, and the generated database layer under them is never
// asked. See docs/skills.md.
//
// A project is its id on the runtime side and a session its runtime id; these
// servers turn entity references into those and back.

type SkillServer struct {
	Layer
	resource.UnimplementedSkillServiceServer
}

type SkillActivationServer struct {
	Layer
	resource.UnimplementedSkillActivationServiceServer
}

func (s Layer) Skill() resource.SkillServiceServer { return SkillServer{Layer: s} }
func (s Layer) SkillActivation() resource.SkillActivationServiceServer {
	return SkillActivationServer{Layer: s}
}

// skillHub tells this layer's watchers that something changed and what asked
// for it. A watcher re-reads and sends what is different; a change made
// elsewhere -- a session erased takes its decisions -- is found by the
// re-read it does anyway every few seconds.
type skillHub struct {
	mu   sync.Mutex
	subs map[chan string]struct{}
}

func (h *skillHub) subscribe() (chan string, func()) {
	ch := make(chan string, 16)
	h.mu.Lock()
	if h.subs == nil {
		h.subs = map[chan string]struct{}{}
	}
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *skillHub) changed(action string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- action:
		default:
		}
	}
}

var skillWatchInterval = 3 * time.Second

func uuidBytes(id string) []byte {
	u, err := uuid.Parse(id)
	if err != nil {
		return nil
	}
	return u[:]
}

func millis(ms int64) *timestamppb.Timestamp {
	if ms == 0 {
		return nil
	}
	return timestamppb.New(time.UnixMilli(ms))
}

func skillOf(r *api.SkillRecord) *resource.Skill {
	return resource.Skill_builder{
		Id: uuidBytes(r.Id), Name: r.Name, Desc: r.Description, Digest: r.Digest, Enabled: r.Enabled, Hub: r.Hub, Dropped: r.Dropped,
		Source: skillsource.Ref(r.Source), SourcePath: r.Source.GetPath(),
		DateCreated: millis(r.CreatedMs), DateUpdated: millis(r.UpdatedMs),
	}.Build()
}

func skillFiles(in []*resource.SkillFile) []*api.SkillFile {
	out := make([]*api.SkillFile, 0, len(in))
	for _, f := range in {
		out = append(out, &api.SkillFile{Path: f.GetPath(), Data: f.GetData(), Executable: f.GetExecutable()})
	}
	return out
}

// skillArchive is the archive a request names, nil for none. What a client may
// say of one that it sends -- its digest and length -- is not in the message.
func skillArchive(v *resource.SkillSource, path string) *api.SkillArchive {
	if v == nil {
		return nil
	}
	return &api.SkillArchive{Url: v.GetRef().GetUrl(), Digest: v.GetRef().GetDigest(), Data: v.GetEmbedded(), Path: path}
}

// refusedSkill is why contents were not stored, with the code of whoever knows.
func refusedSkill(err error) error {
	if _, ok := status.FromError(err); ok {
		return err
	}
	return status.Error(codes.InvalidArgument, err.Error())
}

// skills reads every skill record, by id.
func (s Layer) skills(ctx context.Context) (map[string]*api.SkillRecord, []*api.SkillActivationRecord, error) {
	v, err := s.shared.runtime.ListSkills(ctx, &api.Empty{})
	if err != nil {
		return nil, nil, err
	}
	out := map[string]*api.SkillRecord{}
	for _, r := range v.Skills {
		out[r.Id] = r
	}
	return out, v.Activations, nil
}

// skill finds the record a reference names, by id or by name.
func (s Layer) skill(ctx context.Context, ref *resource.SkillRef) (*api.SkillRecord, error) {
	all, _, err := s.skills(ctx)
	if err != nil {
		return nil, err
	}
	for _, r := range all {
		if matchesSkill(ref, r) {
			return r, nil
		}
	}
	return nil, status.Error(codes.NotFound, "skill not found")
}

func matchesSkill(ref *resource.SkillRef, r *api.SkillRecord) bool {
	switch {
	case ref.HasId():
		return bytes.Equal(ref.GetId(), uuidBytes(r.Id))
	case ref.HasName():
		return ref.GetName() == r.Name
	}
	return false
}

// checkVersion is the compare-and-swap every patch carries: the version it was
// read at, or the explicit choice not to check.
func checkVersion(version *timestamppb.Timestamp, force bool, updatedMs int64) error {
	switch {
	case version != nil && force:
		return status.Error(codes.InvalidArgument, "date_updated and date_updated_force are exclusive")
	case version == nil && !force:
		return status.Error(codes.InvalidArgument, "a patch needs date_updated, or date_updated_force to skip the check")
	case version != nil && version.AsTime().UnixMilli() != updatedMs:
		return status.Error(codes.Aborted, "changed since it was read")
	}
	return nil
}

// Add stores a new skill with its contents, given as files or as an archive to
// read them from. A skill that is already there is replaced with Patch, not
// added again.
func (s SkillServer) Add(ctx context.Context, r *resource.SkillAddRequest) (*resource.Skill, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	if r.GetDesc() != "" || r.GetDigest() != "" || len(r.GetDropped()) > 0 {
		return nil, status.Error(codes.InvalidArgument, "desc, digest and dropped are read from the contents")
	}
	if r.GetName() != "" {
		if _, err := s.skill(ctx, resource.SkillRef_builder{Name: proto.String(r.GetName())}.Build()); err == nil {
			return nil, status.Errorf(codes.AlreadyExists, "%s is already in the library; replace it with Patch", r.GetName())
		}
	}
	if r.GetSource() == nil && r.GetSourcePath() != "" {
		return nil, status.Error(codes.InvalidArgument, "source_path is a directory of the source, and there is none")
	}
	out, err := s.shared.runtime.PutSkill(ctx, &api.SkillPutInput{Name: r.GetName(), Files: skillFiles(r.GetFiles()), Archive: skillArchive(r.GetSource(), r.GetSourcePath()), Digest: r.GetContentsDigest(), Packed: r.GetPacked(), Hub: r.GetHub(), Add: true})
	if err != nil {
		return nil, refusedSkill(err)
	}
	rec := out.Skill
	if r.GetEnabled() {
		if rec, err = s.shared.runtime.SetSkillEnabled(ctx, &api.SkillEnabledInput{Name: rec.Name, Enabled: true}); err != nil {
			return nil, err
		}
	}
	s.shared.skills.changed(resource.SkillService_Add_FullMethodName)
	return skillOf(rec), nil
}

func (s SkillServer) Get(ctx context.Context, r *resource.SkillGetRequest) (*resource.Skill, error) {
	rec, err := s.skill(ctx, r.GetRef())
	if err != nil {
		return nil, err
	}
	return skillOf(rec), nil
}

// Patch switches the installation's default, or replaces the contents whole
// when it carries files or a source.
func (s SkillServer) Patch(ctx context.Context, r *resource.SkillPatchRequest) (*resource.Skill, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	if r.HasDesc() || r.HasDigest() || len(r.GetDropped()) > 0 {
		return nil, status.Error(codes.InvalidArgument, "desc, digest and dropped are read from the contents")
	}
	rec, err := s.skill(ctx, r.GetRef())
	if err != nil {
		return nil, err
	}
	if err := checkVersion(r.GetDateUpdated(), r.GetDateUpdatedForce(), rec.UpdatedMs); err != nil {
		return nil, err
	}
	switch {
	case r.GetSourceNull():
		return nil, status.Error(codes.InvalidArgument, "a skill has contents; to be rid of them, erase it")
	case r.HasSourcePath() && !r.HasSource():
		return nil, status.Error(codes.InvalidArgument, "source_path is a directory of the source, and there is none")
	}
	if len(r.GetFiles()) > 0 || r.HasSource() {
		var asRead int64
		if !r.GetDateUpdatedForce() {
			asRead = rec.UpdatedMs
		}
		out, err := s.shared.runtime.PutSkill(ctx, &api.SkillPutInput{UpdatedMs: asRead, Name: rec.Name, Files: skillFiles(r.GetFiles()), Archive: skillArchive(r.GetSource(), r.GetSourcePath()), Digest: r.GetContentsDigest(), Packed: r.GetPacked(), Hub: r.GetHub()})
		if err != nil {
			return nil, refusedSkill(err)
		}
		rec = out.Skill
	}
	if r.HasEnabled() || r.HasHub() {
		in := &api.SkillEnabledInput{Name: rec.Name, Enabled: rec.Enabled}
		if r.HasEnabled() {
			in.Enabled = r.GetEnabled()
		}
		if r.HasHub() {
			in.Hub = proto.Bool(r.GetHub())
		}
		if rec, err = s.shared.runtime.SetSkillEnabled(ctx, in); err != nil {
			return nil, err
		}
	}
	s.shared.skills.changed(resource.SkillService_Patch_FullMethodName)
	return skillOf(rec), nil
}

func (s SkillServer) Apply(context.Context, *resource.SkillApplyRequest) (*resource.Skill, error) {
	return nil, status.Error(codes.Unimplemented, "a skill is changed with Patch")
}

// Erase deletes the skill, its contents and every decision about it.
func (s SkillServer) Erase(ctx context.Context, ref *resource.SkillRef) (*resource.SkillEraseResponse, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	rec, err := s.skill(ctx, ref)
	if err != nil {
		return nil, err
	}
	if _, err = s.shared.runtime.EraseSkill(ctx, &api.SkillNameInput{Name: rec.Name}); err != nil {
		return nil, err
	}
	s.shared.skills.changed(resource.SkillService_Erase_FullMethodName)
	return resource.SkillEraseResponse_builder{Erased: proto.Bool(true)}.Build(), nil
}

// List reads the library a page at a time, ordered by name.
func (s SkillServer) List(ctx context.Context, r *resource.SkillListRequest) (*resource.SkillListResponse, error) {
	all, _, err := s.skills(ctx)
	if err != nil {
		return nil, err
	}
	var items []*api.SkillRecord
	for _, rec := range all {
		if skillMatches(r.GetFilters(), rec) {
			items = append(items, rec)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].Name != items[j].Name {
			return items[i].Name < items[j].Name
		}
		return items[i].Id < items[j].Id
	})
	page, next := pageOf(items, r.GetAfter(), r.GetReverse(), pageSize(r.GetSize(), 100, 500), func(rec *api.SkillRecord) string { return rec.Name + "\x00" + rec.Id })
	out := resource.SkillListResponse_builder{Next: next}
	for _, rec := range page {
		out.Items = append(out.Items, skillOf(rec))
	}
	return out.Build(), nil
}

func skillMatches(filters []*resource.SkillFilter, rec *api.SkillRecord) bool {
	if len(filters) == 0 {
		return true
	}
	for _, f := range filters {
		if f.GetRef() != nil && matchesSkill(f.GetRef(), rec) {
			return true
		}
	}
	return false
}

func (s SkillServer) Watch(r *resource.SkillWatchRequest, stream grpc.ServerStreamingServer[resource.SkillWatchResponse]) error {
	read := func() (map[string]*resource.Skill, error) {
		all, _, err := s.skills(stream.Context())
		if err != nil {
			return nil, err
		}
		out := map[string]*resource.Skill{}
		for id, rec := range all {
			if skillMatches(r.GetFilters(), rec) {
				out[id] = skillOf(rec)
			}
		}
		return out, nil
	}
	return watchRecords(stream.Context(), s.shared, r.GetSkipSnapshot(), read, func(items []watched[*resource.Skill]) error {
		out := resource.SkillWatchResponse_builder{}
		for _, it := range items {
			out.Items = append(out.Items, resource.SkillWatchItem_builder{Id: it.id, Value: it.value, Action: it.action}.Build())
		}
		return stream.Send(out.Build())
	})
}

// Download reads the contents back whole.
func (s SkillServer) Download(ctx context.Context, ref *resource.SkillRef) (*resource.SkillContent, error) {
	rec, err := s.skill(ctx, ref)
	if err != nil {
		return nil, err
	}
	v, err := s.shared.runtime.GetSkill(ctx, &api.SkillGetInput{Name: rec.Name})
	if err != nil {
		return nil, err
	}
	out := resource.SkillContent_builder{Digest: &v.Digest}
	for _, f := range v.Files {
		out.Files = append(out.Files, resource.SkillFile_builder{Path: &f.Path, Data: f.Data, Executable: &f.Executable}.Build())
	}
	return out.Build(), nil
}

// Upload keeps an archive for the call that will name it by its digest.
func (s SkillServer) Upload(stream grpc.ClientStreamingServer[resource.SkillUpload, resource.SkillSource]) error {
	if err := s.effect(); err != nil {
		return err
	}
	library, ok := s.shared.runtime.(interface {
		UploadSkill(ctx context.Context, size int64, r io.Reader) (*api.SkillArchive, error)
	})
	if !ok {
		return status.Error(codes.FailedPrecondition, "the skills library belongs to an installed host manager")
	}
	first, err := stream.Recv()
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = status.Error(codes.InvalidArgument, "an archive is sent with its size")
		}
		return err
	}
	next := first
	out, err := library.UploadSkill(stream.Context(), first.GetSize(), skillsource.Pieces(func() ([]byte, error) {
		m := next
		if next = nil; m == nil {
			if m, err = stream.Recv(); err != nil {
				return nil, err
			}
		}
		return m.GetData(), nil
	}))
	if err != nil {
		return err
	}
	return stream.SendAndClose(skillsource.Ref(out))
}

// Inspect reads an archive and answers what it has. The runtime refuses where
// there is no library, in a project's own container, before it fetches anything.
func (s SkillServer) Inspect(ctx context.Context, r *resource.SkillInspectRequest) (*resource.SkillInspection, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	in := skillArchive(r.GetSource(), r.GetSourcePath())
	if in == nil {
		return nil, status.Error(codes.InvalidArgument, "a source is an archive or the URL of one")
	}
	v, err := s.shared.runtime.InspectSkill(ctx, in)
	if err != nil {
		return nil, err
	}
	return skillsource.Message(v), nil
}

// Export packs the contents: a zip, the same for the same skill whatever it
// came in, that any place that takes skills takes.
func (s SkillServer) Export(ctx context.Context, ref *resource.SkillRef) (*resource.SkillSource, error) {
	v, err := s.Download(ctx, ref)
	if err != nil {
		return nil, err
	}
	var files []skillconfig.File
	for _, f := range v.GetFiles() {
		files = append(files, skillconfig.File{Path: f.GetPath(), Data: f.GetData(), Executable: f.GetExecutable()})
	}
	b, err := skillconfig.Pack(files)
	if err != nil {
		return nil, err
	}
	return resource.SkillSource_builder{Embedded: b}.Build(), nil
}

// Resolve answers what one scope sees, and whose decision each answer is.
func (s SkillServer) Resolve(ctx context.Context, r *resource.SkillResolveRequest) (*resource.SkillResolution, error) {
	in := &api.SkillsInput{}
	if r.GetSession() != nil {
		session, err := s.runtimeSession(ctx, r.GetSession())
		if err != nil {
			return nil, err
		}
		in.Session = session
	} else if r.GetProject() != nil {
		project, err := s.runtimeProject(ctx, r.GetProject())
		if err != nil {
			return nil, err
		}
		in.Project = project
	}
	v, err := s.shared.runtime.ResolveSkills(ctx, in)
	if err != nil {
		return nil, err
	}
	all, _, err := s.skills(ctx)
	if err != nil {
		return nil, err
	}
	byName := map[string]*api.SkillRecord{}
	for _, rec := range all {
		byName[rec.Name] = rec
	}
	out := resource.SkillResolution_builder{}
	for _, e := range v.Entries {
		rec, ok := byName[e.Name]
		if !ok {
			continue
		}
		source := "default"
		switch {
		case e.SessionOverride != nil:
			source = "session"
		case e.Override != nil:
			source = "project"
		}
		out.Entries = append(out.Entries, resource.SkillResolution_Entry_builder{Skill: skillOf(rec), Effective: &e.Effective, Source: &source}.Build())
	}
	return out.Build(), nil
}

// runtimeProject is the project id the runtime keys decisions by.
func (s Layer) runtimeProject(ctx context.Context, ref *resource.ProjectRef) (string, error) {
	p, err := s.Next().Project().Get(ctx, resource.ProjectGetRequest_builder{Ref: ref}.Build())
	if err != nil {
		return "", err
	}
	return projectid.String(p.GetId()), nil
}

// runtimeSession is the runtime id of a session, which the runtime keys a
// session's decisions by.
func (s Layer) runtimeSession(ctx context.Context, ref *resource.SessionRef) (string, error) {
	v, err := SessionServer{s, s.Next().Session()}.resolve(ctx, ref)
	if err != nil {
		return "", err
	}
	if v.GetRuntimeId() == "" {
		return "", status.Error(codes.FailedPrecondition, "the session has not started yet")
	}
	return v.GetRuntimeId(), nil
}

// activationOf is a decision as the entity says it: its project, or its
// session -- never both, though the runtime keeps a session's project too.
func (s Layer) activationOf(ctx context.Context, r *api.SkillActivationRecord, skills map[string]*api.SkillRecord) *resource.SkillActivation {
	b := resource.SkillActivation_builder{
		Id: uuidBytes(r.Id), Enabled: r.Enabled,
		DateCreated: millis(r.CreatedMs), DateUpdated: millis(r.UpdatedMs),
	}
	for _, rec := range skills {
		if rec.Name == r.Skill {
			b.Skill = resource.Skill_builder{Id: uuidBytes(rec.Id), Name: rec.Name}.Build()
		}
	}
	if r.Session != "" {
		if v, err := s.Next().Session().Get(ctx, resource.SessionGetRequest_builder{Ref: resource.SessionRef_builder{RuntimeId: proto.String(r.Session)}.Build()}.Build()); err == nil {
			b.Session = resource.Session_builder{Id: v.GetId()}.Build()
		}
	} else {
		b.Project = resource.Project_builder{Id: uuidBytes(projectid.Canonical(r.Project))}.Build()
	}
	return b.Build()
}

func (s Layer) activation(ctx context.Context, ref *resource.SkillActivationRef) (*api.SkillActivationRecord, map[string]*api.SkillRecord, error) {
	skills, activations, err := s.skills(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, a := range activations {
		if bytes.Equal(uuidBytes(a.Id), ref.GetId()) {
			return a, skills, nil
		}
	}
	return nil, nil, status.Error(codes.NotFound, "skill decision not found")
}

// Add records a project's or a session's own decision about a skill. Exactly
// one of project and session names whose decision it is; a scope that already
// decided changes its decision with Patch.
func (s SkillActivationServer) Add(ctx context.Context, r *resource.SkillActivationAddRequest) (*resource.SkillActivation, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	if (r.GetProject() == nil) == (r.GetSession() == nil) {
		return nil, status.Error(codes.InvalidArgument, "a decision is a project's or a session's: name exactly one")
	}
	rec, err := s.skill(ctx, r.GetSkill())
	if err != nil {
		return nil, err
	}
	in := &api.SkillActivationInput{Skill: rec.Name, Enabled: r.GetEnabled()}
	if r.GetSession() != nil {
		if in.Session, err = s.runtimeSession(ctx, r.GetSession()); err != nil {
			return nil, err
		}
	} else if in.Project, err = s.runtimeProject(ctx, r.GetProject()); err != nil {
		return nil, err
	}
	skills, activations, err := s.skills(ctx)
	if err != nil {
		return nil, err
	}
	for _, a := range activations {
		if a.Skill == rec.Name && ((in.Session != "" && a.Session == in.Session) || (in.Session == "" && a.Session == "" && projectid.Same(a.Project, in.Project))) {
			return nil, status.Error(codes.AlreadyExists, "this scope already decided about the skill; change it with Patch")
		}
	}
	a, err := s.shared.runtime.SetSkillActivation(ctx, in)
	if err != nil {
		return nil, err
	}
	s.shared.skills.changed(resource.SkillActivationService_Add_FullMethodName)
	return s.activationOf(ctx, a, skills), nil
}

func (s SkillActivationServer) Get(ctx context.Context, r *resource.SkillActivationGetRequest) (*resource.SkillActivation, error) {
	a, skills, err := s.activation(ctx, r.GetRef())
	if err != nil {
		return nil, err
	}
	return s.activationOf(ctx, a, skills), nil
}

func (s SkillActivationServer) Patch(ctx context.Context, r *resource.SkillActivationPatchRequest) (*resource.SkillActivation, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	a, skills, err := s.activation(ctx, r.GetRef())
	if err != nil {
		return nil, err
	}
	if err := checkVersion(r.GetDateUpdated(), r.GetDateUpdatedForce(), a.UpdatedMs); err != nil {
		return nil, err
	}
	if r.HasEnabled() {
		if a, err = s.shared.runtime.PatchSkillActivation(ctx, &api.SkillActivationPatchInput{Id: a.Id, Enabled: r.GetEnabled()}); err != nil {
			return nil, err
		}
	}
	s.shared.skills.changed(resource.SkillActivationService_Patch_FullMethodName)
	return s.activationOf(ctx, a, skills), nil
}

func (s SkillActivationServer) Apply(context.Context, *resource.SkillActivationApplyRequest) (*resource.SkillActivation, error) {
	return nil, status.Error(codes.Unimplemented, "a skill decision is changed with Patch")
}

// Erase drops the decision: its project or session inherits again.
func (s SkillActivationServer) Erase(ctx context.Context, ref *resource.SkillActivationRef) (*resource.SkillActivationEraseResponse, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	a, _, err := s.activation(ctx, ref)
	if err != nil {
		return nil, err
	}
	if _, err = s.shared.runtime.EraseSkillActivation(ctx, &api.SkillActivationEraseInput{Id: a.Id}); err != nil {
		return nil, err
	}
	s.shared.skills.changed(resource.SkillActivationService_Erase_FullMethodName)
	return resource.SkillActivationEraseResponse_builder{Erased: proto.Bool(true)}.Build(), nil
}

// List reads decisions a page at a time, oldest first.
func (s SkillActivationServer) List(ctx context.Context, r *resource.SkillActivationListRequest) (*resource.SkillActivationListResponse, error) {
	skills, activations, err := s.skills(ctx)
	if err != nil {
		return nil, err
	}
	var items []*api.SkillActivationRecord
	for _, a := range activations {
		if activationMatches(r.GetFilters(), a) {
			items = append(items, a)
		}
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].CreatedMs != items[j].CreatedMs {
			return items[i].CreatedMs < items[j].CreatedMs
		}
		return items[i].Id < items[j].Id
	})
	page, next := pageOf(items, r.GetAfter(), r.GetReverse(), pageSize(r.GetSize(), 200, 1000), func(a *api.SkillActivationRecord) string {
		return time.UnixMilli(a.CreatedMs).UTC().Format(time.RFC3339Nano) + "\x00" + a.Id
	})
	out := resource.SkillActivationListResponse_builder{Next: next}
	for _, a := range page {
		out.Items = append(out.Items, s.activationOf(ctx, a, skills))
	}
	return out.Build(), nil
}

func activationMatches(filters []*resource.SkillActivationFilter, a *api.SkillActivationRecord) bool {
	if len(filters) == 0 {
		return true
	}
	for _, f := range filters {
		if f.GetRef() != nil && bytes.Equal(f.GetRef().GetId(), uuidBytes(a.Id)) {
			return true
		}
	}
	return false
}

func (s SkillActivationServer) Watch(r *resource.SkillActivationWatchRequest, stream grpc.ServerStreamingServer[resource.SkillActivationWatchResponse]) error {
	read := func() (map[string]*resource.SkillActivation, error) {
		skills, activations, err := s.skills(stream.Context())
		if err != nil {
			return nil, err
		}
		out := map[string]*resource.SkillActivation{}
		for _, a := range activations {
			if activationMatches(r.GetFilters(), a) {
				out[a.Id] = s.activationOf(stream.Context(), a, skills)
			}
		}
		return out, nil
	}
	return watchRecords(stream.Context(), s.shared, r.GetSkipSnapshot(), read, func(items []watched[*resource.SkillActivation]) error {
		out := resource.SkillActivationWatchResponse_builder{}
		for _, it := range items {
			out.Items = append(out.Items, resource.SkillActivationWatchItem_builder{Id: it.id, Value: it.value, Action: it.action}.Build())
		}
		return stream.Send(out.Build())
	})
}

type watched[T proto.Message] struct {
	id     []byte
	value  T
	action string
}

// watchRecords is Watch for rows read whole: the first message is everything
// read now, and after that a row that is new or different is sent as it is,
// and one that is gone is sent with no value. It re-reads when a change made
// through these servers says so, naming the RPC, and every few seconds
// regardless, for a change made elsewhere.
func watchRecords[T proto.Message](ctx context.Context, sh *shared, skip bool, read func() (map[string]T, error), send func([]watched[T]) error) error {
	ch, done := sh.skills.subscribe()
	defer done()
	prev, err := read()
	if err != nil {
		return err
	}
	if !skip {
		var items []watched[T]
		for _, id := range sortedKeys(prev) {
			items = append(items, watched[T]{id: uuidBytes(id), value: prev[id]})
		}
		if err := send(items); err != nil {
			return err
		}
	}
	tick := time.NewTicker(skillWatchInterval)
	defer tick.Stop()
	for {
		action := ""
		select {
		case <-ctx.Done():
			return nil
		case action = <-ch:
		case <-tick.C:
		}
		next, err := read()
		if err != nil {
			return err
		}
		var items []watched[T]
		for _, id := range sortedKeys(next) {
			if old, ok := prev[id]; !ok || !proto.Equal(old, next[id]) {
				items = append(items, watched[T]{id: uuidBytes(id), value: next[id], action: action})
			}
		}
		for _, id := range sortedKeys(prev) {
			if _, ok := next[id]; !ok {
				var none T
				items = append(items, watched[T]{id: uuidBytes(id), value: none, action: action})
			}
		}
		prev = next
		if len(items) > 0 {
			if err := send(items); err != nil {
				return err
			}
		}
	}
}

func sortedKeys[T any](m map[string]T) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func pageSize(asked, size, max int32) int {
	switch {
	case asked <= 0:
		return int(size)
	case asked > max:
		return int(max)
	}
	return int(asked)
}

// pageOf is one page of items already in order, after the row the cursor
// names. A cursor is the key of the last row of the page before.
func pageOf[T any](items []T, after string, reverse bool, size int, key func(T) string) ([]T, string) {
	if reverse {
		for i, j := 0, len(items)-1; i < j; i, j = i+1, j-1 {
			items[i], items[j] = items[j], items[i]
		}
	}
	start := 0
	if after != "" {
		start = len(items)
		for i, it := range items {
			if (!reverse && strings.Compare(key(it), after) > 0) || (reverse && strings.Compare(key(it), after) < 0) {
				start = i
				break
			}
		}
	}
	end := min(start+size, len(items))
	page := items[start:end]
	if end < len(items) && len(page) > 0 {
		return page, key(page[len(page)-1])
	}
	return page, ""
}
