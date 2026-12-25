package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/kube"
	"github.com/lesomnus/cxz/internal/projectspec"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// An idle project gives its CPU and memory back to the cluster: its pod is
// deleted and its volume kept, as for a stop, but the project is asleep rather
// than stopped. Using it starts the pod again and resumes the sessions that
// were running.
//
// Whether it is idle is the question a runtime update asks (kube_rollout.go),
// and the same lease closes admission between the answer and the deletion. In
// addition nobody may be using the pod directly, through a terminal or a
// command; an update cannot see those.
//
// Using it is doing something: sending a message, resuming or creating a
// session, opening a terminal, starting the project. Reading is not. A browser
// tab keeps reading, and reconnects when it is cut off, so if that counted, a
// forgotten tab would undo every sleep within seconds.

// KubeSleep is what a sleeping project is woken to.
type KubeSleep struct {
	Since int64 // Unix milliseconds
	// Sessions are those that were running, and the run each was in.
	Sessions map[string]string
}

const (
	idleStopNever = "never"
	// stepAsleep is what a sleeping project reports as its provision step, to
	// tell it from one a person stopped. Its container state is the same.
	stepAsleep = "asleep"
)

// idleStopLeast keeps a typing mistake from putting a project to sleep between
// two messages.
const idleStopLeast = time.Minute

// kubeIdleInterval is how often projects are asked whether they are idle.
var kubeIdleInterval = time.Minute

