package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/kube"
	"github.com/lesomnus/cxz/internal/projectspec"
)

// A project pod's runtime is the manager's image at the moment the pod was
// made: the tools init container copies cxz out of it. The manager itself is
// never updated by cxz on Kubernetes -- its version is the image tag of its
// Deployment, which is the deployment's to change -- but once it has been, the
// pods it made earlier still run the previous runtime. Carrying that change
// down to them is a controller's work, the way a Deployment replaces its pods
// when its template changes: the version was declared by a person, cxz only
// propagates it.
//
// A pod is replaced when every session in it has been idle for the update
// idle period, under the runtime's maintenance lease so nothing starts in
// between, and the sessions that were running are resumed afterwards. A pod
// whose runtime speaks another protocol is replaced without waiting: the
// manager cannot be relied on to talk to it. "manual" leaves both to a person
// and only reports them.

const (
	rolloutIdle   = "idle"
	rolloutManual = "manual"

	annotationRevision = "cxz.revision"
	annotationProtocol = "cxz.protocol"
)

// kubeRolloutInterval is how often outdated pods are looked for; a refusal
// (sessions not idle) is simply tried again on the next pass.
var kubeRolloutInterval = time.Minute

type runtimeAge int

const (
	runtimeCurrent runtimeAge = iota
	// runtimeOutdated is an older manager's runtime that this one still talks to.
	runtimeOutdated
	// runtimeIncompatible is a runtime of another protocol.
	runtimeIncompatible
)

// kubeRuntimeAge compares a pod's runtime with this manager's. The tools image
// is what the runtime was copied from, by digest when the node reported one;
// a pod made before the protocol annotation existed is taken to speak this
// protocol, as every runtime so far has.
func (m *Manager) kubeRuntimeAge(pod *kubePod) runtimeAge {
	if pod == nil {
		return runtimeCurrent
	}
	if v, ok := pod.Metadata.Annotations[annotationProtocol]; ok && v != strconv.Itoa(cxzupdate.Protocol) {
		return runtimeIncompatible
	}
	for _, c := range pod.Spec.InitContainers {
		if c.Name == "tools" && c.Image != m.kubeSettings.ToolsImage {
			return runtimeOutdated
		}
	}
	return runtimeCurrent
}

// RunKubeRollout replaces outdated project pods, and brings those in step with
// their resources that a person asked it for, for as long as ctx lasts.
func (m *Manager) RunKubeRollout(ctx context.Context) {
	if m.kube == nil {
		return
	}
	tick := time.NewTicker(kubeRolloutInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		m.kubeRolloutStep(ctx, time.Now(), kubeProbe{ask: m.kubeMaintenance, running: m.kubeRunning}, kubeProbe{ask: m.kubeIdle, running: m.kubeRunning})
	}
}

// kubeRolloutStep replaces at most one pod, so a manager update does not
// restart every project at once. update and idle say when one may be replaced:
// nobody asked for an update of this project now, and it closes terminals as on
// Docker; what a person asked for when it is idle waits for those too.
func (m *Manager) kubeRolloutStep(ctx context.Context, now time.Time, update, idle kubeProbe) {
	all, err := m.all(ctx)
	if err != nil {
		return
	}
	for _, p := range all {
		replaced, err := m.kubeReconcile(ctx, p, now, idle)
		if err != nil {
			fmt.Fprintf(os.Stderr, "apply resources: project %s: %v\n", p.Name, err)
		}
		// "manual" is about what cxz decides by itself, and not about the above.
		if !replaced && m.kubeSettings.RuntimeRollout != rolloutManual {
			if replaced, err = m.kubeRollout(ctx, p, update); err != nil {
				fmt.Fprintf(os.Stderr, "runtime rollout: project %s: %v\n", p.Name, err)
			}
		}
		if replaced {
			return
		}
	}
}

// kubeRollout replaces p's pod when it runs an older runtime and may be
// replaced now. It reports whether it replaced it; a refusal because the
// project is busy is not an error.
func (m *Manager) kubeRollout(ctx context.Context, p *Project, probe kubeProbe) (bool, error) {
	lock := m.projectLock(p.ID)
	if !tryLockFor(lock, time.Second) {
		return false, nil // someone is starting, stopping or building it
	}
	defer lock.Unlock()
	p, err := m.resolve(ctx, p.ID)
	if err != nil {
		return false, err
	}
	pod, err := m.kubePod(ctx, p)
	if err != nil || pod == nil {
		return false, err
	}
	r := kubeReplacement{event: "RuntimeReplaced", action: "prepare", probe: probe}
	why := "its runtime is an older cxz than the manager"
	switch m.kubeRuntimeAge(pod) {
	case runtimeCurrent:
		return false, nil
	case runtimeIncompatible:
		r.action, why = "prepare-force", "its runtime speaks another cxz protocol"
	}
	from := pod.Metadata.Annotations[annotationRevision]
	if from == "" {
		from = "an earlier build"
	}
	r.message = fmt.Sprintf("cxz replaced project %s's pod: %s (runtime %s, manager %s)", p.Name, why, from, cxzupdate.Current().Revision)
	return m.kubeReplace(ctx, p, r)
}

// kubeReplacement is why and how a pod is made again.
type kubeReplacement struct {
	// event and message are what is recorded of it in the cluster.
	event, message string
	// action is "prepare", which an idle project agrees to, or "prepare-force".
	action string
	probe  kubeProbe
	// before is set when the pod is replaced for its resources: those it has,
	// which it gets again when none can be made with the others.
	before *resourceMaps
}

