package sessionstore

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sync"
	"time"

	"github.com/lesomnus/cxz/internal/core"
)

// Log is a session's conversation as its supervisor holds it: an outline of every
// record in memory, and the store the records are in.
//
// It has the shape `journal.Log` had, but not its memory: a conversation is as
// large as its policy lets it be, and a supervisor that held all of it paid for
// that whether or not anybody read a line. What is asked for is read from the
// file. See cxz#278 and cxz#337.
type Log struct {
	store   *Store
	mu      sync.Mutex
	path    string
	entries []entry
	overall bool
	// account is what those records take up, by category. See usage.go.
	account account
}

// OpenLog opens a session's store for writing and reads what it already holds.
//
// A journal beside it is converted first, once: a session recorded before the
// store existed comes back that way, and after this nothing appends to that
// file again. Convert is re-runnable, so a session that has already been
// converted pays a single query for the privilege.
//
// Each of visit is given every record it holds, in order, as they are read: what
// a session starts from and what the log counts take one pass between them.
func OpenLog(ctx context.Context, dir, session string, visit ...func(core.Event)) (*Log, error) {
	if _, err := Convert(ctx, dir, session); err != nil {
		return nil, err
	}
	store, err := Open(ctx, Path(dir), session, true)
	if err != nil {
		return nil, err
	}
	l := &Log{store: store, path: Path(dir), account: newAccount()}
	if l.overall, err = store.overall(ctx); err == nil {
		err = store.backfillBackgroundOrder(ctx)
	}
	if err == nil {
		err = store.Walk(ctx, 0, math.MaxUint64, func(e core.Event) error {
			for _, f := range visit {
				f(e)
			}
			return l.add(e)
		})
	}
	if err == nil {
		err = store.settle(ctx)
	}
	if err != nil {
		store.Close()
		return nil, err
	}
	return l, nil
}

// add takes a record that is in the file into account.
func (l *Log) add(e core.Event) error {
	l.entries = append(l.entries, outline(e))
	return l.note(e)
}

// Store is the file this log writes, for the recorder that keeps the session's
// snapshot beside its events.
func (l *Log) Store() *Store { return l.store }

func (l *Log) Close() error { return l.store.Close() }

// Append and AppendBatch number the events and commit them, exactly as the
// journal did: a batch is one transaction, so a reader sees all of an input and
// its derived events or none of them.
func (l *Log) Append(v core.Event) (core.Event, error) {
	batch, err := l.AppendBatch([]core.Event{v})
	if err != nil {
		return v, err
	}
	return batch[0], nil
}

func (l *Log) AppendBatch(batch []core.Event) ([]core.Event, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(batch) == 0 {
		return nil, fmt.Errorf("empty conversation batch")
	}
	batch = append([]core.Event(nil), batch...)
	for i := range batch {
		batch[i].Seq = l.last() + uint64(i) + 1
		if batch[i].TimeMS == 0 {
			batch[i].TimeMS = time.Now().UnixMilli()
		}
	}
	if err := l.store.Append(context.Background(), batch); err != nil {
		return nil, err
	}
	for _, e := range batch {
		if err := l.add(e); err != nil {
			// It is recorded. What could not be read back only decides whether
			// something said twice is said once.
			fmt.Fprintln(os.Stderr, "conversation accounting:", err)
		}
	}
	return batch, nil
}

// All is every record. It is for a conversation known to be small; anything else
// reads what it needs through Store().Walk.
func (l *Log) All() []core.Event {
	events, _ := l.store.Events(context.Background())
	return events
}

// Compact replaces everything up to and including the checkpoint with the
// checkpoint itself, and keeps the suffix.
func (l *Log) Compact(checkpoint core.Event) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if checkpoint.Kind != core.HistoryCheckpointKind || checkpoint.Seq == 0 {
		return fmt.Errorf("invalid checkpoint")
	}
	if _, err := json.Marshal(checkpoint); err != nil {
		return err
	}
	if len(l.entries) == 0 || checkpoint.Seq < l.entries[0].seq || checkpoint.Seq > l.last() {
		return fmt.Errorf("checkpoint beyond conversation")
	}
	if err := l.store.Trim(context.Background(), checkpoint); err != nil {
		return err
	}
	i, _ := l.at(checkpoint.Seq + 1)
	kept := l.entries[i:]
	for _, v := range l.entries[:i] {
		l.count(v, -1)
	}
	l.account.forget(checkpoint.Seq)
	l.entries = append(make([]entry, 0, len(kept)+1), outline(checkpoint))
	l.count(l.entries[0], 1)
	l.entries = append(l.entries, kept...)
	return nil
}

func (l *Log) last() uint64 {
	if len(l.entries) == 0 {
		return 0
	}
	return l.entries[len(l.entries)-1].seq
}

// Fence is how much of a session's store is on disk and when it last changed,
// for a caller that wants to know whether the conversation has moved without
// reading it.
//
// Both files, because in WAL mode a commit lands in the write-ahead log and the
// database itself only changes when that log is checkpointed. This is what the
// journal's size and mtime used to answer. See cxz#278.
func Fence(dir string) (size, mtimeNS int64, err error) {
	var found bool
	for _, path := range []string{Path(dir), Path(dir) + "-wal"} {
		info, statErr := os.Stat(path)
		if statErr != nil {
			if os.IsNotExist(statErr) {
				continue
			}
			return 0, 0, statErr
		}
		found = true
		size += info.Size()
		if ns := info.ModTime().UnixNano(); ns > mtimeNS {
			mtimeNS = ns
		}
	}
	if !found {
		return 0, 0, os.ErrNotExist
	}
	return size, mtimeNS, nil
}
