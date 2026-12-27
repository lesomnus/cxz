// Package sessionstore keeps a session's conversation, restart state and
// reading projection in the same SQLite database.
package sessionstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"sync"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/agentview"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/eventview"
	"github.com/lesomnus/cxz/internal/transcripthistory"
	"github.com/lesomnus/payday/config"
	_ "github.com/lesomnus/payday/config/dbsqlite3"
)

// Name is the database in each session directory.
const Name = "conversation.db"

// Schema is the current generation. Compat is the oldest writer that may
// update a file of this generation. Both require split checkpoints.
const Schema = 3
const Compat = 3

// Durability syncs every committed batch of live conversation records.
const Durability = "FULL"

func Path(dir string) string { return filepath.Join(dir, Name) }

// Store is one session's file, open for writing by that session's supervisor or
// for reading by anyone else.
type Store struct {
	db      *sql.DB
	session string
	// mu serializes appends and protects the reduction cache.
	mu    sync.Mutex
	cache transcripthistory.Cache
	// background is each run's background tasks, folded as they are appended
	// and kept in the meta table beside the records.
	background map[string]*agentview.BackgroundState
}

func (s *Store) DB() *sql.DB { return s.db }
func (s *Store) Close() error {
	if s.db == nil {
		return nil
	}
	return s.db.Close()
}

var meta = append([]string{
	`CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
	// The events a session recorded, in the shape the reading projection reads.
	`CREATE TABLE IF NOT EXISTS events(session_id TEXT NOT NULL, seq INTEGER NOT NULL, data BLOB NOT NULL, PRIMARY KEY(session_id,seq))`,
	// What a restart needs of the turns that were removed, by what it says: each
	// setting, each command's receipt, each run's background work.
	`CREATE TABLE IF NOT EXISTS control(session_id TEXT NOT NULL, key TEXT NOT NULL, seq INTEGER NOT NULL, data BLOB NOT NULL, PRIMARY KEY(session_id,key))`,
	// And the projection's own tables, so that a store is the whole shape as
	// soon as it exists: a reader of a conversation with no events yet would
	// otherwise find no tables to read.
}, transcripthistory.Schema()...)

// Open prepares the file and answers what it is. A reader that finds a schema
// it does not know still reads what it can: refusing to read would make a
// conversation recorded by a newer cxz invisible rather than merely newer.
// A writer refuses, which is what `write` decides.
func Open(ctx context.Context, path, session string, write bool) (*Store, error) {
	if session == "" {
		return nil, fmt.Errorf("session required")
	}
	query := "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(" + Durability + ")"
	if !write {
		query += "&mode=ro"
	}
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: (&url.URL{Scheme: "file", Path: path}).String() + query, MaxOpenConns: 1}).Open(ctx)
	if err != nil {
		return nil, err
	}
	s := &Store{db: db, session: session}
	if !write {
		return s, nil
	}
	initialized, err := s.initialized(ctx)
	if err != nil {
		db.Close()
		return nil, err
	}
	if initialized {
		err = s.checkWriter(ctx)
	} else {
		err = s.create(ctx)
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	if s.writer(ctx) != Version {
		if _, err = db.ExecContext(ctx, `INSERT OR REPLACE INTO meta VALUES('writer',?)`, Version); err != nil {
			db.Close()
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) initialized(ctx context.Context) (bool, error) {
	var initialized bool
	err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table')").Scan(&initialized)
	return initialized, err
}

func (s *Store) number(ctx context.Context, key string) (int, error) {
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key=?`, key).Scan(&v)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return v, err
}

