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
	if initialized, err := s.initialized(ctx); err != nil || !initialized {
		return err
	}
	return s.checkWriter(ctx)
}

func (s *Store) checkWriter(ctx context.Context) error {
	schema, err := s.Schema(ctx)
	if err != nil {
		return err
	}
	if schema < Schema {
		return fmt.Errorf("conversation %s uses unsupported format %d (minimum %d)", s.session, schema, Schema)
	}
	compat, err := s.Compat(ctx)
	if err != nil {
		return err
	}
	if compat > Schema {
		return newer(s.session, s.writer(ctx), compat)
	}
	return nil
}

func (s *Store) writer(ctx context.Context) string {
	var v string
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='writer'`).Scan(&v)
	return v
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
