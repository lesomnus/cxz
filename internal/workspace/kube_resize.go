package workspace

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/kube"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Kubernetes, from 1.33, can give a pod that runs other CPU and memory without
// restarting it. A change a person makes to a project is applied that way where
// it can be, and one that cannot is applied by making the pod again, which cxz
// does only when somebody asked for it.
//
// Nothing about how far it is gets stored. The API server's acceptance is only
// that the pod now asks for the values; the node then gives them, defers them or
// says it never will, and writes that on the pod. A refusal leaves nothing on the
// pod, so whoever wants to know asks again, as a dry run: it is the same answer,
// for the cost of one request, and it is right after the quota was raised, the
// Role was updated or the manager restarted.
//
// Stored is only what cxz goes on doing, Project.Apply. It is there because a
// person changed or applied something, which is how a difference that came from
// the installation's settings is told apart: that one is shown and left alone.

const (
	// applyInPlace sends the values to the pod until it has them.
	applyInPlace = "in_place"
	// applyWhenIdle does too, and makes the pod again once the project is idle
	// where that does not help.
	applyWhenIdle = "when_idle"

	// stepResources is the step of a project whose last failure was to apply
	// its resources.
	stepResources = "resources"

	// annotationLimitRanged names what a LimitRange added to the runtime
	// container when it was resized, such as limits.cpu. Its admission plugin
	// fills in defaults then as it does for a new pod, but writes its own
	// annotation only on that.
	annotationLimitRanged = "cxz.limit-ranged"
)

// resizeMode is what to do about a pod that could be resized.
type resizeMode int

const (
	resizeCheck resizeMode = iota // ask whether it would be accepted
	resizeSend
	resizeLeave // ask nothing
)

// sameResource compares what the API server or a node says of a resource with
// what is wanted. Both round up what they cannot give a part of.
func sameResource(name, a, b string) bool {
	x, ok := parseQuantity(a)
	y, okay := parseQuantity(b)
	if !ok || !okay {
		return a == b
	}
	switch name {
	case "cpu":
		return ceilQuantity(x, 1000).Cmp(ceilQuantity(y, 1000)) == 0
	case "memory":
		return ceilQuantity(x, 1).Cmp(ceilQuantity(y, 1)) == 0
	}
	return x.Cmp(y) == 0
}

func sameResources(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for name, v := range a {
		if w, ok := b[name]; !ok || !sameResource(name, v, w) {
			return false
		}
	}
	return true
}

// resizing is how far a pod is that already asks for what is wanted.
func (p *kubePod) resizing() (api.ProjectResourcesState, string) {
	state, detail := api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IN_PROGRESS, ""
	for _, c := range p.Status.Conditions {
		if c.Status != "True" || c.ObservedGeneration != 0 && c.ObservedGeneration < p.Metadata.Generation {
			continue // about what was asked before
		}
		switch {
		case c.Type == "PodResizePending" && c.Reason == "Infeasible":
			return api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IMPOSSIBLE_ON_NODE, c.Message
		case c.Type == "PodResizePending":
			return api.ProjectResourcesState_PROJECT_RESOURCES_STATE_WAITING_FOR_ROOM, c.Message
		case c.Type == "PodResizeInProgress" && c.Reason == "Error":
			// The kubelet says so itself once it has tried, and tries again.
			detail = c.Message
			if strings.Contains(c.Message, "below current usage") {
				state = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_BELOW_USE
			}
		}
	}
	if detail == "" && !p.reported() {
		detail = "the pod's node does not say what it gives the container; it may be older than Kubernetes 1.33"
	}
	return state, detail
}

// reported is whether the node says what the runtime container has.
func (p *kubePod) reported() bool {
	for _, c := range p.Status.ContainerStatuses {
		if c.Name == runtimeContainer {
			return c.Resources != nil
		}
	}
	return false
}

// kubeQoS is a pod's QoS class by its containers' cpu and memory, as Kubernetes
// decides it.
func kubeQoS(containers []resourceMaps) string {
	some, guaranteed := false, true
	for _, c := range containers {
		for _, name := range kubeEditable {
			request, limit := c.requests[name], c.limits[name]
			has := func(s string) bool { v, ok := parseQuantity(s); return ok && v.Sign() > 0 }
			some = some || has(request) || has(limit)
			if !has(limit) || request != "" && !sameResource(name, request, limit) {
				guaranteed = false
			}
		}
	}
	switch {
	case !some:
		return "BestEffort"
	case guaranteed:
		return "Guaranteed"
	}
	return "Burstable"
}

