package webui

import (
	"context"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
)

// skillMirror brings the skills people keep at this hub to their nodes. There
// is one worker for each attached node, and it does not follow events: it
// compares what the hub has with what the node says it holds, and does what is
// missing. So a node that was away, a call whose answer was lost and a hub that
// restarted are all the same case.
//
// Contents the hub never gave a node are its owner's own work there, and are
// neither replaced nor erased; see [skillWorker.settle].
type skillMirror struct {
	store *hubstore.Store
	ctx   context.Context
	stop  context.CancelFunc
	wg    sync.WaitGroup

	mu      sync.Mutex
	closed  bool
	workers map[uuid.UUID]*skillWorker
}

// How long things take. They are variables for tests.
var (
	// skillInterval is how often a node is compared when nothing asks for it,
	// which is how a change made on the node itself is noticed.
	skillInterval = time.Minute
	// skillRetry is the first wait after a node could not be compared. It
	// doubles up to skillInterval.
	skillRetry = 5 * time.Second
	// skillRefusedFor is how long a node that refused a skill is not sent the
	// same one again, unless something changed or it attached anew.
	skillRefusedFor = 10 * time.Minute
	skillReadLimit  = 30 * time.Second
	// skillWriteLimit is longer because a Manager answers only once every
	// running project was given the change.
	skillWriteLimit = 2 * time.Minute
)

func newSkillMirror(store *hubstore.Store) *skillMirror {
	ctx, stop := context.WithCancel(context.Background())
	return &skillMirror{store: store, ctx: ctx, stop: stop, workers: map[uuid.UUID]*skillWorker{}}
}

// attached starts the worker of a node that just attached, in place of the one
// of the attachment before.
func (m *skillMirror) attached(r *remote) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	prev := m.workers[r.ID]
	ctx, cancel := context.WithCancel(m.ctx)
	w := &skillWorker{store: m.store, node: r, api: newNodeSkillsClient(r), gone: r.slot.Gone(), wake: make(chan struct{}, 1), cancel: cancel, done: make(chan struct{})}
	m.workers[r.ID] = w
	m.wg.Go(func() {
		defer close(w.done)
		defer cancel()
		if prev != nil {
			prev.cancel()
			<-prev.done
		}
		w.run(ctx)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.workers[r.ID] == w {
			delete(m.workers, r.ID)
		}
	})
}

// changed has nodes compared now rather than at their next turn.
func (m *skillMirror) changed(nodes ...*remote) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range nodes {
		if w := m.workers[r.ID]; w != nil {
			select {
			case w.wake <- struct{}{}:
			default:
			}
		}
	}
}

// report is what the node's worker last found, and whether it has one, which
// is while it is attached.
func (m *skillMirror) report(node uuid.UUID) (skillReport, bool) {
	m.mu.Lock()
	w := m.workers[node]
	m.mu.Unlock()
	if w == nil {
		return skillReport{}, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.report, true
}

// close ends every worker and waits for them, so that the store can be closed.
func (m *skillMirror) close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.stop()
	m.wg.Wait()
}

// skillReport is what is known of a node as a whole.
type skillReport struct {
	// checked is whether the node has answered since it attached.
	checked bool
	// outdated is a node whose Manager does not have skills, or not all of what
	// is needed to bring some.
	outdated bool
	err      string
	// holds is the node's library.
	holds []*resource.Skill
}

type skillWorker struct {
	store *hubstore.Store
	node  *remote
	api   nodeSkillsClient
	// gone is closed when the attachment this is for has ended.
	gone   <-chan struct{}
	wake   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}

	mu     sync.Mutex
	report skillReport
}

func (w *skillWorker) run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	asked, wait := true, skillRetry
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.gone:
			return
		case <-w.wake:
			asked = true
		case <-timer.C:
		}
		if w.over(ctx) {
			return // Several may have been ready.
		}
		if w.compare(ctx, asked) {
			wait = skillRetry
			timer.Reset(skillInterval)
		} else {
			timer.Reset(wait)
			wait = min(2*wait, skillInterval)
		}
		asked = false
	}
}

