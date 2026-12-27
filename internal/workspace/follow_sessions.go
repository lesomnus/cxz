package workspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"google.golang.org/grpc"
	"google.golang.org/grpc/keepalive"
)

// A runtime sees its sessions' journals and the manager does not, so what a
// session is doing, and what it waits for, reaches the manager from there. The
// periodic sweep (Sessions) alone was up to 30 seconds late with it. So the
// manager keeps one stream open to every running runtime, on which the runtime
// says what changed; nothing is asked again while nothing happens. The sweep
// stays, for whatever a stream missed.

const (
	// A runtime that went away, or whose project was just changed, is likely to
	// be back soon and is looked for often, for a while. Any other is not: each
	// attempt asks Docker or Kubernetes where the runtime is.
	followRetryFirst = 250 * time.Millisecond
	followRetryMost  = time.Second
	followEager      = time.Minute
	followIdle       = 30 * time.Second
	// A node that is gone ends no connection. A gRPC server refuses to be asked
	// more often than every five minutes.
	followKeepalive = 6 * time.Minute
)

// follows is a follower for every project that may have a runtime. The zero
// value has none and starts none.
type follows struct {
	mu    sync.Mutex
	start func(id string, changed <-chan struct{})
	by    map[string]chan struct{}
}

// project says that a project was saved: one nobody follows is followed, and
// the follower of any other looks at it again.
func (f *follows) project(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.start == nil {
		return
	}
	ch := f.by[id]
	if ch == nil {
		ch = make(chan struct{}, 1)
		f.by[id] = ch
		f.start(id, ch)
		return
	}
	select {
	case ch <- struct{}{}:
	default:
	}
}

// leave reports whether a follower may end. One whose project was saved since
// it last looked may not.
func (f *follows) leave(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	select {
	case <-f.by[id]:
		return false
	default:
		delete(f.by, id)
		return true
	}
}

// FollowSessions tells save what the sessions of every project are doing, as
// their runtimes say it, for as long as ctx lasts. A runtime begins with all its
// sessions, so what changed while it could not be heard is told too. save is
// called for one session of a project at a time.
func (m *Manager) FollowSessions(ctx context.Context, save func(context.Context, *api.Session) error) error {
	var wg sync.WaitGroup
	m.follows.mu.Lock()
	m.follows.by = map[string]chan struct{}{}
	m.follows.start = func(id string, changed <-chan struct{}) {
		wg.Go(func() { m.followProject(ctx, id, changed, save) })
	}
	m.follows.mu.Unlock()
	// After that, so that a project saved meanwhile is not missed.
	all, err := m.all(ctx)
	for _, p := range all {
		m.follows.project(p.ID)
	}
	if err == nil {
		<-ctx.Done()
	}
	m.follows.mu.Lock()
	m.follows.start = nil
	m.follows.mu.Unlock()
	wg.Wait()
	return err
}

func (m *Manager) followProject(ctx context.Context, id string, changed <-chan struct{}, save func(context.Context, *api.Session) error) {
	var eager time.Time
	wait := followRetryFirst
	reported := ""
	for ctx.Err() == nil {
		began := time.Now()
		heard, err := m.followRuntime(ctx, id, changed, save)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errNothingToFollow) {
			if m.follows.leave(id) {
				return
			}
			continue
		}
		if heard {
			eager = time.Now().Add(followEager)
			if time.Since(began) > followRetryMost {
				wait = followRetryFirst
			}
		}
		var absent *runtimeAbsentError
		if errors.As(err, &absent) {
			if reported != "" && reported != "absent" {
				// Its sessions ended with it, which only a sweep records.
				m.woken()
			}
			reported = "absent"
		} else if heard {
			reported = "heard"
		} else if text := err.Error(); time.Now().After(eager) && reported != text {
			fmt.Fprintf(os.Stderr, "project %s: cannot follow its sessions, their states may be up to 30s late: %v\n", id, err)
			reported = text
		}
		pause := followIdle
		if time.Now().Before(eager) {
			pause = wait
			wait = min(2*wait, followRetryMost)
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
		case <-timer.C:
		case <-changed:
			eager = time.Now().Add(followEager)
			wait = followRetryFirst
		}
		timer.Stop()
	}
}

// errNothingToFollow is a project that is gone, or that has no container.
var errNothingToFollow = errors.New("nothing to follow")

// errRuntimeChanged ends the stream of a runtime that may have been replaced.
var errRuntimeChanged = errors.New("the project was started, stopped or changed")

// runtimeIdentity is what a stream belongs to: with any of it changed, the project may
// have another runtime, which the old stream need not notice.
type runtimeIdentity struct {
	container, network, token, step string
	attempt                         uint64
	asleep                          bool
}

func (m *Manager) projectToFollow(ctx context.Context, id string) (*Project, runtimeIdentity, error) {
	all, err := m.all(ctx)
	if err != nil {
		return nil, runtimeIdentity{}, err
	}
	for _, p := range all {
		if p.ID == id && p.ContainerID != "" {
			return p, runtimeIdentity{p.ContainerID, p.Network, p.Token, p.Job.Step, p.Job.Attempt, p.Asleep != nil}, nil
		}
	}
	return nil, runtimeIdentity{}, errNothingToFollow
}

// followRuntime follows one connection to the project's runtime until it ends.
// It reports whether the runtime said anything.
func (m *Manager) followRuntime(ctx context.Context, id string, changed <-chan struct{}, save func(context.Context, *api.Session) error) (heard bool, err error) {
	p, was, err := m.projectToFollow(ctx, id)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	find, found := context.WithTimeout(ctx, sessionSweepTimeout)
	conn, client, err := m.client(find, p, grpc.WithKeepaliveParams(keepalive.ClientParameters{Time: followKeepalive, Timeout: 20 * time.Second}))
	found()
	if err != nil {
		return false, err
	}
	defer conn.Close()
	watching := make(chan struct{})
	defer func() { cancel(nil); <-watching }()
	go func() {
		defer close(watching)
		for {
			select {
			case <-ctx.Done():
				return
			case <-changed:
				if _, now, err := m.projectToFollow(ctx, id); err != nil || now != was {
					cancel(errRuntimeChanged)
					return
				}
			}
		}
	}()
	err = client.(*resourceclient.Client).FollowSessions(ctx, func(s *api.Session) error {
		heard = true
		s.ProjectId = id
		return save(ctx, s)
	})
	if cause := context.Cause(ctx); cause != nil {
		err = cause
	}
	return heard, err
}
