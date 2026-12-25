package sessionstore

import (
	"context"

	"github.com/lesomnus/cxz/internal/core"
)

// A session recorded before the categories had limits is kept by the one limit it
// was recorded under, for everything it holds, and the one for the provider's
// lines. The file says so from its upgrade until a person has the limits per
// category apply to it: see historypolicy.Policy.ApplyToExisting.
const markOverall = `INSERT OR REPLACE INTO meta VALUES('retention','overall')`

func (s *Store) overall(ctx context.Context) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM meta WHERE key='retention' AND value='overall'`).Scan(&n)
	return n > 0, err
}

// Overall is whether this session is kept by the one limit for everything.
func (l *Log) Overall() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.overall
}

// LimitCategories has the limits per category apply to this session from here on.
func (l *Log) LimitCategories(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.store.db.ExecContext(ctx, `DELETE FROM meta WHERE key='retention'`); err != nil {
		return err
	}
	l.overall = false
	return nil
}

// Stored is what the one limit is measured against: every record as it is
// written, with what a restart needs of the removed ones.
func (l *Log) Stored(ctx context.Context) (int64, error) {
	var n int64
	err := l.store.db.QueryRowContext(ctx, `SELECT
		(SELECT COALESCE(sum(length(data)),0) FROM events WHERE session_id=?1) +
		(SELECT COALESCE(sum(length(data)),0) FROM control WHERE session_id=?1)`, l.store.session).Scan(&n)
	return n, err
}

// RawBytes is how much of the provider's lines is still stored.
func (l *Log) RawBytes() (n int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.entries {
		n += e.raw
	}
	return n
}

// RawThrough is the last of the provider's lines to empty for them to fit target,
// oldest first and none from before on, or zero when there is none.
func (l *Log) RawThrough(before uint64, target int64) (through uint64) {
	total := l.RawBytes()
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, e := range l.entries {
		if e.seq >= before || total <= target {
			break
		}
		if e.raw > 0 {
			total -= e.raw
			through = e.seq
		}
	}
	return through
}

// EmptyRaw takes the provider's lines out of the records through a sequence, at
// most limit of them, and leaves the records. It answers what is no longer stored
// and whether there is more of it.
func (l *Log) EmptyRaw(ctx context.Context, through uint64, limit int) (freed int64, more bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entries := append([]entry(nil), l.entries...)
	var emptied []core.Event
	var at []int
	for i, v := range entries {
		if v.seq > through {
			break
		}
		if v.raw == 0 {
			continue
		}
		if len(emptied) == limit {
			more = true
			break
		}
		e, ok, err := l.store.Record(ctx, v.seq)
		if err != nil {
			return 0, true, err
		}
		if !ok {
			continue
		}
		freed += v.raw
		e.Raw = nil
		emptied, at = append(emptied, e), append(at, i)
	}
	if err = l.store.Rewrite(ctx, nil, emptied); err != nil {
		return 0, true, err
	}
	for n, i := range at {
		l.count(entries[i], -1)
		entries[i] = outline(emptied[n])
		l.count(entries[i], 1)
	}
	l.entries = entries
	return freed, more, nil
}
