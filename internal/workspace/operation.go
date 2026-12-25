package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"sync"
	"time"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// A container operation belongs to the manager, not to the call that asked for
// it. A first start pulls images and builds for minutes, and the call is a
// browser tab, a terminal or a deadline: when the work ran on the call's
// context, any of them going away killed `docker compose` halfway and left the
// project failed. The call only waits. See cxz#457.

// How long an operation may run before the manager gives up on it. No caller
// is timing it any more, so something has to: an operation holds its project,
// and one that hangs would hold it until the manager restarts. They bound a
// hang and are not estimates; a large first image must fit.
var (
	provisionLimit = 2 * time.Hour
	containerLimit = 15 * time.Minute
	// A session's first start downloads its agent CLI.
	sessionLimit = 30 * time.Minute
)

// How long the manager waits for cancelled work when it stops. Docker kills
// the manager's container ten seconds after asking it to stop.
var closeGrace = 8 * time.Second

// interruption is why the manager stopped work that was going on, in place of
// the "signal: killed" the work itself reports.
type interruption struct {
	code    codes.Code
	message string
	// state is what the project's record says of the attempt.
	state string
}

func (e *interruption) Error() string              { return e.message }
func (e *interruption) GRPCStatus() *status.Status { return status.New(e.code, e.message) }

var errManagerStopping = &interruption{codes.Unavailable, "manager stopped", "interrupted"}

func errOverLimit(limit time.Duration) error {
	return &interruption{codes.DeadlineExceeded, fmt.Sprintf("gave up after %s", limit), "failed"}
}

// interruptedBy is why ctx was cancelled, if the manager did it.
func interruptedBy(ctx context.Context) *interruption {
	var why *interruption
	if ctx.Err() == nil || !errors.As(context.Cause(ctx), &why) {
		return nil
	}
	return why
}

// operations is the work the manager is doing on nobody's context but its own.
type operations struct {
	mu sync.Mutex
	// running is at most one container operation for each project.
	running map[string]*operation
	cancels map[*byte]context.CancelCauseFunc
	closed  bool
	wg      sync.WaitGroup
}

type operation struct {
	operationKind
	cancel context.CancelCauseFunc
	// done is closed once receipt and err are set.
	done    chan struct{}
	receipt *api.Receipt
	err     error
}

type operationKind struct {
	// name is what the operation is called in errors, and with key what makes
	// two requests the same: a second one joins the first.
	name, key string
	limit     time.Duration
	// provisions marks what Stop, Remove and erasing interrupt rather than
	// wait for.
	provisions bool
}

// begin takes work off its caller's context and ties it to the manager's life
// and to limit instead. The values stay. end must be called.
func (m *Manager) begin(ctx context.Context, limit time.Duration) (_ context.Context, cancel context.CancelCauseFunc, end func(), err error) {
	m.operations.mu.Lock()
	defer m.operations.mu.Unlock()
	return m.beginLocked(ctx, limit)
}

func (m *Manager) beginLocked(ctx context.Context, limit time.Duration) (_ context.Context, cancel context.CancelCauseFunc, end func(), err error) {
	o := &m.operations
	if o.closed {
		return nil, nil, nil, errManagerStopping
	}
	ctx, cancel = context.WithCancelCause(context.WithoutCancel(ctx))
	ctx, stop := context.WithTimeoutCause(ctx, limit, errOverLimit(limit))
	if o.cancels == nil {
		o.cancels = map[*byte]context.CancelCauseFunc{}
	}
	id := new(byte)
	o.cancels[id] = cancel
	o.wg.Add(1)
	return ctx, cancel, func() {
		stop()
		cancel(nil)
		o.mu.Lock()
		delete(o.cancels, id)
		o.mu.Unlock()
		o.wg.Done()
	}, nil
}

// stopOperations interrupts everything begun and waits for it to record that.
func (m *Manager) stopOperations() {
	o := &m.operations
	o.mu.Lock()
	o.closed = true
	for _, cancel := range o.cancels {
		cancel(errManagerStopping)
	}
	o.mu.Unlock()
	done := make(chan struct{})
	go func() { o.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(closeGrace):
		fmt.Fprintln(os.Stderr, "manager: stopping without waiting longer for project operations")
	}
}

