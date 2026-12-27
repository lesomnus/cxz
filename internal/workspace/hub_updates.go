package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/hubupdate"
	"github.com/lesomnus/cxz/internal/installationid"
	"github.com/lesomnus/cxz/internal/releasechannel"
	"github.com/lesomnus/cxz/internal/versionpin"
)

// The Manager's side of an update that a hub starts. The hub says to which
// version; everything else is decided here: whether this installation takes that
// from that hub, whether there is such a release at its own source, whether it is
// ahead of what runs, and when. What is taken is one release, resolved when it is
// taken, and [Manager.cxzUpdateStep] applies it as it does any other.
//
// Which requests there were is kept in a file, so that one that arrives again is
// the same one, and one that a restart interrupts is gone on with.

const hubUpdatesFile = "hub-updates.json"

var (
	// hubAskedMost in hubAskedWithin is how many requests are looked at.
	hubAskedMost   = 10
	hubAskedWithin = 10 * time.Minute
	// hubTries is how often the replacement may fail to begin, a tick apart each,
	// before the request has failed.
	hubTries = 10
	// discoverInterval is how often an installation that the hub updates looks
	// what there is, so that the hub can say so.
	discoverInterval = time.Hour
	// hubResolveLimit bounds asking the release source while the hub waits.
	hubResolveLimit = 45 * time.Second
)

// hubKept is how many requests are kept that are over. One whose time is not over
// is kept besides, so that it cannot be asked for again.
const hubKept = 20

type hubRequest struct {
	hubupdate.Progress
	Hub     string            `json:"hub"`
	Target  string            `json:"target"`
	Release cxzupdate.Release `json:"release"`
	// Tries are the times in a row that its replacement could not begin.
	Tries int `json:"tries,omitempty"`
	// Scheduled is when it last did.
	Scheduled time.Time `json:"date_scheduled,omitzero"`
	// Recorded is that the host's record has the result.
	Recorded bool `json:"recorded,omitempty"`
}

type hubRequests struct {
	// Requests are the oldest first. One at most is not over.
	Requests []hubRequest `json:"requests"`
}

func (v *hubRequests) active() *hubRequest {
	for i := range v.Requests {
		if !hubupdate.Over(v.Requests[i].State) {
			return &v.Requests[i]
		}
	}
	return nil
}

func (v *hubRequests) find(id uuid.UUID) *hubRequest {
	for i := range v.Requests {
		if v.Requests[i].ID == id {
			return &v.Requests[i]
		}
	}
	return nil
}

func (q *hubRequest) end(state, code, reason string) {
	q.State, q.Code, q.Reason, q.Turns, q.Updated = state, code, hubupdate.Plain(reason), 0, time.Now().UTC()
}

func (m *Manager) hubRequests() (hubRequests, error) {
	var v hubRequests
	b, err := os.ReadFile(filepath.Join(m.Root, hubUpdatesFile))
	if os.IsNotExist(err) {
		return v, nil
	}
	if err == nil {
		err = json.Unmarshal(b, &v)
	}
	return v, err
}

// changeHubRequests saves what change makes of them, unless it returns false.
func (m *Manager) changeHubRequests(change func(*hubRequests) bool) error {
	m.hubMu.Lock()
	defer m.hubMu.Unlock()
	v, err := m.hubRequests()
	if err != nil {
		return err
	}
	if !change(&v) {
		return nil
	}
	now := time.Now()
	over := 0
	for i := len(v.Requests) - 1; i >= 0; i-- {
		q := v.Requests[i]
		if !hubupdate.Over(q.State) || q.Expires.After(now) {
			continue
		}
		if over++; over > hubKept {
			v.Requests = slices.Delete(v.Requests, i, i+1)
		}
	}
	return core.WriteJSON(filepath.Join(m.Root, hubUpdatesFile), v)
}

func versionOf(b cxzupdate.Build) hubupdate.Version {
	return hubupdate.Version{Version: b.Version, Revision: b.Revision}
}

func versionOfRelease(r cxzupdate.Release) hubupdate.Version {
	v := hubupdate.Version{Version: r.Version, Revision: r.Revision}
	v.Version = v.Named()
	return v
}

func heldByEnvironment() bool {
	v := os.Getenv("CXZ_AUTO_UPDATE")
	return v == "0" || strings.EqualFold(v, "false")
}

