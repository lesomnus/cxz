package supervisor

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/sessionstore"
)

func shedFixture(t *testing.T) (*Supervisor, *sessionstore.Log, string) {
	t.Helper()
	root := t.TempDir()
	log, err := sessionstore.OpenLog(context.Background(), filepath.Dir(filepath.Join(root, "events.jsonl")), "session")
	if err != nil {
		t.Fatal(err)
	}
	s := &Supervisor{
		session: core.Session{ID: "session", Kind: "codex"}, log: log,
		snap: core.Snapshot{RunID: "run", State: "idle"}, receipts: map[string]record{},
	}
	return s, log, root
}

// A turn of conversation with a fat vendor stream beside it, which is the shape
// a real journal has: a few hundred bytes of what was said and a megabyte of
// how it was transported.
func shedTurns(s *Supervisor, turns int, rawPerTurn int) {
	for i := 0; i < turns; i++ {
		s.event("input", "prompt", "", nil, nil)
		s.event("state", "working", "", nil, nil)
		s.event("raw", "", "", nil, []byte(`{"stream":"`+strings.Repeat("x", rawPerTurn)+`"}`))
		s.event("assistant", "the answer", "", nil, nil)
		s.event("turn_end", "completed", "", nil, nil)
		s.event("state", "idle", "", nil, nil)
	}
}

func conversationText(events []core.Event) []string {
	var out []string
	for _, e := range events {
		if e.Kind == "input" || e.Kind == "assistant" {
			out = append(out, e.Text)
		}
	}
	return out
}

