package webui

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/hostaudit"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/hubupdate"
	"github.com/lesomnus/cxz/resource"
)

// A hub asks its nodes to update themselves. It says to which version and to
// whom it matters, brings that to the node once it is there, and follows what
// becomes of it. Everything about the release is the node's; see [hubupdate].

const updatesPath = "/hub/updates"

// What a request is at the hub, besides what it is at the node.
const (
	// updatePending is one the node does not have yet, as far as is known.
	updatePending = "pending"
	// updateRefused is one the node, or this hub for it, did not take.
	updateRefused = "refused"
	// updateSkipped is one there was nothing to do for, or whose sequence was
	// stopped before it.
	updateSkipped = "skipped"
)

// How long things take. They are variables for tests.
var (
	// updateIdle is how often a node is asked for its version, and updateActive
	// how often while it has a request.
	updateIdle   = time.Minute
	updateActive = 5 * time.Second
	updateSweep  = 30 * time.Second
	// updateFresh is how old what a node said may be when somebody looks.
	updateFresh = 10 * time.Second
	// updateGrace is how long after its time a request that the node took is
	// still waited for, whose Manager may be in the middle of it.
	updateGrace = 30 * time.Minute
	updateAsk   = 20 * time.Second
	updateSend  = 75 * time.Second
	// updateStarts are how many requests to start somebody has in a minute.
	updateStarts = 20
)

// updates brings requests to nodes. Each attached node has a loop for as long as
// one attachment of it lasts.
type updates struct {
	auth  *browserAuth
	store *hubstore.Store
	hub   *hub
	ctx   context.Context
	stop  context.CancelFunc
	wg    sync.WaitGroup

	// deciding orders who of a sequence is next with what ends one.
	deciding sync.Mutex

	mu       sync.Mutex
	closed   bool
	loops    map[uuid.UUID]*updateLoop
	started  map[uuid.UUID][]time.Time
	versions map[uuid.UUID]nodeVersion
}

// nodeVersion is what a node last said, and when.
type nodeVersion struct {
	hubupdate.Status
	seen time.Time
}

type updateLoop struct {
	node *remote
	gone <-chan struct{}
	wake chan struct{}
	// answers is whether the node's Manager could be asked last time.
	answers bool
}

func newUpdates(ctx context.Context, a *browserAuth) (*updates, error) {
	u := &updates{auth: a, store: a.members.store, hub: a.hub, loops: map[uuid.UUID]*updateLoop{}, started: map[uuid.UUID][]time.Time{}, versions: map[uuid.UUID]nodeVersion{}}
	known, err := u.store.NodeVersions(ctx)
	if err != nil {
		return nil, err
	}
	for id, v := range known {
		var s hubupdate.Status
		if json.Unmarshal(v.Status, &s) == nil {
			u.versions[id] = nodeVersion{s, v.Seen}
		}
	}
	u.ctx, u.stop = context.WithCancel(context.Background())
	u.wg.Go(u.sweep)
	return u, nil
}

func (u *updates) close() {
	u.mu.Lock()
	u.closed = true
	u.mu.Unlock()
	u.stop()
	u.wg.Wait()
}

// attached starts the loop of a node that just attached.
func (u *updates) attached(r *remote) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.closed {
		return
	}
	l := &updateLoop{node: r, gone: r.slot.Gone(), wake: make(chan struct{}, 1)}
	u.loops[r.ID] = l
	u.wg.Go(func() {
		u.run(l)
		u.mu.Lock()
		defer u.mu.Unlock()
		if u.loops[r.ID] == l {
			delete(u.loops, r.ID)
		}
	})
}

func (u *updates) run(l *updateLoop) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	ctx, cancel := context.WithCancel(u.ctx)
	defer cancel()
	go func() {
		select {
		case <-l.gone:
			cancel()
		case <-ctx.Done():
		}
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-l.wake:
		case <-timer.C:
		}
		if ctx.Err() != nil {
			return
		}
		wait := updateIdle
		if u.visit(ctx, l) {
			wait = updateActive
		}
		timer.Reset(wait)
	}
}

// wake has nodes looked at now, all that are attached without any named.
func (u *updates) wake(nodes ...uuid.UUID) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for id, l := range u.loops {
		if len(nodes) > 0 && !slices.Contains(nodes, id) {
			continue
		}
		select {
		case l.wake <- struct{}{}:
		default:
		}
	}
}

func (u *updates) version(node uuid.UUID) (nodeVersion, bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	v, ok := u.versions[node]
	return v, ok
}

