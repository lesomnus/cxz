package sessionstore

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/transcripthistory"
	"github.com/lesomnus/payday/config"
	"google.golang.org/protobuf/proto"
)

// conversation records the shapes that make the reduction interesting:
// a tool call assembled from three records, an approval resolved after the fact,
// a turn that closes and folds its metrics onto an earlier response, kinds that
// produce no row at all, and a second run after the first ends.
func conversation(t *testing.T, dir string) []core.Event {
	t.Helper()
	l, err := OpenLog(t.Context(), dir, "s")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	write := func(e core.Event) {
		t.Helper()
		if _, err := l.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	run := "run-1"
	write(core.Event{SessionID: "s", RunID: run, Kind: "vendor", Text: "vendor-1"})
	write(core.Event{SessionID: "s", RunID: run, Kind: "input", Text: "build it"})
	write(core.Event{SessionID: "s", RunID: run, Kind: "assistant", Text: "on it", Response: &core.ResponseMetadata{Phase: "final_answer"}})
	write(core.Event{SessionID: "s", RunID: run, Kind: "tool_call", RequestID: "t1", Text: "Bash", Payload: json.RawMessage(`{"input":{"command":"go build ./..."}}`)})
	write(core.Event{SessionID: "s", RunID: run, Kind: "approval", RequestID: "a1", Text: "Bash", Payload: json.RawMessage(`{"tool_use_id":"t1"}`)})
	write(core.Event{SessionID: "s", RunID: run, Kind: "approval_resolved", RequestID: "a1", Text: "allowed"})
	write(core.Event{SessionID: "s", RunID: run, Kind: "tool_output", RequestID: "t1", Payload: json.RawMessage(`{"chunk":"compiling"}`)})
	write(core.Event{SessionID: "s", RunID: run, Kind: "tool_result", RequestID: "t1", Payload: json.RawMessage(`{"is_error":false}`)})
	write(core.Event{SessionID: "s", RunID: run, Kind: "usage", Payload: json.RawMessage(`{"input_tokens":10}`)})
	write(core.Event{SessionID: "s", RunID: run, Kind: "state", Text: "idle"})
	write(core.Event{SessionID: "s", RunID: run, Kind: "turn_end", Text: "completed", Payload: json.RawMessage(`{"duration_ms":1200,"usage":{"input_tokens":10,"output_tokens":5}}`)})
	run = "run-2"
	write(core.Event{SessionID: "s", RunID: run, Kind: "input", Text: "again"})
	write(core.Event{SessionID: "s", RunID: run, Kind: "assistant", Text: "sure"})
	return l.All()
}

// today reduces a complete event table independently of the live appender.
func today(t *testing.T, dir string, events []core.Event) *api.TranscriptReply {
	t.Helper()
	ctx := context.Background()
	path := filepath.Join(dir, "today.db")
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: (&url.URL{Scheme: "file", Path: path}).String() + "?_pragma=journal_mode(WAL)", MaxOpenConns: 1}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err = db.ExecContext(ctx, `CREATE TABLE events(session_id TEXT NOT NULL, seq INTEGER NOT NULL, data BLOB NOT NULL, PRIMARY KEY(session_id,seq))`); err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		b, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.ExecContext(ctx, `INSERT OR REPLACE INTO events VALUES(?,?,?)`, "s", e.Seq, b); err != nil {
			t.Fatal(err)
		}
	}
	if err = transcripthistory.Sync(ctx, db, "s", Decode); err != nil {
		t.Fatal(err)
	}
	page, err := transcripthistory.Page(ctx, db, &api.TranscriptRequest{SessionId: "s"}, Decode)
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func TestAStoreAndTheServerReduceToTheSameRows(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	events := conversation(t, dir)
	want := today(t, dir, events)

	s, err := Open(ctx, Path(dir), "s", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := transcripthistory.Page(ctx, s.DB(), &api.TranscriptRequest{SessionId: "s"}, Decode)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Events) == 0 {
		t.Fatal("the store answered no rows")
	}
	if len(got.Events) != len(want.Events) {
		t.Fatalf("the store has %d rows, the server %d", len(got.Events), len(want.Events))
	}
	for i := range want.Events {
		if !proto.Equal(got.Events[i], want.Events[i]) {
			t.Fatalf("row %d differs\n store: %v\nserver: %v", i, got.Events[i], want.Events[i])
		}
	}
	if len(got.Metadata) != len(want.Metadata) {
		t.Fatalf("the store carries %d metadata records, the server %d", len(got.Metadata), len(want.Metadata))
	}
	for i := range want.Metadata {
		if !proto.Equal(got.Metadata[i], want.Metadata[i]) {
			t.Fatalf("metadata %d differs", i)
		}
	}
	if got.SnapshotSeq != want.SnapshotSeq || got.HasOlder != want.HasOlder || got.HasNewer != want.HasNewer {
		t.Fatal("the page fences differ", got.SnapshotSeq, want.SnapshotSeq)
	}
}