// needsNew is why a pod cannot be given what is wanted while it runs, or
// nothing. Only its resources count: whether its image or templates are those of
// a new pod is another question, which a resize neither answers nor makes worse.
func (p *kubePod) needsNew(wanted, asks resourceMaps, ranged resourceMaps) string {
	var runtime kubeContainer
	var before, after []resourceMaps
	for _, c := range slices.Concat(p.Spec.InitContainers, p.Spec.Containers) {
		has := containerResources(c.Resources)
		before = append(before, has)
		if c.Name == runtimeContainer {
			runtime = c
			has = resourceMaps{maps.Clone(has.requests), maps.Clone(has.limits)}
			maps.Copy(has.requests, wanted.requests)
			maps.Copy(has.limits, wanted.limits)
		}
		after = append(after, has)
	}
	restarts := map[string]bool{}
	for _, r := range runtime.ResizePolicy {
		restarts[r.ResourceName] = r.RestartPolicy == "RestartContainer"
	}
	for _, list := range []struct {
		name                 string
		wanted, asks, ranged map[string]string
	}{{"requests", wanted.requests, asks.requests, ranged.requests}, {"limits", wanted.limits, asks.limits, ranged.limits}} {
		names := maps.Clone(list.wanted)
		maps.Copy(names, list.asks)
		for _, name := range slices.Sorted(maps.Keys(names)) {
			want, wants := list.wanted[name]
			ask, has := list.asks[name]
			if _, given := list.ranged[name]; given && !wants || wants && has && sameResource(name, want, ask) {
				continue
			}
			switch {
			case !slices.Contains(kubeEditable, name):
				return fmt.Sprintf("%s.%s differs, and only cpu and memory can be changed in a pod that runs", list.name, name)
			case !wants:
				return fmt.Sprintf("%s.%s would be taken away, and a pod that runs can only be given another value", list.name, name)
			case restarts[name]:
				return fmt.Sprintf("the container's resizePolicy restarts it for another %s, which would end its sessions", name)
			}
		}
	}
	// With resources for the pod as a whole the class is not the containers'.
	if a, b := kubeQoS(before), kubeQoS(after); a != b && p.Spec.Resources == nil {
		return fmt.Sprintf("its QoS class would change from %s to %s, which is fixed when a pod is made", a, b)
	}
	return ""
}

// kubeResize asks the API server to change the runtime container's cpu and
// memory, or whether it would. pod then is as the server has it.
func (m *Manager) kubeResize(ctx context.Context, p *Project, pod *kubePod, wanted resourceMaps, dry bool) error {
	resources := map[string]any{}
	for name, values := range map[string]map[string]string{"requests": wanted.requests, "limits": wanted.limits} {
		values = maps.Clone(values)
		maps.DeleteFunc(values, func(name, _ string) bool { return !slices.Contains(kubeEditable, name) })
		if len(values) > 0 {
			resources[name] = values
		}
	}
	path := m.kube.Path("pods", m.kubeResource(p))
	patch := map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": runtimeContainer, "resources": resources}}}}
	var now kubePod
	if err := m.kube.Patch(ctx, path+"/resize", patch, dry, &now); err != nil || dry {
		return err
	}
	_, before := pod.resources()
	_, after := now.resources()
	given := pod.Metadata.Annotations[annotationLimitRanged]
	for _, list := range []struct {
		name                  string
		before, after, wanted map[string]string
	}{{"requests", before.requests, after.requests, wanted.requests}, {"limits", before.limits, after.limits, wanted.limits}} {
		for _, name := range slices.Sorted(maps.Keys(list.after)) {
			if list.before[name] == "" && list.wanted[name] == "" {
				given = strings.TrimPrefix(given+","+list.name+"."+name, ",")
			}
		}
	}
	if given != pod.Metadata.Annotations[annotationLimitRanged] {
		if now.Metadata.Annotations == nil {
			now.Metadata.Annotations = map[string]string{}
		}
		now.Metadata.Annotations[annotationLimitRanged] = given
		if err := m.kube.Patch(ctx, path, map[string]any{"metadata": map[string]any{"annotations": map[string]string{annotationLimitRanged: given}}}, false, nil); err != nil {
			fmt.Fprintf(os.Stderr, "project %s: note what a LimitRange gave its pod: %v\n", p.Name, err)
		}
	}
	*pod = now
	return nil
}

