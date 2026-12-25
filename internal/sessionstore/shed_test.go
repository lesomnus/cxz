package sessionstore

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
)

func ptr(n int) *int { return &n }

func budgets(p map[historypolicy.Category]historypolicy.CategoryPolicy) historypolicy.RecordPolicy {
	return historypolicy.RecordPolicy{Categories: p}
}

func open(t *testing.T, dir string) *Log {
	t.Helper()
	l, err := OpenLog(context.Background(), dir, "session")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	return l
}

func add(t *testing.T, l *Log, e core.Event) core.Event {
	t.Helper()
	e.SessionID, e.RunID = "session", "run"
	e, err := l.Append(e)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func retain(t *testing.T, l *Log, p historypolicy.RecordPolicy) []Removed {
	t.Helper()
	var out []Removed
	for {
		r, more, err := l.Retain(context.Background(), p, math.MaxUint64, func(string, string) bool { return false }, 100, time.UnixMilli(9))
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, r...)
		if !more {
			return out
		}
	}
}

func kindsOf(l *Log) string {
	var out []string
	for _, e := range l.All() {
		out = append(out, e.Kind)
	}
	return strings.Join(out, " ")
}

func record(t *testing.T, l *Log, seq uint64) core.Event {
	t.Helper()
	e, ok, err := l.store.Record(t.Context(), seq)
	if err != nil || !ok {
		t.Fatal("gone", seq, err)
	}
	return e
}