// hubRefuses is why this installation takes no update from a hub now, whatever
// is asked. "" is that it may.
func (m *Manager) hubRefuses(hub string) (code, reason string) {
	if m.kube != nil {
		return hubupdate.Deployment, "this installation runs on Kubernetes and is updated by its deployment"
	}
	if versionpin.Pending(m.Root) {
		return hubupdate.Busy, "a switch to another version is under way on this installation"
	}
	pin, err := versionpin.Load(m.Root)
	if err != nil {
		return hubupdate.Busy, "this installation's version selection is unreadable"
	}
	if pin.Pinned() {
		return hubupdate.Pinned, "this installation is kept at " + pin.Version + " on its host"
	}
	policy, err := cxzupdate.Policy(m.Root)
	switch {
	case err != nil:
		return hubupdate.NotConsented, "this installation's update setting is unreadable"
	case policy.Mode != versionpin.ModeHub:
		return hubupdate.NotConsented, "this installation does not take updates from a hub"
	case policy.Hub != hub:
		return hubupdate.OtherHub, "this installation takes updates from another hub"
	case heldByEnvironment():
		return hubupdate.Held, "this installation was made never to update"
	case !cxzupdate.Current().Managed():
		return hubupdate.Unmanaged, "this installation runs a build of its own that is not updated"
	}
	return "", ""
}

// HubUpdates says how this installation updates and what became of a request.
func (m *Manager) HubUpdates(ctx context.Context, r *api.HubUpdate) (*api.HubUpdate, error) {
	var q hubupdate.Query
	if err := json.Unmarshal(r.Message, &q); err != nil {
		return nil, status.Error(codes.InvalidArgument, "the question is not readable")
	}
	return hubReply(m.hubReport(ctx, q))
}

func hubReply[T any](v T, err error) (*api.HubUpdate, error) {
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	return &api.HubUpdate{Message: b}, err
}

func (m *Manager) hubReport(ctx context.Context, q hubupdate.Query) (hubupdate.Report, error) {
	var out hubupdate.Report
	id, err := installationid.Load(m.Root)
	if err != nil {
		return out, status.Error(codes.Unavailable, "this installation has no id to be known by")
	}
	out.Protocol, out.Installation, out.Running, out.Mode = hubupdate.Protocol, id, versionOf(cxzupdate.Current()), versionpin.ModeManual
	out.Refuses, _ = m.hubRefuses(q.Hub)
	if policy, err := cxzupdate.Policy(m.Root); err == nil {
		out.Mode = policy.Mode
		out.Hub = out.Mode == versionpin.ModeHub && policy.Hub == q.Hub
	}
	if pin, err := versionpin.Load(m.Root); err == nil && pin.Pinned() {
		out.Pin = pin.Version
	}
	out.Channel, _ = versionpin.Channel(m.Root)
	if s, err := cxzupdate.Load(m.Root); err == nil && s.Release != nil && s.Channel == out.Channel {
		out.Checked = s.CheckedAt.UTC()
		if s.Release.Revision != cxzupdate.Current().Revision && s.Release.CanReplace(cxzupdate.Current()) {
			v := versionOfRelease(*s.Release)
			out.Available = &v
		}
	}
	counted := map[string]int{}
	for _, v := range m.outdatedRuntimes() {
		counted[v.Revision]++
	}
	for revision, n := range counted {
		out.Outdated = append(out.Outdated, hubupdate.Runtimes{Revision: revision, Projects: n})
	}
	slices.SortFunc(out.Outdated, func(a, b hubupdate.Runtimes) int { return strings.Compare(a.Revision, b.Revision) })

	have, err := m.hubRequests()
	if err != nil {
		return out, status.Error(codes.Unavailable, "this installation's record of updates is unreadable")
	}
	if q.Unrecorded {
		for _, v := range have.Requests {
			if hubupdate.Over(v.State) && !v.Recorded && v.Hub == q.Hub {
				out.Unrecorded = append(out.Unrecorded, v.Progress)
			}
		}
		return out, nil
	}
	found := have.find(q.ID)
	if q.ID == uuid.Nil {
		for i := range have.Requests {
			if have.Requests[i].Hub == q.Hub {
				found = &have.Requests[i]
			}
		}
	}
	if found != nil && found.Hub == q.Hub {
		p := m.progress(ctx, *found)
		out.Request = &p
	}
	return out, nil
}

