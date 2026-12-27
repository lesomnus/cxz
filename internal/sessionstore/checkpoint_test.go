package sessionstore

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
)

func reads(t *testing.T, dir string, want []core.Event) {
	t.Helper()
	r, err := Open(t.Context(), Path(dir), "session", false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	got, err := r.Events(t.Context())
	if err != nil || !bytes.Equal(jsonOf(got), jsonOf(want)) {
		t.Fatalf("%v\n%s\n%s", err, jsonOf(got), jsonOf(want))
	}
}

func query[T any](t *testing.T, dir, q string) (v T) {
	t.Helper()
	r, err := Open(t.Context(), Path(dir), "session", false)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err = r.DB().QueryRow(q).Scan(&v); err != nil {
		t.Fatal(q, err)
	}
	return v
}

const stored = `SELECT CAST(data AS TEXT) FROM events ORDER BY seq LIMIT 1`

// Removing turns writes what changed of what a restart needs, not all of it.
func TestControlIsWrittenByKey(t *testing.T) {
	l := open(t, t.TempDir())
	trim := func(settings ...string) {
		t.Helper()
		e := add(t, l, core.Event{Kind: "state", Text: "idle"})
		add(t, l, core.Event{Kind: "input"})
		c := core.HistoryCheckpoint{Version: 1, Snapshot: core.Snapshot{State: "idle"}}
		for i, v := range settings {
			c.Resume = append(c.Resume, core.Event{Seq: uint64(i + 1), Kind: "setting", Text: string(rune('a' + i)), Payload: jsonOf(v)})
		}
		if err := l.Compact(core.Event{SessionID: "session", Seq: e.Seq, Kind: core.HistoryCheckpointKind, Payload: jsonOf(c)}); err != nil {
			t.Fatal(err)
		}
		check(t, l)
		var got core.HistoryCheckpoint
		if err := json.Unmarshal(record(t, l, e.Seq).Payload, &got); err != nil || !bytes.Equal(jsonOf(got), jsonOf(c)) {
			t.Fatalf("%+v", got)
		}
	}
	trim("1", "2", "3")
	if _, err := l.store.DB().Exec(`CREATE TABLE writes(key TEXT); CREATE TRIGGER w AFTER INSERT ON control BEGIN INSERT INTO writes VALUES(new.key); END`); err != nil {
		t.Fatal(err)
	}
	trim("1", "9")
	var keys string
	if err := l.store.DB().QueryRow(`SELECT group_concat(key) FROM writes`).Scan(&keys); err != nil || keys != "setting:b" {
		t.Fatal(keys, err)
	}
}

// A build that may not write a conversation says which one may.
func TestARefusalNamesTheVersionToUse(t *testing.T) {
	dir := t.TempDir()
	if err := Writable(t.Context(), dir, "session"); err != nil {
		t.Fatal(err)
	}
	defer func(v string) { Version = v }(Version)
	Version = "v9.8.0"
	l := open(t, dir)
	if _, err := l.store.DB().Exec(`UPDATE meta SET value='99' WHERE key='compat'`); err != nil {
		t.Fatal(err)
	}
	l.Close()
	Version = "v0.1.0"
	_, err := OpenLog(t.Context(), dir, "session")
	for _, err := range []error{err, Writable(t.Context(), dir, "session")} {
		if err == nil || !strings.Contains(err.Error(), "use cxz v9.8.0 or newer") || !strings.Contains(err.Error(), "v0.1.0") {
			t.Error(err)
		}
	}
	if v := query[string](t, dir, `SELECT value FROM meta WHERE key='writer'`); v != "v9.8.0" {
		t.Fatal("a refused build signed the file", v)
	}
}

// A recorder never silently stamps a database in an unsupported format.
func TestUnsupportedStoreIsLeftUntouched(t *testing.T) {
	dir := t.TempDir()
	l := open(t, dir)
	add(t, l, core.Event{Kind: "input", Text: "keep this"})
	if _, err := l.store.DB().Exec("UPDATE meta SET value='2' WHERE key IN ('schema','compat')"); err != nil {
		t.Fatal(err)
	}
	l.Close()
	before := query[string](t, dir, stored)
	if err := Writable(t.Context(), dir, "session"); err == nil {
		t.Fatal("preflight accepted an unsupported format")
	}
	if log, err := OpenLog(t.Context(), dir, "session"); err == nil {
		log.Close()
		t.Fatal("writer accepted an unsupported format")
	}
	if after := query[string](t, dir, stored); after != before {
		t.Fatal("a refused write changed the conversation")
	}
	if schema := query[int](t, dir, "SELECT value FROM meta WHERE key='schema'"); schema != 2 {
		t.Fatal("a refused write changed the format", schema)
	}
}

func TestCheckpointSurvivesRestartAndBulkFill(t *testing.T) {
	dir := t.TempDir()
	l := open(t, dir)
	setting := add(t, l, core.Event{Kind: "setting", Text: "model"})
	receipt := add(t, l, core.Event{Kind: "receipt", RequestID: "keep"})
	old := add(t, l, core.Event{Kind: "state", Text: "idle"})
	suffix := add(t, l, core.Event{Kind: "input", Text: "still here"})
	c := core.HistoryCheckpoint{Version: 1, Snapshot: core.Snapshot{LastSeq: old.Seq, State: "idle"}, Resume: []core.Event{receipt, setting}}
	checkpoint := core.Event{SessionID: "session", Seq: old.Seq, Kind: core.HistoryCheckpointKind, Payload: jsonOf(c)}
	if err := l.Compact(checkpoint); err != nil {
		t.Fatal(err)
	}
	l.Close()
	want := []core.Event{checkpoint, suffix}
	reads(t, dir, want)
	var events []core.Event
	reader, err := OpenLog(t.Context(), dir, "session", func(e core.Event) { events = append(events, e) })
	if err != nil {
		t.Fatal(err)
	}
	reader.Close()
	child := t.TempDir()
	w, err := Open(t.Context(), Path(child), "session", true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.BulkFill(t.Context(), events, 0); err != nil {
		t.Fatal(err)
	}
	w.Close()
	reads(t, child, want)
	if v := query[string](t, child, stored); strings.Contains(v, "resume") {
		t.Fatal("control records were copied into the checkpoint")
	}
}
