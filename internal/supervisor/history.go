package supervisor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/lesomnus/cxz/internal/agentview"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/sessionstore"
)

func commandDigest(c core.Command) string {
	b, _ := json.Marshal(c)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func compactRecord(r record) record {
	if r.Digest == "" {
		r.Digest = commandDigest(r.Command)
		r.Setting = r.Op == "send" && isSettingCommand(r.Command.Text)
	}
	r.Command = core.Command{ClientID: r.Command.ClientID, RunID: r.Command.RunID}
	return r
}

// settle records the outcome of a command. What the command said is in the
// intent before it; what a repeated one is recognized by is its digest.
func (s *Supervisor) settle(text string, r record) record {
	r = compactRecord(r)
	s.event("receipt", text, r.Command.ClientID, r, nil)
	s.receipts[r.Command.ClientID] = r
	return r
}

// resume is what a session starts from, folded from its records one at a time:
// where it was, and of the records only those that say what is still in force.
type resume struct {
	core.Snapshot
	events []core.Event
}

func (r *resume) add(e core.Event) {
	r.Snapshot = ReplayFrom(r.Snapshot, []core.Event{e})
	switch e.Kind {
	case core.ForkBoundaryKind:
		r.events = nil
	case core.HistoryCheckpointKind:
		var c core.HistoryCheckpoint
		_ = json.Unmarshal(e.Payload, &c)
		r.events = append(r.events, c.Resume...)
	case "background", "setting", historypolicy.AppliedKind, "intent", "receipt", "permission":
		r.events = append(r.events, e)
	}
}

// checkpoint is the control state of a conversation that no longer holds the
// records it was folded from, standing where the last of them did. Of the commands
// already answered it holds the last most, or all of them for zero: whether an
// earlier one is a repeat is no longer known.
func (r *resume) checkpoint(last core.Event, most int) (core.Event, error) {
	snap := r.Snapshot
	if last.Seq == 0 {
		return core.Event{}, fmt.Errorf("empty checkpoint")
	}
	if len(snap.Pending) > 0 || (snap.State != "idle" && snap.State != "stopped" && snap.State != "failed" && snap.State != "interrupted") {
		return core.Event{}, fmt.Errorf("checkpoint is not a completed turn boundary")
	}
	latest := map[string]core.Event{}
	for _, e := range r.events {
		switch e.Kind {
		case "background":
			// Preserve the last normalized provider snapshot across retention,
			// including an authoritative empty list or unavailable status.
			latest["background:"+e.RunID] = e
		case "setting":
			latest["setting:"+e.Text] = e
		case historypolicy.AppliedKind:
			latest["policy"] = e
		case "intent", "receipt", "permission":
			if e.RequestID == "" {
				continue
			}
			var r record
			if err := json.Unmarshal(e.Payload, &r); err != nil {
				return core.Event{}, err
			}
			r = compactRecord(r)
			e.Payload, _ = json.Marshal(r)
			e.Raw = nil
			e.Text = ""
			e.Kind = "receipt"
			latest["receipt:"+r.Command.ClientID] = e
		}
	}
	var receipts []string
	for k := range latest {
		if strings.HasPrefix(k, "receipt:") {
			receipts = append(receipts, k)
		}
	}
	if most > 0 && len(receipts) > most {
		sort.Slice(receipts, func(i, j int) bool { return latest[receipts[i]].Seq < latest[receipts[j]].Seq })
		for _, k := range receipts[:len(receipts)-most] {
			delete(latest, k)
		}
	}
	keys := make([]string, 0, len(latest))
	for k := range latest {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	c := core.HistoryCheckpoint{Version: 1, Snapshot: snap}
	for _, k := range keys {
		c.Resume = append(c.Resume, latest[k])
	}
	payload, err := json.Marshal(c)
	return core.Event{SessionID: last.SessionID, RunID: last.RunID, Seq: last.Seq, TimeMS: last.TimeMS, Kind: core.HistoryCheckpointKind, Payload: payload}, err
}

// Called with the supervisor mutex held, during a turn as well as between turns:
// each kind of removal checks what it needs. No provider file is opened or
// rewritten.
func (s *Supervisor) retainHistory(root string) error {
	old, err := historypolicy.Load(root)
	if err != nil {
		return err
	}
	p := old.Records()
	if p.Disabled {
		s.retaining = false
		return nil
	}
	if s.log.Overall() {
		return s.retainOverall(old)
	}
	// Every category gives up its own first. None of it moves a replay point, so
	// it needs no turn boundary; waiting for one is what let a single long turn
	// grow without end, and one budget for all of it is what made the conversation
	// pay for the telemetry it arrived with.
	unanswered := func(run, request string) bool {
		if run != s.snap.RunID {
			return false
		}
		_, ok := s.pending[request]
		return ok
	}
	removed, more, err := s.log.Retain(context.Background(), p, settledBefore(s.log.Outline()), unanswered, retainRows, time.Now())
	s.retaining = more
	if err != nil {
		return err
	}
	for _, r := range removed {
		total, err := s.log.Shed(r.Category)
		if err != nil {
			return err
		}
		s.event(core.HistoryShedKind, "Older "+string(r.Category)+" was removed by its own storage limit; the conversation was kept.", "", core.HistoryBoundary{
			Through: r.Through, Category: string(r.Category), Records: total.Records + r.Records, Bytes: total.Bytes + r.Bytes}, nil)
	}
	if more {
		return nil
	}
	// What only removing turns takes back: what was said and what a restart needs
	// of it, against the conversation's budget, and how turns ended, which the
	// pass above leaves alone even when it is all that is over theirs.
	spoken, ended := budget{}, budget{}
	spoken.limit(p, historypolicy.CategoryConversation)
	ended.limit(p, historypolicy.CategoryTurnMetrics)
	usage := s.log.Usage()
	spoken.events = usage[historypolicy.CategoryConversation].Events
	spoken.bytes = usage[historypolicy.CategoryConversation].Bytes + usage[historypolicy.CategoryControl].Bytes
	ended.events, ended.bytes = usage[historypolicy.CategoryTurnMetrics].Events, usage[historypolicy.CategoryTurnMetrics].Bytes
	if spoken.fits(10) && ended.fits(10) {
		return nil
	}
	most, _ := p.Keys(historypolicy.CategoryControl)
	return s.removeTurns(most, func(e core.Event) bool {
		switch sessionstore.CategoryOf(e) {
		case historypolicy.CategoryConversation:
			spoken.bytes -= sessionstore.Size(e)
			spoken.events--
		case historypolicy.CategoryControl:
			spoken.bytes -= sessionstore.Size(e)
		case historypolicy.CategoryTurnMetrics:
			ended.bytes -= sessionstore.Size(e)
			ended.events--
		}
		return spoken.fits(8) && ended.fits(8)
	})
}

// retainOverall keeps a session from before the limits per category as it was
// kept then: the provider's lines are emptied over their limit, and the oldest
// turns go when everything together is over the other. Nothing else is removed,
// however much of one kind there is.
func (s *Supervisor) retainOverall(p historypolicy.Policy) error {
	ctx := context.Background()
	s.retaining = false
	raw := p.RawLimit()
	if raw == 0 {
		s.emptying = 0
	} else {
		target := raw * 8 / 10
		started := s.emptying != 0
		if !started && s.log.RawBytes() > raw {
			s.emptying = s.log.RawThrough(settledBefore(s.log.Outline()), target)
		} else if started && s.log.RawBytes() <= target {
			// The limit was raised since.
			s.emptying = 0
		}
		if through := s.emptying; through != 0 {
			freed, more, err := s.log.EmptyRaw(ctx, through, retainRows)
			s.retaining = more && err == nil
			if !s.retaining {
				s.emptying = 0
			}
			if err != nil {
				return err
			}
			// Said once, for all of it, when the first of it is gone.
			if !started && freed > 0 {
				s.event(core.HistoryShedKind, "Vendor stream detail up to this point was removed by its own size limit; the conversation was kept.", "", core.HistoryBoundary{Through: through}, nil)
			}
			if more {
				// What is left to empty is still counted, and turns must not be
				// removed for it.
				return nil
			}
		}
	}
	limit, _, _ := p.Limits()
	size, err := s.log.Stored(ctx)
	if err != nil || limit == 0 || size <= limit {
		return err
	}
	for range s.log.Outline() {
		size++
	}
	return s.removeTurns(0, func(e core.Event) bool {
		b, _ := json.Marshal(e)
		size -= int64(len(b) + 1)
		return size <= limit*8/10
	})
}

// removeTurns removes the oldest completed turns through the first at whose end
// enough says that what is left is little enough. It is given every record on the
// way there. The checkpoint holds the last most receipts, or all for zero.
func (s *Supervisor) removeTurns(most int, enough func(core.Event) bool) error {
	// Removing turns does need a boundary. Unknown or active background work
	// postpones it.
	if s.snap.State != "idle" || len(s.pending) > 0 || s.settingPending != "" || s.updateUnknown || s.updateBackground.Unavailable || len(s.updateTools) > 0 {
		return nil
	}
	if s.codex != nil && (s.codex.turn != "" || len(s.codex.asyncReplies) > 0) {
		return nil
	}
	for _, task := range s.updateBackground.Tasks {
		if task.Active {
			return nil
		}
	}
	// Pick the earliest safe boundary that leaves at most 80% of the budget.
	// The latest completed turn is retained even if it alone exceeds the budget.
	var last, lastInput uint64
	for e := range s.log.Outline() {
		last = e.Seq
		if e.Kind == "input" {
			lastInput = e.Seq
		}
	}
	if lastInput == 0 {
		lastInput = last
	}
	var cut core.Event
	kept := resume{Snapshot: Replay(nil)}
	pending := map[string]bool{}
	run := ""
	var background agentview.BackgroundState
	found := errors.New("found")
	err := s.log.Store().Walk(context.Background(), 0, lastInput, func(e core.Event) error {
		if e.Seq == lastInput {
			return found
		}
		kept.add(e)
		switch e.Kind {
		case core.HistoryCheckpointKind:
			var c core.HistoryCheckpoint
			_ = json.Unmarshal(e.Payload, &c)
			run = c.Snapshot.RunID
			for _, p := range c.Snapshot.Pending {
				pending[p.RequestID] = true
			}
		case "state":
			if run != e.RunID {
				pending = map[string]bool{}
				background = agentview.BackgroundState{}
				run = e.RunID
			}
		case "approval":
			pending[e.RequestID] = true
		case "approval_resolved":
			delete(pending, e.RequestID)
		case "raw":
			if agentview.IsBackgroundEvent(e.Raw) {
				background.Apply(e.Raw)
			}
		case "background":
			background.Apply(e.Payload)
		}

		if enough(e) && e.Kind == "state" && (e.Text == "idle" || e.Text == "stopped" || e.Text == "failed" || e.Text == "interrupted") && len(pending) == 0 {
			active := false
			for _, task := range background.Tasks {
				active = active || task.Active
			}
			if !active {
				cut = e
				return found
			}
		}
		return nil
	})
	if err != nil && err != found {
		return err
	}
	if cut.Seq == 0 {
		return nil
	}
	checkpoint, err := kept.checkpoint(cut, most)
	if err != nil {
		return err
	}
	// Compact is the trim. The log it compacts is the store, so one call removes
	// the events and rebuilds the projection of what is left; it used to be
	// followed by a second Trim of the same store with the same checkpoint,
	// which rebuilt that projection again for nothing. The commit error the
	// journal could raise here, where a rewritten file had to replace the old
	// one, has no equivalent in a transaction.
	if err = s.log.Compact(checkpoint); err != nil {
		return err
	}
	// The trim just took the last catalog and the last quota with it: the
	// checkpoint carries settings, receipts and background work, not polled
	// state. Republishing every minute is what used to put them back, so a
	// session that now records a poll only when it changes has to be told that
	// what it recorded is gone.
	s.forgetLatest()
	if s.store != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		s.recordState(ctx)
		cancel()
	}
	// Release large command bodies in memory without forgetting duplicate IDs.
	compacted := resume{}
	compacted.add(checkpoint)
	for _, e := range compacted.events {
		if e.Kind == "receipt" {
			var r record
			_ = json.Unmarshal(e.Payload, &r)
			if current, ok := s.receipts[r.Command.ClientID]; ok && current.Status == r.Status {
				s.receipts[r.Command.ClientID] = r
			}
		}
	}
	// The trim is not announced as an event. The checkpoint it just wrote is the
	// head of the conversation, and every reader renders that as the boundary
	// marker (eventview.FromCore) -- so an appended event says the same thing a
	// second time, with the same floor, and stays in the conversation for good.
	// Two markers per trim is what the integration test found once it started
	// asking whether any floor was announced twice. See cxz#286.
	return nil
}

// budget is a count against the limits of a category.
type budget struct {
	bytes, most   int64
	events, count int
}

func (b *budget) limit(p historypolicy.RecordPolicy, c historypolicy.Category) {
	b.most, _ = p.Bytes(c)
	b.count, _ = p.Events(c)
}

// fits is whether the count is within so many tenths of the limits. A limit of
// zero is none.
func (b budget) fits(tenths int64) bool {
	return (b.most == 0 || b.bytes <= b.most*tenths/10) && (b.count == 0 || int64(b.events) <= int64(b.count)*tenths/10)
}

// retainRows bounds how many records one pass removes or rewrites. The caller
// holds the supervisor's mutex, so an approval or an interrupt waits for the whole
// pass, and the cost is per row, about 10-20us.
const retainRows = 2000

// settledBefore is the first record of the turns whose contents are left alone:
// the one in flight and the one before it. The most recent turn is what a person
// is looking at. Between turns, the one before is the last that completed.
func settledBefore(events iter.Seq[core.Event]) uint64 {
	// A turn is bounded by the session's state, not by its input: a steered
	// message is an input in the middle of a turn, and an answered question
	// starts a turn without one.
	var previous, current uint64
	open := false
	for e := range events {
		switch e.Kind {
		case "input", "state":
			switch {
			case e.Kind == "state" && (e.Text == "idle" || e.Text == "stopped" || e.Text == "failed" || e.Text == "interrupted"):
				open = false
			case !open && (e.Kind == "input" || e.Text == "working" || e.Text == "waiting_input"):
				previous, current, open = current, e.Seq, true
			}
		}
	}
	protected := current
	if open && previous > 0 {
		protected = previous
	}
	if protected == 0 {
		return math.MaxUint64
	}
	return protected
}

// Called under mu after completed turns and on the periodic check.
func (s *Supervisor) maintainHistory(root string) {
	s.applyRecording(root)
	if err := s.retainHistory(root); err != nil {
		fmt.Fprintln(os.Stderr, "history retention:", err)
	}
}