// resizeRefusal is what the API server's refusal of a resize means. Three of
// them are a 403, which only the text and the causes tell apart. One that means
// nothing in particular leaves the pod as different as it was.
func resizeRefusal(err error) (api.ProjectResourcesState, string) {
	var e *kube.Error
	if !errors.As(err, &e) {
		return api.ProjectResourcesState_PROJECT_RESOURCES_STATE_DIFFERS, err.Error()
	}
	says := func(texts ...string) bool {
		return slices.ContainsFunc(texts, func(s string) bool { return strings.Contains(e.Message, s) })
	}
	switch e.Code {
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		if e.Name == "" {
			return api.ProjectResourcesState_PROJECT_RESOURCES_STATE_CLUSTER_TOO_OLD, e.Message
		}
	case http.StatusForbidden:
		switch {
		case says(`cannot patch resource "pods/resize"`):
			return api.ProjectResourcesState_PROJECT_RESOURCES_STATE_NO_PERMISSION, e.Message
		case slices.Contains(e.Causes, "NodeCapacity") || says("node didn't have enough allocatable"):
			return api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IMPOSSIBLE_ON_NODE, e.Message
		}
		return api.ProjectResourcesState_PROJECT_RESOURCES_STATE_REFUSED, e.Message
	case http.StatusUnprocessableEntity:
		if says("QOS Class", "cannot be removed", "only cpu and memory resources are mutable") {
			return api.ProjectResourcesState_PROJECT_RESOURCES_STATE_NEEDS_NEW_POD, e.Message
		}
		return api.ProjectResourcesState_PROJECT_RESOURCES_STATE_REFUSED, e.Message
	}
	return api.ProjectResourcesState_PROJECT_RESOURCES_STATE_DIFFERS, "Kubernetes did not say whether the pod can be given them: " + e.Error()
}

// resourcesSettled is that there is nothing left to apply: the pod has them, or
// there is none and the next one is made with them.
func resourcesSettled(v *api.ProjectResources) bool {
	return v.State == api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IN_STEP || v.State == api.ProjectResourcesState_PROJECT_RESOURCES_STATE_NO_POD
}

func applyOf(p *Project, v *api.ProjectResources) api.ProjectResourcesApply {
	switch {
	case resourcesSettled(v):
	case p.Apply == applyInPlace:
		return api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_IN_PLACE
	case p.Apply == applyWhenIdle:
		return api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_WHEN_IDLE
	}
	return api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_NONE
}

// resizeRetry spaces the attempts at a resize that is refused, which is only
// ever granted after somebody changed something.
type resizeRetry struct {
	wanted string
	at     time.Time
	wait   time.Duration
	state  api.ProjectResourcesState // what it was refused for
}

const resizeRetryMost = 30 * time.Minute

// kubeReconcile brings a pod in step with what a person saved, as far as they
// asked for: it sends a resize that was not accepted yet and, if they chose so,
// makes the pod again when nothing else helps and the project is idle. It reports
// whether it did the latter.
func (m *Manager) kubeReconcile(ctx context.Context, p *Project, now time.Time, probe kubeProbe) (bool, error) {
	due, err := m.kubeReconcileInPlace(ctx, p, now)
	if err != nil || !due {
		return false, err
	}
	// As an operation, so that stopping the project ends the wait for its new
	// pod, as it ends a start. It may have been taken back since it was found due.
	return m.kubeReplaceAs(ctx, p.ID, "prepare", func(p *Project, v *api.ProjectResources) bool {
		return p.Apply == applyWhenIdle && p.Asleep == nil && !resourcesSettled(v)
	}, probe)
}

