package webui

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/hubstore"
)

// mirror brings what people keep at this hub to their nodes. There is one worker
// for each attached node, whatever the kinds of things it brings, and it does not
// follow events: it compares what the hub has with what the node says it holds,
// and does what is missing. So a node that was away, a call whose answer was lost
// and a hub that restarted are all the same case.
//
// What the hub never gave a node is its owner's own work there, and is neither
// replaced nor taken away; see [settling.settle] and [settlingAccount.settle].
type mirror struct {
	store *hubstore.Store
	ctx   context.Context
	stop  context.CancelFunc
	wg    sync.WaitGroup

	mu      sync.Mutex
	closed  bool
	workers map[uuid.UUID]*nodeWorker
}

// How long things take. They are variables for tests.
var (
	// mirrorInterval is how often a node is compared when nothing asks for it,
	// which is how a change made on the node itself is noticed.
	mirrorInterval = time.Minute
	// mirrorRetry is the first wait after a node could not be compared. It
	// doubles up to mirrorInterval.
	mirrorRetry = 5 * time.Second
	// mirrorRefusedFor is how long a node that refused something is not sent the
	// same again, unless something changed or it attached anew.
	mirrorRefusedFor = 10 * time.Minute
	mirrorReadLimit  = 30 * time.Second
	// mirrorWriteLimit is longer because a Manager answers a skill only once every
	// running project was given it, and an account only between other work on them.
	mirrorWriteLimit = 2 * time.Minute
)

func newMirror(store *hubstore.Store) *mirror {
	ctx, stop := context.WithCancel(context.Background())
	return &mirror{store: store, ctx: ctx, stop: stop, workers: map[uuid.UUID]*nodeWorker{}}
}

// attached starts the worker of a node that just attached, in place of the one
// of the attachment before.
func (m *mirror) attached(r *remote) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return
	}
	prev := m.workers[r.ID]
	ctx, cancel := context.WithCancel(m.ctx)
	w := &nodeWorker{store: m.store, node: r, gone: r.slot.Gone(), wake: make(chan struct{}, 1), cancel: cancel, done: make(chan struct{})}
	w.accounts, w.skills = newAccountWorker(w, func() { m.changed(r.owner) }), newSkillWorker(w)
	m.workers[r.ID] = w
	m.wg.Go(func() {
		defer close(w.done)
		defer cancel()
		if prev != nil {
			prev.cancel()
			<-prev.done
		}
		w.run(ctx)
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.workers[r.ID] == w {
			delete(m.workers, r.ID)
		}
	})
}

// changed has a user's nodes compared now rather than at their next turn.
func (m *mirror) changed(owner uuid.UUID) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, w := range m.workers {
		if w.node.owner == owner {
			select {
			case w.wake <- struct{}{}:
			default:
			}
		}
	}
}

// worker is the node's, nil while it is not attached.
func (m *mirror) worker(node uuid.UUID) *nodeWorker {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.workers[node]
}

// skills is what the node's worker last found of its skills, and whether it has
// one, which is while it is attached.
func (m *mirror) skills(node uuid.UUID) (skillReport, bool) {
	if w := m.worker(node); w != nil {
		return w.skills.last(), true
	}
	return skillReport{}, false
}

// accounts is the same for its accounts.
func (m *mirror) accounts(node uuid.UUID) (accountReport, bool) {
	if w := m.worker(node); w != nil {
		return w.accounts.last(), true
	}
	return accountReport{}, false
}

// close ends every worker and waits for them, so that the store can be closed.
func (m *mirror) close() {
	m.mu.Lock()
	m.closed = true
	m.mu.Unlock()
	m.stop()
	m.wg.Wait()
}

// nodeWorker compares one node for as long as one attachment of it lasts.
type nodeWorker struct {
	store *hubstore.Store
	node  *remote
	// gone is closed when the attachment this is for has ended.
	gone   <-chan struct{}
	wake   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}

	accounts *accountWorker
	skills   *skillWorker
}

func (w *nodeWorker) run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	asked, wait := true, mirrorRetry
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.gone:
			return
		case <-w.wake:
			asked = true
		case <-timer.C:
		}
		if w.over(ctx) {
			return // Several may have been ready.
		}
		if w.compare(ctx, asked) {
			wait = mirrorRetry
			timer.Reset(mirrorInterval)
		} else {
			timer.Reset(wait)
			wait = min(2*wait, mirrorInterval)
		}
		asked = false
	}
}

// compare is one pass over the node. It reports whether it got through, rather
// than having to be tried again soon. asked is whether something happened, as
// opposed to time having passed.
func (w *nodeWorker) compare(ctx context.Context, asked bool) bool {
	// Accounts first: they are small, and a skill may take minutes. What one kind
	// runs into is no reason not to bring the other.
	accounts := w.accounts.compare(ctx, asked)
	if w.over(ctx) {
		return false
	}
	return w.skills.compare(ctx, asked) && accounts
}