// kubeReplace makes p's pod again, under the project's lock. The volume stays,
// the sessions that were running run again afterwards, and a session stopped by
// a person stays stopped. It reports whether it did; a project that is not idle
// is not an error.
func (m *Manager) kubeReplace(ctx context.Context, p *Project, r kubeReplacement) (bool, error) {
	pod, err := m.kubePod(ctx, p)
	if err != nil || pod == nil || !pod.ready() {
		return false, err
	}
	running, unknown := r.probe.running(ctx, p)
	// The lease closes admission until the pod is gone, so no turn starts
	// between the check and the replacement.
	tx := core.ID()
	h, err := r.probe.ask(ctx, p, r.action, tx)
	if err != nil || !h.Ready {
		return false, nil // not idle yet; the next pass asks again
	}
	if unknown != nil {
		// One that is replaced for not being understood cannot be asked.
		running = map[string]bool{}
		for id := range h.Sessions {
			running[id] = true
		}
	}
	// Recorded first, as for a sleep: a manager that dies in between finds a
	// project that is woken to its sessions, and a message that is sent to one
	// meanwhile waits for it.
	was := *p
	p.Asleep, p.Error = sleepWith(h.Sessions, running), ""
	p.Job.State, p.Job.Step, p.Job.UpdatedAt = "running", "pod", p.Asleep.Since
	if err = m.save(ctx, p); err != nil {
		_, release := r.probe.ask(ctx, p, "release", tx)
		return false, errors.Join(err, release)
	}
	m.kubeEvent(ctx, p, r.event, r.message)
	if err = m.kubeDeletePod(ctx, p); err != nil {
		late := context.WithoutCancel(ctx)
		if pod, look := m.kubePod(late, p); look == nil && pod != nil && pod.ready() {
			// It was refused, and the pod goes on as if nothing had been asked.
			p.Asleep, p.Error, p.Job = nil, was.Error, was.Job
			_, release := r.probe.ask(late, p, "release", tx)
			return false, errors.Join(err, release, m.save(late, p))
		}
		return false, m.kubeReplaceFailed(ctx, p, err)
	}
	unfit := ""
	if err = m.kubeUp(ctx, p); err != nil && r.before != nil && ctx.Err() == nil {
		refused := err
		if err = m.kubeDeletePod(ctx, p); err == nil { // one that ran and failed is still there
			err = m.kubeUpWith(ctx, p, r.before)
		}
		if err == nil {
			unfit = "no pod could be started with the CPU and memory that were asked for, so the project has those it had before: " + strings.Join(strings.Fields(refused.Error()), " ")
		} else {
			err = refused
		}
	}
	if err != nil {
		return false, m.kubeReplaceFailed(ctx, p, err)
	}
	p.Asleep, p.Error = nil, ""
	p.Job.State, p.Job.Step, p.Job.UpdatedAt = "complete", "ready", time.Now().UnixMilli()
	if unfit != "" {
		m.kubeEvent(ctx, p, "ResourcesNotApplied", "project "+p.Name+": "+unfit)
		p.notice(stepResources, unfit)
	}
	if err = m.save(ctx, p); err != nil {
		return true, err
	}
	// Their agent CLIs are refreshed, as a start does.
	for _, agent := range m.kubeResume(ctx, p, sleepWith(h.Sessions, running).Sessions) {
		go m.kubePrepareAgent(p.ID, agent)
	}
	return true, nil
}

// kubeReplaceFailed records a replacement that left the project without a pod.
// It was idle, and now it is down: using it tries again.
func (m *Manager) kubeReplaceFailed(ctx context.Context, p *Project, err error) error {
	p.Error = err.Error()
	p.Job.State, p.Job.UpdatedAt = "failed", time.Now().UnixMilli()
	return errors.Join(err, m.save(context.WithoutCancel(ctx), p))
}

// kubeMaintenance asks the project runtime's maintenance endpoint, as the
// Docker backend's ContainerHealth does through docker exec.
func (m *Manager) kubeMaintenance(ctx context.Context, p *Project, action, tx string) (cxzupdate.Health, error) {
	var h cxzupdate.Health
	args := []string{"--user", p.RemoteUser, p.ContainerID, kube.RuntimeBinary, "_maintenance", projectspec.StateDir, action, tx}
	b, err := m.containerCommand(ctx, args...).Output()
	if err != nil {
		return h, err
	}
	return h, json.Unmarshal(b, &h)
}

// kubeEvent records what cxz did to a project's pod where `kubectl describe`
// and `kubectl get events` show it. An event that cannot be written is not a
// reason to stop.
func (m *Manager) kubeEvent(ctx context.Context, p *Project, reason, message string) {
	name := m.kubeResource(p)
	now := time.Now().UTC().Format(time.RFC3339)
	event := map[string]any{
		"apiVersion": "v1", "kind": "Event",
		"metadata":       map[string]any{"name": fmt.Sprintf("%s.%x", name, time.Now().UnixNano()), "labels": m.kubeLabels(p)},
		"involvedObject": map[string]any{"kind": "Pod", "name": name, "namespace": m.kube.Namespace()},
		"reason":         reason, "message": message, "type": "Normal",
		"source":         map[string]any{"component": "cxz"},
		"firstTimestamp": now, "lastTimestamp": now, "count": 1,
	}
	if err := m.kube.Apply(ctx, m.kube.Path("events", event["metadata"].(map[string]any)["name"].(string)), event, nil); err != nil {
		fmt.Fprintf(os.Stderr, "kubernetes event %s: %v\n", reason, err)
	}
}