// progress is a request as it is now, which is more than what was last written: a
// replacement that was refused for a turn is known before the next tick.
func (m *Manager) progress(ctx context.Context, q hubRequest) hubupdate.Progress {
	if hubupdate.Over(q.State) {
		return q.Progress
	}
	// The Manager refuses its replacement by itself, or grants it and a project
	// then does. The helper leaves the transaction staged for both, and says that
	// it waits. Nothing is being replaced then, also while it is tried again.
	attempt, tried := cxzupdate.LastAttempt(m.Root)
	if tx, err := cxzupdate.ReadManagerTransaction(m.Root); err == nil && tx.Release.Revision == q.Release.Revision && !q.Scheduled.IsZero() {
		switch tx.State {
		case "staged":
			if q.State == hubupdate.Applying && tried && attempt.At.After(q.Scheduled) {
				s, err := cxzupdate.Load(m.Root)
				if attempt.Outcome == "refused" || err == nil && s.State == "waiting" {
					q.State = hubupdate.Waiting
				}
			}
		case "prepared", "starting", "rolling_back":
			q.State, q.Code, q.Reason = hubupdate.Applying, "", ""
		}
	}
	if q.State == hubupdate.Waiting {
		if q.Turns = m.turns(ctx); q.Turns > 0 {
			q.Code = hubupdate.Turns
		} else if q.Code == "" && tried && attempt.At.After(q.Taken) {
			q.Code = hubupdate.NotIdle
		}
	}
	return q.Progress
}

// turns is how many sessions are in one, as they were last heard of.
func (m *Manager) turns(ctx context.Context) int {
	if m.DB == nil {
		return 0
	}
	ps, err := m.all(ctx)
	if err != nil {
		return 0
	}
	n := 0
	for _, p := range ps {
		if p.ContainerID == "" {
			continue
		}
		for _, s := range p.Sessions {
			if s.State == "working" || s.State == "waiting_input" {
				n++
			}
		}
	}
	return n
}

// ChangeHubUpdate starts or cancels an update that a hub asks for, or notes that
// the host's record has a result.
func (m *Manager) ChangeHubUpdate(ctx context.Context, r *api.HubUpdate) (*api.HubUpdate, error) {
	var c hubupdate.Change
	if err := json.Unmarshal(r.Message, &c); err != nil || c.Hub == "" {
		return nil, status.Error(codes.InvalidArgument, "the change is not readable")
	}
	switch {
	case c.Start != nil:
		return hubReply(m.startHubUpdate(ctx, c.Hub, *c.Start), nil)
	case c.Cancel != nil:
		return hubReply(m.cancelHubUpdate(ctx, c.Hub, *c.Cancel, c.By), nil)
	}
	err := m.changeHubRequests(func(v *hubRequests) bool {
		for _, id := range c.Recorded {
			if q := v.find(id); q != nil && hubupdate.Over(q.State) {
				q.Recorded = true
			}
		}
		return len(c.Recorded) > 0
	})
	return hubReply(hubupdate.Answer{Running: versionOf(cxzupdate.Current())}, err)
}