// kubeReconcileInPlace is the part of kubeReconcile that leaves the pod be. It
// reports whether it is to be made again.
func (m *Manager) kubeReconcileInPlace(ctx context.Context, p *Project, now time.Time) (bool, error) {
	if p.Apply == "" || p.Asleep != nil {
		delete(m.resizes, p.ID)
		return false, nil
	}
	lock := m.projectLock(p.ID)
	if !tryLockFor(lock, time.Second) {
		return false, nil // someone is starting, stopping or building it
	}
	defer lock.Unlock()
	p, err := m.resolve(ctx, p.ID)
	if err != nil || p.Apply == "" || p.Asleep != nil {
		return false, err
	}
	_, _, _, requests, limits := m.kubeProject(p)
	wanted := resourceMaps{requests, limits}.String()
	retry := m.resizes[p.ID]
	if retry.wanted != wanted {
		retry = resizeRetry{wanted: wanted}
	}
	mode := resizeSend
	if now.Before(retry.at) {
		mode = resizeLeave
	}
	v, sent := m.kubeCompare(ctx, p, mode)
	if v.State == api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IN_STEP {
		delete(m.resizes, p.ID)
		p.Apply = ""
		p.retire(stepResources)
		if err = m.save(ctx, p); err == nil {
			m.kubeEvent(ctx, p, "ResourcesApplied", fmt.Sprintf("project %s's pod has the CPU and memory that were asked for, without having been restarted", p.Name))
		}
		return false, err
	}
	state := v.State
	switch state {
	case api.ProjectResourcesState_PROJECT_RESOURCES_STATE_DIFFERS,
		api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IMPOSSIBLE_ON_NODE,
		api.ProjectResourcesState_PROJECT_RESOURCES_STATE_REFUSED,
		api.ProjectResourcesState_PROJECT_RESOURCES_STATE_NO_PERMISSION,
		api.ProjectResourcesState_PROJECT_RESOURCES_STATE_CLUSTER_TOO_OLD,
		api.ProjectResourcesState_PROJECT_RESOURCES_STATE_NEEDS_NEW_POD:
		if mode == resizeLeave {
			if state == api.ProjectResourcesState_PROJECT_RESOURCES_STATE_DIFFERS {
				state = retry.state // nobody was asked now
			}
			break
		}
		retry.wait = min(max(2*retry.wait, kubeRolloutInterval), resizeRetryMost)
		retry.at, retry.state = now.Add(retry.wait), state
		if m.resizes == nil {
			m.resizes = map[string]resizeRetry{}
		}
		m.resizes[p.ID] = retry
	default:
		delete(m.resizes, p.ID)
	}
	return p.Apply == applyWhenIdle && !sent && newPodHelps(state), nil
}

// kubeReplaceAs makes the pod again for its resources, if it still should be, as
// an operation on the project. It reports whether it did.
func (m *Manager) kubeReplaceAs(ctx context.Context, id, action string, should func(*Project, *api.ProjectResources) bool, probe kubeProbe) (bool, error) {
	kind := operationKind{name: "replace", key: action, limit: provisionLimit, provisions: true}
	out, err := m.operate(ctx, &api.ProjectRequest{}, id, kind, nil, func(ctx context.Context, p *Project) (*api.Receipt, error) {
		out := &api.Receipt{}
		v, _ := m.kubeCompare(ctx, p, resizeLeave)
		if !should(p, v) {
			return out, nil
		}
		replaced, err := m.kubeReplace(ctx, p, resourcesReplacement(p, v, action, probe))
		if replaced {
			out.Status = "replaced"
		}
		return out, err
	})
	return out.GetStatus() == "replaced", err
}

// newPodHelps is whether a new pod may get what the one there is does not have.
// What the cluster does not allow it refuses for either.
func newPodHelps(state api.ProjectResourcesState) bool {
	switch state {
	case api.ProjectResourcesState_PROJECT_RESOURCES_STATE_NEEDS_NEW_POD,
		api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IN_PROGRESS,
		api.ProjectResourcesState_PROJECT_RESOURCES_STATE_WAITING_FOR_ROOM,
		api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IMPOSSIBLE_ON_NODE,
		api.ProjectResourcesState_PROJECT_RESOURCES_STATE_BELOW_USE,
		api.ProjectResourcesState_PROJECT_RESOURCES_STATE_NO_PERMISSION,
		api.ProjectResourcesState_PROJECT_RESOURCES_STATE_CLUSTER_TOO_OLD:
		return true
	}
	return false
}

// resourcesReplacement is the replacement of a pod for its resources, asked for
// by a person. What it has now is kept, for if none can be made with the others.
func resourcesReplacement(p *Project, v *api.ProjectResources, action string, probe kubeProbe) kubeReplacement {
	when := "once the project is idle"
	if action == "prepare-force" {
		when = "at once"
	}
	has := func(list *api.ProjectResourceMap) map[string]string {
		out := maps.Clone(list.Running)
		maps.DeleteFunc(out, func(name, _ string) bool { return slices.Contains(list.ClusterSet, name) })
		return out
	}
	return kubeReplacement{
		event: "ResourcesReplaced", action: action, probe: probe,
		message: fmt.Sprintf("cxz replaced project %s's pod to give it the CPU and memory that were saved, as a person asked %s", p.Name, when),
		before:  &resourceMaps{has(v.Requests), has(v.Limits)},
	}
}

