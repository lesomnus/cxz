package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc"
)

// How long one project runtime has to list its sessions in a sweep. Projects
// are asked at once, so this is also about how long a sweep can take.
var sessionSweepTimeout = 5 * time.Second

// How long a runtime that could not be asked keeps its sessions' last known
// states. A loaded host makes a runtime miss a deadline, or Docker fail to say
// where it is, for a while; that is not its sessions stopping, and reporting it
// as such hides them from any view that leaves out stopped sessions. A runtime
// silent for longer than this is treated as gone.
var slowRuntimeGrace = 5 * time.Minute

// runtimeAbsentError marks a failure to reach a runtime that is an observation:
// its container or pod was looked for and is not there, or is not running.
// Every other failure means only that the runtime could not be asked.
type runtimeAbsentError struct{ err error }

func (e *runtimeAbsentError) Error() string { return e.err.Error() }
func (e *runtimeAbsentError) Unwrap() error { return e.err }

type sweepAnswer struct {
	project *Project
	// unanswered is why the runtime did not list its sessions, if it did not.
	unanswered error
	// err fails the whole sweep.
	err error
}

// Sessions asks every project runtime for its sessions, all at once.
func (m *Manager) Sessions(ctx context.Context) (*api.SessionList, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	all, e := m.all(ctx)
	if e != nil {
		return nil, e
	}
	answers := make([]sweepAnswer, len(all))
	var wg sync.WaitGroup
	for i, p := range all {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i] = m.sweepProject(ctx, p)
		}()
	}
	wg.Wait()
	if m.slowSince == nil {
		m.slowSince = map[string]time.Time{}
	}
	if m.runtimeGone == nil {
		m.runtimeGone = map[string]bool{}
	}
	now := time.Now()
	out := &api.SessionList{}
	for _, a := range answers {
		if a.err != nil {
			return nil, a.err
		}
		p := a.project
		m.noteSweep(p, a.unanswered, now)
		if m.runtimeGone[p.ID] {
			interrupt(p)
		}
		out.Sessions = append(out.Sessions, p.Sessions...)
	}
	if c, err := m.auxiliaryController(); err == nil {
		for _, v := range out.Sessions {
			if title, e := c.Title(v.Id); e == nil && title.Text != "" {
				v.Title = title.Text
			}
		}
	}
	return out, nil
}

// noteSweep decides whether a project's runtime is gone, from how it answered
// this sweep and the ones before. Clients sweep often, so it logs changes
// rather than every failure. The caller holds mu.
func (m *Manager) noteSweep(p *Project, unanswered error, now time.Time) {
	if unanswered == nil {
		delete(m.slowSince, p.ID)
		delete(m.runtimeGone, p.ID)
		return
	}
	var absent *runtimeAbsentError
	if errors.As(unanswered, &absent) {
		delete(m.slowSince, p.ID)
		if !m.runtimeGone[p.ID] {
			fmt.Fprintf(os.Stderr, "project %s: no runtime is running; reporting its sessions as interrupted: %v\n", p.ID, unanswered)
		}
		m.runtimeGone[p.ID] = true
		return
	}
	// A runtime already known to be gone stays gone: failing to look again is
	// no reason to report its sessions as running.
	since, seen := m.slowSince[p.ID]
	if !seen {
		since = now
		m.slowSince[p.ID] = now
		fmt.Fprintf(os.Stderr, "project %s: could not list the runtime's sessions; keeping their last known states for up to %s: %v\n", p.ID, slowRuntimeGrace, unanswered)
	}
	if !m.runtimeGone[p.ID] && now.Sub(since) >= slowRuntimeGrace {
		fmt.Fprintf(os.Stderr, "project %s: runtime did not answer for %s; reporting its sessions as interrupted: %v\n", p.ID, now.Sub(since).Round(time.Second), unanswered)
		m.runtimeGone[p.ID] = true
	}
}

// sweepProject refreshes one project's sessions from its runtime. A project
// another operation holds answers with what it last recorded.
func (m *Manager) sweepProject(ctx context.Context, p *Project) sweepAnswer {
	lock := m.projectLock(p.ID)
	if !lock.TryLock() {
		return sweepAnswer{project: p}
	}
	defer lock.Unlock()
	latest, err := m.resolve(ctx, p.ID)
	if err != nil {
		return sweepAnswer{err: err}
	}
	p = latest
	dial := m.sweepClient
	if dial == nil {
		dial = func(ctx context.Context, p *Project) (*grpc.ClientConn, api.SessionsClient, error) {
			return m.client(ctx, p)
		}
	}
	c, client, e := dial(ctx, p)
	var list *api.SessionList
	if e == nil {
		q, cancel := context.WithTimeout(ctx, sessionSweepTimeout)
		list, e = client.List(q, &api.Empty{})
		cancel()
		if c != nil {
			c.Close()
		}
	}
	if e != nil {
		return sweepAnswer{project: p, unanswered: e}
	}
	for _, s := range list.Sessions {
		s.ProjectId = p.ID
	}
	before, _ := json.Marshal(p.Sessions)
	after, _ := json.Marshal(list.Sessions)
	p.Sessions = list.Sessions
	// The answer is also the proof that whatever the last attempt
	// recorded as broken is not broken now.
	if p.settle() || string(before) != string(after) {
		if e = m.save(ctx, p); e != nil {
			return sweepAnswer{err: e}
		}
	}
	return sweepAnswer{project: p}
}

// interrupt reports what a gone runtime's sessions are: not running. One that
// never ran had nothing to interrupt.
func interrupt(p *Project) {
	for _, s := range p.Sessions {
		if s.State != "stopped" && s.State != "failed" && s.State != "created" {
			s.State = "interrupted"
		}
		s.Pending = nil
	}
}