// over reports that there is no node to talk to any more. A call that fails then
// says nothing about the node.
func (w *skillWorker) over(ctx context.Context) bool {
	select {
	case <-w.gone:
		return true
	default:
		return ctx.Err() != nil
	}
}

// compare is one pass over the node. It reports whether it got through, rather
// than having to be tried again soon. asked is whether something happened, as
// opposed to time having passed.
func (w *skillWorker) compare(ctx context.Context, asked bool) bool {
	holds, err := w.api.list(ctx)
	if err == nil {
		w.found(func(r *skillReport) { r.checked, r.holds = true, holds })
		var again bool
		if again, err = w.settleAll(ctx, holds, asked); err == nil {
			w.ended("", false)
			return !again
		}
	}
	if w.over(ctx) || errors.Is(err, attach.ErrNotAttached) {
		return false
	}
	if connect.CodeOf(err) == connect.CodeUnimplemented {
		// Nothing to try again soon: it takes an update of the node, which is
		// noticed at the next turn or when it attaches again.
		w.ended("", true)
		return true
	}
	w.ended(brief(err), false)
	return false
}

func (w *skillWorker) found(change func(*skillReport)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	change(&w.report)
}

// ended records how a pass ended, and logs it if that is news.
func (w *skillWorker) ended(message string, outdated bool) {
	w.mu.Lock()
	news := message != w.report.err || outdated != w.report.outdated
	w.report.err, w.report.outdated = message, outdated
	if outdated {
		w.report.checked, w.report.holds = true, nil
	}
	w.mu.Unlock()
	switch {
	case !news:
	case outdated:
		log.Printf("cxz web: node %s: its Manager is too old to be brought skills", w.node.ID)
	case message != "":
		log.Printf("cxz web: node %s: skills: %s", w.node.ID, message)
	}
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
		p := &settling{w: w, skill: skill, st: st, held: held[skill.Name], resend: asked || st.Status != hubstore.SkillFailed || st.Revision != skill.Revision || time.Since(st.Updated) > skillRefusedFor}
		err := p.settle(ctx)
		switch {
		case err == nil:
		case errors.Is(err, hubstore.ErrStale), errors.Is(err, hubstore.ErrNoSkill), errors.Is(err, errHeldChanged):
			again = true
		default:
			return again, err
		}
	}
	return again, nil
}

// errHeldChanged is a node whose skill is no longer what the pass saw.
var errHeldChanged = errors.New("the node's skill changed meanwhile")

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
	case same && p.held.GetEnabled() == p.skill.Enabled:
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

// failed records a skill the node refused, which is no reason not to go on
// with the others. An error that is about the node and not about the skill is
// returned.
func (p *settling) failed(ctx context.Context, err error) error {
	if p.w.over(ctx) || errors.Is(err, attach.ErrNotAttached) {
		return err
	}
	switch connect.CodeOf(err) {
	case connect.CodeAlreadyExists, connect.CodeAborted, connect.CodeNotFound:
		return errHeldChanged
	case connect.CodeInvalidArgument, connect.CodeFailedPrecondition, connect.CodeResourceExhausted, connect.CodeInternal, connect.CodeUnknown, connect.CodeDeadlineExceeded:
		p.st.Status, p.st.Revision, p.st.Error = hubstore.SkillFailed, p.skill.Revision, brief(err)
		return p.record(ctx)
	}
	return err
}

// brief is an error to keep and to show. Its words may be the node's.
func brief(err error) string {
	message := err.Error()
	var wire *connect.Error
	if errors.As(err, &wire) {
		message = wire.Message()
	}
	message = strings.ToValidUTF8(message, "?")
	if r := []rune(message); len(r) > 300 {
		message = string(r[:300]) + "…"
	}
	return message
}

