package lifecycle

import (
	"context"
	"fmt"
	"math"
	"sync"

	"golang.org/x/sync/semaphore"
)

// projectionLock orders projections, which read the runtime and then save what
// they read. Two of one session must not overlap, or the older reading may be
// saved last; and one must not overlap what adds or removes rows across
// sessions, or it may save a row back after it was erased.
//
// Two of different sessions may overlap. They did not when this was one mutex,
// and since the reading asks the session's supervisor, one that was slow to
// answer used up the time every other session had. See cxz#397.
type projectionLock struct {
	// Held once by a session's projection, and whole by what is not of one
	// session. Who waits for the whole is not passed by who comes later.
	inventory *semaphore.Weighted

	mu       sync.Mutex
	sessions map[string]*sessionTurn
}

type sessionTurn struct {
	*semaphore.Weighted
	users int // holding or waiting; the entry goes with the last
}

func newProjectionLock() *projectionLock {
	return &projectionLock{inventory: semaphore.NewWeighted(math.MaxInt64), sessions: map[string]*sessionTurn{}}
}

// all waits until no projection is under way, and keeps others from starting.
func (l *projectionLock) all(ctx context.Context) (release func(), err error) {
	if err := l.inventory.Acquire(ctx, math.MaxInt64); err != nil {
		return nil, fmt.Errorf("waiting for session projections: %w", err)
	}
	return func() { l.inventory.Release(math.MaxInt64) }, nil
}

// session waits for this session's turn.
func (l *projectionLock) session(ctx context.Context, id string) (release func(), err error) {
	l.mu.Lock()
	turn := l.sessions[id]
	if turn == nil {
		turn = &sessionTurn{Weighted: semaphore.NewWeighted(1)}
		l.sessions[id] = turn
	}
	turn.users++
	l.mu.Unlock()
	leave := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if turn.users--; turn.users == 0 {
			delete(l.sessions, id)
		}
	}
	// The session's own turn first: waiting for it while counted in the
	// inventory would make what waits for the inventory wait for both.
	if err := turn.Acquire(ctx, 1); err != nil {
		leave()
		return nil, fmt.Errorf("waiting for another projection of the session: %w", err)
	}
	if err := l.inventory.Acquire(ctx, 1); err != nil {
		turn.Release(1)
		leave()
		return nil, fmt.Errorf("waiting for the session inventory: %w", err)
	}
	return func() {
		l.inventory.Release(1)
		turn.Release(1)
		leave()
	}, nil
}