func TestAppendingAfterRestartMatchesOneBatch(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	events := conversation(t, dir)
	later := []core.Event{
		{SessionID: "s", RunID: "run-2", Seq: events[len(events)-1].Seq + 1, TimeMS: 1_700_000_000_000, Kind: "tool_call", RequestID: "t2", Text: "Read", Payload: json.RawMessage(`{"input":{"file_path":"/tmp/x"}}`)},
		{SessionID: "s", RunID: "run-2", Seq: events[len(events)-1].Seq + 2, TimeMS: 1_700_000_000_001, Kind: "tool_result", RequestID: "t2", Payload: json.RawMessage(`{"is_error":true}`)},
	}
	s, err := Open(ctx, Path(dir), "s", true)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Append(ctx, later); err != nil {
		t.Fatal(err)
	}
	got, err := transcripthistory.Page(ctx, s.DB(), &api.TranscriptRequest{SessionId: "s"}, Decode)
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	want := today(t, dir, append(events, later...))
	if len(got.Events) != len(want.Events) {
		t.Fatalf("appended gives %d rows, a single batch gives %d", len(got.Events), len(want.Events))
	}
	for i := range want.Events {
		if !proto.Equal(got.Events[i], want.Events[i]) {
			t.Fatalf("row %d differs after appending\n appended: %v\n whole: %v", i, got.Events[i], want.Events[i])
		}
	}
}

// A store written by a newer cxz is not written by an older one. The number that
// decides it is `compat`, not the schema, so that adding to the shape does not
// lock out the build a rollback puts back.
func TestAStoreFromTheFutureRefusesAWriter(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, Path(dir), "s", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB().ExecContext(ctx, `INSERT OR REPLACE INTO meta VALUES('compat',?)`, Schema+1); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err = Open(ctx, Path(dir), "s", true); err == nil {
		t.Fatal("a store that demands a newer writer accepted this one")
	}
	// Reading is still allowed: a conversation recorded by a newer cxz is newer,
	// not invisible.
	r, err := Open(ctx, Path(dir), "s", false)
	if err != nil {
		t.Fatal("a newer store refused a reader:", err)
	}
	r.Close()
}

// A schema higher than this build's, with compat left where it was, is the
// additive case: the older build keeps writing.
func TestAnAdditiveSchemaStillAcceptsAnOlderWriter(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, Path(dir), "s", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.DB().ExecContext(ctx, `INSERT OR REPLACE INTO meta VALUES('schema',?)`, Schema+1); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(ctx, Path(dir), "s", true)
	if err != nil {
		t.Fatal("an additive change locked out this writer:", err)
	}
	defer s.Close()
	if err = s.Append(ctx, []core.Event{{SessionID: "s", Seq: 1, Kind: "input", Text: "hello"}}); err != nil {
		t.Fatal(err)
	}
}

// The store is stamped with what built it, so a reader can tell these rows from
// rows built by other rules.
func TestAStoreIsStamped(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s, err := Open(ctx, Path(dir), "s", true)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	schema, err := s.Schema(ctx)
	if err != nil {
		t.Fatal(err)
	}
	compat, err := s.Compat(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var format int
	if err = s.DB().QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key='rows_format'`).Scan(&format); err != nil {
		t.Fatal(err)
	}
	if schema != Schema || compat != Compat || format != transcripthistory.Format() {
		t.Fatal("stamp", schema, compat, format)
	}
	if _, err = os.Stat(Path(dir)); err != nil {
		t.Fatal(err)
	}
}

// Usage answers for the conversation, not for the file it lives in: a policy
// measured against the file trims and never gets under its budget. See cxz#286.
func TestUsageCountsTheConversationAndNotTheFile(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	l, err := OpenLog(ctx, dir, "s")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	body := strings.Repeat("x", 64*1024)
	for i := range 24 {
		if _, err = l.AppendBatch([]core.Event{
			{SessionID: "s", RunID: "run", Kind: "input", Text: "prompt"},
			{SessionID: "s", RunID: "run", Kind: "assistant", Text: body},
			{SessionID: "s", RunID: "run", Kind: "turn_end", Text: "completed"},
			{SessionID: "s", RunID: "run", Kind: "state", Text: "idle"},
		}); err != nil {
			t.Fatal(i, err)
		}
	}
	total := func() (n int64) {
		for _, u := range l.Usage() {
			n += u.Bytes
		}
		return n
	}
	full, events := total(), l.All()
	if full < 24*64*1024 || full > 25*64*1024 {
		t.Fatalf("size %d is not the conversation's", full)
	}
	// Trim to the last turn and the size has to follow it down. The file does
	// not: it stays at its high-water mark, which is the whole point.
	cut := events[len(events)-5]
	checkpoint := core.Event{SessionID: "s", RunID: "run", Seq: cut.Seq, Kind: core.HistoryCheckpointKind, Payload: json.RawMessage(`{"version":1}`)}
	if err = l.Compact(checkpoint); err != nil {
		t.Fatal(err)
	}
	trimmed := total()
	if trimmed >= full/2 {
		t.Fatalf("a trim of nearly everything moved the size %d -> %d", full, trimmed)
	}
	info, err := os.Stat(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() <= trimmed {
		t.Fatal("the file is expected to stay larger than the conversation in it", info.Size(), trimmed)
	}
}

// Usage is asked for every minute and state is cxz's own: a session left alone
// was last active when its last turn ended.
func TestLastActiveIsTheLastTurn(t *testing.T) {
	dir := t.TempDir()
	l, err := OpenLog(t.Context(), dir, "s")
	if err != nil {
		t.Fatal(err)
	}
	for i, kind := range []string{"vendor", "input", "assistant", "turn_end", "state", "usage", "usage", "raw"} {
		if _, err := l.Append(core.Event{SessionID: "s", RunID: "run", Kind: kind, Text: "idle", TimeMS: int64(i+1) * 1000, Payload: json.RawMessage(`{}`)}); err != nil {
			t.Fatal(err)
		}
	}
	events := l.All()
	l.Close()
	s, err := Open(t.Context(), Path(dir), "s", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	at, err := s.LastActive(t.Context())
	if err != nil || at != events[3].TimeMS {
		t.Fatal(at, "is not when the turn ended,", events[3].TimeMS, err)
	}
}