// saw keeps what a node said of itself. What it said of a request goes with that.
func (u *updates) saw(ctx context.Context, node uuid.UUID, s hubupdate.Status) {
	s.Request = nil
	v := nodeVersion{s, time.Now().UTC()}
	u.mu.Lock()
	u.versions[node] = v
	u.mu.Unlock()
	data, err := json.Marshal(s)
	if err == nil {
		err = u.store.PutNodeVersion(ctx, hubstore.NodeVersion{Node: node, Status: data, Seen: v.seen})
	}
	if err != nil && ctx.Err() == nil && !errors.Is(err, hubstore.ErrNoNode) {
		log.Printf("cxz web: node %s: its version is not kept: %v", node, err)
	}
}

// visit asks a node how it is and does what is next of its request. It reports
// whether there is more to come soon.
func (u *updates) visit(ctx context.Context, l *updateLoop) bool {
	r := l.node
	open, err := u.store.OpenUpdate(ctx, r.ID)
	if err != nil && !errors.Is(err, hubstore.ErrNoUpdate) {
		log.Printf("cxz web: %v", err)
		return true
	}
	has := err == nil
	said, err := u.ask(ctx, r, open.ID)
	u.mu.Lock()
	l.answers = err == nil
	u.mu.Unlock()
	if err != nil {
		return true // Its Manager may be the one that is being replaced.
	}
	if !has {
		return false
	}
	switch {
	case open.Delivered.IsZero():
		u.deliver(ctx, r, open, said)
	case said.Request != nil && said.Request.ID == open.ID:
		if open.CancelledBy != uuid.Nil && !hubupdate.Over(said.Request.State) {
			u.takeBack(ctx, r, open)
			return true
		}
		u.follow(ctx, open.ID, *said.Request)
	case open.CancelledBy != uuid.Nil:
		// It never got there.
		u.finish(ctx, open.ID, hubupdate.Cancelled, hubupdate.CancelledCode, "")
	default:
		// The answer was lost with the request, or the node put it off. The same
		// request arrives twice at worst.
		u.deliver(ctx, r, open, said)
	}
	return true
}

var errNodeTooOld = errors.New("this node is too old to be updated from the hub")

// exchange is one request to a node at [hubupdate.Path].
func (u *updates) exchange(ctx context.Context, r *remote, limit time.Duration, method, query string, in, out any) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return 0, err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.target.String()+hubupdate.Path+query, body)
	if err != nil {
		return 0, err
	}
	res, err := nodeClient(r).Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	kind, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if kind != "application/json" || res.StatusCode == http.StatusNotImplemented {
		// An older gateway answers with its page, or that there is none.
		if res.StatusCode == http.StatusOK || res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusNotImplemented || res.StatusCode == http.StatusMethodNotAllowed {
			return res.StatusCode, errNodeTooOld
		}
		return res.StatusCode, fmt.Errorf("the node answered %s", http.StatusText(res.StatusCode))
	}
	return res.StatusCode, json.NewDecoder(io.LimitReader(res.Body, hubupdate.Most)).Decode(out)
}

// ask is what a node says of itself, and of the request with this id. One that is
// too old for that says less, and is Refuses with [hubupdate.TooOld].
func (u *updates) ask(ctx context.Context, r *remote, id uuid.UUID) (hubupdate.Status, error) {
	var s hubupdate.Status
	query := ""
	if id != uuid.Nil {
		query = "?id=" + id.String()
	}
	code, err := u.exchange(ctx, r, updateAsk, http.MethodGet, query, nil, &s)
	if errors.Is(err, errNodeTooOld) {
		if s, err = u.askOld(ctx, r); err != nil {
			return s, err
		}
	} else if err == nil && (code != http.StatusOK || s.Installation == "") {
		err = errors.New("the node cannot say how it is updated now")
	}
	if err != nil {
		return s, err
	}
	s = bounded(s)
	u.saw(ctx, r.ID, s)
	return s, nil
}