// parseIdleStop reads an idle_stop setting. Zero is never.
func parseIdleStop(s string) (time.Duration, error) {
	if s == "" || s == idleStopNever {
		return 0, nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < idleStopLeast {
		return 0, fmt.Errorf("idle_stop: %q is neither a duration of at least %s, such as 30m, nor %q", s, idleStopLeast, idleStopNever)
	}
	return d, nil
}

// kubeIdleStop is how long p may be idle. Both settings were checked when they
// were read.
func (m *Manager) kubeIdleStop(p *Project) time.Duration {
	s := m.kubeSettings.IdleStop
	if p.Kube != nil && p.Kube.IdleStop != "" {
		s = p.Kube.IdleStop
	}
	d, _ := parseIdleStop(s)
	return d
}

// kubeProbe is what the idle loop asks of a project's runtime. It is a value
// because a test has no pod to ask.
type kubeProbe struct {
	// ask reports whether the project is idle; "prepare" also holds the lease.
	ask func(ctx context.Context, p *Project, action, tx string) (cxzupdate.Health, error)
	// running are the sessions that have an agent.
	running func(ctx context.Context, p *Project) (map[string]bool, error)
}

// RunKubeIdle puts idle projects to sleep for as long as ctx lasts.
func (m *Manager) RunKubeIdle(ctx context.Context) {
	if m.kube == nil {
		return
	}
	tick := time.NewTicker(kubeIdleInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		m.kubeIdleStep(ctx, time.Now(), kubeProbe{ask: m.kubeIdle, running: m.kubeRunning})
	}
}

// kubeIdleStep asks every project that may sleep, and puts to sleep those that
// have been idle for long enough. The time counts from the first pass that
// found it idle, so a manager that restarts counts again.
func (m *Manager) kubeIdleStep(ctx context.Context, now time.Time, probe kubeProbe) {
	all, err := m.all(ctx)
	if err != nil {
		return
	}
	since := map[string]time.Time{}
	defer func() { m.idleSince = since }()
	for _, p := range all {
		limit := m.kubeIdleStop(p)
		if limit == 0 || p.Asleep != nil || p.ContainerID == "" {
			continue
		}
		if pod, err := m.kubePod(ctx, p); err != nil || pod == nil || !pod.ready() {
			continue
		}
		// One that cannot say it is idle is not. That includes a runtime from
		// before it could be asked, until it is replaced.
		if h, err := probe.ask(ctx, p, "status", core.ID()); err != nil || !h.Ready {
			continue
		}
		first, seen := m.idleSince[p.ID]
		if !seen {
			first = now
		}
		since[p.ID] = first
		if now.Sub(first) < limit {
			continue
		}
		delete(since, p.ID)
		if err := m.kubeSleep(ctx, p, limit, probe); err != nil {
			fmt.Fprintf(os.Stderr, "idle project %s: %v\n", p.Name, err)
		}
	}
}

// kubeSleep deletes the pod of an idle project. A project that turns out not to
// be idle is left alone, which is not an error.
func (m *Manager) kubeSleep(ctx context.Context, p *Project, limit time.Duration, probe kubeProbe) error {
	lock := m.projectLock(p.ID)
	if !tryLockFor(lock, time.Second) {
		return nil // someone is starting, stopping or building it
	}
	defer lock.Unlock()
	p, err := m.resolve(ctx, p.ID)
	if err != nil {
		return err
	}
	if p.Asleep != nil || p.ContainerID == "" {
		return nil
	}
	// A session whose agent is not running is not started by a wake.
	running, err := probe.running(ctx, p)
	if err != nil {
		return err
	}
	tx := core.ID()
	h, err := probe.ask(ctx, p, "prepare", tx)
	if err != nil || !h.Ready {
		return nil
	}
	asleep := &KubeSleep{Since: time.Now().UnixMilli(), Sessions: map[string]string{}}
	for id, run := range h.Sessions {
		if running[id] {
			asleep.Sessions[id] = run
		}
	}
	// Recorded first: a manager that dies in between finds a project that is
	// asleep, and not one whose sessions nobody will resume.
	p.Asleep, p.Error = asleep, ""
	p.Job.State, p.Job.Step, p.Job.UpdatedAt = "complete", stepAsleep, asleep.Since
	if err = m.save(ctx, p); err != nil {
		return err
	}
	m.kubeEvent(ctx, p, "ProjectAsleep", fmt.Sprintf("cxz deleted project %s's pod: it has been idle for %s; using the project starts it again", p.Name, limit))
	if err = m.kubeDeletePod(ctx, p); err == nil {
		return nil
	}
	pod, look := m.kubePod(context.WithoutCancel(ctx), p)
	if look != nil || pod == nil || !pod.ready() {
		return err // on its way out
	}
	// It was refused, and the pod goes on as if nothing had been asked of it.
	p.Asleep = nil
	p.Job.Step = "ready"
	_, release := probe.ask(ctx, p, "release", tx)
	return errors.Join(err, release, m.save(context.WithoutCancel(ctx), p))
}

func (m *Manager) kubeRunning(ctx context.Context, p *Project) (map[string]bool, error) {
	conn, client, err := m.client(ctx, p)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	list, err := m.sessions(ctx, client)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, s := range list.Sessions {
		out[s.Id] = liveSession(s)
	}
	return out, nil
}

// kubeIdle asks in the pod whether it is idle; see kube.Execs for what counts
// beside the sessions. With "prepare" a yes holds the lease.
func (m *Manager) kubeIdle(ctx context.Context, p *Project, action, tx string) (cxzupdate.Health, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var h cxzupdate.Health
	b, err := m.containerCommand(ctx, "--user", p.RemoteUser, p.ContainerID, kube.RuntimeBinary, "_kube-idle", projectspec.StateDir, action, tx).Output()
	if err != nil {
		return h, err
	}
	return h, json.Unmarshal(b, &h)
}

// kubeWake starts the pod of a project that is asleep and resumes its sessions.
// Any other project is left as it is: one a person stopped stays stopped.
// Callers that arrive together wait for the same start, which goes on if they
// leave.
func (m *Manager) kubeWake(ctx context.Context, p *Project) error {
	if m.kube == nil || p.Asleep == nil {
		return nil
	}
	kind := operationKind{name: "wake", limit: provisionLimit, provisions: true}
	_, err := m.operate(ctx, &api.ProjectRequest{}, p.ID, kind, nil, func(ctx context.Context, p *Project) (*api.Receipt, error) {
		if p.Asleep == nil {
			return &api.Receipt{Status: "awake"}, nil
		}
		// What it may do on its node was agreed to when it was started. If that
		// has changed since, a person has to start it.
		return m.kubeStartPod(ctx, p, &api.ProjectRequest{}, answer{})
	})
	return err
}

// kubeResume resumes what was running before the project slept, under the
// project's lock. A session that does not come back is a session to resume by
// hand, and not a project that failed to start.
func (m *Manager) kubeResume(ctx context.Context, p *Project, sessions map[string]string) {
	for id, run := range sessions {
		if _, err := m.resumeSession(ctx, p, &api.Control{SessionId: id, RunId: run, ClientId: core.ID()}); err != nil {
			fmt.Fprintf(os.Stderr, "project %s: resume session %s after sleeping: %v\n", p.Name, id, err)
		}
	}
	m.woken()
}

func (m *Manager) woken() {
	if m.Woken != nil {
		m.Woken()
	}
}

// ClientForInput is ClientFor for something a person does in a session. It
// wakes the session's project. The run is the caller's, or the one it became:
// waking resumes a session as another run, and the caller could only know the
// one it slept in. Nothing can have been said in between.
func (m *Manager) ClientForInput(ctx context.Context, session, run string) (*grpc.ClientConn, api.SessionsClient, string, error) {
	p, err := m.sessionProject(ctx, session)
	if err != nil || m.kube == nil || p.Asleep == nil {
		conn, client, err := m.ClientFor(ctx, session)
		return conn, client, run, err
	}
	slept, was := p.Asleep.Sessions[session]
	if !was {
		return nil, nil, "", status.Error(codes.FailedPrecondition, "the session is not running and its project is asleep; resume the session first")
	}
	if err = m.kubeWake(ctx, p); err != nil {
		return nil, nil, "", err
	}
	if p, err = m.resolve(ctx, p.ID); err != nil {
		return nil, nil, "", err
	}
	conn, client, err := m.client(ctx, p)
	if err != nil || run != slept {
		return conn, client, run, err
	}
	for {
		v, err := client.Get(ctx, &api.SessionRef{Id: session})
		if err == nil && v.State != "starting" {
			m.woken()
			return conn, client, v.RunId, nil
		}
		select {
		case <-ctx.Done():
			conn.Close()
			return nil, nil, "", status.FromContextError(ctx.Err()).Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// StopAsleep stops a session whose project sleeps, which only means that it is
// not resumed. It reports whether that was the case.
func (m *Manager) StopAsleep(ctx context.Context, session string) (bool, error) {
	if m.kube == nil {
		return false, nil
	}
	p, err := m.sessionProject(ctx, session)
	if err != nil || p.Asleep == nil {
		return false, err
	}
	unlock, err := m.lockProject(ctx, p.ID)
	if err != nil {
		return false, err
	}
	defer unlock()
	if p, err = m.resolve(ctx, p.ID); err != nil || p.Asleep == nil {
		return false, err // woken meanwhile: ask the session
	}
	delete(p.Asleep.Sessions, session)
	return true, m.save(ctx, p)
}