// maxNodeAnswer is how much of a node's answer the hub reads: a skill's worth,
// and what is around it.
const maxNodeAnswer = 4 << 20

// nodeSkillsClient calls a node's Manager over the connection the node opened.
// The hub is the one asking here, and not a browser through it: the node takes
// either for its owner, because it is the connection that is trusted.
type nodeSkillsClient struct {
	listing  *connect.Client[resource.SkillListRequest, resource.SkillListResponse]
	adding   *connect.Client[resource.SkillAddRequest, resource.Skill]
	patching *connect.Client[resource.SkillPatchRequest, resource.Skill]
	erasing  *connect.Client[resource.SkillRef, resource.SkillEraseResponse]
	reading  *connect.Client[resource.SkillRef, resource.SkillContent]
}

func newNodeSkillsClient(r *remote) nodeSkillsClient {
	// Without the timeout of [hubClient], which is for asking about a sign-in:
	// each call here has its own.
	client := &http.Client{Transport: r.slot, CheckRedirect: r.client.CheckRedirect}
	at, limit := r.target.String(), connect.WithReadMaxBytes(maxNodeAnswer)
	return nodeSkillsClient{
		listing:  connect.NewClient[resource.SkillListRequest, resource.SkillListResponse](client, at+resource.SkillService_List_FullMethodName, limit),
		adding:   connect.NewClient[resource.SkillAddRequest, resource.Skill](client, at+resource.SkillService_Add_FullMethodName, limit),
		patching: connect.NewClient[resource.SkillPatchRequest, resource.Skill](client, at+resource.SkillService_Patch_FullMethodName, limit),
		erasing:  connect.NewClient[resource.SkillRef, resource.SkillEraseResponse](client, at+resource.SkillService_Erase_FullMethodName, limit),
		reading:  connect.NewClient[resource.SkillRef, resource.SkillContent](client, at+resource.SkillService_Download_FullMethodName, limit),
	}
}

func call[Req, Res any](ctx context.Context, c *connect.Client[Req, Res], limit time.Duration, req *Req) (*Res, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	res, err := c.CallUnary(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}

func (c nodeSkillsClient) list(ctx context.Context) ([]*resource.Skill, error) {
	// A library is smaller than one page; see [skillconfig.MaxSkills].
	res, err := call(ctx, c.listing, skillReadLimit, resource.SkillListRequest_builder{Size: 500}.Build())
	if err != nil {
		return nil, err
	}
	if res.GetNext() != "" {
		return nil, connect.NewError(connect.CodeOutOfRange, errors.New("the node lists more skills than it can have"))
	}
	return res.GetItems(), nil
}

func (c nodeSkillsClient) add(ctx context.Context, v hubstore.Skill, files []skillconfig.File) (*resource.Skill, error) {
	return call(ctx, c.adding, skillWriteLimit, resource.SkillAddRequest_builder{Name: v.Name, Enabled: v.Enabled, Files: skillFiles(files)}.Build())
}

// patch replaces what the node holds, provided it still is what was seen there.
// Without files only the default is switched.
func (c nodeSkillsClient) patch(ctx context.Context, held *resource.Skill, v hubstore.Skill, files []skillconfig.File) (*resource.Skill, error) {
	req := resource.SkillPatchRequest_builder{Ref: skillNamed(v.Name), Enabled: proto.Bool(v.Enabled), Files: skillFiles(files)}
	if held.GetDateUpdated() != nil {
		req.DateUpdated = held.GetDateUpdated()
	} else {
		req.DateUpdatedForce = proto.Bool(true)
	}
	return call(ctx, c.patching, skillWriteLimit, req.Build())
}

func (c nodeSkillsClient) erase(ctx context.Context, name string) error {
	_, err := call(ctx, c.erasing, skillWriteLimit, skillNamed(name))
	return err
}

func (c nodeSkillsClient) download(ctx context.Context, name string) ([]skillconfig.File, error) {
	res, err := call(ctx, c.reading, skillReadLimit, skillNamed(name))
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