func (u *updates) askOld(ctx context.Context, r *remote) (hubupdate.Status, error) {
	client := connect.NewClient[resource.EngineRequest, resource.InstallationVersion](nodeClient(r), r.target.String()+resource.InstallationService_Version_FullMethodName)
	v, err := call(ctx, client, updateAsk, &resource.EngineRequest{})
	s := hubupdate.Status{Refuses: hubupdate.TooOld}
	if connect.CodeOf(err) == connect.CodeUnimplemented {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	s.Running = hubupdate.Version{Version: v.GetVersion(), Revision: v.GetRevision()}
	s.Channel, s.Pin, s.Installation = v.GetChannel(), v.GetPin(), v.GetInstallationId()
	if v.GetProjectBackend() == "kubernetes" {
		s.Refuses = hubupdate.Deployment
	}
	return s, nil
}

// bounded is what a node said, no longer than it has any reason to be.
func bounded(s hubupdate.Status) hubupdate.Status {
	short := func(v string) string {
		if v = hubupdate.Plain(v); len(v) > 128 {
			return strings.ToValidUTF8(v[:128], "")
		}
		return v
	}
	s.Installation, s.Channel, s.Mode, s.Refuses, s.Pin = short(s.Installation), short(s.Channel), short(s.Mode), short(s.Refuses), short(s.Pin)
	s.Running = hubupdate.Version{Version: short(s.Running.Version), Revision: short(s.Running.Revision)}
	if s.Available != nil {
		s.Available = &hubupdate.Version{Version: short(s.Available.Version), Revision: short(s.Available.Revision)}
	}
	s.Outdated = s.Outdated[:min(len(s.Outdated), 20)]
	for i := range s.Outdated {
		s.Outdated[i].Revision = short(s.Outdated[i].Revision)
	}
	return s
}

// mayUpdate is whether somebody may have a node updated: its owner, or an
// administrator of the hub.
func mayUpdate(user hubstore.User, r *remote) bool {
	return r.Node && (r.owner == user.ID || user.Admin)
}

// stillMay checks again at delivery, which can be a day after the request.
// A refusal has a reason safe to show. No answer yet (false, "") leaves the
// request pending for the next visit, without ending the whole sequence.
func (u *updates) stillMay(ctx context.Context, requester uuid.UUID, r *remote) (bool, string) {
	const noLongerAdmitted = "whoever asked for it is not admitted to this hub any more"
	user, err := u.store.User(ctx, requester)
	if errors.Is(err, hubstore.ErrNotFound) {
		return false, noLongerAdmitted
	}
	if err != nil {
		return false, ""
	}
	rights, err := u.auth.members.permissions(ctx, user.ID, time.Now())
	if errors.Is(err, errSuspended) {
		return false, noLongerAdmitted
	}
	if err != nil || u.hub.suspension(requester) != "" {
		// An outage also suspends attachments until roster can be checked.
		return false, ""
	}
	if !rights.Covers(updatesMethod) {
		return false, "update permission withdrawn"
	}
	user.Admin = rights.Covers(adminMethod)
	if !mayUpdate(user, r) {
		return false, "whoever asked for it may not update this node any more"
	}
	return true, ""
}

func askedBy(requester uuid.UUID, r *remote) string {
	if requester == r.owner {
		return "user " + requester.String() + ", its owner"
	}
	return "user " + requester.String() + ", an administrator of the hub"
}

// deliver brings a request to its node, if it is its turn.
func (u *updates) deliver(ctx context.Context, r *remote, v hubstore.NodeUpdate, said hubupdate.Status) {
	if v.CancelledBy != uuid.Nil {
		u.finish(ctx, v.ID, hubupdate.Cancelled, hubupdate.CancelledCode, "")
		return
	}
	if !v.Expires.After(time.Now()) {
		u.expire(ctx, v)
		return
	}
	if allowed, why := u.stillMay(ctx, v.Requester, r); !allowed {
		if why != "" && ctx.Err() == nil {
			u.finish(ctx, v.ID, updateRefused, hubupdate.Requester, why)
		}
		return
	}
	switch {
	case said.Refuses == hubupdate.TooOld:
		u.finish(ctx, v.ID, updateRefused, hubupdate.TooOld, errNodeTooOld.Error())
		return
	case v.Installation != "" && v.Installation != said.Installation:
		u.finish(ctx, v.ID, updateRefused, hubupdate.OtherNode, "another installation has joined as this node since it was asked for")
		return
	case !u.turn(ctx, v):
		return
	}
	ask := hubupdate.Ask{ID: v.ID, Installation: said.Installation, Target: v.Target, By: askedBy(v.Requester, r), Issued: v.Created, Expires: v.Expires}
	var answer hubupdate.Answer
	code, err := u.exchange(ctx, r, updateSend, http.MethodPost, "", ask, &answer)
	switch {
	case errors.Is(err, errNodeTooOld):
		u.finish(ctx, v.ID, updateRefused, hubupdate.TooOld, err.Error())
	case err != nil || answer.Later || code == http.StatusServiceUnavailable:
		// Whether it arrived is seen when the node is next asked.
	case answer.Progress != nil && answer.Progress.ID == v.ID:
		u.follow(ctx, v.ID, *answer.Progress)
	case answer.Code == hubupdate.UpToDate:
		u.finish(ctx, v.ID, updateSkipped, hubupdate.UpToDate, answer.Reason)
	default:
		u.finish(ctx, v.ID, updateRefused, cmp.Or(answer.Code, hubupdate.Invalid), answer.Reason)
	}
}

// turn reports whether a request may be sent now, and if so has it down as sent.
// Of one sequence only one node is at it at a time, and those that are there go
// before those that are not.
func (u *updates) turn(ctx context.Context, v hubstore.NodeUpdate) bool {
	u.deciding.Lock()
	defer u.deciding.Unlock()
	if v.Batch != uuid.Nil && v.Delivered.IsZero() {
		open, err := u.store.OpenUpdates(ctx)
		if err != nil {
			return false
		}
		for _, other := range open {
			if other.Batch != v.Batch || other.ID == v.ID {
				continue
			}
			if !other.Delivered.IsZero() || other.Position < v.Position && other.CancelledBy == uuid.Nil && u.answering(other.Node) {
				return false
			}
		}
	}
	_, err := u.store.ChangeUpdate(ctx, v.ID, func(v *hubstore.NodeUpdate) error {
		if v.CancelledBy != uuid.Nil {
			return hubstore.ErrNoUpdate
		}
		if v.Delivered.IsZero() {
			v.Delivered = time.Now().UTC()
		}
		return nil
	})
	return err == nil
}

func (u *updates) answering(node uuid.UUID) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	l := u.loops[node]
	return l != nil && l.answers
}

