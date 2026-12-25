package sessionstore

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
)

func heap() int64 {
	runtime.GC()
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

// A session does not hold what it recorded: opening a long conversation costs an
// outline of it, and one page of it at a time while it is read.
func TestOpeningALongConversationDoesNotLoadIt(t *testing.T) {
	const records, each = 1200, 32 << 10
	dir := t.TempDir()
	l := open(t, dir)
	for n := 0; n < records; n += 100 {
		batch := make([]core.Event, 100)
		for i := range batch {
			batch[i] = core.Event{Kind: "tool_result", Text: strings.Repeat("x", each), RunID: "run", RequestID: fmt.Sprint(n + i)}
		}
		if _, err := l.AppendBatch(batch); err != nil {
			t.Fatal(err)
		}
	}
	l.Close()
	before, peak, seen := heap(), int64(0), 0
	l, err := OpenLog(t.Context(), dir, "session", func(core.Event) {
		if seen++; seen%400 == 0 {
			peak = max(peak, heap()-before)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if held := heap() - before; held > records*each/20 || peak > records*each/2 {
		t.Fatalf("holds %d and held %d of %d", held, peak, records*each)
	}
	if seen != records || l.Usage()[historypolicy.CategoryWorkDetail].Bytes < records*each {
		t.Fatal(seen, l.Usage())
	}
}

// Removing turns leaves the same account as counting what is left.
func TestTheAccountFollowsARemovalOfTurns(t *testing.T) {
	l := open(t, t.TempDir())
	big := strings.Repeat("x", 2000)
	turn := func(id string) core.Event {
		add(t, l, core.Event{Kind: "input", Text: "go"})
		add(t, l, core.Event{Kind: "tool_call", RunID: "run", RequestID: id, Payload: jsonOf(map[string]any{"item": map[string]any{"command": big}})})
		add(t, l, core.Event{Kind: "approval", Text: "exec", RunID: "run", RequestID: "ask-" + id, Payload: jsonOf(map[string]any{"params": map[string]any{"itemId": id, "command": big}})})
		add(t, l, core.Event{Kind: "approval_resolved", RunID: "run", RequestID: "ask-" + id})
		add(t, l, core.Event{Kind: "models", Text: "catalog", RunID: "run", Payload: jsonOf(id)})
		add(t, l, core.Event{Kind: "tool_output", Text: "out", RunID: "run", RequestID: id})
		return add(t, l, core.Event{Kind: "state", Text: "idle", RunID: "run"})
	}
	cut := turn("a")
	turn("b")
	err := l.Compact(core.Event{SessionID: "session", Seq: cut.Seq, Kind: core.HistoryCheckpointKind, Payload: jsonOf(core.HistoryCheckpoint{Version: 1, Snapshot: core.Snapshot{State: "idle"}})})
	if err != nil {
		t.Fatal(err)
	}
	check(t, l)
	add(t, l, core.Event{Kind: "tool_result", Text: "out", RunID: "run", RequestID: "b"})
	add(t, l, core.Event{Kind: "input"})
	if _, _, err = l.Retain(t.Context(), budgets(map[historypolicy.Category]historypolicy.CategoryPolicy{"work_detail": {MiB: ptr(1)}}), math.MaxUint64, func(string, string) bool { return false }, 100, time.Now()); err != nil {
		t.Fatal(err)
	}
	check(t, l)
	if got := kindsOf(l); got != "history_checkpoint input tool_call approval approval_resolved models state tool_result input" {
		t.Fatal(got)
	}
	var kinds []string
	for e := range l.Outline() {
		kinds = append(kinds, e.Kind)
	}
	if strings.Join(kinds, " ") != kindsOf(l) {
		t.Fatal("the outline is of another conversation", kinds)
	}
}

// A fork reads the conversation through where it was taken, while it goes on.
func TestACopyEndsWhereItWasTaken(t *testing.T) {
	l := open(t, t.TempDir())
	last := add(t, l, core.Event{Kind: "input", Text: "a"})
	add(t, l, core.Event{Kind: "input", Text: "b"})
	events, err := l.Copy(t.Context(), last.Seq)
	if err != nil || len(events) != 1 || events[0].Text != "a" {
		t.Fatal(events, err)
	}
}