// over reports that there is no node to talk to any more. A call that fails then
// says nothing about the node.
func (w *nodeWorker) over(ctx context.Context) bool {
	select {
	case <-w.gone:
		return true
	default:
		return ctx.Err() != nil
	}
}

// nodeReport is what is known of a node as a whole, as far as one kind of thing
// goes.
type nodeReport[T any] struct {
	// checked is whether the node has answered since it attached.
	checked bool
	// outdated is a node whose Manager does not have this kind, or not all of
	// what is needed to bring it.
	outdated bool
	err      string
	// holds is what the node has of it.
	holds []T
}

// kindWorker is a worker's part for one kind of thing.
type kindWorker[T any] struct {
	*nodeWorker
	// what is the kind in words, for the log.
	what string
	list func(context.Context) ([]T, error)
	// settleAll brings what the owner has of it to the node, which holds this.
	// again is whether something moved underneath it.
	settleAll func(ctx context.Context, holds []T, asked bool) (again bool, err error)

	mu     sync.Mutex
	report nodeReport[T]
}

// last is what was last found.
func (k *kindWorker[T]) last() nodeReport[T] {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.report
}

func (k *kindWorker[T]) found(change func(*nodeReport[T])) {
	k.mu.Lock()
	defer k.mu.Unlock()
	change(&k.report)
}

func (k *kindWorker[T]) compare(ctx context.Context, asked bool) bool {
	holds, err := k.list(ctx)
	if err == nil {
		k.found(func(r *nodeReport[T]) { r.checked, r.holds = true, holds })
		var again bool
		if again, err = k.settleAll(ctx, holds, asked); err == nil {
			k.ended("", false)
			return !again
		}
	}
	if k.over(ctx) || errors.Is(err, attach.ErrNotAttached) {
		return false
	}
	if connect.CodeOf(err) == connect.CodeUnimplemented {
		// Nothing to try again soon: it takes an update of the node, which is
		// noticed at the next turn or when it attaches again.
		k.ended("", true)
		return true
	}
	k.ended(brief(err), false)
	return false
}

// ended records how a pass ended, and logs it if that is news.
func (k *kindWorker[T]) ended(message string, outdated bool) {
	k.mu.Lock()
	news := message != k.report.err || outdated != k.report.outdated
	k.report.err, k.report.outdated = message, outdated
	if outdated {
		k.report.checked, k.report.holds = true, nil
	}
	k.mu.Unlock()
	switch {
	case !news:
	case outdated:
		log.Printf("cxz web: node %s: its Manager is too old to be brought %s", k.node.ID, k.what)
	case message != "":
		log.Printf("cxz web: node %s: %s: %s", k.node.ID, k.what, message)
	}
}

// errHeldChanged is a node that does not hold what the pass saw any more.
var errHeldChanged = errors.New("what the node holds changed meanwhile")

// moved reports that a thing could not be settled only because something changed
// underneath, at the hub or on the node. The next pass sees how it is by then.
func moved(err error) bool {
	return errors.Is(err, hubstore.ErrStale) || errors.Is(err, errHeldChanged)
}

// refused sorts what a node answered a change with. nil is that the node does not
// take this one thing, which is no reason not to go on with the others. Anything
// else ends either the thing, see [moved], or the pass: it is about the node.
func (w *nodeWorker) refused(ctx context.Context, err error) error {
	if w.over(ctx) || errors.Is(err, attach.ErrNotAttached) {
		return err
	}
	switch connect.CodeOf(err) {
	case connect.CodeAlreadyExists, connect.CodeAborted, connect.CodeNotFound:
		return errHeldChanged
	case connect.CodeInvalidArgument, connect.CodeFailedPrecondition, connect.CodeResourceExhausted, connect.CodeInternal, connect.CodeUnknown, connect.CodeDeadlineExceeded:
		return nil
	}
	return err
}

// brief is an error to keep and to show. Its words may be the node's.
func brief(err error) string {
	message := err.Error()
	var wire *connect.Error
	if errors.As(err, &wire) {
		message = wire.Message()
	}
	message = strings.ToValidUTF8(message, "?")
	if r := []rune(message); len(r) > 300 {
		message = string(r[:300]) + "…"
	}
	return message
}

// maxNodeAnswer is how much of a node's answer the hub reads; a skill it gives
// may be more, see [maxNodeSkill].
const maxNodeAnswer = 4 << 20

// nodeClient is what the hub itself asks a node with, over the connection the
// node opened. It has none of the timeout of [hubClient], which is for asking
// about a sign-in: each [call] has its own.
func nodeClient(r *remote) *http.Client {
	return &http.Client{Transport: r.slot, CheckRedirect: r.client.CheckRedirect}
}

func call[Req, Res any](ctx context.Context, c *connect.Client[Req, Res], limit time.Duration, req *Req) (*Res, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	res, err := c.CallUnary(ctx, connect.NewRequest(req))
	if err != nil {
		return nil, err
	}
	return res.Msg, nil
}