func (u *updates) takeBack(ctx context.Context, r *remote, v hubstore.NodeUpdate) {
	var answer hubupdate.Answer
	_, err := u.exchange(ctx, r, updateSend, http.MethodDelete, "", map[string]string{"id": v.ID.String(), "by": "user " + v.CancelledBy.String()}, &answer)
	switch {
	case err != nil || answer.Later:
	case answer.Progress != nil && answer.Progress.ID == v.ID:
		u.follow(ctx, v.ID, *answer.Progress)
	case answer.Code == hubupdate.Unknown:
		u.finish(ctx, v.ID, hubupdate.Cancelled, hubupdate.CancelledCode, "")
	default:
		// Too late: it goes on, and is followed again.
		_, _ = u.store.ChangeUpdate(ctx, v.ID, func(v *hubstore.NodeUpdate) error {
			v.CancelledBy, v.Code = uuid.Nil, hubupdate.TooLate
			return nil
		})
	}
}

// follow writes down what a node said of a request.
func (u *updates) follow(ctx context.Context, id uuid.UUID, p hubupdate.Progress) {
	switch p.State {
	case hubupdate.Waiting, hubupdate.Applying, hubupdate.Succeeded, hubupdate.Failed, hubupdate.Cancelled, hubupdate.Expired:
	default:
		return // Of a later version, which a node is not updated from the hub by.
	}
	over := hubupdate.Over(p.State)
	if !over {
		_, err := u.store.ChangeUpdate(ctx, id, func(v *hubstore.NodeUpdate) error {
			code := p.Code
			if code == "" && v.Code == hubupdate.TooLate {
				code = v.Code
			}
			v.State, v.Turns, v.Code, v.Reason = p.State, max(p.Turns, 0), hubupdate.Plain(code), hubupdate.Plain(p.Reason)
			v.From, v.To = hubupdate.Plain(p.From.Named()), hubupdate.Plain(p.To.Named())
			return nil
		})
		if err != nil && ctx.Err() == nil && !errors.Is(err, hubstore.ErrNoUpdate) {
			log.Printf("cxz web: %v", err)
		}
		return
	}
	u.end(ctx, id, func(v *hubstore.NodeUpdate) {
		v.State, v.Code, v.Reason = p.State, hubupdate.Plain(p.Code), hubupdate.Plain(p.Reason)
		v.From, v.To = hubupdate.Plain(p.From.Named()), hubupdate.Plain(p.To.Named())
	})
}

func (u *updates) finish(ctx context.Context, id uuid.UUID, state, code, reason string) {
	u.end(ctx, id, func(v *hubstore.NodeUpdate) {
		v.State, v.Code, v.Reason = state, hubupdate.Plain(code), hubupdate.Plain(reason)
	})
}

func (u *updates) expire(ctx context.Context, v hubstore.NodeUpdate) {
	u.finish(ctx, v.ID, hubupdate.Expired, hubupdate.ExpiredCode, "the node was not there to take it, or its turn did not come, in time")
}

// end finishes a request, records that, and goes on with its sequence: with the
// next, or, once one was refused or has failed, with none.
func (u *updates) end(ctx context.Context, id uuid.UUID, how func(*hubstore.NodeUpdate)) {
	// What a node said is not lost because it went right after.
	ctx = context.WithoutCancel(ctx)
	u.deciding.Lock()
	defer u.deciding.Unlock()
	v, err := u.endOne(ctx, id, how)
	if err != nil {
		return
	}
	if v.Batch == uuid.Nil {
		return
	}
	if v.State != hubupdate.Failed && v.State != updateRefused {
		u.wake()
		return
	}
	open, err := u.store.OpenUpdates(ctx)
	if err != nil {
		log.Printf("cxz web: a sequence of updates could not be stopped: %v", err)
		return
	}
	name := v.Node.String()
	if r := u.hub.node(v.Node); r != nil {
		name = r.Name()
	}
	for _, other := range open {
		if other.Batch == v.Batch && other.Delivered.IsZero() {
			_, _ = u.endOne(ctx, other.ID, func(o *hubstore.NodeUpdate) {
				o.State, o.Code, o.Reason = updateSkipped, hubupdate.Stopped, "the sequence was stopped because the update of "+name+" was "+map[string]string{hubupdate.Failed: "not successful", updateRefused: "refused"}[v.State]
			})
		}
	}
}