func (m *Manager) startHubUpdate(ctx context.Context, hub string, ask hubupdate.Ask) hubupdate.Answer {
	running := cxzupdate.Current()
	refuse := func(code, reason string) hubupdate.Answer {
		return hubupdate.Answer{Code: code, Reason: hubupdate.Plain(reason), Running: versionOf(running)}
	}
	later := func(reason string) hubupdate.Answer {
		out := refuse(hubupdate.Busy, reason)
		out.Later = true
		return out
	}
	now := time.Now()
	if err := ask.Validate(now); err != nil {
		return refuse(hubupdate.Invalid, err.Error())
	}
	if id, err := installationid.Load(m.Root); err != nil || id != ask.Installation {
		return refuse(hubupdate.OtherNode, "the request is for another installation")
	}
	// known answers a request that was taken before with what became of it.
	known := func() (hubupdate.Answer, bool) {
		have, err := m.hubRequests()
		if err != nil {
			return later("this installation's record of updates is unreadable"), true
		}
		q := have.find(ask.ID)
		if q == nil {
			return hubupdate.Answer{}, false
		}
		if q.Hub != hub {
			return refuse(hubupdate.Invalid, "the request is another hub's"), true
		}
		p := m.progress(ctx, *q)
		return hubupdate.Answer{Progress: &p, Again: true, Running: versionOf(running)}, true
	}
	if out, ok := known(); ok {
		return out
	}
	if !ask.Expires.After(now) {
		return refuse(hubupdate.ExpiredCode, "the request's time is over")
	}
	if m.hubAsksTooMuch(now) {
		return refuse(hubupdate.RateLimited, "too many update requests; ask again in ten minutes")
	}
	if code, reason := m.hubRefuses(hub); code != "" {
		return refuse(code, reason)
	}
	// It is also what keeps a self-update, a version switch's helper and a second
	// request out for as long as this one is looked at.
	lock, err := lockRollout(ctx, filepath.Join(m.Root, "rollout.lock"))
	if err != nil {
		return later("an update is being looked at on this installation")
	}
	defer lock.Close()
	if out, ok := known(); ok {
		return out
	}
	if code, reason := m.hubRefuses(hub); code != "" {
		return refuse(code, reason) // Changed while this waited.
	}
	if have, err := m.hubRequests(); err != nil {
		return later("this installation's record of updates is unreadable")
	} else if have.active() != nil {
		return refuse(hubupdate.Busy, "another update from the hub is under way on this installation")
	}
	release, code, err := m.releaseFor(ctx, ask.Target)
	if err != nil {
		return refuse(code, hostadmin.Plain(err))
	}
	to := versionOfRelease(release)
	if release.Revision == running.Revision {
		return refuse(hubupdate.UpToDate, "this installation already runs "+to.Named())
	}
	if !release.CanReplace(running) {
		return refuse(hubupdate.NotNewer, to.Named()+" is not ahead of what this installation runs; a hub cannot take it back. Use cxz use on its host")
	}
	if tx, err := cxzupdate.ReadManagerTransaction(m.Root); err == nil {
		switch tx.State {
		case "", "staged", "healthy", "rolled_back":
		default:
			return refuse(hubupdate.Busy, "another update is under way on this installation")
		}
	}
	// Somebody asks for it now, so that it failed before is no reason to wait.
	if s, err := cxzupdate.Load(m.Root); err == nil && s.FailedRevision == release.Revision {
		s.FailedRevision, s.FailedAt = "", time.Time{}
		if err = cxzupdate.Save(m.Root, s); err != nil {
			return later("this installation's update state cannot be written")
		}
	}
	taken := time.Now().UTC()
	q := hubRequest{Hub: hub, Target: ask.Target, Release: release, Progress: hubupdate.Progress{
		ID: ask.ID, State: hubupdate.Waiting, By: ask.By, From: versionOf(running), To: to, Taken: taken, Updated: taken, Expires: ask.Expires.UTC(),
	}}
	if err = m.changeHubRequests(func(v *hubRequests) bool { v.Requests = append(v.Requests, q); return true }); err != nil {
		return later("this installation's record of updates cannot be written")
	}
	select {
	case m.hubWake <- struct{}{}:
	default:
	}
	p := m.progress(ctx, q)
	return hubupdate.Answer{Progress: &p, Running: versionOf(running)}
}

// hubAsksTooMuch counts a request that is about to be looked at.
func (m *Manager) hubAsksTooMuch(now time.Time) bool {
	m.hubMu.Lock()
	defer m.hubMu.Unlock()
	m.hubAsked = slices.DeleteFunc(m.hubAsked, func(t time.Time) bool { return now.Sub(t) >= hubAskedWithin })
	if len(m.hubAsked) >= hubAskedMost {
		return true
	}
	m.hubAsked = append(m.hubAsked, now)
	return false
}

