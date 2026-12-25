package supervisor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/lesomnus/cxz/internal/agentview"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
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
func resumeEvents(events []core.Event) []core.Event {
	var out []core.Event
	for _, e := range events {
		if e.Kind == core.ForkBoundaryKind {
			out = nil
			continue
		}
		if e.Kind == core.HistoryCheckpointKind {
			var c core.HistoryCheckpoint
			_ = json.Unmarshal(e.Payload, &c)
			out = append(out, c.Resume...)
		} else {
			out = append(out, e)
		}
	}
	return out
}
func makeHistoryCheckpoint(events []core.Event) (core.Event, error) {
	if len(events) == 0 {
		return core.Event{}, fmt.Errorf("empty checkpoint")
	}
	snap := Replay(events)
	if len(snap.Pending) > 0 || (snap.State != "idle" && snap.State != "stopped" && snap.State != "failed" && snap.State != "interrupted") {
		return core.Event{}, fmt.Errorf("checkpoint is not a completed turn boundary")
	}
	latest := map[string]core.Event{}
	for _, e := range resumeEvents(events) {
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
	last := events[len(events)-1]
	return core.Event{SessionID: last.SessionID, RunID: last.RunID, Seq: last.Seq, TimeMS: last.TimeMS, Kind: core.HistoryCheckpointKind, Payload: payload}, err
}

// Called with the supervisor mutex held, during a turn as well as between turns:
// each kind of removal checks what it needs. No provider file is opened or
// rewritten.
func (s *Supervisor) retainHistory(root string) error {
	p, err := historypolicy.Load(root)
	if err != nil {
		return err
	}
	limit, _, _ := p.Limits()
	raw := p.RawLimit()
	if raw == 0 {
		s.shedThrough = 0
	}
	// The vendor stream goes first, and on its own budget. It is most of the
	// bytes and none of the conversation, so shedding it is what keeps the
	// trim below from being reached by telemetry. It needs no turn boundary:
	// emptying a payload moves no replay point, and shedRaw leaves the recent
	// turns alone. Waiting for idle is what let one long turn grow without end.
	if raw > 0 && (s.shedThrough != 0 || s.log.RawBytes() > raw) {
		more, err := s.shedRaw(raw)
		// What is left to shed is still counted, and turns must not be removed
		// for it.
		if err != nil || more {
			return err
		}
	}
	if limit == 0 {
		return nil
	}
	size, err := s.log.Size()
	if err != nil || size <= limit {
		return err
	}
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
	events := s.log.All()
	// Pick the earliest safe boundary that leaves at most 80% of the budget.
	// The latest completed turn is retained even if it alone exceeds the budget.
	target := limit * 8 / 10
	sizes := make([]int64, len(events))
	var total int64
	lastInput := -1
	for i, e := range events {
		b, _ := json.Marshal(e)
		sizes[i] = int64(len(b) + 1)
		total += sizes[i]
		if e.Kind == "input" {
			lastInput = i
		}
	}
	if lastInput < 0 {
		lastInput = len(events) - 1
	}
	cut := -1
	pending := map[string]bool{}
	run := ""
	var background agentview.BackgroundState
	for i, e := range events {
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

		total -= sizes[i]
		if i >= lastInput {
			break
		}
		if e.Kind == "state" && (e.Text == "idle" || e.Text == "stopped" || e.Text == "failed" || e.Text == "interrupted") && total <= target && len(pending) == 0 {
			active := false
			for _, task := range background.Tasks {
				active = active || task.Active
			}
			if active {
				continue
			}
			cut = i
			break
		}
	}
	if cut < 0 {
		return nil
	}
	checkpoint, err := makeHistoryCheckpoint(events[:cut+1])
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
	for _, e := range resumeEvents([]core.Event{checkpoint}) {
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

// shedRows bounds how many events one shedRaw call rewrites. The caller holds the
// supervisor's mutex, so an approval or an interrupt waits for the whole call,
// and the cost is per row, about 10-20us: 4 MiB of small deltas took 0.2s and a
// budget lowered on a long session 0.8s.
const shedRows = 2000

// shedRaw empties vendor payloads oldest first, down to four fifths of the
// budget, and never touches the turn in flight or the one before it: the most
// recent turn's stream is what a person is looking at when they open the raw
// view. Between turns, the one before is the last that completed.
//
// It answers whether payloads it chose are still to be emptied; the caller comes
// back for them with the mutex released in between.
func (s *Supervisor) shedRaw(limit int64) (bool, error) {
	target := limit * 8 / 10
	started := s.shedThrough != 0
	if !started {
		s.shedThrough = shedBoundary(s.log.All(), target)
	} else if s.log.RawBytes() <= target {
		// The budget was raised since.
		s.shedThrough = 0
	}
	if s.shedThrough == 0 {
		return false, nil
	}
	through := s.shedThrough
	freed, more, err := s.log.Shed(through, shedRows)
	if !more || err != nil {
		s.shedThrough = 0
	}
	if err != nil {
		return false, err
	}
	// Said once, for all of it, when the first of it is gone.
	if !started && freed > 0 {
		s.event(core.HistoryShedKind, "Vendor stream detail up to this point was removed by its own size limit; the conversation was kept.", "", core.HistoryBoundary{Through: through}, nil)
	}
	return more, nil
}

// shedBoundary is the last raw event to empty for the stream to fit target, or
// zero when nothing outside the protected turns can be.
func shedBoundary(events []core.Event, target int64) uint64 {
	// A turn is bounded by the session's state, not by its input: a steered
	// message is an input in the middle of a turn, and an answered question
	// starts a turn without one.
	previous, current, open := -1, -1, false
	var total int64
	for i, e := range events {
		switch e.Kind {
		case "raw":
			total += int64(len(e.Raw))
		case "input", "state":
			switch {
			case e.Kind == "state" && (e.Text == "idle" || e.Text == "stopped" || e.Text == "failed" || e.Text == "interrupted"):
				open = false
			case !open && (e.Kind == "input" || e.Text == "working" || e.Text == "waiting_input"):
				previous, current, open = current, i, true
			}
		}
	}
	protected := current
	if open && previous >= 0 {
		protected = previous
	}
	if protected < 0 {
		protected = len(events)
	}
	through := uint64(0)
	for _, e := range events[:protected] {
		if total <= target {
			break
		}
		if e.Kind == "raw" && len(e.Raw) > 0 {
			total -= int64(len(e.Raw))
			through = e.Seq
		}
	}
	return through
}

// Called under mu after completed turns and on the periodic check.
func (s *Supervisor) maintainHistory(root string) {
	s.applyRecording(root)
	if err := s.retainHistory(root); err != nil {
		fmt.Fprintln(os.Stderr, "history retention:", err)
	}
}
