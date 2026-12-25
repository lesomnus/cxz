package sessionstore

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
)

const (
	// envelope is what a record costs besides its content: its ids, its time and
	// its kind. Counting it is what keeps a session of empty records bounded.
	envelope = 160
	// detailBytes is the size past which a tool's record is counted, and can be
	// removed, as its contents. Below it the record is its own summary, and
	// taking anything out of it would cost more to say than it freed.
	detailBytes = 1024
)

// Usage is what one category of a conversation takes up.
type Usage struct {
	Bytes  int64 `json:"bytes"`
	Events int   `json:"events"`
}

// Size is what a record is counted as: the bytes of its content.
//
// It is deliberately not the file, and not the pages in use either. A delete
// does not return pages to the filesystem, so the file stays at its high-water
// mark -- but the pages in use do not come back down to the conversation either:
// they carry the index, the derived rows, and the overflow of blobs that are
// still stored. A policy measured against either one removes, sees no
// improvement, and removes again every turn. See cxz#286.
func Size(e core.Event) int64 {
	n := envelope + len(e.Text) + len(e.Payload) + len(e.Raw) + len(e.ToolSummary)
	if e.Response != nil {
		n += len(e.Response.CompletionJSON)
	}
	return int64(n)
}

func question(e core.Event) bool {
	return e.Kind == "approval" && (e.Text == "AskUserQuestion" || e.Text == "item/tool/requestUserInput" || e.Text == "agentMessage/questions")
}

func expired(e core.Event) bool {
	for _, m := range e.Missing {
		if m.State == string(historypolicy.AvailabilityExpired) {
			return true
		}
	}
	return false
}

// CategoryOf is the category a stored record is counted in. A tool's record is
// its contents while it has them, and the summary of the work once they are
// gone. It parses nothing but the provider's own lines.
func CategoryOf(e core.Event) historypolicy.Category {
	switch e.Kind {
	case "tool_call", "tool_result", "approval":
		if question(e) {
			return historypolicy.CategoryConversation
		}
		if len(e.Text)+len(e.Payload) <= detailBytes || expired(e) {
			return historypolicy.CategoryWorkSummary
		}
		if e.Kind != "approval" && bytes.Contains(e.Payload, []byte(`"type":"fileChange"`)) {
			return historypolicy.CategoryWorkDiff
		}
		return historypolicy.CategoryWorkDetail
	}
	return historypolicy.Classify(historypolicy.Record{Kind: e.Kind, Text: e.Text, RawBody: e.Raw})
}

// latestKey is what a record is the present value of, or "" for one that is not
// a value but something that happened.
//
// It holds the run, because a reader asks for a run's values, and which of an
// account's limits a report covers, because reports do not all cover the same
// ones and replacing one by another would lose a limit it did not mention.
func latestKey(e core.Event) string {
	c := historypolicy.Classify(historypolicy.Record{Kind: e.Kind, Text: e.Text})
	switch e.Kind {
	case "usage":
		if c != historypolicy.CategoryAccountLimits {
			return ""
		}
		return historypolicy.LatestKey(c, e.Kind, e.Text, e.RunID, limits(e.Payload))
	case "models", "usage_status", "models_status":
		return historypolicy.LatestKey(c, e.Kind, e.Text, e.RunID)
	case "setting_status":
		return historypolicy.LatestKey(c, e.Kind, e.RequestID, e.RunID)
	case core.HistoryShedKind:
		var b core.HistoryBoundary
		if json.Unmarshal(e.Payload, &b) != nil || b.Category == "" {
			return ""
		}
		return historypolicy.LatestKey(c, e.Kind, b.Category)
	}
	return ""
}

// limits names the limits a quota report covers.
func limits(payload []byte) string {
	var p struct {
		RateLimits map[string]json.RawMessage `json:"rateLimits"`
		ByID       map[string]json.RawMessage `json:"rateLimitsByLimitId"`
		Claude     map[string]json.RawMessage `json:"rate_limits"`
		Info       struct {
			Type    string                     `json:"rateLimitType"`
			Windows map[string]json.RawMessage `json:"unifiedWindows"`
		} `json:"rate_limit_info"`
	}
	if json.Unmarshal(payload, &p) != nil {
		return ""
	}
	names := []string{p.Info.Type}
	for prefix, m := range map[string]map[string]json.RawMessage{"": p.RateLimits, "id:": p.ByID, "rate:": p.Claude, "window:": p.Info.Windows} {
		for name, v := range m {
			if len(v) > 0 && !bytes.Equal(v, []byte("null")) {
				names = append(names, prefix+name)
			}
		}
	}
	names = append(names, "limit:"+string(p.RateLimits["limitId"]))
	sort.Strings(names)
	return strings.Join(names, ",")
}