// kubeReplaceNow makes the pod again for its resources without waiting for the
// project to be idle.
func (m *Manager) kubeReplaceNow(ctx context.Context, id string, probe kubeProbe) error {
	p, err := m.resolve(ctx, id)
	if err != nil {
		return err
	}
	switch v := m.kubeResources(ctx, p); {
	case resourcesSettled(v):
		return nil
	case v.Problem != "":
		return status.Error(codes.FailedPrecondition, "the pod was not replaced: "+v.Problem)
	case v.State == api.ProjectResourcesState_PROJECT_RESOURCES_STATE_REFUSED:
		return status.Error(codes.FailedPrecondition, "the pod was not replaced, since the cluster would refuse the new one as well: "+v.Detail)
	}
	settled := false
	replaced, err := m.kubeReplaceAs(ctx, id, "prepare-force", func(p *Project, v *api.ProjectResources) bool {
		settled = resourcesSettled(v)
		return !settled
	}, probe)
	if err == nil && !replaced && !settled {
		err = status.Error(codes.Unavailable, "the pod was not replaced: its runtime does not answer, or is being replaced already; stop and start the project instead")
	}
	return err
}

// notice records what a person should know of an operation that otherwise
// succeeded, where they see a failed one; it stays until it is retired, or by
// the next operation.
func (p *Project) notice(step, text string) {
	if p.Error != "" {
		text = p.Error + "\n" + text
	}
	if p.Job.Step != stepResources {
		p.Job.Step = step
	}
	p.Error, p.Job.State, p.Job.UpdatedAt = text, "failed", time.Now().UnixMilli()
}

// retire takes back a notice of a step, but not that a session is to be resumed,
// which is so until it is.
func (p *Project) retire(step string) {
	if p.Job.State != "failed" || p.Job.Step != step {
		return
	}
	lines := slices.DeleteFunc(strings.Split(p.Error, "\n"), func(line string) bool { return !strings.HasPrefix(line, sessionNotice) })
	p.Error, p.Job.UpdatedAt = strings.Join(lines, "\n"), time.Now().UnixMilli()
	if p.Job.Step = "session"; len(lines) == 0 {
		p.Job.State, p.Job.Step = "complete", "ready"
	}
}

// sessionNotice begins the line about a session that was not resumed.
const sessionNotice = "session "

// resumed takes a session that runs again out of the notice about it. It reports
// whether it was in one.
func (p *Project) resumed(session string) bool {
	if p.Job.State != "failed" || p.Job.Step != "session" && p.Job.Step != stepResources {
		return false
	}
	lines := strings.Split(p.Error, "\n")
	left := slices.DeleteFunc(slices.Clone(lines), func(line string) bool { return strings.HasPrefix(line, sessionNotice+session+" ") })
	if len(left) == len(lines) {
		return false
	}
	if p.Error = strings.Join(left, "\n"); p.Error == "" {
		p.retire(p.Job.Step)
	}
	return true
}

// kubeResume resumes sessions that were running until cxz took the pod down,
// under the project's lock, and answers with the agents they use. One that does
// not come back is a session to resume by hand, and not a project that failed to
// start: the project says which.
func (m *Manager) kubeResume(ctx context.Context, p *Project, sessions map[string]string) []string {
	agents := map[string]bool{}
	failed := false
	for _, id := range slices.Sorted(maps.Keys(sessions)) {
		s, err := m.resumeSession(ctx, p, &api.Control{SessionId: id, RunId: sessions[id], ClientId: core.ID()})
		if err == nil {
			if s.Agent != "" {
				agents[s.Agent] = true
			}
			continue
		}
		title := ""
		for _, s := range p.Sessions {
			if s.Id == id && s.Title != "" {
				title = fmt.Sprintf("(%s) ", strings.Join(strings.Fields(s.Title), " "))
			}
		}
		text := fmt.Sprintf(sessionNotice+"%s %swas running before cxz took the pod down, and could not be resumed; resume it yourself: %s", id, title, strings.Join(strings.Fields(err.Error()), " "))
		fmt.Fprintf(os.Stderr, "project %s: %s\n", p.Name, text)
		m.kubeEvent(ctx, p, "SessionNotResumed", fmt.Sprintf("project %s: %s", p.Name, text))
		p.notice("session", text)
		failed = true
	}
	if failed {
		if err := m.save(context.WithoutCancel(ctx), p); err != nil {
			fmt.Fprintf(os.Stderr, "project %s: record sessions that were not resumed: %v\n", p.Name, err)
		}
	}
	m.woken()
	return slices.Sorted(maps.Keys(agents))
}
