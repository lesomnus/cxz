package sessionstore

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
)

// schema2 is a conversation written by cxz at fb4baef0, the last commit before the
// format changed: twelve turns, trimmed to a checkpoint and the two after it. What
// that cxz read from it is beside it.
func schema2(t *testing.T) (dir string, want []core.Event) {
	t.Helper()
	dir = t.TempDir()
	b, err := os.ReadFile("testdata/schema2/conversation.db")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(Path(dir), b, 0600); err != nil {
		t.Fatal(err)
	}
	if b, err = os.ReadFile("testdata/schema2/events.json"); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	return dir, want
}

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

func TestAnOlderConversationIsUpgradedOnce(t *testing.T) {
	dir, want := schema2(t)
	before := query[string](t, dir, stored)
	// A reader does not need it upgraded and does not do it.
	reads(t, dir, want)
	if v := query[int](t, dir, `SELECT value FROM meta WHERE key='schema'`); v != 2 {
		t.Fatal("a reader upgraded it", v)
	}
	open(t, dir).Close()
	reads(t, dir, want)
	if v := query[string](t, dir, stored); strings.Contains(v, "resume") || !strings.Contains(v, `"version":2`) {
		t.Fatal(v)
	}
	if n := query[int](t, dir, `SELECT COUNT(*) FROM control`); n != 13 {
		t.Fatal(n)
	}
	if v := query[int](t, dir, `SELECT value FROM meta WHERE key='compat'`); v != Schema {
		t.Fatal(v)
	}
	// What was rewritten is there until the result has been opened and read.
	if v := query[string](t, dir, `SELECT CAST(data AS TEXT) FROM replaced`); v != before {
		t.Fatal(v)
	}
	l := open(t, dir)
	check(t, l)
	if e := add(t, l, core.Event{Kind: "input"}); e.Seq != want[len(want)-1].Seq+1 {
		t.Fatal(e.Seq)
	}
	l.Close()
	if n := query[int](t, dir, `SELECT COUNT(*) FROM replaced`); n != 0 {
		t.Fatal("kept", n)
	}
}

// Putting the checkpoint back as the documentation says gives the file the older
// cxz wrote.
func TestAnUpgradeCanBeUndone(t *testing.T) {
	dir, want := schema2(t)
	before := query[string](t, dir, stored)
	l := open(t, dir)
	doc, err := os.ReadFile("../../docs/history.md")
	if err != nil {
		t.Fatal(err)
	}
	_, sql, ok := strings.Cut(string(doc), "```sql\n")
	if !ok {
		t.Fatal("not documented")
	}
	sql, _, _ = strings.Cut(sql, "```")
	if _, err = l.store.DB().Exec(sql); err != nil {
		t.Fatal(err)
	}
	l.Close()
	if v := query[string](t, dir, stored); v != before {
		t.Fatal(v)
	}
	if v := query[int](t, dir, `SELECT value FROM meta WHERE key='compat'`); v != 2 {
		t.Fatal(v)
	}
	reads(t, dir, want)
}

func TestMain(m *testing.M) {
	if dir := os.Getenv("CXZ_TEST_INTERRUPT_UPGRADE"); dir != "" {
		// As a killed process leaves it: written, not committed, not rolled back.
		beforeUpgrade = func() { os.Exit(7) }
		_, _ = OpenLog(context.Background(), dir, "session")
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func TestAnInterruptedUpgradeDidNotHappen(t *testing.T) {
	dir, want := schema2(t)
	before := query[string](t, dir, stored)
	for range 2 {
		cmd := exec.Command(os.Args[0])
		cmd.Env = append(os.Environ(), "CXZ_TEST_INTERRUPT_UPGRADE="+dir)
		if err := cmd.Run(); cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 7 {
			t.Fatal(err)
		}
		if v := query[string](t, dir, stored); v != before {
			t.Fatal(v)
		}
		if v := query[int](t, dir, `SELECT value FROM meta WHERE key='compat'`); v != 2 {
			t.Fatal("an older cxz is locked out of what was not upgraded", v)
		}
		reads(t, dir, want)
	}
	open(t, dir).Close()
	reads(t, dir, want)
	if v := query[string](t, dir, `SELECT CAST(data AS TEXT) FROM replaced`); v != before {
		t.Fatal(v)
	}
}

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
	if m, _ := filepath.Glob(filepath.Join(dir, "*")); len(m) == 0 {
		t.Fatal(m)
	}
}

// A fork and an import write what they read into a store of their own.
func TestAConversationIsTheSameInANewStore(t *testing.T) {
	dir, want := schema2(t)
	for range 2 { // As it was written, then upgraded.
		r, err := Open(t.Context(), Path(dir), "session", false)
		if err != nil {
			t.Fatal(err)
		}
		events, err := r.Events(t.Context())
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		child := t.TempDir()
		w, err := Open(t.Context(), Path(child), "session", true)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = w.BulkFill(t.Context(), events, 0); err != nil {
			t.Fatal(err)
		}
		w.Close()
		reads(t, child, want)
		if v := query[string](t, child, stored); strings.Contains(v, "resume") {
			t.Fatal(v)
		}
		open(t, dir).Close()
	}
}