func jsonOf(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

// check is that the account kept record by record is the one counted afresh, and
// that the file holds what the log does.
func check(t *testing.T, l *Log) {
	t.Helper()
	got := l.Usage()
	stored, err := l.store.Events(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(jsonOf(stored), jsonOf(l.All())) {
		t.Fatal("the file and the log differ")
	}
	fresh := &Log{store: l.store, account: newAccount()}
	for _, e := range stored {
		if err = fresh.add(e); err != nil {
			t.Fatal(err)
		}
	}
	if want := fresh.Usage(); !reflect.DeepEqual(got, want) {
		t.Fatalf("counted %v, holds %v", got, want)
	}
}

func rows(t *testing.T, l *Log) map[uint64]*api.Event {
	t.Helper()
	r, err := l.store.DB().Query(`SELECT data FROM transcript_rows ORDER BY seq,updated`)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	out := map[uint64]*api.Event{}
	for r.Next() {
		var b []byte
		var e api.Event
		if err = r.Scan(&b); err != nil {
			t.Fatal(err)
		}
		if err = json.Unmarshal(b, &e); err != nil {
			t.Fatal(err)
		}
		out[e.Seq] = &e
	}
	return out
}

func TestAPassIsBoundedAndResumes(t *testing.T) {
	dir := t.TempDir()
	l := open(t, dir)
	for range 6 {
		add(t, l, core.Event{Kind: "raw", Raw: []byte("payload")})
	}
	p := budgets(map[historypolicy.Category]historypolicy.CategoryPolicy{historypolicy.CategoryProviderStream: {Events: ptr(2)}})
	never := func(string, string) bool { return false }
	for i, want := range []struct {
		left int
		more bool
	}{{4, true}, {2, true}, {1, false}, {1, false}} {
		// The last record is protected.
		_, more, err := l.Retain(t.Context(), p, 6, never, 2, time.Now())
		if err != nil || more != want.more || len(l.All()) != want.left {
			t.Fatal("pass", i, len(l.All()), more, err)
		}
	}
	check(t, l)
	for range 3 {
		add(t, l, core.Event{Kind: "raw", Raw: []byte("payload")})
	}
	before := l.Usage()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	// A pass that did not commit leaves memory saying what the file says.
	if _, _, err := l.Retain(t.Context(), p, math.MaxUint64, never, 100, time.Now()); err == nil {
		t.Fatal("retained a closed store")
	}
	if !reflect.DeepEqual(l.Usage(), before) || len(l.entries) != 4 {
		t.Fatal("a failed pass forgot records")
	}
	l = open(t, dir)
	if !reflect.DeepEqual(l.Usage(), before) || len(l.All()) != 4 {
		t.Fatal("reopened", l.Usage())
	}
}

// The contents of old work go; that it was done, on what and how it ended stay,
// in the record and in the row, and also in a row made again from the record.
func TestWorkOutlivesItsContents(t *testing.T) {
	dir := t.TempDir()
	l := open(t, dir)
	big := strings.Repeat("line\n", 1000)
	add(t, l, core.Event{Kind: "input", Text: "do it"})
	write := add(t, l, core.Event{Kind: "tool_call", Text: "Write", RequestID: "w", Payload: jsonOf(map[string]any{"file_path": "/a.txt", "content": big})})
	result := add(t, l, core.Event{Kind: "tool_result", Text: big, RequestID: "w", Payload: jsonOf(map[string]any{"tool_use_id": "w", "is_error": true, "content": big})})
	small := add(t, l, core.Event{Kind: "tool_call", Text: "Bash", RequestID: "b", Payload: jsonOf(map[string]any{"command": "ls"})})
	change := add(t, l, core.Event{Kind: "tool_call", RequestID: "c", Payload: jsonOf(map[string]any{"item": map[string]any{"type": "fileChange", "id": "c", "changes": []any{map[string]any{"path": "b.go", "kind": map[string]any{"type": "update"}, "diff": "@@ -1 +1 @@\n-a\n+" + big}}}})})
	add(t, l, core.Event{Kind: "assistant", Text: big})
	before := rows(t, l)
	p := budgets(map[historypolicy.Category]historypolicy.CategoryPolicy{
		historypolicy.CategoryWorkDetail: {Events: ptr(1)}, historypolicy.CategoryWorkDiff: {Events: ptr(1)},
	})
	add(t, l, core.Event{Kind: "tool_call", RequestID: "d", Payload: change.Payload})
	removed := retain(t, l, p)
	if len(removed) != 2 || removed[0].Category != historypolicy.CategoryWorkDetail || removed[0].Records != 2 || removed[0].Through != result.Seq || removed[1].Category != historypolicy.CategoryWorkDiff {
		t.Fatalf("%+v", removed)
	}
	check(t, l)
	if got := kindsOf(l); got != "input tool_call tool_result tool_call tool_call assistant tool_call" {
		t.Fatal("records went", got)
	}
	at := func(seq uint64) core.Event {
		return record(t, l, seq)
	}
	if e := at(result.Seq); e.Text != "" || string(e.Payload) != `{"is_error":true,"tool_use_id":"w"}` || len(e.Missing) != 2 || e.Missing[1] != (core.Missing{Category: "work_detail", Field: "text", State: "expired", Bytes: int64(len(big)), AtMS: 9}) {
		t.Fatalf("%s %+v", e.Payload, e.Missing)
	}
	if e := at(write.Seq); string(e.Payload) != `{"file_path":"/a.txt"}` {
		t.Fatal(string(e.Payload))
	}
	if e := at(small.Seq); len(e.Missing) != 0 || !bytes.Equal(e.Payload, small.Payload) {
		t.Fatal("a record that is its own summary was touched", e)
	}
	if e := at(6); e.Text != big {
		t.Fatal("the conversation was touched")
	}
	if len(retain(t, l, p)) != 0 {
		t.Fatal("the same contents went twice")
	}
	same := func(why string) {
		t.Helper()
		after := rows(t, l)
		for seq, row := range before {
			if !bytes.Equal(jsonOf(after[seq]), jsonOf(row)) {
				t.Fatalf("%s: row %d\n%s\n%s", why, seq, jsonOf(row), jsonOf(after[seq]))
			}
		}
	}
	same("retained")
	if s := before[write.Seq].ToolSummary; s.State != "failed" || len(s.Files) != 1 || s.Files[0].Lines != 1000 {
		t.Fatal("fixture", s)
	}
	if _, err := l.store.DB().Exec(`DELETE FROM transcript_format`); err != nil {
		t.Fatal(err)
	}
	l.Close()
	l = open(t, dir)
	add(t, l, core.Event{Kind: "input", Text: "next"})
	same("rebuilt")
}

// Each category gives up its own. Everything else, the conversation first of
// all, is exactly what it was.
func TestABudgetTakesOnlyItsOwn(t *testing.T) {
	big := strings.Repeat("x", 4000)
	fill := func(t *testing.T) *Log {
		l := open(t, t.TempDir())
		for i := range 8 {
			id := string(rune('a' + i))
			add(t, l, core.Event{Kind: "input", Text: "question"})
			add(t, l, core.Event{Kind: "raw", Raw: []byte(`{"type":"assistant"}`)})
			add(t, l, core.Event{Kind: "raw", Raw: []byte(`{"type":"control_response"}`)})
			add(t, l, core.Event{Kind: "tool_call", Text: "Write", RequestID: id, Payload: jsonOf(map[string]any{"file_path": id, "content": big})})
			add(t, l, core.Event{Kind: "tool_result", Text: "ok", RequestID: id})
			add(t, l, core.Event{Kind: "tool_call", RequestID: "f" + id, Payload: jsonOf(map[string]any{"item": map[string]any{"type": "fileChange", "x": big}})})
			add(t, l, core.Event{Kind: "usage", Text: "context/message", Payload: jsonOf(map[string]int{"input_tokens": i})})
			add(t, l, core.Event{Kind: "diagnostic", Text: "note"})
			add(t, l, core.Event{Kind: "intent", RequestID: id})
			add(t, l, core.Event{Kind: "turn_end", Text: "completed"})
			add(t, l, core.Event{Kind: "assistant", Text: "answer"})
		}
		return l
	}
	for _, c := range []historypolicy.Category{"provider_stream", "provider_reply", "work_detail", "work_diff", "turn_metrics", "diagnostic", "work_summary"} {
		t.Run(string(c), func(t *testing.T) {
			l := fill(t)
			before, all := l.Usage(), l.All()
			most := 5
			if c == "turn_metrics" {
				most = 12
			}
			removed := retain(t, l, budgets(map[historypolicy.Category]historypolicy.CategoryPolicy{c: {Events: ptr(most)}}))
			if len(removed) != 1 || removed[0].Category != c {
				t.Fatalf("%+v", removed)
			}
			check(t, l)
			after := l.Usage()
			if after[c].Events > most || after[c].Events == 0 {
				t.Fatal("left", after[c])
			}
			for other, u := range before {
				// Contents become a summary; a summary goes with its contents.
				if other != c && after[other] != u && !(strings.HasPrefix(string(other), "work_") && strings.HasPrefix(string(c), "work_")) {
					t.Errorf("%s was %v and is %v", other, u, after[other])
				}
			}
			for _, e := range all {
				if e.Kind != "input" && e.Kind != "assistant" && e.Kind != "turn_end" && e.Kind != "intent" {
					continue
				}
				if record(t, l, e.Seq).Text != e.Text {
					t.Fatal("took", e.Kind, e.Seq)
				}
			}
		})
	}
	t.Run("disabled", func(t *testing.T) {
		l := fill(t)
		p := budgets(map[historypolicy.Category]historypolicy.CategoryPolicy{"diagnostic": {Events: ptr(1)}})
		p.Disabled = true
		n := len(l.All())
		add(t, l, core.Event{Kind: "models", Text: "catalog"})
		add(t, l, core.Event{Kind: "models", Text: "catalog"})
		if retain(t, l, p); len(l.All()) != n+2 {
			t.Fatal("removed with removal turned off")
		}
	})
}

// A value read 4,500 times is one value, whatever about it differs each time,
// and a limit one report does not mention is still a limit.
func TestAPresentValueIsKeptOnce(t *testing.T) {
	l := open(t, t.TempDir())
	add(t, l, core.Event{Kind: "input", Text: "hi"})
	var batch []core.Event
	for i := range 4500 {
		batch = append(batch,
			core.Event{RunID: "run", Kind: "models", Text: "catalog", Payload: jsonOf([]string{"a", "b"})},
			core.Event{RunID: "run", Kind: "usage", Text: "get_usage", Payload: jsonOf(map[string]any{"_cxz_observed_ms": i, "rate_limits": map[string]any{"five_hour": 1, "seven_day": 2}})},
			core.Event{RunID: "run", Kind: "usage_status", Text: "observed"})
	}
	for _, window := range []string{"five_hour", "seven_day"} {
		batch = append(batch, core.Event{RunID: "run", Kind: "usage", Text: "rate_limit_event", Payload: jsonOf(map[string]any{"rate_limit_info": map[string]any{"rateLimitType": window}})})
	}
	batch = append(batch,
		core.Event{RunID: "run", Kind: "usage", Text: "get_usage", Payload: jsonOf(map[string]any{"rate_limits": map[string]any{"five_hour": 3, "seven_day": nil}})},
		core.Event{RunID: "run", Kind: "usage", Text: "context/message", Payload: jsonOf(1)},
		core.Event{RunID: "run", Kind: "usage", Text: "context/message", Payload: jsonOf(2)},
		core.Event{RunID: "other", Kind: "models", Text: "catalog"})
	if _, err := l.AppendBatch(batch); err != nil {
		t.Fatal(err)
	}
	if removed := retain(t, l, historypolicy.RecordPolicy{}); len(removed) != 0 {
		t.Fatal("a value replaced by its successor was reported lost", removed)
	}
	if got := kindsOf(l); got != "input models usage usage_status usage usage usage usage usage models" {
		t.Fatal(got)
	}
	check(t, l)
	// Asked for its past, it keeps it.
	for range 3 {
		add(t, l, core.Event{Kind: "usage_status", Text: "observed"})
	}
	n := len(l.All())
	keep := budgets(map[historypolicy.Category]historypolicy.CategoryPolicy{"availability": {Keep: historypolicy.KeepHistory}})
	if retain(t, l, keep); len(l.All()) != n {
		t.Fatal("removed a past that was asked for")
	}
	// And only so many of them: the run before is the older value.
	if retain(t, l, budgets(map[historypolicy.Category]historypolicy.CategoryPolicy{"model_catalog": {Keys: ptr(1)}})); strings.Count(kindsOf(l), "models") != 1 || l.All()[len(l.All())-1].Kind != "usage_status" {
		t.Fatal(kindsOf(l))
	}
	check(t, l)
}

// What two records both hold is held once, and an open request holds all of it.
func TestWhatARecordRepeatsIsNotKeptTwice(t *testing.T) {
	l := open(t, t.TempDir())
	item := map[string]any{"id": "t", "type": "commandExecution", "command": "make all"}
	call := add(t, l, core.Event{Kind: "tool_call", Text: "make all", RequestID: "t", Payload: jsonOf(map[string]any{"item": item})})
	ask := func(id string) core.Event {
		return add(t, l, core.Event{Kind: "approval", Text: "exec", RequestID: id, Payload: jsonOf(map[string]any{"method": "exec", "params": map[string]any{"itemId": "t", "command": "make all", "commandActions": []any{1}, "availableDecisions": []string{"yes", "no"}}})})
	}
	first := ask("1")
	add(t, l, core.Event{Kind: "tool_output", Text: "one\n", RequestID: "t"})
	add(t, l, core.Event{Kind: "tool_output", Text: "two\n", RequestID: "t"})
	retain(t, l, historypolicy.RecordPolicy{})
	if !bytes.Equal(record(t, l, first.Seq).Payload, first.Payload) || strings.Count(kindsOf(l), "tool_output") != 2 {
		t.Fatal("touched what is still in use")
	}
	add(t, l, core.Event{Kind: "approval_resolved", Text: "allowed", RequestID: "1"})
	second := ask("2")
	add(t, l, core.Event{Kind: "approval_resolved", Text: "allowed", RequestID: "2"})
	result := add(t, l, core.Event{Kind: "tool_result", Text: "one\ntwo\n", RequestID: "t", Payload: jsonOf(map[string]any{"item": item})})
	add(t, l, core.Event{Kind: "tool_output", Text: "kept", RequestID: "u"})
	add(t, l, core.Event{Kind: "tool_result", Text: "something else", RequestID: "u"})
	if removed := retain(t, l, historypolicy.RecordPolicy{}); len(removed) != 0 {
		t.Fatal(removed)
	}
	for seq, want := range map[uint64]string{
		call.Seq:   string(call.Payload),
		first.Seq:  `{"method":"exec","params":{"itemId":"t"}}`,
		second.Seq: `{"method":"exec","params":{"availableDecisions":["yes","no"],"itemId":"t"}}`,
		result.Seq: `{"item":{"id":"t","type":"commandExecution"}}`,
	} {
		if e := record(t, l, seq); string(e.Payload) != want || len(e.Missing) != 0 {
			t.Errorf("%d: %s, want %s", seq, e.Payload, want)
		}
	}
	if strings.Count(kindsOf(l), "tool_output") != 1 {
		t.Fatal("an output its result does not hold was removed", kindsOf(l))
	}
	check(t, l)
}

// An unanswered approval is what a session waits for, however old and large.
func TestAnOpenRequestIsNotShed(t *testing.T) {
	l := open(t, t.TempDir())
	big := jsonOf(map[string]any{"input": strings.Repeat("x", 5000)})
	add(t, l, core.Event{Kind: "approval", Text: "Write", RequestID: "open", Payload: big})
	add(t, l, core.Event{Kind: "approval", Text: "Write", RequestID: "done", Payload: big})
	add(t, l, core.Event{Kind: "approval", Text: "AskUserQuestion", RequestID: "q", Payload: big})
	p := budgets(map[historypolicy.Category]historypolicy.CategoryPolicy{"work_detail": {Events: ptr(1)}})
	if _, _, err := l.Retain(t.Context(), p, math.MaxUint64, func(_, id string) bool { return id == "open" }, 100, time.Now()); err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{0, 1, 0} {
		if got := len(l.All()[i].Missing); got != want {
			t.Error(i, got)
		}
	}
}

// Which number comes next is read from the newest record, so that one stays
// however little it is worth: another record must never get its number.
func TestTheNewestRecordIsNeverRemoved(t *testing.T) {
	dir := t.TempDir()
	l := open(t, dir)
	for range 3 {
		add(t, l, core.Event{Kind: "diagnostic", Text: "x"})
	}
	p := budgets(map[historypolicy.Category]historypolicy.CategoryPolicy{"diagnostic": {Events: ptr(1)}})
	retain(t, l, p)
	if n := len(l.All()); n != 1 || l.All()[0].Seq != 3 {
		t.Fatal(l.All())
	}
	l.Close()
	if e := add(t, open(t, dir), core.Event{Kind: "input"}); e.Seq != 4 {
		t.Fatal("reused", e.Seq)
	}
}