// account is what a log knows about its records without reading them again:
// what each category takes up, and which records say nothing that a later one
// does not. It is brought up to date by each record appended.
type account struct {
	usage map[historypolicy.Category]Usage
	// latest is where the present value of each key is.
	latest map[string]uint64
	// stale are records another replaced: a value by a newer one, the pieces of
	// an output by the whole of it.
	stale []uint64
	// fold are records that repeat what another holds, to be stored without it.
	fold []uint64
	// unfinished are the categories a pass is still bringing down.
	unfinished map[historypolicy.Category]bool
	// outputs are the pieces of a running tool's output, by execution.
	outputs map[string][]uint64
	// calls is where each execution was recorded, and approvals each request.
	calls, approvals map[string]uint64
	// open are the approvals not answered yet, which are not to be touched.
	open map[string]bool
	// options is the newest approval of each method. What a provider offers with
	// every approval is kept with that one.
	options map[string]uint64
}

func execution(run, request string) string { return run + "\x00" + request }

func (l *Log) count(v entry, sign int) {
	u := l.account.usage[v.category]
	u.Bytes += int64(sign) * v.size
	u.Events += sign
	l.account.usage[v.category] = u
}

func newAccount() account {
	return account{usage: map[historypolicy.Category]Usage{}, latest: map[string]uint64{}, outputs: map[string][]uint64{}, calls: map[string]uint64{}, approvals: map[string]uint64{}, options: map[string]uint64{}, open: map[string]bool{}}
}

// forget drops what the account says of records through a sequence, which are gone.
func (a *account) forget(through uint64) {
	gone := func(seq uint64) bool { return seq <= through }
	for key, seq := range a.approvals {
		if gone(seq) {
			delete(a.open, key)
		}
	}
	for _, m := range []map[string]uint64{a.latest, a.calls, a.approvals, a.options} {
		maps.DeleteFunc(m, func(_ string, seq uint64) bool { return gone(seq) })
	}
	for key, pieces := range a.outputs {
		if pieces = slices.DeleteFunc(pieces, gone); len(pieces) == 0 {
			delete(a.outputs, key)
		} else {
			a.outputs[key] = pieces
		}
	}
	a.stale, a.fold = slices.DeleteFunc(a.stale, gone), slices.DeleteFunc(a.fold, gone)
}

// note takes the newest entry's record into account. The ones before it are already.
func (l *Log) note(e core.Event) error {
	a := &l.account
	l.count(l.entries[len(l.entries)-1], 1)
	if key := latestKey(e); key != "" {
		if old, ok := a.latest[key]; ok {
			a.stale = append(a.stale, old)
		}
		a.latest[key] = e.Seq
	}
	if e.RequestID == "" {
		return nil
	}
	key := execution(e.RunID, e.RequestID)
	switch e.Kind {
	case "tool_call":
		if _, ok := a.calls[key]; !ok {
			a.calls[key] = e.Seq
		}
	case "tool_output":
		a.outputs[key] = append(a.outputs[key], e.Seq)
	case "tool_result":
		if pieces := a.outputs[key]; len(pieces) > 0 {
			delete(a.outputs, key)
			whole, err := l.contains(e.Text, pieces)
			if err != nil {
				return err
			}
			if whole {
				a.stale = append(a.stale, pieces...)
			}
		}
		if bytes.Contains(e.Payload, []byte(`"command"`)) {
			a.fold = append(a.fold, e.Seq)
		}
	case "approval":
		if question(e) {
			return nil
		}
		a.approvals[key], a.open[key] = e.Seq, true
		if old, ok := a.options[e.Text]; ok {
			a.fold = append(a.fold, old)
		}
		a.options[e.Text] = e.Seq
	case "approval_resolved":
		delete(a.open, key)
		if seq, ok := a.approvals[key]; ok {
			a.fold = append(a.fold, seq)
		}
	}
	return nil
}