// Create the tables and format markers atomically. A failed first open leaves
// an empty file that can be initialized again.
func (s *Store) create(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range meta {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	for key, value := range map[string]int{"schema": Schema, "compat": Compat, "rows_format": transcripthistory.Format()} {
		if _, err := tx.ExecContext(ctx, "INSERT INTO meta VALUES(?,?)", key, fmt.Sprint(value)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Schema reports the shape this file is in, and Compat the lowest generation
// that may write it. Both are zero in a file nothing has written yet.
func (s *Store) Schema(ctx context.Context) (int, error) { return s.number(ctx, "schema") }
func (s *Store) Compat(ctx context.Context) (int, error) { return s.number(ctx, "compat") }

// Append commits the unmodified events first, then updates the reading
// projection. A failure to reduce a record leaves it available for replay.
func (s *Store) Append(ctx context.Context, events []core.Event) error {
	if len(events) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, e := range events {
		if err = s.put(ctx, tx, e); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	// Sync reads the events table it was just given and writes the rows beside
	// them. It is incremental, so this costs the appended suffix rather than the
	// conversation.
	if err = transcripthistory.SyncWith(ctx, s.db, s.session, Decode, &s.cache); err != nil {
		return fmt.Errorf("reduce %s: %w", s.session, err)
	}
	return s.foldBackground(ctx, events)
}

// foldBackground keeps each run's background tasks beside the records.
//
// It is folded here, by the writer, because it cannot be found again
// afterwards: for one provider a background frame is an event of its own, and
// for the other it is a raw frame that only the reading view turns into one --
// and raw frames get no row in the reading projection, so a reader looking for
// them would have to walk the whole conversation. Reading state a writer
// already computed is the point of this file. See cxz#278.
func (s *Store) foldBackground(ctx context.Context, events []core.Event) error {
	changed := false
	for _, e := range events {
		v := eventview.FromCore(e)
		if v.Kind != "background" {
			continue
		}
		if s.background == nil {
			if err := s.loadBackground(ctx); err != nil {
				return err
			}
		}
		if s.background[e.RunID] == nil {
			s.background[e.RunID] = &agentview.BackgroundState{}
		}
		s.background[e.RunID].ApplyAt(v.Payload, e.Seq, e.TimeMS)
		changed = true
	}
	if !changed {
		return nil
	}
	b, err := json.Marshal(s.background)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO meta VALUES('background',?)`, string(b))
	return err
}

func (s *Store) loadBackground(ctx context.Context) error {
	s.background = map[string]*agentview.BackgroundState{}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='background'`).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), &s.background)
}

// Background is each run's background tasks as the session recorded them.
func (s *Store) Background(ctx context.Context) (map[string]*agentview.BackgroundState, error) {
	out := map[string]*agentview.BackgroundState{}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='background'`).Scan(&raw)
	if err == sql.ErrNoRows {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	if err = json.Unmarshal([]byte(raw), &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Decode reads a stored record the way a reader sees it. Exported because a
// caller that pages this store directly through `transcripthistory` needs the
// same rules.
func Decode(b []byte) (*api.Event, error) {
	var e core.Event
	if err := json.Unmarshal(b, &e); err != nil {
		return nil, err
	}
	return eventview.FromCore(e), nil
}

// Through is the highest sequence this store holds, or zero when it holds
// nothing.
func (s *Store) Through(ctx context.Context) (uint64, error) {
	var v uint64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq),0) FROM events WHERE session_id=?`, s.session).Scan(&v)
	return v, err
}

// BulkFill fills a store that is not a record yet, which is what a fork's child
// is until its session.json names it: nothing reads this file, and a failure
// deletes it rather than recovering it.
//
// So the per-commit sync that a live recording needs buys nothing here, and it
// is most of the cost. Measured on a 60,051 event conversation (cxz#396):
// 13.41s at the recording durability, 4.35s without it -- and the difference is
// not the commits themselves but WAL checkpoints fsyncing a growing file, which
// happen regardless of how the events are batched. Chunking them differently
// changes nothing (4.66s at 5k).
//
// The relaxed setting lasts exactly as long as the load. What was written is
// made durable before this returns, so a caller that goes on to record into
// this store is writing to a file that is already on disk, and one that
// crashes mid-load leaves a file its caller was going to delete anyway.
func (s *Store) BulkFill(ctx context.Context, events []core.Event, through uint64) (int, error) {
	if _, err := s.db.ExecContext(ctx, "PRAGMA synchronous(OFF)"); err != nil {
		return 0, err
	}
	n, err := s.Fill(ctx, events, through)
	// Restored whatever happened above: the next writer of this file must not
	// inherit a relaxed sync, and a failed load must not leave one behind.
	if _, restore := s.db.ExecContext(ctx, "PRAGMA synchronous("+Durability+")"); err == nil {
		err = restore
	}
	if err != nil {
		return n, err
	}
	return n, s.Sync(ctx)
}

// Sync puts what is written where a crash cannot take it. The relaxed load
// above leaves pages in the write-ahead log and in the page cache; a checkpoint
// at the recording durability is what carries them into the file and fsyncs it.
func (s *Store) Sync(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "PRAGMA wal_checkpoint(FULL)")
	return err
}

func (s *Store) Fill(ctx context.Context, events []core.Event, through uint64) (int, error) {
	pending := make([]core.Event, 0, len(events))
	for _, e := range events {
		if e.Seq > through {
			pending = append(pending, e)
		}
	}
	const batch = 2048
	for i := 0; i < len(pending); i += batch {
		if err := s.Append(ctx, pending[i:min(i+batch, len(pending))]); err != nil {
			return i, err
		}
	}
	return len(pending), nil
}

type state struct {
	Snapshot core.Snapshot `json:"snapshot"`
}

// SetState records the reduced session state beside the records it was reduced
// from. A reader has the state without replaying anything, which is the whole
// reason this store exists.
func (s *Store) SetState(ctx context.Context, snap core.Snapshot) error {
	b, err := json.Marshal(state{Snapshot: snap})
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT OR REPLACE INTO meta VALUES('state',?)`, string(b))
	return err
}

// State answers the recorded state, and whether there is one.
func (s *Store) State(ctx context.Context) (core.Snapshot, bool, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='state'`).Scan(&raw)
	if err == sql.ErrNoRows {
		return core.Snapshot{}, false, nil
	}
	if err != nil {
		return core.Snapshot{}, false, err
	}
	var v state
	if err = json.Unmarshal([]byte(raw), &v); err != nil {
		return core.Snapshot{}, false, err
	}
	return v.Snapshot, true, nil
}

