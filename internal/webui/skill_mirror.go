package webui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
)

type skillReport = nodeReport[*resource.Skill]

// skillWorker brings the skills a node's owner keeps at this hub to the node.
type skillWorker struct {
	kindWorker[*resource.Skill]
	api nodeSkillsClient
	// unmarked is whether the node keeps no record of which skills a hub
	// brought, being older than that.
	unmarked bool
}

func newSkillWorker(w *nodeWorker) *skillWorker {
	s := &skillWorker{api: newNodeSkillsClient(w.node)}
	s.kindWorker = kindWorker[*resource.Skill]{nodeWorker: w, what: "skills", list: s.api.list, settleAll: s.settleAll}
	return s
}

// settleAll brings every skill of the owner's to the node. again is whether
// something moved underneath it.
func (w *skillWorker) settleAll(ctx context.Context, holds []*resource.Skill, asked bool) (again bool, err error) {
	skills, err := w.store.Skills(ctx, w.node.owner)
	if err != nil {
		return false, err
	}
	records, err := w.store.NodeSkills(ctx, w.node.owner)
	if err != nil {
		return false, err
	}
	known := map[uuid.UUID]hubstore.NodeSkill{}
	for _, st := range records {
		if st.Node == w.node.ID {
			known[st.Skill] = st
		}
	}
	held := map[string]*resource.Skill{}
	for _, v := range holds {
		held[v.GetName()] = v
	}
	for _, skill := range skills {
		st, ok := known[skill.ID]
		if !ok {
			st = hubstore.NodeSkill{Node: w.node.ID, Skill: skill.ID}
		}
		p := &settling{w: w, skill: skill, st: st, held: held[skill.Name], resend: asked || st.Status != hubstore.SkillFailed || st.Revision != skill.Revision || time.Since(st.Updated) > mirrorRefusedFor}
		err := p.settle(ctx)
		switch {
		case err == nil:
		case moved(err), errors.Is(err, hubstore.ErrNoSkill):
			again = true
		default:
			return again, err
		}
	}
	return again, nil
}

// settling is one skill at one node.
type settling struct {
	w     *skillWorker
	skill hubstore.Skill
	st    hubstore.NodeSkill
	// held is what the node has by that name, nil when nothing.
	held   *resource.Skill
	resend bool
}

// holds has the report say what the node holds by this name now, nil when
// nothing. It goes before what is recorded in the store: once a removed skill is
// forgotten there, one still reported would pass for the node's own.
func (p *settling) holds(now *resource.Skill) {
	p.w.found(func(r *skillReport) {
		// Another slice, since the one there may be being read.
		next := slices.DeleteFunc(slices.Clone(r.holds), func(v *resource.Skill) bool { return v.GetName() == p.skill.Name })
		if now != nil {
			next = append(next, now)
		}
		r.holds = next
	})
}

// settle does what one skill needs at one node, which follows from three
// digests: what the hub has, what the hub last gave the node, and what the node
// holds. A node that holds anything else than the first two was changed there,
// and what somebody wrote is not the hub's to replace: that is a conflict, and
// its owner's to decide.
//
// What is sent is recorded as offered before it is, since an answer can be lost
// after the node did what it was asked. Without that the hub's own contents
// would be found there later and taken for somebody's change.
func (p *settling) settle(ctx context.Context) error {
	digest := p.held.GetDigest()
	ours := p.held != nil && digest != "" && (digest == p.st.Applied || digest == p.st.Offered)
	if !p.skill.Erased.IsZero() {
		switch {
		case p.st.Status == "":
			return nil // It was never here.
		case p.held == nil:
			return p.w.store.ForgetNodeSkill(ctx, p.st)
		case !ours:
			return p.conflict(ctx, digest)
		case !p.resend:
			return nil
		}
		if err := p.w.api.erase(ctx, p.skill.Name); err != nil && connect.CodeOf(err) != connect.CodeNotFound {
			return p.failed(ctx, err)
		}
		p.holds(nil)
		return p.w.store.ForgetNodeSkill(ctx, p.st)
	}

	if p.st.Status == hubstore.SkillKept {
		if p.st.Held == digest {
			return nil
		}
		// Taking the decision back is about what is there by then.
		p.st.Revision, p.st.Held = p.skill.Revision, digest
		return p.record(ctx)
	}
	same := p.held != nil && digest == p.skill.Digest
	switch {
	case same && p.held.GetEnabled() == p.skill.Enabled && (p.held.GetHub() || p.w.unmarked):
		return p.synced(ctx)
	case p.held != nil && !same && !ours:
		return p.conflict(ctx, digest)
	case !p.resend:
		return nil
	}

	skill, files := p.skill, []skillconfig.File(nil)
	if !same {
		var err error
		if skill, files, err = p.w.store.SkillFiles(ctx, p.skill.ID); err != nil {
			return err
		}
		if skill.Revision != p.skill.Revision {
			return hubstore.ErrStale
		}
	}
	p.st.Status, p.st.Revision, p.st.Error = hubstore.SkillPending, skill.Revision, ""
	if ours {
		// Whichever of the two it was, this is what it has now.
		p.st.Applied = digest
	}
	p.st.Offered, p.st.Held = skill.Digest, ""
	if err := p.record(ctx); err != nil {
		return err
	}
	var now *resource.Skill
	var err error
	if p.held == nil {
		now, err = p.w.api.add(ctx, skill, files)
	} else {
		now, err = p.w.api.patch(ctx, p.held, skill, files)
	}
	if err != nil {
		return p.failed(ctx, err)
	}
	p.holds(now)
	p.w.unmarked = !now.GetHub()
	if now.GetDigest() != skill.Digest || now.GetEnabled() != skill.Enabled {
		return p.failed(ctx, connect.NewError(connect.CodeInternal, errors.New("the node did not keep the skill as it was sent")))
	}
	return p.synced(ctx)
}