// releaseFor is what a target is at this installation's own release source, by
// the rules of the channel it follows. It is called under rollout.lock.
func (m *Manager) releaseFor(ctx context.Context, target string) (cxzupdate.Release, string, error) {
	var none cxzupdate.Release
	ctx, cancel := context.WithTimeout(ctx, hubResolveLimit)
	defer cancel()
	channel, err := versionpin.Channel(m.Root)
	if err != nil {
		return none, hubupdate.WrongChannel, errors.New("this installation's update channel is unreadable")
	}
	if named := hubupdate.Channel(target); named != "" && named != channel || hubupdate.Tag(target) && channel != "stable" || hubupdate.Source(target) && channel != "edge" {
		return none, hubupdate.WrongChannel, errors.New("this installation follows @" + channel + "; " + target + " is not of that channel")
	}
	unavailable := func(err error) (cxzupdate.Release, string, error) {
		if releasechannel.IsNotFound(err) {
			return none, hubupdate.Unknown, errors.New("there is no such release at this installation's release source")
		}
		return none, hubupdate.Unavailable, errors.New("this installation's release source: " + hostadmin.Plain(err))
	}
	if hubupdate.Tag(target) {
		published, err := releasechannel.Published(ctx, target)
		if err != nil {
			return unavailable(err)
		}
		var r cxzupdate.Release
		b, err := json.Marshal(published)
		if err == nil {
			err = json.Unmarshal(b, &r)
		}
		if err == nil {
			err = r.Validate()
		}
		if err != nil {
			return unavailable(err)
		}
		return r, "", nil
	}
	s, err := cxzupdate.Check(ctx, m.Root, true)
	if err != nil {
		return unavailable(err)
	}
	if s.Release == nil {
		return none, hubupdate.Unavailable, errors.New("no release is known for @" + channel)
	}
	if hubupdate.Source(target) && versionOfRelease(*s.Release).Named() != target {
		return none, hubupdate.Unknown, errors.New("the edge channel publishes only its newest build, which is " + versionOfRelease(*s.Release).Named())
	}
	return *s.Release, "", nil
}

func (m *Manager) cancelHubUpdate(ctx context.Context, hub string, id uuid.UUID, by string) hubupdate.Answer {
	out := hubupdate.Answer{Running: versionOf(cxzupdate.Current())}
	refuse := func(code, reason string, later bool) hubupdate.Answer {
		out.Code, out.Reason, out.Later = code, reason, later
		return out
	}
	lock, err := lockRollout(ctx, filepath.Join(m.Root, "rollout.lock"))
	if err != nil {
		return refuse(hubupdate.Busy, "the update is being applied or looked at", true)
	}
	defer lock.Close()
	have, err := m.hubRequests()
	if err != nil {
		return refuse(hubupdate.Busy, "this installation's record of updates is unreadable", true)
	}
	q := have.find(id)
	if q == nil || q.Hub != hub {
		return refuse(hubupdate.Unknown, "this installation has no such request", false)
	}
	if !hubupdate.Over(q.State) {
		m.settleHubUpdate(time.Now())
		if have, err = m.hubRequests(); err != nil {
			return refuse(hubupdate.Busy, "this installation's record of updates is unreadable", true)
		}
		if q = have.find(id); q == nil {
			return refuse(hubupdate.Unknown, "this installation has no such request", false)
		}
	}
	if !hubupdate.Over(q.State) {
		gone, err := cxzupdate.Unstage(m.Root, q.Release.Revision, "cancelled from the hub")
		if err != nil {
			return refuse(hubupdate.Busy, "the update cannot be taken back now", true)
		}
		if !gone {
			return refuse(hubupdate.TooLate, "the Manager is being replaced already", false)
		}
		reason := "cancelled from the hub"
		if by != "" {
			reason += " by " + by
		}
		m.endHubUpdate(hubupdate.Cancelled, hubupdate.CancelledCode, reason)
		if have, err = m.hubRequests(); err == nil {
			q = have.find(id)
		}
		if err != nil || q == nil || !hubupdate.Over(q.State) {
			return refuse(hubupdate.Busy, "this installation's record of updates cannot be written", true)
		}
	}
	out.Progress = &q.Progress
	return out
}

// endHubUpdate ends the request that is not over, if there is one.
func (m *Manager) endHubUpdate(state, code, reason string) {
	_ = m.changeHubRequests(func(v *hubRequests) bool {
		q := v.active()
		if q != nil {
			q.end(state, code, reason)
		}
		return q != nil
	})
}

// withdrawHubUpdate ends what a hub asked for once this installation does not
// take that any more.
func (m *Manager) withdrawHubUpdate(ctx context.Context) {
	have, err := m.hubRequests()
	if err != nil {
		return
	}
	q := have.active()
	if q == nil {
		return
	}
	lock, err := lockRollout(ctx, filepath.Join(m.Root, "rollout.lock"))
	if err != nil {
		return // At the next tick.
	}
	defer lock.Close()
	m.settleHubUpdate(time.Now())
	if gone, err := cxzupdate.Unstage(m.Root, q.Release.Revision, "this installation does not take updates from the hub any more"); err != nil || !gone {
		return
	}
	m.endHubUpdate(hubupdate.Cancelled, hubupdate.ConsentTaken, "this installation does not take updates from the hub any more")
}