// LatestPerRun answers the newest record of a kind for each run, which is how a
// reduction that only cares about the last one -- a model catalog, republished
// whenever a setting changes -- is found without replaying a conversation. The
// record index is keyed by kind, so this reads the index and then the handful of
// bodies that survive it.
func (s *Store) LatestPerRun(ctx context.Context, kind string) ([]core.Event, error) {
	return s.records(ctx, `SELECT (SELECT data FROM events WHERE session_id=? AND seq=k.seq) FROM`+
		` (SELECT run_id, MAX(seq) AS seq FROM transcript_records WHERE session_id=? AND kind=? GROUP BY run_id) k`+
		` ORDER BY k.seq`, s.session, s.session, kind)
}

// LastActive is when something was last said or done, in milliseconds, or zero.
// The other kinds are what cxz records by itself, and what it asks a provider for
// every minute.
func (s *Store) LastActive(ctx context.Context) (int64, error) {
	found, err := s.records(ctx, `SELECT data FROM events WHERE session_id=? AND seq=(SELECT MAX(seq) FROM transcript_records WHERE session_id=?`+
		` AND kind IN ('input','assistant','tool_call','tool_result','approval','turn_end'))`, s.session, s.session)
	if err != nil || len(found) == 0 {
		return 0, err
	}
	return found[0].TimeMS, nil
}

// EachOfKind answers every record of a kind in order, for a reduction that is a
// fold rather than a last-one-wins. It is bounded by how many records of that
// kind a session wrote, not by how long the conversation is.
func (s *Store) EachOfKind(ctx context.Context, kind string) ([]core.Event, error) {
	return s.records(ctx, `SELECT (SELECT data FROM events WHERE session_id=? AND seq=k.seq) FROM`+
		` (SELECT seq FROM transcript_records WHERE session_id=? AND kind=? ORDER BY seq) k`+
		` ORDER BY k.seq`, s.session, s.session, kind)
}

func (s *Store) records(ctx context.Context, query string, args ...any) ([]core.Event, error) {
	// One transaction, so that a checkpoint is read with its own control records
	// while the session goes on.
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []core.Event
	for rows.Next() {
		var b []byte
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if b == nil {
			// A record whose body is gone, which a trim can leave behind until
			// the rows are rebuilt. It is not a record any more.
			continue
		}
		var e core.Event
		if err = json.Unmarshal(b, &e); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i := range out {
		if err = s.whole(ctx, tx, &out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// Trim makes the store hold what the journal holds after a compaction: the
// records below the checkpoint are gone, and the checkpoint stands where they
// were. The rows are rebuilt rather than edited, because the first sequence
// moving is exactly what the reading projection treats as a rebuild -- a row
// reduced from records that no longer exist is not a row anyone should read.
func (s *Store) Trim(ctx context.Context, checkpoint core.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `DELETE FROM events WHERE session_id=? AND seq<?`, s.session, checkpoint.Seq); err != nil {
		return err
	}
	if err = s.put(ctx, tx, checkpoint); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	s.cache.Drop()
	return transcripthistory.SyncWith(ctx, s.db, s.session, Decode, &s.cache)
}

// Events is the whole conversation in sequence order, which is how a session
// loads its own history at startup.
func (s *Store) Events(ctx context.Context) ([]core.Event, error) {
	return s.records(ctx, `SELECT data FROM events WHERE session_id=? ORDER BY seq`, s.session)
}

// Rewrite removes records and rewrites others in place, keeping their sequence,
// in one transaction with the rows derived from them. Rows are not rebuilt: a
// removed record takes its own row with it, and a rewritten one carries what its
// row says.
func (s *Store) Rewrite(ctx context.Context, remove []uint64, replace []core.Event) error {
	if len(remove)+len(replace) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var rows int64
	for _, seq := range remove {
		for _, table := range []string{"events", "transcript_records", "transcript_rows"} {
			r, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE session_id=? AND seq=?`, s.session, seq)
			if err != nil {
				return err
			}
			if table == "transcript_rows" {
				n, _ := r.RowsAffected()
				rows += n
			}
		}
	}
	for _, e := range replace {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE events SET data=? WHERE session_id=? AND seq=?`, b, s.session, e.Seq); err != nil {
			return err
		}
	}
	// The first record moving is how the projection recognizes a trim, and
	// rebuilds. This is not one.
	if _, err = tx.ExecContext(ctx, `UPDATE transcript_state SET first=(SELECT COALESCE(MIN(seq),0) FROM events WHERE session_id=?) WHERE session_id=?`, s.session, s.session); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if rows > 0 {
		s.cache.Drop()
	}
	return nil
}

// Recent is the tail of a conversation: the last limit records, in order. It is
// what a diagnostic read wants -- the journal's tail, now that the tail is rows
// rather than the end of a file. See cxz#278.
func (s *Store) Recent(ctx context.Context, limit int) ([]core.Event, error) {
	if limit <= 0 {
		return nil, nil
	}
	out, err := s.records(ctx, `SELECT data FROM (SELECT seq, data FROM events WHERE session_id=?`+
		` ORDER BY seq DESC LIMIT ?) ORDER BY seq`, s.session, limit)
	return out, err
}