// contains answers whether an output is made of the pieces it arrived in, so
// that the pieces say nothing it does not.
func (l *Log) contains(output string, pieces []uint64) (bool, error) {
	var b strings.Builder
	for _, seq := range pieces {
		e, ok, err := l.store.Record(context.Background(), seq)
		if err != nil {
			return false, err
		}
		if ok {
			b.WriteString(e.Text)
		}
		if b.Len() > len(output) {
			return false, nil
		}
	}
	return strings.Contains(output, b.String()), nil
}

// Usage is what each category of the conversation takes up.
func (l *Log) Usage() map[historypolicy.Category]Usage {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make(map[historypolicy.Category]Usage, len(l.account.usage))
	for c, u := range l.account.usage {
		if u.Events > 0 {
			out[c] = u
		}
	}
	return out
}

// folded is a record without what the call it belongs to already holds, and
// whether that changed it. An approval keeps the choices the provider offered
// only while it is the newest of its kind, and everything while it is open.
func (l *Log) folded(e core.Event) (core.Event, bool, error) {
	var root map[string]json.RawMessage
	if json.Unmarshal(e.Payload, &root) != nil {
		return e, false, nil
	}
	switch e.Kind {
	case "tool_result":
		var item map[string]json.RawMessage
		call, ok, err := l.call(e.RunID, e.RequestID)
		if err != nil {
			return e, false, err
		}
		if !ok || json.Unmarshal(root["item"], &item) != nil || !same(item["command"], call.command) {
			return e, false, nil
		}
		delete(item, "command")
		root["item"], _ = json.Marshal(item)
	case "approval":
		if l.account.open[execution(e.RunID, e.RequestID)] {
			return e, false, nil
		}
		latest := l.account.options[e.Text] == e.Seq
		inner, nested := root, false
		var params map[string]json.RawMessage
		if json.Unmarshal(root["params"], &params) == nil && params != nil {
			inner, nested = params, true
		}
		before := len(inner)
		var request string
		for _, name := range []string{"itemId", "tool_use_id"} {
			var v string
			if json.Unmarshal(inner[name], &v) == nil && v != "" {
				request = v
			}
		}
		call, ok, err := l.call(e.RunID, request)
		if err != nil {
			return e, false, err
		}
		if ok {
			if same(inner["command"], call.command) {
				delete(inner, "command")
				delete(inner, "commandActions")
			}
			if same(inner["input"], call.payload) {
				delete(inner, "input")
			}
		}
		if !latest {
			for _, name := range []string{"availableDecisions", "proposedExecpolicyAmendment", "permission_suggestions"} {
				delete(inner, name)
			}
		}
		if len(inner) == before {
			return e, false, nil
		}
		if nested {
			root["params"], _ = json.Marshal(inner)
		}
	default:
		return e, false, nil
	}
	b, err := json.Marshal(root)
	if err != nil {
		return e, false, nil
	}
	e.Payload = b
	return e, true, nil
}

type call struct{ payload, command json.RawMessage }

func (l *Log) call(run, request string) (call, bool, error) {
	if request == "" {
		return call{}, false, nil
	}
	seq, ok := l.account.calls[execution(run, request)]
	if !ok {
		return call{}, false, nil
	}
	e, ok, err := l.store.Record(context.Background(), seq)
	if err != nil || !ok || len(e.Missing) > 0 {
		return call{}, false, err
	}
	var p struct {
		Item struct{ Command json.RawMessage }
	}
	_ = json.Unmarshal(e.Payload, &p)
	return call{e.Payload, p.Item.Command}, true, nil
}

func same(a, b json.RawMessage) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

// Shed is what the conversation says was taken from a category so far.
func (l *Log) Shed(c historypolicy.Category) (core.HistoryBoundary, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out core.HistoryBoundary
	seq, ok := l.account.latest[historypolicy.LatestKey(historypolicy.CategoryDiagnostic, core.HistoryShedKind, string(c))]
	if !ok {
		return out, nil
	}
	e, ok, err := l.store.Record(context.Background(), seq)
	if ok {
		_ = json.Unmarshal(e.Payload, &out)
	}
	return out, err
}
