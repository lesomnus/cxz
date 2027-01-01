package server

import (
	"context"
	"database/sql"
	"fmt"
	"os"

	"github.com/lesomnus/cxz/internal/agentview"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/eventview"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/observe"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/internal/supervisor"
	"github.com/lesomnus/cxz/internal/transcripthistory"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type sessionProjection struct {
	mu         projectionMutex
	floor      uint64
	snapshot   core.Snapshot
	background map[string]*agentview.BackgroundState
	// catalogs is the latest model catalog per run. It is reduced state like the
	// background map: clients ask what the current capability is, which is one
	// event out of a journal, and reconstructing that by reading the journal from
	// a client costs the whole conversation to find one record.
	catalogs map[string]catalogRecord
	// transcript is the reading projection's reduced state, kept here because
	// this lock is what serializes a session: without it every sync rebuilds
	// that state by reading every current row of the conversation. Only a
	// caller holding mu may pass it on.
	transcript transcripthistory.Cache
	// store is the session's own conversation, opened for reading. The session
	// writes it; this server reads it. Held open because opening it per call
	// would be a file open per page.
	store *sessionstore.Store
	// derived says the reduced state above was built from this store, so a call
	// that finds the session unmoved can answer without building it again.
	derived bool
	// active is when something was last said or done, or zero.
	active int64
}

// projectionMutex is a mutex whose waiter can give up. A page of a long
// conversation is read under it, and a projection with a budget that waited for
// one regardless held up every other session the observer had to project.
type projectionMutex chan struct{}

func (m projectionMutex) Lock()   { m <- struct{}{} }
func (m projectionMutex) Unlock() { <-m }

func (m projectionMutex) LockContext(ctx context.Context) error {
	select {
	case m <- struct{}{}:
		return nil
	default:
	}
	select {
	case m <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("waiting for another read of the session: %w", ctx.Err())
	}
}

type catalogRecord struct {
	payload []byte
	seq     uint64
	ms      int64
}

// lockProjection returns a committed projection with its per-session lock held.
// Only the cursor and reduced state are retained, not the transcript. A failed
// read/transaction never advances them, so the same suffix is retried safely.
func (s *Server) lockProjection(ctx context.Context, m core.Session) (*sessionProjection, error) {
	s.projectionMu.Lock()
	if s.projections == nil {
		s.projections = map[string]*sessionProjection{}
	}
	p := s.projections[m.ID]
	if p == nil {
		p = &sessionProjection{mu: make(projectionMutex, 1)}
		s.projections[m.ID] = p
	}
	s.projectionMu.Unlock()
	var waited error
	observe.Wait(ctx, "session projection", func() { waited = p.mu.LockContext(ctx) })
	if waited != nil {
		return nil, waited
	}
	ok := false
	defer func() {
		if !ok {
			p.mu.Unlock()
		}
	}()
	// The session's own store is the conversation. It records its reduced state
	// beside its records, so a projection new to this process starts where the
	// session left off instead of replaying anything -- which on a real
	// installation was 0.26 to 0.95s per session, every time this process was
	// new.
	if p.store == nil {
		store, err := s.openStore(ctx, m.ID)
		// An erase stops listing the session before it takes the files, and
		// closes the store of a projection it finds after that. So whatever was
		// found here, whether the session is still listed is asked afterwards: a
		// store missing or half removed is then an erased session, and one that
		// opened is not kept past the erase.
		if _, e := s.manifest(ctx, m.ID); e != nil && (err == nil || status.Code(e) == codes.NotFound) {
			if store != nil {
				store.Close()
			}
			if status.Code(e) == codes.NotFound {
				s.projectionMu.Lock()
				if s.projections[m.ID] == p {
					delete(s.projections, m.ID)
				}
				s.projectionMu.Unlock()
			}
			return nil, e
		}
		if err != nil {
			return nil, err
		}
		if store == nil {
			p.snapshot = supervisor.Replay(nil)
			p.background = map[string]*agentview.BackgroundState{}
			p.catalogs = map[string]catalogRecord{}
			ok = true
			return p, nil
		}
		p.store = store
	}
	snap, found, err := p.store.State(ctx)
	if err != nil {
		return nil, err
	}
	if !found {
		through, err := p.store.Through(ctx)
		if err != nil {
			return nil, err
		}
		if through == 0 {
			// A session that has recorded nothing yet. Not an error: it is about to.
			p.snapshot = supervisor.Replay(nil)
			p.background = map[string]*agentview.BackgroundState{}
			p.catalogs = map[string]catalogRecord{}
			ok = true
			return p, nil
		}
		// A crash may leave committed events without a saved snapshot. Recover
		// by replaying them once and reuse that reduction until the store moves.
		if p.derived && p.snapshot.LastSeq == through {
			snap = p.snapshot
		} else {
			events, err := p.store.Events(ctx)
			if err != nil {
				return nil, err
			}
			snap = supervisor.Replay(events)
		}
	}
	// Derived on every call where the session has moved, not once: a session
	// keeps recording, and a projection taken and then left alone would answer
	// with the conversation as it was when it was taken -- which is how the
	// first version of this left `Background` empty for the rest of a run.
	if !p.derived || snap.LastSeq != p.snapshot.LastSeq {
		if err = s.deriveFromStore(ctx, p, m); err != nil {
			return nil, err
		}
		p.derived = true
	}
	p.snapshot = snap
	ok = true
	return p, nil
}

// openStore opens a session's own store for reading, or answers nil without an
// error when there is none. A session with no store has recorded nothing: it was
// created and has not started, or it is being asked about while its directory is
// still being made. That is an empty conversation, not an error.
func (s *Server) openStore(ctx context.Context, id string) (*sessionstore.Store, error) {
	path := sessionstore.Path(core.Dir(s.root, id))
	if _, err := os.Stat(path); err != nil {
		return nil, nil
	}
	return sessionstore.Open(ctx, path, id, false)
}

// readFailed is what a read of a session's store that failed is answered with:
// that the session is gone when it was erased meanwhile, and err otherwise.
func (s *Server) readFailed(ctx context.Context, id string, err error) error {
	if _, e := s.manifest(ctx, id); status.Code(e) == codes.NotFound {
		return e
	}
	return err
}

// deriveFromStore reads indexed state alongside the journal.
func (s *Server) deriveFromStore(ctx context.Context, p *sessionProjection, m core.Session) error {
	catalogs, err := p.store.LatestPerRun(ctx, "models")
	if err != nil {
		return err
	}
	p.catalogs = map[string]catalogRecord{}
	for _, e := range catalogs {
		v := eventview.FromCore(e)
		p.catalogs[e.RunID] = catalogRecord{payload: v.Payload, seq: v.Seq, ms: v.TimeMs}
	}
	// Folded by the writer, because a raw background frame gets no row in the
	// reading projection and finding it again would mean walking the whole
	// conversation. See cxz#278.
	background, err := p.store.Background(ctx)
	if err != nil {
		return err
	}
	p.background = background
	if p.active, err = p.store.LastActive(ctx); err != nil {
		return err
	}
	// The trim floor is already durable, in the policy table this server owns.
	// It is read in a transaction because that is what the policy helper takes,
	// and it creates its table on the way past.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	floor, err := historypolicy.Floor(ctx, tx, m.ID)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	p.floor = floor
	return nil
}

// conversation returns the database that holds this session's journal.
func (s *Server) conversation(p *sessionProjection) *sql.DB {
	if p.store == nil {
		return nil // a session that has recorded nothing
	}
	return p.store.DB()
}

// conversationFor is `conversation` for a caller that does not hold the
// projection and must not take it. The projection is the runtime's; a manager
// runs this same server with no journals at all, so asking for a projection
// here would fail for every session it holds.
//
// The store it answers with is the caller's to close.
func (s *Server) conversationFor(ctx context.Context, m core.Session) (*sql.DB, func()) {
	if s.manager != nil {
		// Running beside the manager, which has no journals of its own: every
		// session's store is a file in the manager's volume, and the manager
		// knows which. It used to read the manager's copy of the events, which
		// stops existing in cxz#268.
		store, err := s.manager.ConversationStore(ctx, m.ID)
		if err != nil {
			return s.db, func() {}
		}
		return store.DB(), func() { store.Close() }
	}
	store, err := sessionstore.Open(ctx, sessionstore.Path(core.Dir(s.root, m.ID)), m.ID, false)
	if err != nil {
		return s.db, func() {}
	}
	return store.DB(), func() { store.Close() }
}