// The point of the whole thing: a journal that is mostly vendor stream loses the
// vendor stream, not the conversation. Before this, the disk budget was spent on
// telemetry and the trim that followed removed turns to get under it.
func TestTelemetryIsShedBeforeConversationIsTrimmed(t *testing.T) {
	s, log, root := shedFixture(t)
	shedTurns(s, 12, 200<<10)
	before := len(conversationText(log.All()))
	if before != 24 {
		t.Fatal("fixture", before)
	}
	// A budget the vendor stream is far over and the conversation is nowhere
	// near: 2.4 MiB of stream, a few hundred bytes of what was said.
	if err := historypolicy.Save(root, historypolicy.Policy{MaxMiB: 10, RawMiB: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.retainHistory(root); err != nil {
		t.Fatal(err)
	}
	events := log.All()
	if got := len(conversationText(events)); got != before {
		t.Fatalf("conversation was taken: %d of %d", got, before)
	}
	if events[0].Kind == core.HistoryCheckpointKind {
		t.Fatal("the journal was trimmed instead of shed")
	}
	// Under its budget now, and what is left is the most recent stream.
	raw := log.RawBytes()
	if raw > 1<<20 {
		t.Fatal("still over the telemetry budget", raw)
	}
	if raw == 0 {
		t.Fatal("every vendor payload was shed, including the recent ones")
	}
	// The stub stays where the payload was, so a reader can tell that a turn
	// produced a stream from a turn that did not.
	stubs, kept := 0, 0
	for _, e := range events {
		if e.Kind != "raw" {
			continue
		}
		if len(e.Raw) == 0 {
			stubs++
		} else {
			kept++
		}
	}
	if stubs == 0 || kept == 0 {
		t.Fatal("expected shed stubs and kept payloads", stubs, kept)
	}
	// And it says so in the journal rather than leaving a reader to wonder.
	marker := core.Event{}
	for _, e := range events {
		if e.Kind == core.HistoryShedKind {
			marker = e
		}
	}
	if marker.Seq == 0 || core.HistoryFloor(marker.Kind, marker.Payload) != 0 {
		t.Fatal("no shed marker, or one that reads as a floor", marker)
	}
	var boundary core.HistoryBoundary
	if err := json.Unmarshal(marker.Payload, &boundary); err != nil || boundary.Through == 0 {
		t.Fatal("the marker does not say how far it went", err, boundary)
	}
}

// The most recent turn keeps its stream: that is the one a person opens the raw
// view on, and the one background work is reconstructed from.
func TestTheLastTurnKeepsItsStream(t *testing.T) {
	s, log, root := shedFixture(t)
	shedTurns(s, 2, 400<<10)
	if err := historypolicy.Save(root, historypolicy.Policy{RawMiB: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.retainHistory(root); err != nil {
		t.Fatal(err)
	}
	events := log.All()
	last := core.Event{}
	for _, e := range events {
		if e.Kind == "raw" {
			last = e
		}
	}
	if len(last.Raw) == 0 {
		t.Fatal("the latest vendor payload was shed")
	}
}

// Turning retention off turns both budgets off: one switch, not two.
func TestDisabledRetentionShedsNothing(t *testing.T) {
	s, log, root := shedFixture(t)
	shedTurns(s, 12, 200<<10)
	before := log.RawBytes()
	if err := historypolicy.Save(root, historypolicy.Policy{Disabled: true, RawMiB: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.retainHistory(root); err != nil {
		t.Fatal(err)
	}
	if log.RawBytes() != before {
		t.Fatal("a disabled policy shed anyway")
	}
}

// keptStreams is, per input in order, whether the stream recorded after it is
// still there.
func keptStreams(events []core.Event) []bool {
	var out []bool
	for _, e := range events {
		switch e.Kind {
		case "input":
			out = append(out, false)
		case "raw":
			out[len(out)-1] = len(e.Raw) > 0
		}
	}
	return out
}

// A long turn does not hold the stream's budget open: what is over it goes while
// the turn runs, except from that turn and the one before it. The conversation
// waits for the boundary its own trim needs, however far over it is.
func TestALongTurnShedsOlderStreams(t *testing.T) {
	s, log, root := shedFixture(t)
	shedTurns(s, 4, 600<<10)
	s.event("input", "the next question", "", nil, nil)
	s.event("state", "working", "", nil, nil)
	s.event("raw", "", "", nil, []byte(`"`+strings.Repeat("x", 600<<10)+`"`))
	// A message steered into the running turn does not begin another one.
	s.event("input", "and one more thing", "", nil, nil)
	s.event("raw", "", "", nil, []byte(`"`+strings.Repeat("x", 600<<10)+`"`))
	if err := historypolicy.Save(root, historypolicy.Policy{MaxMiB: 1, RawMiB: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.retainHistory(root); err != nil {
		t.Fatal(err)
	}
	if got, want := keptStreams(log.All()), []bool{false, false, false, true, true, true}; !slices.Equal(got, want) {
		t.Fatalf("streams kept %v, want %v", got, want)
	}
	if size, err := log.Size(); err != nil || size <= 1<<20 {
		t.Fatal("fixture: the conversation is meant to be over its budget", size, err)
	}
	if log.All()[0].Kind == core.HistoryCheckpointKind {
		t.Fatal("turns were removed while one was in flight")
	}
}

// The last completed turn is protected from its beginning, not from the last
// message steered into it.
func TestASteeredTurnKeepsItsWholeStream(t *testing.T) {
	s, log, root := shedFixture(t)
	shedTurns(s, 1, 600<<10)
	s.event("input", "question", "", nil, nil)
	s.event("state", "working", "", nil, nil)
	s.event("raw", "", "", nil, []byte(`"`+strings.Repeat("x", 600<<10)+`"`))
	s.event("input", "steered", "", nil, nil)
	s.event("raw", "", "", nil, []byte(`"`+strings.Repeat("x", 600<<10)+`"`))
	s.event("turn_end", "completed", "", nil, nil)
	s.event("state", "idle", "", nil, nil)
	if err := historypolicy.Save(root, historypolicy.Policy{RawMiB: 1}); err != nil {
		t.Fatal(err)
	}
	if err := s.retainHistory(root); err != nil {
		t.Fatal(err)
	}
	if got, want := keptStreams(log.All()), []bool{false, true, true}; !slices.Equal(got, want) {
		t.Fatalf("streams kept %v, want %v", got, want)
	}
}

// The mutex is held for a bounded number of rewrites at a time. Until the shed
// is finished, turns are not removed for bytes it is about to free.
func TestALargeShedIsSpreadOverPasses(t *testing.T) {
	s, log, root := shedFixture(t)
	s.event("input", "prompt", "", nil, nil)
	s.event("state", "working", "", nil, nil)
	const rows = shedRows*2 + 500
	stream := make([]core.Event, rows)
	for i := range stream {
		stream[i] = core.Event{SessionID: "session", RunID: "run", Kind: "raw", Raw: []byte(strings.Repeat("x", 1<<10))}
	}
	if _, err := log.AppendBatch(stream); err != nil {
		t.Fatal(err)
	}
	s.event("turn_end", "completed", "", nil, nil)
	s.event("state", "idle", "", nil, nil)
	shedTurns(s, 1, 900<<10)
	if err := historypolicy.Save(root, historypolicy.Policy{MaxMiB: 2, RawMiB: 1}); err != nil {
		t.Fatal(err)
	}
	count := func() (empty, markers int) {
		for _, e := range log.All() {
			switch {
			case e.Kind == core.HistoryCheckpointKind:
				t.Fatal("turns were removed before the stream was shed")
			case e.Kind == core.HistoryShedKind:
				markers++
			case e.Kind == "raw" && len(e.Raw) == 0:
				empty++
			}
		}
		return
	}
	for _, want := range []int{shedRows, shedRows * 2, rows} {
		if err := s.retainHistory(root); err != nil {
			t.Fatal(err)
		}
		empty, markers := count()
		if empty != want || markers != 1 || (s.shedThrough != 0) != (want != rows) {
			t.Fatal("pass", empty, want, markers, s.shedThrough)
		}
	}
}
