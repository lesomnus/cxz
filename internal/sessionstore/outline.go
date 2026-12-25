package sessionstore

import (
	"context"
	"iter"
	"sort"
	"unique"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/eventview"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/transcripthistory"
)

// entry is what a log remembers of a record: enough to count it, to know what it
// belongs to and to decide whether it goes. What it holds stays in the file.
type entry struct {
	seq  uint64
	size int64
	// raw is how much of it is a provider's line, verbatim.
	raw  int64
	kind string
	// text is what a state record says, and nothing for any other: how a turn
	// begins and ends is read from it.
	text         string
	run, request string
	category     historypolicy.Category
	// owner is the execution an approval was asked for, when it names one.
	owner    string
	question bool
}

// shared is one copy of a string that many records hold.
func shared(s string) string { return unique.Make(s).Value() }

func outline(e core.Event) entry {
	v := entry{seq: e.Seq, size: Size(e), raw: int64(len(e.Raw)), kind: shared(e.Kind), run: shared(e.RunID), request: shared(e.RequestID), category: CategoryOf(e), question: question(e)}
	if e.Kind == "state" {
		v.text = shared(e.Text)
	}
	if e.Kind == "approval" && !v.question {
		if id := transcripthistory.Related(eventview.FromCore(e)); id != "" {
			v.owner = execution(e.RunID, id)
		}
	}
	return v
}

// Outline is every record without what it holds, in order. A state still says
// which one it is.
func (l *Log) Outline() iter.Seq[core.Event] {
	return func(yield func(core.Event) bool) {
		l.mu.Lock()
		entries := l.entries
		l.mu.Unlock()
		// Entries are appended to and replaced as a whole, never changed in
		// place, so what was there when this began can be read without the lock.
		for _, v := range entries {
			if !yield(core.Event{Seq: v.seq, Kind: v.kind, Text: v.text, RunID: v.run, RequestID: v.request}) {
				return
			}
		}
	}
}

func (l *Log) at(seq uint64) (int, bool) {
	i := sort.Search(len(l.entries), func(i int) bool { return l.entries[i].seq >= seq })
	return i, i < len(l.entries) && l.entries[i].seq == seq
}

// Walk reads the records after one sequence and through another in order, a page
// at a time, so that reading a conversation takes the memory of a page of it.
// Another reader or a writer may come between two pages.
func (s *Store) Walk(ctx context.Context, after, through uint64, visit func(core.Event) error) error {
	const page = 256
	// SQLite's integers are signed.
	through = min(through, 1<<63-1)
	for after < through {
		events, err := s.records(ctx, `SELECT data FROM events WHERE session_id=? AND seq>? AND seq<=? ORDER BY seq LIMIT ?`, s.session, after, through, page)
		if err != nil {
			return err
		}
		for _, e := range events {
			if err = visit(e); err != nil {
				return err
			}
			after = e.Seq
		}
		if len(events) < page {
			return nil
		}
	}
	return nil
}

// Record is one record, and whether there is one.
func (s *Store) Record(ctx context.Context, seq uint64) (core.Event, bool, error) {
	events, err := s.records(ctx, `SELECT data FROM events WHERE session_id=? AND seq=?`, s.session, seq)
	if err != nil || len(events) == 0 {
		return core.Event{}, false, err
	}
	return events[0], true, nil
}

// Copy reads the whole conversation through a sequence for a caller that needs
// all of it at once, which is a fork. It has a connection of its own, so that
// the session goes on recording meanwhile, and what it reads is the conversation
// as it was when the read began.
func (l *Log) Copy(ctx context.Context, through uint64) ([]core.Event, error) {
	r, err := Open(ctx, l.path, l.store.session, false)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return r.records(ctx, `SELECT data FROM events WHERE session_id=? AND seq<=? ORDER BY seq`, r.session, min(through, 1<<63-1))
}