func (p *settling) record(ctx context.Context) error {
	st, err := p.w.store.RecordNodeSkill(ctx, p.st)
	if err == nil {
		p.st = st
	}
	return err
}

func (p *settling) synced(ctx context.Context) error {
	want := p.st
	want.Status, want.Revision, want.Applied, want.Offered, want.Held, want.Error = hubstore.SkillSynced, p.skill.Revision, p.skill.Digest, p.skill.Digest, "", ""
	if want == p.st {
		return nil
	}
	p.st = want
	return p.record(ctx)
}

func (p *settling) conflict(ctx context.Context, digest string) error {
	want := p.st
	want.Status, want.Revision, want.Held, want.Error = hubstore.SkillConflict, p.skill.Revision, digest, ""
	if want == p.st {
		return nil
	}
	p.st = want
	return p.record(ctx)
}

// failed records a skill the node refused.
func (p *settling) failed(ctx context.Context, err error) error {
	if other := p.w.refused(ctx, err); other != nil {
		return other
	}
	p.st.Status, p.st.Revision, p.st.Error = hubstore.SkillFailed, p.skill.Revision, brief(err)
	return p.record(ctx)
}

// nodeSkillsClient calls a node's Manager over the connection the node opened.
// The hub is the one asking here, and not a browser through it: the node takes
// either for its owner, because it is the connection that is trusted.
type nodeSkillsClient struct {
	listing  *connect.Client[resource.SkillListRequest, resource.SkillListResponse]
	adding   *connect.Client[resource.SkillAddRequest, resource.Skill]
	patching *connect.Client[resource.SkillPatchRequest, resource.Skill]
	erasing  *connect.Client[resource.SkillRef, resource.SkillEraseResponse]
	reading  *connect.Client[resource.SkillRef, resource.SkillContent]
	sending  *connect.Client[resource.SkillUpload, resource.SkillSource]
}

func newNodeSkillsClient(r *remote) nodeSkillsClient {
	client := nodeClient(r)
	at, limit := r.target.String(), connect.WithReadMaxBytes(maxNodeAnswer)
	return nodeSkillsClient{
		listing:  connect.NewClient[resource.SkillListRequest, resource.SkillListResponse](client, at+resource.SkillService_List_FullMethodName, limit),
		adding:   connect.NewClient[resource.SkillAddRequest, resource.Skill](client, at+resource.SkillService_Add_FullMethodName, limit),
		patching: connect.NewClient[resource.SkillPatchRequest, resource.Skill](client, at+resource.SkillService_Patch_FullMethodName, limit),
		erasing:  connect.NewClient[resource.SkillRef, resource.SkillEraseResponse](client, at+resource.SkillService_Erase_FullMethodName, limit),
		reading:  connect.NewClient[resource.SkillRef, resource.SkillContent](client, at+resource.SkillService_Download_FullMethodName, connect.WithReadMaxBytes(maxNodeSkill)),
		sending:  connect.NewClient[resource.SkillUpload, resource.SkillSource](client, at+resource.SkillService_Upload_FullMethodName, limit),
	}
}

// maxNodeSkill is a skill as a node gives it, with its paths around it.
const maxNodeSkill = skillconfig.MaxBytes + 4<<20

// contents are a skill's files as a call has them: the files, or for a skill
// that is too large for one message the archive of them, which is sent first.
type contents struct {
	files  []*resource.SkillFile
	source *resource.SkillSource
}

