package server

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/convindex"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/payday/config"
)

// What a session removed is not found in the index either, nor put back when the
// index is made again. What it kept still is.
func TestTheIndexForgetsWhatASessionRemoved(t *testing.T) {
	s := searchFixture(t)
	ctx := t.Context()
	m := core.Session{ID: strings.Repeat("a", 24), Title: "work", Kind: "claude"}
	dir := core.Dir(s.root, m.ID)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	log, err := sessionstore.OpenLog(ctx, dir, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	say := func(kind, id, text string) {
		t.Helper()
		if _, err := log.Append(core.Event{SessionID: m.ID, RunID: "run", RequestID: id, Kind: kind, Text: text, TimeMS: 1}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"one", "two"} {
		say("input", "", "question "+id)
		say("tool_call", id, "Bash")
		say("tool_output", id, "piece "+id)
		say("tool_result", id, "piece "+id+strings.Repeat(" x", 1000))
	}
	texts := func() string {
		t.Helper()
		if _, _, err := s.ingestStored(ctx, m, mustCursor(t, s.conversations, m.ID)); err != nil {
			t.Fatal(err)
		}
		db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(s.root, "conversations.db")}).Open(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.Query("SELECT text FROM messages ORDER BY seq")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var text string
			if err = rows.Scan(&text); err != nil {
				t.Fatal(err)
			}
			out = append(out, text)
		}
		return strings.Join(out, "\n")
	}
	if got := texts(); !strings.Contains(got, "piece one") || !strings.Contains(got, "piece two") {
		t.Fatal(got)
	}
	n := 1
	policy := historypolicy.RecordPolicy{Categories: map[historypolicy.Category]historypolicy.CategoryPolicy{historypolicy.CategoryWorkDetail: {Events: &n}}}
	removed, _, err := log.Retain(ctx, policy, math.MaxUint64, func(string, string) bool { return false }, 100, time.Now())
	if err != nil || len(removed) != 1 {
		t.Fatal(removed, err)
	}
	b, _ := json.Marshal(core.HistoryBoundary{Through: removed[0].Through, Category: "work_detail"})
	if _, err = log.Append(core.Event{SessionID: m.ID, Kind: core.HistoryShedKind, Payload: b, TimeMS: 1}); err != nil {
		t.Fatal(err)
	}
	if got := texts(); strings.Contains(got, "piece one") || !strings.Contains(got, "question one") || !strings.Contains(got, "Bash") {
		t.Fatal(got)
	}
	if err = log.Compact(core.Event{SessionID: m.ID, Seq: 4, Kind: core.HistoryCheckpointKind, Payload: json.RawMessage(`{"version":1}`)}); err != nil {
		t.Fatal(err)
	}
	want := texts()
	if strings.Contains(want, "question one") || !strings.Contains(want, "question two") {
		t.Fatal(want)
	}
	if err = s.conversations.Forget(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if got := texts(); got != want {
		t.Fatal("made again it says", got)
	}
}

func mustCursor(t *testing.T, i *convindex.Index, id string) uint64 {
	t.Helper()
	seq, err := i.Cursor(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return seq
}