func (u *updates) endOne(ctx context.Context, id uuid.UUID, how func(*hubstore.NodeUpdate)) (hubstore.NodeUpdate, error) {
	v, err := u.store.ChangeUpdate(ctx, id, func(v *hubstore.NodeUpdate) error {
		how(v)
		v.Turns, v.Finished = 0, time.Now().UTC()
		return nil
	})
	if err != nil {
		if !errors.Is(err, hubstore.ErrNoUpdate) {
			log.Printf("cxz web: %v", err)
		}
		return v, err
	}
	what := fmt.Sprintf("update %s to %s %s", cmp.Or(v.From, "an unknown build"), cmp.Or(v.To, v.Target), v.State)
	if v.Reason != "" {
		what += ": " + v.Reason
	}
	code := http.StatusOK
	if v.State != hubupdate.Succeeded && v.State != updateSkipped {
		code = http.StatusConflict
	}
	who := "user " + v.Requester.String()
	if v.State == hubupdate.Cancelled && v.CancelledBy != uuid.Nil {
		who = "user " + v.CancelledBy.String()
	}
	keepUpdate(u.auth.audit, "node "+v.Node.String(), hostaudit.Entry{Who: who, Method: http.MethodPost, Status: code, Refused: v.State == updateRefused, What: what + ", request " + v.ID.String()})
	return v, nil
}