func (c nodeSkillsClient) contents(ctx context.Context, files []skillconfig.File) (contents, error) {
	if skillconfig.Inline(files) {
		return contents{files: skillFiles(files)}, nil
	}
	b, err := skillconfig.Pack(files)
	if err != nil {
		return contents{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, mirrorWriteLimit)
	defer cancel()
	stream := c.sending.CallClientStream(ctx)
	for left := b; len(left) > 0; {
		n := min(len(left), skillconfig.MaxPiece)
		m := resource.SkillUpload_builder{Data: left[:n]}
		if len(left) == len(b) {
			m.Size = proto.Int64(int64(len(b)))
		}
		if err := stream.Send(m.Build()); err != nil {
			break // The node has answered, and says why below.
		}
		left = left[n:]
	}
	res, err := stream.CloseAndReceive()
	if connect.CodeOf(err) == connect.CodeUnimplemented {
		// Of this skill alone: the node takes the others.
		return contents{}, connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf("the node's cxz is too old for a skill this large; it takes %d files and %s. Update it",
			skillconfig.InlineFiles, skillconfig.SizeText(skillconfig.InlineBytes)))
	}
	if err != nil {
		return contents{}, err
	}
	if want := skillconfig.ArchiveDigest(b); res.Msg.GetRef().GetDigest() != want {
		return contents{}, connect.NewError(connect.CodeInternal, errors.New("the skill did not arrive at the node as it was sent"))
	}
	return contents{source: resource.SkillSource_builder{Ref: resource.SkillSource_Ref_builder{Digest: res.Msg.GetRef().GetDigest()}.Build()}.Build()}, nil
}

func (c nodeSkillsClient) list(ctx context.Context) ([]*resource.Skill, error) {
	// A library is smaller than one page; see [skillconfig.MaxSkills].
	res, err := call(ctx, c.listing, mirrorReadLimit, resource.SkillListRequest_builder{Size: 500}.Build())
	if err != nil {
		return nil, err
	}
	if res.GetNext() != "" {
		return nil, connect.NewError(connect.CodeOutOfRange, errors.New("the node lists more skills than it can have"))
	}
	return res.GetItems(), nil
}

// add stores a skill the node does not have. The node is told what the digest is
// to be and stores nothing else. One too old for that is caught by what it
// answers; see [settling.settle].
func (c nodeSkillsClient) add(ctx context.Context, v hubstore.Skill, files []skillconfig.File) (*resource.Skill, error) {
	in, err := c.contents(ctx, files)
	if err != nil {
		return nil, err
	}
	return call(ctx, c.adding, mirrorWriteLimit, resource.SkillAddRequest_builder{Name: v.Name, Enabled: v.Enabled, Hub: proto.Bool(true), Files: in.files, Source: in.source, Packed: proto.Bool(in.source != nil), ContentsDigest: &v.Digest}.Build())
}

// patch replaces what the node holds, provided it still is what was seen there.
// Without files only the default is switched.
func (c nodeSkillsClient) patch(ctx context.Context, held *resource.Skill, v hubstore.Skill, files []skillconfig.File) (*resource.Skill, error) {
	in, err := c.contents(ctx, files)
	if err != nil {
		return nil, err
	}
	req := resource.SkillPatchRequest_builder{Ref: skillNamed(v.Name), Enabled: proto.Bool(v.Enabled), Hub: proto.Bool(true), Files: in.files, Source: in.source, Packed: proto.Bool(in.source != nil)}
	if len(files) > 0 {
		req.ContentsDigest = &v.Digest
	}
	if held.GetDateUpdated() != nil {
		req.DateUpdated = held.GetDateUpdated()
	} else {
		req.DateUpdatedForce = proto.Bool(true)
	}
	return call(ctx, c.patching, mirrorWriteLimit, req.Build())
}

func (c nodeSkillsClient) erase(ctx context.Context, name string) error {
	_, err := call(ctx, c.erasing, mirrorWriteLimit, skillNamed(name))
	return err
}

func (c nodeSkillsClient) download(ctx context.Context, name string) ([]skillconfig.File, error) {
	res, err := call(ctx, c.reading, mirrorWriteLimit, skillNamed(name))
	if err != nil {
		return nil, err
	}
	var files []skillconfig.File
	for _, f := range res.GetFiles() {
		files = append(files, skillconfig.File{Path: f.GetPath(), Data: f.GetData(), Executable: f.GetExecutable()})
	}
	return files, nil
}

func skillNamed(name string) *resource.SkillRef {
	return resource.SkillRef_builder{Name: proto.String(name)}.Build()
}

func skillFiles(files []skillconfig.File) []*resource.SkillFile {
	var out []*resource.SkillFile
	for _, f := range files {
		out = append(out, resource.SkillFile_builder{Path: proto.String(f.Path), Data: f.Data, Executable: proto.Bool(f.Executable)}.Build())
	}
	return out
}
