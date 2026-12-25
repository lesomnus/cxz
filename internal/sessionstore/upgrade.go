package sessionstore

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/lesomnus/cxz/internal/core"
)

// Version names this build in the files it writes, so that a build which cannot
// write one of them can say which to use instead. A command sets it.
var Version = "unknown"

// newer is why a file is not written: which cxz wrote it last, which is one that
// can write it again.
func newer(session, writer string, compat int) error {
	if writer == "" {
		writer = "a newer version"
	}
	return fmt.Errorf("conversation %s was last recorded by cxz %s in format %d, and this cxz (%s) writes format %d only: use cxz %s or newer to continue it; it can still be read here", session, writer, compat, Version, Schema, writer)
}

// Writable is whether this build may continue a conversation, asked before one is
// started so that the answer is not an exit code. A conversation that does not
// exist yet is one it may.
func Writable(ctx context.Context, dir, session string) error {
	if _, err := os.Stat(Path(dir)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	s, err := Open(ctx, Path(dir), session, false)
	if err != nil {
		return err
	}
	defer s.Close()
	compat, err := s.number(ctx, "compat")
	if err != nil || compat <= Schema {
		// Whatever else is wrong with it is said by whoever opens it to write.
		return nil
	}
	return newer(session, s.writer(ctx), compat)
}

func (s *Store) writer(ctx context.Context) string {
	var v string
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='writer'`).Scan(&v)
	return v
}

// beforeUpgrade is called where an upgrade has written everything and committed
// nothing, for a test to stop there.
var beforeUpgrade = func() {}

// upgrade brings a file an older cxz wrote to this shape, in one transaction with
// the generation that says so: an upgrade that is interrupted did not happen, and
// the next one starts from what the older cxz left.
//
// Generation 3 takes what a restart needs out of the checkpoint, where every
// removal of turns wrote all of it again as one record, and keeps it by key. An
// older cxz would find a checkpoint with none of it: it would run an answered
// command a second time and forget the session's settings. So it may not write.
//
// The checkpoint as it was stays in `replaced` until the file has been opened
// again and read through. See docs/history.md for putting it back.
func (s *Store) upgrade(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var b []byte
	err = tx.QueryRowContext(ctx, `SELECT data FROM events WHERE session_id=? ORDER BY seq LIMIT 1`, s.session).Scan(&b)
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	var first core.Event
	if err == nil {
		if err = json.Unmarshal(b, &first); err != nil {
			return fmt.Errorf("upgrade %s: %w", s.session, err)
		}
	}
	if first.Kind == core.HistoryCheckpointKind {
		if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO replaced VALUES(?,?,?)`, s.session, first.Seq, b); err != nil {
			return err
		}
		if err = s.put(ctx, tx, first); err != nil {
			return err
		}
	}
	// What this session holds was recorded under one limit for all of it, and an
	// upgrade is no reason to remove any.
	if _, err = tx.ExecContext(ctx, markOverall); err != nil {
		return err
	}
	if err = generation(ctx, tx); err != nil {
		return err
	}
	beforeUpgrade()
	return tx.Commit()
}

// settle lets go of what an upgrade replaced, once the file it made has been
// opened and read.
func (s *Store) settle(ctx context.Context) error {
	if s.upgraded {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM replaced`)
	return err
}

// put writes one record. The checkpoint a conversation begins with is written
// without what a restart needs of it, which goes to the control table by key, and
// only what is different from what is there.
func (s *Store) put(ctx context.Context, tx *sql.Tx, e core.Event) error {
	if e.Kind == core.HistoryCheckpointKind {
		var before bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE session_id=? AND seq<?)`, s.session, e.Seq).Scan(&before); err != nil {
			return err
		}
		var c core.HistoryCheckpoint
		if err := json.Unmarshal(e.Payload, &c); err == nil && !before && c.Version == 1 {
			if err = s.putControl(ctx, tx, c.Resume); err != nil {
				return err
			}
			c.Version, c.Resume = splitCheckpoint, nil
			if e.Payload, err = json.Marshal(c); err != nil {
				return err
			}
		}
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO events VALUES(?,?,?)`, s.session, e.Seq, b)
	return err
}

// splitCheckpoint is the version of a checkpoint whose control records are in the
// control table. It is how one is stored; everybody is given version 1, with them.
const splitCheckpoint = 2

func controlKey(e core.Event) string {
	switch e.Kind {
	case "background":
		return e.Kind + ":" + e.RunID
	case "setting":
		return e.Kind + ":" + e.Text
	case "receipt":
		return e.Kind + ":" + e.RequestID
	}
	return e.Kind
}

func (s *Store) putControl(ctx context.Context, tx *sql.Tx, events []core.Event) error {
	old := map[string][]byte{}
	rows, err := tx.QueryContext(ctx, `SELECT key, data FROM control WHERE session_id=?`, s.session)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var b []byte
		if err = rows.Scan(&key, &b); err != nil {
			return err
		}
		old[key] = b
	}
	if err = rows.Err(); err != nil {
		return err
	}
	rows.Close()
	written := map[string]bool{}
	for _, e := range events {
		b, err := json.Marshal(e)
		if err != nil {
			return err
		}
		key := controlKey(e)
		if written[key] {
			// Two records of one thing are not expected. Neither is lost.
			key = fmt.Sprintf("%s\x00%d", key, e.Seq)
		}
		written[key] = true
		if bytes.Equal(old[key], b) {
			continue
		}
		if _, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO control VALUES(?,?,?,?)`, s.session, key, e.Seq, b); err != nil {
			return err
		}
	}
	for key := range old {
		if !written[key] {
			if _, err = tx.ExecContext(ctx, `DELETE FROM control WHERE session_id=? AND key=?`, s.session, key); err != nil {
				return err
			}
		}
	}
	return nil
}

// whole puts back into a checkpoint what put took out of it, so that nobody who
// reads a conversation needs to know where a store keeps which part of it.
func (s *Store) whole(ctx context.Context, tx *sql.Tx, e *core.Event) error {
	var c core.HistoryCheckpoint
	if e.Kind != core.HistoryCheckpointKind || json.Unmarshal(e.Payload, &c) != nil || c.Version != splitCheckpoint {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT data FROM control WHERE session_id=? ORDER BY key`, s.session)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var b []byte
		var v core.Event
		if err = rows.Scan(&b); err != nil {
			return err
		}
		if err = json.Unmarshal(b, &v); err != nil {
			return err
		}
		c.Resume = append(c.Resume, v)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	c.Version = 1
	e.Payload, err = json.Marshal(c)
	return err
}