// sweep ends what no node is there for.
func (u *updates) sweep() {
	tick := time.NewTicker(updateSweep)
	defer tick.Stop()
	for {
		open, err := u.store.OpenUpdates(u.ctx)
		if err != nil && u.ctx.Err() == nil {
			log.Printf("cxz web: %v", err)
		}
		now := time.Now()
		for _, v := range open {
			switch {
			case v.Delivered.IsZero() && v.CancelledBy != uuid.Nil:
				u.finish(u.ctx, v.ID, hubupdate.Cancelled, hubupdate.CancelledCode, "")
			case v.Delivered.IsZero() && !v.Expires.After(now):
				u.expire(u.ctx, v)
			case !v.Delivered.IsZero() && now.After(v.Expires.Add(updateGrace)):
				u.finish(u.ctx, v.ID, hubupdate.Failed, hubupdate.Lost, "the node has not said what became of it")
			}
		}
		select {
		case <-u.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// startsTooMuch counts a request to start, by who makes it.
func (u *updates) startsTooMuch(user uuid.UUID) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	recent := slices.DeleteFunc(u.started[user], func(t time.Time) bool { return now.Sub(t) >= time.Minute })
	over := len(recent) >= updateStarts
	if !over {
		recent = append(recent, now)
	}
	u.started[user] = recent
	return over
}

type updateView struct {
	ID       uuid.UUID  `json:"id"`
	Batch    *uuid.UUID `json:"batch,omitempty"`
	State    string     `json:"state"`
	Target   string     `json:"target"`
	From     string     `json:"from,omitempty"`
	To       string     `json:"to,omitempty"`
	Turns    int        `json:"turns,omitempty"`
	Code     string     `json:"code,omitempty"`
	Reason   string     `json:"reason,omitempty"`
	By       uuid.UUID  `json:"by"`
	Created  time.Time  `json:"date_created"`
	Expires  time.Time  `json:"date_expires"`
	Updated  time.Time  `json:"date_updated"`
	Finished *time.Time `json:"date_finished,omitempty"`
	// Cancelling is one that somebody took back and the node may have already.
	Cancelling bool `json:"cancelling,omitempty"`
}

func viewUpdate(v hubstore.NodeUpdate) updateView {
	out := updateView{ID: v.ID, State: v.State, Target: v.Target, From: v.From, To: v.To, Turns: v.Turns, Code: v.Code, Reason: v.Reason, By: v.Requester,
		Created: v.Created, Expires: v.Expires, Updated: v.Updated, Cancelling: v.CancelledBy != uuid.Nil && v.Finished.IsZero()}
	if v.Batch != uuid.Nil {
		out.Batch = &v.Batch
	}
	if !v.Finished.IsZero() {
		out.Finished = &v.Finished
	}
	return out
}

type nodeUpdateView struct {
	ID    uuid.UUID  `json:"id"`
	Name  string     `json:"name"`
	State string     `json:"state"`
	Owner *ownerView `json:"owner,omitempty"`
	// Status is what the node last said, at Seen; absent if it never did.
	Status *hubupdate.Status `json:"status,omitempty"`
	Seen   *time.Time        `json:"date_seen,omitempty"`
	Update *updateView       `json:"update,omitempty"`
}

// startsUpdate reports a request that would start or stop an update.
func startsUpdate(r *http.Request) bool {
	return (r.URL.Path == updatesPath || strings.HasPrefix(r.URL.Path, updatesPath+"/")) && r.Method != http.MethodGet && r.Method != http.MethodHead
}

func (a *browserAuth) refuseUpdate(w http.ResponseWriter, r *http.Request, user hubstore.User, at string, status int, code, reason string) {
	keepUpdate(a.audit, at, hostaudit.Entry{Who: "user " + user.ID.String(), From: r.RemoteAddr, Method: r.Method, Status: status, Refused: true, What: "update refused: " + reason})
	answerUpdate(w, status, updateRefusal{Code: code, Reason: reason})
}

// serveUpdates is how a signed-in user sees which versions their nodes run and
// has them updated. A node of somebody else is answered as one that does not
// exist, but to an administrator.
func (a *browserAuth) serveUpdates(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	rest := strings.TrimPrefix(r.URL.Path, updatesPath)
	if _, program := tokenSession(r); program && startsUpdate(r) {
		http.Error(w, "an access token is not accepted for this; use the browser", http.StatusForbidden)
		return
	}
	switch {
	case rest == "" && r.Method == http.MethodGet:
		a.listUpdates(w, r, user)
	case rest == "" && r.Method == http.MethodPost:
		a.startUpdates(w, r, user)
	case rest != "" && r.Method == http.MethodDelete:
		a.cancelUpdate(w, r, user, strings.TrimPrefix(rest, "/"))
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (a *browserAuth) listUpdates(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	all := r.URL.Query().Get("all") == "true"
	if all && !user.Admin {
		http.Error(w, "only an administrator of this hub may list everybody's nodes", http.StatusForbidden)
		return
	}
	nodes, err := a.members.store.Nodes(r.Context())
	if err != nil {
		unavailable(w, err)
		return
	}
	last, err := a.members.store.LastUpdates(r.Context())
	if err != nil {
		unavailable(w, err)
		return
	}
	owners := map[uuid.UUID]*ownerView{}
	if all {
		if owners, err = a.owners(r.Context()); err != nil {
			unavailable(w, err)
			return
		}
	}
	out := []nodeUpdateView{}
	var stale []uuid.UUID
	for _, n := range nodes {
		if (!all && n.Owner != user.ID) || (user.NodeScope != uuid.Nil && user.NodeScope != n.ID) {
			continue
		}
		v := nodeUpdateView{ID: n.ID, Name: n.Name, State: a.viewNode(n).State}
		if all {
			v.Owner = cmp.Or(owners[n.Owner], &ownerView{ID: n.Owner})
		}
		if known, ok := a.hub.updates.version(n.ID); ok {
			v.Status, v.Seen = &known.Status, &known.seen
			if time.Since(known.seen) > updateFresh {
				stale = append(stale, n.ID)
			}
		}
		if u, ok := last[n.ID]; ok {
			view := viewUpdate(u)
			v.Update = &view
		}
		out = append(out, v)
	}
	if len(stale) > 0 {
		a.hub.updates.wake(stale...)
	}
	writeJSON(w, map[string]any{"nodes": out, "lifetime_seconds": int(hubupdate.Lifetime.Seconds())})
}

type startInput struct {
	Node *uuid.UUID `json:"node"`
	// All is every node that agreed to it: one's own, or with Everybody those of
	// everybody.
	All       bool   `json:"all"`
	Everybody bool   `json:"everybody"`
	To        string `json:"to"`
}

type leftOut struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Code   string    `json:"code"`
	Reason string    `json:"reason,omitempty"`
}

func (a *browserAuth) startUpdates(w http.ResponseWriter, r *http.Request, user hubstore.User) {
	const at = "the hub's nodes"
	if a.hub.updates.startsTooMuch(user.ID) {
		w.Header().Set("Retry-After", "60")
		a.refuseUpdate(w, r, user, at, http.StatusTooManyRequests, hubupdate.RateLimited, "too many update requests; wait a minute")
		return
	}
	var in startInput
	if err := hubupdate.Decode(http.MaxBytesReader(w, r.Body, 4096), &in); err != nil || (in.Node == nil) == !in.All || in.Everybody && !in.All {
		a.refuseUpdate(w, r, user, at, http.StatusBadRequest, hubupdate.Invalid, "name one node, or all")
		return
	}
	in.To = cmp.Or(in.To, hubupdate.Latest)
	if err := hubupdate.ValidTarget(in.To); err != nil {
		a.refuseUpdate(w, r, user, at, http.StatusBadRequest, hubupdate.Invalid, err.Error())
		return
	}
	if in.Everybody && !user.Admin {
		a.refuseUpdate(w, r, user, at, http.StatusForbidden, hubupdate.Requester, "only an administrator of this hub may update everybody's nodes")
		return
	}
	if in.Node != nil {
		a.startUpdate(w, r, user, *in.Node, in.To)
		return
	}
	a.startAll(w, r, user, in)
}

func (a *browserAuth) startUpdate(w http.ResponseWriter, r *http.Request, user hubstore.User, id uuid.UUID, to string) {
	node, at := a.hub.node(id), "node "+id.String()
	if node == nil || !mayUpdate(user, node) {
		a.refuseUpdate(w, r, user, at, http.StatusNotFound, hubupdate.Requester, "no such node")
		return
	}
	if node.slot.Attached() {
		// What it said a minute ago may have been changed there since.
		ctx, cancel := context.WithTimeout(r.Context(), updateAsk)
		_, _ = a.hub.updates.ask(ctx, node, uuid.Nil)
		cancel()
	}
	said, known := a.hub.updates.version(id)
	if code, reason := a.refusesUpdate(node, said, known); code != "" {
		a.refuseUpdate(w, r, user, at, http.StatusConflict, code, reason)
		return
	}
	v := newUpdate(node, user, to, said)
	if err := a.members.store.AddUpdates(r.Context(), v); err != nil {
		a.notStarted(w, r, user, at, err)
		return
	}
	a.asked(r, user, v)
	a.hub.updates.wake(id)
	answerUpdate(w, http.StatusCreated, map[string]any{"updates": []updateView{viewUpdate(v)}, "left_out": []leftOut{}})
}

func (a *browserAuth) notStarted(w http.ResponseWriter, r *http.Request, user hubstore.User, at string, err error) {
	switch {
	case errors.Is(err, hubstore.ErrUpdateOpen):
		a.refuseUpdate(w, r, user, at, http.StatusConflict, hubupdate.Busy, "an update of this node is under way or waiting already")
	case errors.Is(err, hubstore.ErrNoNode):
		a.refuseUpdate(w, r, user, at, http.StatusNotFound, hubupdate.Requester, "no such node")
	default:
		unavailable(w, err)
	}
}

func newUpdate(node *remote, user hubstore.User, to string, said nodeVersion) hubstore.NodeUpdate {
	now := time.Now().UTC()
	v := hubstore.NodeUpdate{ID: uuid.New(), Node: node.ID, Requester: user.ID, Installation: said.Installation, Target: to, State: updatePending, Created: now, Updated: now, Expires: now.Add(hubupdate.Lifetime)}
	if said.Installation != "" {
		v.From = said.Running.Named()
	}
	return v
}

func (a *browserAuth) asked(r *http.Request, user hubstore.User, v hubstore.NodeUpdate) {
	what := fmt.Sprintf("update %s to %s asked for, request %s", cmp.Or(v.From, "an unknown build"), v.Target, v.ID)
	if v.Batch != uuid.Nil {
		what += ", sequence " + v.Batch.String()
	}
	keepUpdate(a.audit, "node "+v.Node.String(), hostaudit.Entry{Who: "user " + user.ID.String(), From: r.RemoteAddr, Method: r.Method, Status: http.StatusCreated, What: what})
}

// refusals are what the hub says for a node that would refuse, before asking it.
var refusals = map[string]string{
	hubupdate.TooOld:       errNodeTooOld.Error(),
	hubupdate.Deployment:   "this node runs on Kubernetes and is managed by its deployment",
	hubupdate.NotConsented: "this node does not take updates from the hub; that is set on the node, with cxz self-update mode --server hub",
	hubupdate.OtherHub:     "this node takes updates from another hub",
	hubupdate.Pinned:       "this node is kept at one version on its host",
	hubupdate.Held:         "this node was made never to update",
	hubupdate.Unmanaged:    "this node runs a build of its own that is not updated",
	hubupdate.Busy:         "this node is being changed to another version on its host",
}

// refusesUpdate is why a node is not asked at all, by what it last said. A node
// that never said anything is asked when it is there.
func (a *browserAuth) refusesUpdate(node *remote, said nodeVersion, known bool) (code, reason string) {
	if a.hub.suspension(node.owner) != "" {
		return hubupdate.Suspended, "this node is suspended"
	}
	if !node.joined.Load() {
		return hubupdate.Invalid, "this node has not joined yet"
	}
	if !known || said.Refuses == "" {
		return "", ""
	}
	if reason = refusals[said.Refuses]; reason == "" {
		reason = "this node takes no updates from the hub now"
	}
	return said.Refuses, reason
}

// startAll starts a sequence: the nodes that are there first, one at a time.
func (a *browserAuth) startAll(w http.ResponseWriter, r *http.Request, user hubstore.User, in startInput) {
	out, left := []updateView{}, []leftOut{}
	open, err := a.members.store.OpenUpdates(r.Context())
	if err != nil {
		unavailable(w, err)
		return
	}
	var nodes []*remote
	for _, n := range a.hub.allNodes() {
		if n.owner == user.ID || in.Everybody {
			nodes = append(nodes, n)
		}
	}
	slices.SortStableFunc(nodes, func(x, y *remote) int {
		return cmp.Compare(map[bool]int{true: 0, false: 1}[x.slot.Attached()], map[bool]int{true: 0, false: 1}[y.slot.Attached()])
	})
	batch := uuid.New()
	var all []hubstore.NodeUpdate
	for _, n := range nodes {
		said, known := a.hub.updates.version(n.ID)
		code, reason := a.refusesUpdate(n, said, known)
		if code == "" && !known {
			code, reason = hubupdate.NotConsented, "this node has not said yet whether it takes updates from the hub"
		}
		if code == "" && slices.ContainsFunc(open, func(v hubstore.NodeUpdate) bool { return v.Node == n.ID }) {
			code, reason = hubupdate.Busy, "an update of this node is under way or waiting already"
		}
		if code != "" {
			left = append(left, leftOut{n.ID, n.Name(), code, reason})
			continue
		}
		v := newUpdate(n, user, in.To, said)
		v.Batch, v.Position = batch, len(all)
		all = append(all, v)
	}
	if len(all) == 0 {
		keepUpdate(a.audit, "the hub's nodes", hostaudit.Entry{Who: "user " + user.ID.String(), From: r.RemoteAddr, Method: r.Method, Status: http.StatusConflict, Refused: true, What: "update refused: no node takes updates from the hub"})
		answerUpdate(w, http.StatusConflict, map[string]any{"code": hubupdate.NotConsented, "reason": "no node takes updates from the hub now", "left_out": left})
		return
	}
	if err = a.members.store.AddUpdates(r.Context(), all...); err != nil {
		a.notStarted(w, r, user, "the hub's nodes", err)
		return
	}
	for _, v := range all {
		a.asked(r, user, v)
		out = append(out, viewUpdate(v))
	}
	a.hub.updates.wake()
	answerUpdate(w, http.StatusCreated, map[string]any{"batch": batch, "updates": out, "left_out": left})
}

// cancelUpdate takes back a request, or with sequence/ID what is left of one.
func (a *browserAuth) cancelUpdate(w http.ResponseWriter, r *http.Request, user hubstore.User, handle string) {
	name, whole := strings.CutPrefix(handle, "sequence/")
	id, err := uuid.Parse(name)
	var found []hubstore.NodeUpdate
	if err == nil {
		var open []hubstore.NodeUpdate
		if open, err = a.members.store.OpenUpdates(r.Context()); err != nil {
			unavailable(w, err)
			return
		}
		for _, v := range open {
			node := a.hub.node(v.Node)
			if node != nil && mayUpdate(user, node) && (whole && v.Batch == id || !whole && v.ID == id) {
				found = append(found, v)
			}
		}
	}
	if len(found) == 0 {
		a.refuseUpdate(w, r, user, "the hub's nodes", http.StatusNotFound, hubupdate.Unknown, "no such update, or it is over")
		return
	}
	// The last ones first, so that none of them is begun for the one before it
	// being gone.
	slices.Reverse(found)
	for _, v := range found {
		_, err = a.members.store.ChangeUpdate(r.Context(), v.ID, func(v *hubstore.NodeUpdate) error { v.CancelledBy = user.ID; return nil })
		if err != nil && !errors.Is(err, hubstore.ErrNoUpdate) {
			unavailable(w, err)
			return
		}
		keepUpdate(a.audit, "node "+v.Node.String(), hostaudit.Entry{Who: "user " + user.ID.String(), From: r.RemoteAddr, Method: r.Method, Status: http.StatusAccepted, What: "update to " + v.Target + " taken back, request " + v.ID.String()})
	}
	for _, v := range found {
		a.hub.updates.cancelled(r.Context(), v.ID)
	}
	w.WriteHeader(http.StatusAccepted)
}

// cancelled ends a request that no node can have, and has the one that may asked.
func (u *updates) cancelled(ctx context.Context, id uuid.UUID) {
	u.deciding.Lock()
	v, err := u.store.Update(ctx, id)
	u.deciding.Unlock()
	if err != nil || !v.Finished.IsZero() {
		return
	}
	if v.Delivered.IsZero() {
		// [updates.turn] does not send one that was taken back.
		u.finish(ctx, id, hubupdate.Cancelled, hubupdate.CancelledCode, "")
		return
	}
	u.wake(v.Node)
}

// isUpdatesPath is a path that only a hub itself asks a node for.
func isUpdatesPath(path string) bool { return strings.HasSuffix(path, hubupdate.Path) }
