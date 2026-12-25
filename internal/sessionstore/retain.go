package sessionstore

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/eventview"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/transcripthistory"
)

// Removed is what one pass took from one category.
type Removed struct {
	Category historypolicy.Category
	Through  uint64
	Records  int
	Bytes    int64
}

// Retain brings every category that needs no turn boundary back inside what the
// policy gives it. A category over its limit gives up its own oldest records,
// down to four fifths of the limit, and nothing of another's.
//
// before is the first record of the turns that are not touched, and pending the
// requests nobody has answered. At most limit records are rewritten or removed,
// because the session waits; more says that there is work left for another call.
//
// The contents of a tool's record are taken out of it and the record stays, with
// what it held written on it: that the work was done outlives how. Records that
// repeat what another says are removed without being reported, because nothing
// they said is gone.
//
// A pass is one transaction. If it fails, neither the file nor this log changed.
func (l *Log) Retain(ctx context.Context, p historypolicy.RecordPolicy, before uint64, pending func(run, request string) bool, limit int, now time.Time) (out []Removed, more bool, err error) {
	if p.Disabled {
		return nil, false, nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	// The next record's number is one past the newest, so the newest stays.
	before = min(before, lastSeq(l.events))
	pass := pass{log: l, limit: limit, remove: map[uint64]bool{}, replace: map[uint64]core.Event{}, unfinished: map[historypolicy.Category]bool{}}
	pass.superseded(p)
	pass.repeated()
	for _, c := range []historypolicy.Category{
		historypolicy.CategoryProviderReply, historypolicy.CategoryProviderStream,
		historypolicy.CategoryWorkDetail, historypolicy.CategoryWorkDiff,
		historypolicy.CategoryDiagnostic, historypolicy.CategoryTurnMetrics, historypolicy.CategoryWorkSummary,
		historypolicy.CategoryAccountLimits, historypolicy.CategoryModelCatalog, historypolicy.CategoryAvailability,
	} {
		if r := pass.over(c, p, before, pending, now); r.Records > 0 {
			out = append(out, r)
		}
	}
	if err = pass.commit(ctx); err != nil {
		return nil, false, err
	}
	return out, pass.more, nil
}

type pass struct {
	log     *Log
	limit   int
	more    bool
	remove  map[uint64]bool
	replace map[uint64]core.Event
	// stale and fold are what the account still has queued once this is committed.
	stale, fold []uint64
	// unfinished are the categories this pass left above their target.
	unfinished map[historypolicy.Category]bool
}

func (p *pass) full() bool { return len(p.remove)+len(p.replace) >= p.limit }

// superseded removes values a newer one replaced, and the oldest of more keys
// than the policy keeps.
func (p *pass) superseded(policy historypolicy.RecordPolicy) {
	a := &p.log.account
	type value struct {
		key string
		seq uint64
	}
	values := map[historypolicy.Category][]value{}
	for key, seq := range a.latest {
		i, ok := p.log.at(seq)
		if !ok {
			delete(a.latest, key)
			continue
		}
		c := CategoryOf(p.log.events[i])
		values[c] = append(values[c], value{key, seq})
	}
	for c, v := range values {
		most, ok := policy.Keys(c)
		if !ok || len(v) <= most {
			continue
		}
		slices.SortFunc(v, func(a, b value) int { return cmp.Compare(a.seq, b.seq) })
		for _, old := range v[:len(v)-most] {
			a.stale = append(a.stale, old.seq)
			delete(a.latest, old.key)
		}
	}
	for n, seq := range a.stale {
		if p.full() {
			p.stale, p.more = append(p.stale, a.stale[n:]...), true
			return
		}
		i, ok := p.log.at(seq)
		if !ok {
			continue
		}
		e := p.log.events[i]
		if e.Kind != "tool_output" && e.Kind != core.HistoryShedKind && policy.For(CategoryOf(e)).Keep != historypolicy.KeepLatest {
			// Its past was asked for. It stays known, in case it no longer is.
			p.stale = append(p.stale, seq)
			continue
		}
		p.remove[seq] = true
	}
}

// repeated stores records without what the call they belong to already says.
func (p *pass) repeated() {
	read := 0
	for n, seq := range p.log.account.fold {
		if p.full() || read >= p.limit {
			p.fold, p.more = append(p.fold, p.log.account.fold[n:]...), true
			return
		}
		read++
		if i, ok := p.log.at(seq); ok && len(p.log.events[i].Missing) == 0 {
			if e, changed := p.log.folded(p.log.events[i]); changed {
				p.replace[seq] = e
			}
		}
	}
}

// over takes the oldest records of a category until it is inside its limits.
func (p *pass) over(c historypolicy.Category, policy historypolicy.RecordPolicy, before uint64, pending func(run, request string) bool, now time.Time) Removed {
	out := Removed{Category: c}
	size, sized := policy.Bytes(c)
	most, counted := policy.Events(c)
	u := p.log.account.usage[c]
	if !(sized && u.Bytes > size) && !(counted && u.Events > most) && !p.log.account.unfinished[c] {
		return out
	}
	if p.full() {
		p.more, p.unfinished[c] = true, p.log.account.unfinished[c]
		return out
	}
	var groups map[string][]uint64
	if c == historypolicy.CategoryWorkSummary {
		groups = p.executions()
	}
	done := func() bool {
		return !(sized && u.Bytes > size*8/10) && !(counted && u.Events > most*8/10)
	}
	for _, e := range p.log.events {
		if e.Seq >= before || done() {
			return out
		}
		if CategoryOf(e) != c || p.remove[e.Seq] || !removable(e) {
			continue
		}
		if e.Kind == "approval" && pending(e.RunID, e.RequestID) {
			continue
		}
		if p.full() {
			p.more, p.unfinished[c] = true, true
			return out
		}
		freed := Size(e)
		switch c {
		case historypolicy.CategoryWorkDetail, historypolicy.CategoryWorkDiff:
			if v, ok := p.replace[e.Seq]; ok {
				e = v
			}
			kept := withoutDetail(e, c, now)
			p.replace[e.Seq] = kept
			out.Bytes += freed - Size(kept)
			u.Bytes -= freed
			u.Events--
			out.Records++
		case historypolicy.CategoryWorkSummary:
			// All of an execution goes together, or what is left would be read
			// as work of its own.
			members := groups[execution(e.RunID, e.RequestID)]
			if len(members) == 0 {
				members = []uint64{e.Seq}
			}
			if members[len(members)-1] >= before {
				continue
			}
			for _, seq := range members {
				i, _ := p.log.at(seq)
				v := p.log.events[i]
				if p.remove[seq] {
					continue
				}
				p.remove[seq] = true
				delete(p.replace, seq)
				out.Records++
				out.Bytes += Size(v)
				if CategoryOf(v) == c {
					u.Bytes -= Size(v)
					u.Events--
				}
			}
		default:
			p.remove[e.Seq] = true
			out.Records++
			out.Bytes += freed
			u.Bytes -= freed
			u.Events--
		}
		out.Through = e.Seq
	}
	return out
}

// removable is whether a record may go while the conversation around it stays.
// How a turn ended is what a session is resumed from.
func removable(e core.Event) bool {
	return e.Kind != "turn_end" && e.Kind != core.HistoryShedKind && e.Kind != core.HistoryTrimmedKind
}

// executions are the records of each tool's run: its call, its output, its
// result, and the approvals asked for it.
func (p *pass) executions() map[string][]uint64 {
	out := map[string][]uint64{}
	owner := map[string]string{}
	for _, e := range p.log.events {
		if e.RequestID == "" {
			continue
		}
		key := execution(e.RunID, e.RequestID)
		switch e.Kind {
		case "approval":
			if question(e) {
				continue
			}
			if id := transcripthistory.Related(eventview.FromCore(e)); id != "" {
				owner[key] = execution(e.RunID, id)
			}
		case "tool_call", "tool_output", "tool_result", "approval_resolved":
		default:
			continue
		}
		if v, ok := owner[key]; ok {
			// Under both, so that whichever record is met first finds them all.
			key = v
		}
		out[key] = append(out[key], e.Seq)
	}
	for request, tool := range owner {
		out[request] = out[tool]
	}
	return out
}

func (p *pass) commit(ctx context.Context) error {
	l := p.log
	if len(p.remove)+len(p.replace) > 0 {
		replace := make([]core.Event, 0, len(p.replace))
		remove := make([]uint64, 0, len(p.remove))
		for _, e := range l.events {
			if p.remove[e.Seq] {
				remove = append(remove, e.Seq)
			} else if v, ok := p.replace[e.Seq]; ok {
				replace = append(replace, v)
			}
		}
		if err := l.store.Rewrite(ctx, remove, replace); err != nil {
			return err
		}
		kept := make([]core.Event, 0, len(l.events)-len(remove))
		for _, e := range l.events {
			if p.remove[e.Seq] {
				l.count(e, -1)
				continue
			}
			if v, ok := p.replace[e.Seq]; ok {
				l.count(e, -1)
				l.count(v, 1)
				e = v
			}
			kept = append(kept, e)
		}
		l.events = kept
	}
	l.account.stale, l.account.fold, l.account.unfinished = p.stale, p.fold, p.unfinished
	return nil
}

// What stays of a tool's payload once its contents are gone: what was run, on
// what, where, and how it ended.
var summaryFields = map[string]bool{
	"type": true, "id": true, "status": true, "command": true, "cwd": true, "exitCode": true, "durationMs": true,
	"threadId": true, "turnId": true, "itemId": true, "tool_use_id": true, "is_error": true, "method": true,
	"name": true, "description": true, "file_path": true, "notebook_path": true, "path": true, "pattern": true, "url": true,
	"server": true, "tool": true, "tool_name": true, "subagent_type": true, "subtype": true, "decision_reason": true,
}

func withoutDetail(e core.Event, c historypolicy.Category, now time.Time) core.Event {
	missing := func(field string, n int) {
		e.Missing = append(e.Missing[:len(e.Missing):len(e.Missing)], core.Missing{Category: string(c), Field: field, State: string(historypolicy.AvailabilityExpired), Bytes: int64(n), AtMS: now.UnixMilli()})
	}
	if e.Kind != "approval" && len(e.ToolSummary) == 0 {
		// The line a reader sees for this work is made from its contents.
		e.ToolSummary, _ = json.Marshal(transcripthistory.Summary(eventview.FromCore(e)))
	}
	kept := summaryOf(e.Payload)
	if n := len(e.Payload) - len(kept); n > 0 {
		e.Payload = kept
		missing("payload", n)
	}
	if e.Kind == "tool_result" && len(e.Text) > 0 {
		n := len(e.Text)
		e.Text = ""
		missing("text", n)
	} else if len(e.Text) > detailBytes {
		n := len(e.Text)
		e.Text = string([]rune(e.Text[:detailBytes])[:detailBytes/4]) + "…"
		missing("text", n-len(e.Text))
	}
	if !expired(e) && len(e.Payload) > 0 {
		// Nothing but short fields, and too many of them.
		n := len(e.Payload)
		e.Payload = nil
		missing("payload", n)
	}
	return e
}

func summaryOf(payload json.RawMessage) json.RawMessage {
	var root map[string]json.RawMessage
	if json.Unmarshal(payload, &root) != nil {
		return nil
	}
	reduce := func(m map[string]json.RawMessage) {
		for name, v := range m {
			if !summaryFields[name] || len(v) > detailBytes || len(v) > 0 && (v[0] == '{' || v[0] == '[') {
				delete(m, name)
			}
		}
	}
	nested := map[string]json.RawMessage{}
	for _, name := range []string{"item", "params"} {
		var inner map[string]json.RawMessage
		if json.Unmarshal(root[name], &inner) == nil && inner != nil {
			reduce(inner)
			nested[name], _ = json.Marshal(inner)
		}
	}
	reduce(root)
	for name, v := range nested {
		root[name] = v
	}
	b, _ := json.Marshal(root)
	return b
}