// settleHubUpdate notes what became of the request that is not over, and answers
// the release that is to be applied: its own, or that of the last one if it is
// what runs, whose project runtimes and sessions may be behind still. It is
// called under rollout.lock, so no helper is in the middle of anything: a
// Manager that was only just started may still be taken back otherwise.
func (m *Manager) settleHubUpdate(now time.Time) *cxzupdate.Release {
	var out *cxzupdate.Release
	running := cxzupdate.Current()
	err := m.changeHubRequests(func(v *hubRequests) bool {
		q := v.active()
		if q == nil {
			for i := len(v.Requests) - 1; i >= 0; i-- {
				if q := v.Requests[i]; q.State == hubupdate.Succeeded && q.Release.Revision == running.Revision {
					out = &q.Release
					break
				}
			}
			return false
		}
		tx, _ := cxzupdate.ReadManagerTransaction(m.Root)
		own := tx.Release.Revision == q.Release.Revision
		s, err := cxzupdate.Load(m.Root)
		if err != nil {
			return false
		}
		release := q.Release
		switch {
		case running.Revision == release.Revision:
			if own && tx.State != "healthy" {
				return false // Its helper has yet to say that it works.
			}
			q.end(hubupdate.Succeeded, "", "")
			out = &release
		case own && tx.State != "" && tx.State != "staged" && tx.State != "healthy" && tx.State != "rolled_back":
			out = &release // Half done, which its helper finishes.
			return false
		case s.FailedRevision == release.Revision && s.FailedAt.After(q.Taken):
			why := tx.Error
			if !own || why == "" {
				why = s.Reason
			}
			q.end(hubupdate.Failed, hubupdate.RolledBack, "the previous version was put back: "+hostadmin.Plain(errors.New(why)))
		case !release.CanReplace(running):
			q.end(hubupdate.Cancelled, hubupdate.Superseded, "this installation was updated to "+versionOf(running).Named()+" meanwhile")
		case now.After(q.Expires):
			if gone, err := cxzupdate.Unstage(m.Root, release.Revision, "the hub's request expired"); err != nil || !gone {
				return false
			}
			reason := "it could not begin in time"
			if n := m.turns(context.Background()); n == 1 {
				reason += "; a turn was still running"
			} else if n > 1 {
				reason += "; " + strconv.Itoa(n) + " turns were still running"
			} else if q.Reason != "" {
				reason += ": " + q.Reason
			}
			q.end(hubupdate.Expired, hubupdate.ExpiredCode, reason)
		default:
			out = &release
			return false
		}
		return true
	})
	if err != nil {
		return nil
	}
	return out
}

// hubUpdateScheduled notes that the replacement of the Manager was begun, or why
// it could not be.
func (m *Manager) hubUpdateScheduled(failed error) {
	_ = m.changeHubRequests(func(v *hubRequests) bool {
		q := v.active()
		if q == nil {
			return false
		}
		now := time.Now().UTC()
		q.Updated = now
		if failed == nil {
			// One that is begun again was refused before, and most likely is again.
			q.State = hubupdate.Applying
			if !q.Scheduled.IsZero() {
				q.State = hubupdate.Waiting
			}
			q.Tries, q.Scheduled, q.Code, q.Reason = 0, now, "", ""
			return true
		}
		q.State, q.Code, q.Reason = hubupdate.Waiting, hubupdate.NotScheduled, hubupdate.Plain(hostadmin.Plain(failed))
		if q.Tries++; q.Tries >= hubTries {
			q.end(hubupdate.Failed, hubupdate.NotScheduled, q.Reason)
		}
		return true
	})
}

// discover looks what there is to update to, and applies nothing.
func (m *Manager) discover(ctx context.Context) {
	if s, err := cxzupdate.Load(m.Root); err != nil || time.Since(s.CheckedAt) < discoverInterval {
		return
	}
	_, _ = cxzupdate.Check(ctx, m.Root, true)
}
