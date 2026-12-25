package supervisor

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/sessionstore"
)

// large is a session cxz at fb4baef0 recorded, before the categories had limits:
// forty turns with 40 MiB of tool output, 6 MiB of diagnostics, 4 MiB of the
// provider's lines, one catalog forty times and every output twice.
func large(t *testing.T) (root string) {
	t.Helper()
	root = t.TempDir()
	f, err := os.Open("testdata/schema2/large.db.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(sessionstore.Path(root), b, 0600); err != nil {
		t.Fatal(err)
	}
	return root
}

func supervise(t *testing.T, root string) *Supervisor {
	t.Helper()
	old := resume{Snapshot: Replay(nil)}
	l, err := sessionstore.OpenLog(t.Context(), root, "session", old.add)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s := &Supervisor{session: core.Session{ID: "session", Kind: "codex"}, log: l, snap: core.Snapshot{RunID: "run", State: "idle"}, receipts: map[string]record{}}
	for _, e := range old.events {
		if e.Kind == historypolicy.AppliedKind {
			s.recording.restore(e)
		}
	}
	return s
}

func stored(t *testing.T, s *Supervisor) []core.Event {
	t.Helper()
	events, err := s.log.Store().Events(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func save(t *testing.T, root string, p historypolicy.Policy) {
	t.Helper()
	if err := historypolicy.Save(root, p); err != nil {
		t.Fatal(err)
	}
}

// An update removes nothing a session holds, however long the session goes on
// being checked, until a person has the limits apply to it.
func TestAnUpgradedSessionKeepsWhatItHeld(t *testing.T) {
	root := large(t)
	r, err := sessionstore.Open(t.Context(), sessionstore.Path(root), "session", false)
	if err != nil {
		t.Fatal(err)
	}
	before, err := r.Events(t.Context())
	r.Close()
	if err != nil || len(before) != 40*13 {
		t.Fatal(len(before), err)
	}
	policies := []historypolicy.Policy{
		{},
		// Neither a limit written into the file nor an older client's save is a
		// person's word about what is there.
		{MaxMiB: 100, RawMiB: 20, Categories: map[historypolicy.Category]historypolicy.CategoryPolicy{historypolicy.CategoryWorkDetail: {MiB: new(1)}}},
	}
	for start := range 2 {
		s := supervise(t, root)
		for _, p := range policies {
			save(t, root, p)
			for range 3 {
				s.maintainHistory(root)
			}
		}
		var got []core.Event
		for _, e := range stored(t, s) {
			if e.Kind != historypolicy.AppliedKind {
				got = append(got, e)
			}
		}
		a, _ := json.Marshal(got)
		b, _ := json.Marshal(before)
		if !bytes.Equal(a, b) {
			t.Fatal("start", start, "changed what was recorded", len(got), len(before))
		}
		if s.retaining || !s.log.Overall() {
			t.Fatal("start", start, s.retaining, s.log.Overall())
		}
		s.log.Close()
	}

	// A person saves limits, having been told what that does to this session.
	save(t, root, historypolicy.Policy{ApplyToExisting: true})
	s := supervise(t, root)
	spoken := conversationText(before)
	for range 3 {
		s.maintainHistory(root)
	}
	usage := s.log.Usage()
	if n := usage[historypolicy.CategoryWorkDetail].Bytes; n > 32*historypolicy.MiB || n < 20*historypolicy.MiB {
		t.Fatal("work", n)
	}
	if n := usage[historypolicy.CategoryDiagnostic].Bytes; n > 4*historypolicy.MiB {
		t.Fatal("diagnostics", n)
	}
	after := stored(t, s)
	if !slices.Equal(conversationText(after), spoken) || len(ofKindIn(after, "tool_result")) != 40 || len(ofKindIn(after, "models")) != 1 {
		t.Fatal("more than contents over a limit went")
	}
	var applied historypolicy.Applied
	policy := ofKindIn(after, historypolicy.AppliedKind)
	if err := json.Unmarshal(policy[len(policy)-1].Payload, &applied); err != nil || applied.Overall {
		t.Fatal("the conversation does not say its limits apply", err)
	}
	if err := json.Unmarshal(policy[0].Payload, &applied); err != nil || !applied.Overall {
		t.Fatal("the conversation does not say that they did not", err)
	}
	s.log.Close()
	// It is as any other session from then on.
	save(t, root, historypolicy.Policy{})
	if s = supervise(t, root); s.log.Overall() {
		t.Fatal("forgot")
	}
}

func ofKindIn(events []core.Event, kind string) (out []core.Event) {
	for _, e := range events {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// Over the limits it was recorded under, such a session is left with exactly what
// the cxz that recorded it would have left: large.kept is what that one did.
func TestAnUpgradedSessionIsKeptByTheRuleItHad(t *testing.T) {
	root := large(t)
	want, err := os.ReadFile("testdata/schema2/large.kept")
	if err != nil {
		t.Fatal(err)
	}
	save(t, root, historypolicy.Policy{MaxMiB: 20, RawMiB: 1})
	s := supervise(t, root)
	for range 3 {
		if err := s.retainHistory(root); err != nil {
			t.Fatal(err)
		}
	}
	var out strings.Builder
	for _, e := range stored(t, s) {
		if e.Kind == core.HistoryCheckpointKind {
			fmt.Fprintf(&out, "%d %s %s\n", e.Seq, e.Kind, e.Payload)
			continue
		}
		fmt.Fprintf(&out, "%d %s %d %d %d\n", e.Seq, e.Kind, len(e.Text), len(e.Payload), len(e.Raw))
	}
	if got := out.String(); got != string(want) {
		for i, line := range strings.Split(got, "\n") {
			if w := strings.Split(string(want), "\n"); i >= len(w) || w[i] != line {
				t.Fatalf("line %d: %.400s", i, line)
			}
		}
		t.Fatal("removed more")
	}
}

// Emptying is bounded per pass, said once, and finished before any turn is
// removed for bytes it is about to free.
func TestEmptyingIsSpreadOverPasses(t *testing.T) {
	root := large(t)
	s := supervise(t, root)
	s.event("input", "prompt", "", nil, nil)
	s.event("state", "working", "", nil, nil)
	const rows = retainRows*2 + 500
	stream := make([]core.Event, rows)
	for i := range stream {
		stream[i] = core.Event{SessionID: "session", RunID: "run", Kind: "raw", Raw: []byte(strings.Repeat("x", 1<<10))}
	}
	if _, err := s.log.AppendBatch(stream); err != nil {
		t.Fatal(err)
	}
	s.event("state", "idle", "", nil, nil)
	shedTurns(s, 1, 900<<10)
	save(t, root, historypolicy.Policy{MaxMiB: 45, RawMiB: 1})
	for pass, want := range []bool{true, true, false} {
		if err := s.retainHistory(root); err != nil {
			t.Fatal(err)
		}
		events := stored(t, s)
		if n := len(ofKindIn(events, core.HistoryShedKind)); s.retaining != want || n != 1 {
			t.Fatal("pass", pass, s.retaining, n)
		}
		if trimmed := events[0].Kind == core.HistoryCheckpointKind; trimmed == want {
			t.Fatal("pass", pass, "trimmed", trimmed)
		}
	}
	if n := s.log.RawBytes(); n > 1<<20 || n == 0 {
		t.Fatal(n)
	}
}

// A session converted from the journal is one from before as well, and one that
// this version began is not.
func TestOnlyOlderSessionsAreKeptByTheOldRule(t *testing.T) {
	if s := supervise(t, t.TempDir()); s.log.Overall() {
		t.Fatal("a new session")
	}
	root := t.TempDir()
	b, _ := json.Marshal([]core.Event{{SessionID: "session", Seq: 1, TimeMS: 1, Kind: "input", Text: "hello"}})
	if err := os.WriteFile(filepath.Join(root, "events.jsonl"), append(b, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if s := supervise(t, root); !s.log.Overall() || len(stored(t, s)) != 1 {
		t.Fatal("a journal")
	}
}