// working reports how much work is going on. A call that is still waiting for
// its operation keeps an update out by itself, through the update gate; work
// whose caller left is only known here.
func (m *Manager) working() int {
	m.operations.mu.Lock()
	defer m.operations.mu.Unlock()
	return len(m.operations.cancels)
}

// operate runs fn on a project, under its lock and with its current record,
// to the end whatever becomes of ctx, which only bounds the waiting here.
//
// One operation runs on a project at a time. The same request joins the one
// that is running and gets its answer; another waits its turn, and is dropped
// if its caller leaves before that. With interrupt set the one running is
// cancelled for that reason first, if it is one that provisions.
func (m *Manager) operate(ctx context.Context, r *api.ProjectRequest, id string, kind operationKind, interrupt *interruption, fn func(context.Context, *Project) (*api.Receipt, error)) (*api.Receipt, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, status.FromContextError(err).Err()
		}
		op, err := m.claim(ctx, id, kind, interrupt, fn)
		if err != nil {
			return nil, err
		}
		select {
		case <-op.done:
		case <-ctx.Done():
			return nil, status.FromContextError(ctx.Err()).Err()
		}
		if op.name != kind.name || op.key != kind.key {
			continue
		}
		if op.err != nil {
			return nil, op.err
		}
		out := proto.CloneOf(op.receipt)
		out.ClientId = r.ClientId
		return out, nil
	}
}

// claim is the operation running on the project, which is a new one if there
// was none.
func (m *Manager) claim(ctx context.Context, id string, kind operationKind, interrupt *interruption, fn func(context.Context, *Project) (*api.Receipt, error)) (*operation, error) {
	o := &m.operations
	o.mu.Lock()
	defer o.mu.Unlock()
	if op := o.running[id]; op != nil {
		if interrupt != nil && op.provisions {
			op.cancel(interrupt)
		}
		return op, nil
	}
	ctx, cancel, end, err := m.beginLocked(ctx, kind.limit)
	if err != nil {
		return nil, err
	}
	op := &operation{operationKind: kind, cancel: cancel, done: make(chan struct{})}
	if o.running == nil {
		o.running = map[string]*operation{}
	}
	o.running[id] = op
	go func() {
		defer end()
		defer func() {
			o.mu.Lock()
			delete(o.running, id)
			o.mu.Unlock()
			close(op.done)
		}()
		defer func() {
			// Off the call's goroutine nothing else would catch it, and the
			// manager serves more than this project.
			if v := recover(); v != nil {
				fmt.Fprintf(os.Stderr, "project %s: %s: panic: %v\n%s", id, kind.name, v, debug.Stack())
				op.err = status.Error(codes.Internal, "internal error")
			}
		}()
		unlock, err := m.lockProject(ctx, id)
		if err != nil {
			op.err = err
			return
		}
		defer unlock()
		// Under the lock, because the project may have moved, or gone, while
		// this was waiting.
		p, err := m.resolve(ctx, id)
		if err != nil {
			op.err = err
			return
		}
		op.receipt, op.err = fn(ctx, p)
		// What was cut short says so itself where it was recorded; the rest
		// reports a killed command.
		var said *interruption
		if why := interruptedBy(ctx); op.err != nil && why != nil && !errors.As(op.err, &said) {
			op.err = why
		}
	}()
	return op, nil
}

// interruptProvisioning cancels what provisions the project, for an operation
// that takes the project's lock itself, and waits until it has let go of it.
func (m *Manager) interruptProvisioning(ctx context.Context, id string, why *interruption) error {
	m.operations.mu.Lock()
	op := m.operations.running[id]
	m.operations.mu.Unlock()
	if op == nil || !op.provisions {
		return nil
	}
	op.cancel(why)
	select {
	case <-op.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// lockProject is projectLock for work that can be interrupted while it waits.
func (m *Manager) lockProject(ctx context.Context, id string) (func(), error) {
	lock := m.projectLock(id)
	for !lock.TryLock() {
		select {
		case <-ctx.Done():
			return nil, context.Cause(ctx)
		case <-time.After(25 * time.Millisecond):
		}
	}
	return lock.Unlock, nil
}
