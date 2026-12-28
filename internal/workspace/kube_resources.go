package workspace

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/cxz/api"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// A project's CPU and memory can be changed after it was added. What is stored
// is only what the project wants (KubeProject.Requests and Limits), which every
// later pod is made from. Whether the pod there is now has it is read off the
// pod each time it is asked, so a manager that restarted, a pod somebody else
// changed and an installation whose defaults moved are all told the same way.

// kubeEditable are the resources a change may name. Any other, such as a GPU,
// is chosen when the project is added.
var kubeEditable = []string{"cpu", "memory"}

// kubeChangeWait is how long a change waits for whoever holds the project.
var kubeChangeWait = 10 * time.Second

// resourceMaps are a container's resources, a quantity by resource name.
type resourceMaps struct{ requests, limits map[string]string }

// podResources are the resources of the runtime container of a normalized pod.
func podResources(pod map[string]any) resourceMaps {
	runtime := named(obj(pod, "spec")["containers"], "name", runtimeContainer)
	return containerResources(obj(runtime, "resources"))
}

func containerResources(resources map[string]any) resourceMaps {
	list := func(name string) map[string]string {
		out := map[string]string{}
		for k, v := range obj(resources, name) {
			switch v := v.(type) {
			case nil:
			case float64: // a template may also write a number
				out[k] = strconv.FormatFloat(v, 'f', -1, 64)
			default:
				out[k] = fmt.Sprint(v)
			}
		}
		return out
	}
	return resourceMaps{list("requests"), list("limits")}
}

type resourceValues map[string]*api.ProjectResourceValue

// quantities are the values that a container gets.
func (v resourceValues) quantities() map[string]string {
	out := map[string]string{}
	for name, value := range v {
		if value.Value != "" {
			out[name] = value.Value
		}
	}
	return out
}

// kubePlan is the pod that would be made of a project now.
type kubePlan struct {
	pod map[string]any
	// requests and limits are what its runtime container gets, and what decided
	// each. An empty value is one that a template took away.
	requests, limits resourceValues
}

// kubePlanPod makes the pod kubeUp would apply, its templates merged, and
// refuses one the API server would. The plan comes with the error when its
// resources are what is wrong with it.
func (m *Manager) kubePlanPod(ctx context.Context, p *Project) (*kubePlan, error) {
	image, user, _, requests, limits := m.kubeProject(p)
	spec, err := m.kubeSpec(p)
	if err != nil {
		return nil, err
	}
	templates, err := m.kubePodTemplates(ctx, p)
	if err != nil {
		return nil, err
	}
	pod, err := applyPodTemplates(m.kubePodObject(p, spec, image, user, requests, limits), templates)
	if err != nil {
		return nil, err
	}
	merged, err := normalized(pod)
	if err != nil {
		return nil, err
	}
	plan := &kubePlan{pod: pod}
	plan.decide(p, podResources(merged.(map[string]any)), requests, limits, templates)
	if err = validResources(plan.requests.quantities(), plan.limits.quantities()); err != nil {
		return plan, fmt.Errorf("project resources: %w%s", err, plan.origins(err))
	}
	return plan, nil
}

// decide says where each of the merged pod's resources comes from: the last
// template that names it, and else the map it was made with.
func (plan *kubePlan) decide(p *Project, merged resourceMaps, requests, limits map[string]string, templates []podTemplate) {
	k := p.Kube
	if k == nil {
		k = &KubeProject{}
	}
	values := func(list string, own bool, base, merged map[string]string) resourceValues {
		source := api.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_INSTALLATION
		if own {
			source = api.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_PROJECT
		}
		out := resourceValues{}
		for name := range base {
			out[name] = &api.ProjectResourceValue{Source: source}
		}
		for _, t := range templates {
			body, err := normalized(t.body)
			if err != nil {
				continue // refused when it was applied
			}
			template, _ := body.(map[string]any)
			container := named(obj(template, "spec")["containers"], "name", runtimeContainer)
			resources, has := container["resources"]
			if !has {
				continue
			}
			written, _ := resources.(map[string]any)
			section, has := written[list]
			if resources != nil && !has {
				continue
			}
			names, _ := section.(map[string]any)
			if section == nil { // null takes the whole map away
				names = map[string]any{}
				for name := range out {
					names[name] = nil
				}
			}
			for name := range names {
				out[name] = &api.ProjectResourceValue{Source: api.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_POD_TEMPLATE, Template: t.source}
			}
		}
		for name, value := range out {
			value.Value = merged[name]
		}
		return out
	}
	plan.requests = values("requests", k.Requests != nil, requests, merged.requests)
	plan.limits = values("limits", k.Limits != nil, limits, merged.limits)
	// The API server's own default, which the pod then has as if it was asked for.
	for name, limit := range plan.limits.quantities() {
		if plan.requests[name].GetValue() == "" {
			plan.requests[name] = &api.ProjectResourceValue{Value: limit, Source: api.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_LIMIT}
		}
	}
}

// origins says where the values that err is about come from.
func (plan *kubePlan) origins(err error) string {
	var wrong *resourceError
	if !errors.As(err, &wrong) {
		return ""
	}
	var out []string
	for _, list := range wrong.lists {
		values := plan.requests
		if list == "limits" {
			values = plan.limits
		}
		v, from := values[wrong.name], ""
		switch v.GetSource() {
		case api.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_PROJECT:
			from = "the project's own settings"
		case api.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_INSTALLATION:
			from = "the installation's settings"
		case api.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_POD_TEMPLATE:
			from = v.Template
		default:
			continue
		}
		out = append(out, fmt.Sprintf("%s.%s is from %s", list, wrong.name, from))
	}
	if len(out) == 0 {
		return ""
	}
	return "; " + strings.Join(out, " and ")
}

// resources are the runtime container's. has is what its node reports, and what
// the pod asks for where the node reports nothing; asks is the latter alone. The
// two part while a resize is not done.
func (p *kubePod) resources() (has, asks resourceMaps) {
	for _, c := range p.Spec.Containers {
		if c.Name == runtimeContainer {
			has, asks = containerResources(c.Resources), containerResources(c.Resources)
		}
	}
	for _, c := range p.Status.ContainerStatuses {
		if c.Name != runtimeContainer {
			continue
		}
		reported := containerResources(c.Resources)
		for _, name := range kubeEditable {
			if v, ok := reported.requests[name]; ok && has.requests != nil {
				has.requests[name] = v
			}
			if v, ok := reported.limits[name]; ok && has.limits != nil {
				has.limits[name] = v
			}
		}
	}
	return has, asks
}

// present reports a pod that is there to stay. One that finished is replaced by
// the next start, and one being deleted is as good as gone.
func (p *kubePod) present() bool {
	return p != nil && p.Metadata.DeletionTimestamp == "" && p.Status.Phase != "Failed" && p.Status.Phase != "Succeeded"
}

const annotationLimitRanger = "kubernetes.io/limit-ranger"

// limitRanged are the resources that a LimitRange of the namespace gave the
// runtime container, by what its admission plugin wrote on the pod:
//
//	LimitRanger plugin set: cpu, memory request for container runtime; cpu limit for container runtime
func (p *kubePod) limitRanged() (requests, limits []string) {
	_, said, _ := strings.Cut(p.Metadata.Annotations[annotationLimitRanger], ":")
	for part := range strings.SplitSeq(said, ";") {
		part = strings.TrimSpace(part)
		if names, ok := strings.CutSuffix(part, " request for container "+runtimeContainer); ok {
			requests = append(requests, strings.Split(names, ", ")...)
		} else if names, ok = strings.CutSuffix(part, " limit for container "+runtimeContainer); ok {
			limits = append(limits, strings.Split(names, ", ")...)
		}
	}
	return requests, limits
}

func sameQuantity(a, b string) bool {
	x, ok := parseQuantity(a)
	y, okay := parseQuantity(b)
	return a == b || ok && okay && x.Cmp(y) == 0
}

func sameQuantities(a, b map[string]string) bool { return maps.EqualFunc(a, b, sameQuantity) }

// kubeInStep reports whether a pod has what is wanted, and which of its
// resources a LimitRange gave it and nothing here asks for.
func kubeInStep(wanted, has, asks map[string]string, ranged []string) (bool, []string) {
	var extra []string
	for _, name := range ranged {
		if _, named := wanted[name]; !named && asks[name] != "" {
			extra = append(extra, name)
		}
	}
	slices.Sort(extra)
	but := func(list map[string]string) map[string]string {
		list = maps.Clone(list)
		maps.DeleteFunc(list, func(name, _ string) bool { return slices.Contains(extra, name) })
		return list
	}
	return sameQuantities(wanted, but(asks)) && sameQuantities(wanted, but(has)), extra
}

// kubeResources is what p stores, what a pod made now would get and what its
// pod has. What cannot be told is the problem in it, not an error: the rest is
// still worth knowing.
func (m *Manager) kubeResources(ctx context.Context, p *Project) *api.ProjectResources {
	k := p.Kube
	if k == nil {
		k = &KubeProject{}
	}
	out := &api.ProjectResources{
		Requests: &api.ProjectResourceMap{Inherited: k.Requests == nil, Project: k.Requests, Installation: m.kubeSettings.Requests},
		Limits:   &api.ProjectResourceMap{Inherited: k.Limits == nil, Project: k.Limits, Installation: m.kubeSettings.Limits},
	}
	plan, planErr := m.kubePlanPod(ctx, p)
	if planErr != nil {
		out.Problem = planErr.Error()
	}
	if plan != nil {
		out.Requests.Effective, out.Limits.Effective = plan.requests, plan.limits
	}
	pod, err := m.kubePod(ctx, p)
	if err != nil {
		if out.Problem != "" {
			out.Problem += "; "
		}
		out.Problem += "read the project's pod: " + err.Error()
		return out
	}
	if !pod.present() {
		out.State = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_NO_POD
		return out
	}
	has, asks := pod.resources()
	out.Requests.Running, out.Limits.Running = has.requests, has.limits
	if planErr != nil {
		return out
	}
	rangedRequests, rangedLimits := pod.limitRanged()
	requests, extraRequests := kubeInStep(plan.requests.quantities(), has.requests, asks.requests, rangedRequests)
	limits, extraLimits := kubeInStep(plan.limits.quantities(), has.limits, asks.limits, rangedLimits)
	out.Requests.ClusterSet, out.Limits.ClusterSet = extraRequests, extraLimits
	out.State = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_DIFFERS
	if requests && limits {
		out.State = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IN_STEP
	}
	return out
}

func errNoKubeResources() error {
	return status.Error(codes.FailedPrecondition, "CPU and memory settings are for projects on Kubernetes; a Docker project's are in its devcontainer configuration, as runArgs or its Compose service")
}

// ProjectResources answers what CPU and memory a project wants and has.
func (m *Manager) ProjectResources(ctx context.Context, r *api.ProjectResourcesInput) (*api.ProjectResources, error) {
	if m.kube == nil {
		return nil, errNoKubeResources()
	}
	p, err := m.resolve(ctx, r.Workspace)
	if err != nil {
		return nil, err
	}
	return m.kubeResources(ctx, p), nil
}

// SetProjectResources saves the CPU and memory a project's later pods are made
// with. It neither starts a project nor touches the pod of one that runs.
func (m *Manager) SetProjectResources(ctx context.Context, r *api.ProjectResourcesChange) (*api.ProjectResources, error) {
	if m.kube == nil {
		return nil, errNoKubeResources()
	}
	if r.Requests == nil && r.Limits == nil {
		return nil, status.Error(codes.InvalidArgument, "name the requests or the limits to change")
	}
	p, err := m.resolve(ctx, r.Workspace)
	if err != nil {
		return nil, err
	}
	// Whoever holds the project saves the whole of it when they are done, so
	// this has to wait for them; a start may take longer than a person will.
	wait, cancel := context.WithTimeout(ctx, kubeChangeWait)
	defer cancel()
	unlock, err := m.lockProject(wait, p.ID)
	if err != nil {
		if ctx.Err() != nil {
			return nil, status.FromContextError(ctx.Err()).Err()
		}
		return nil, status.Error(codes.Unavailable, "nothing was changed: the project is being started, stopped, built or given its agent's CLI; try again when that is done, or stop the project first")
	}
	defer unlock()
	if p, err = m.resolve(ctx, p.ID); err != nil {
		return nil, err
	}
	k := KubeProject{}
	if p.Kube != nil {
		k = *p.Kube
	}
	was := resourceMaps{k.Requests, k.Limits}
	if k.Requests, err = changedResources("requests", r.Requests, k.Requests, m.kubeSettings.Requests); err != nil {
		return nil, err
	}
	if k.Limits, err = changedResources("limits", r.Limits, k.Limits, m.kubeSettings.Limits); err != nil {
		return nil, err
	}
	if reflect.DeepEqual(was, resourceMaps{k.Requests, k.Limits}) {
		return m.kubeResources(ctx, p), nil
	}
	if err = m.kubeResourcesFit(&k); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	changed := *p
	changed.Kube = &k
	if _, err = m.kubePlanPod(ctx, &changed); err != nil {
		return nil, status.Errorf(codes.FailedPrecondition, "nothing was changed: no pod could be made with these: %v", err)
	}
	if err = m.save(ctx, &changed); err != nil {
		return nil, err
	}
	m.kubeEvent(ctx, &changed, "ResourcesChanged", fmt.Sprintf("project %s's resources were changed from %s to %s; its next pod is made with them", p.Name, was, resourceMaps{k.Requests, k.Limits}))
	return m.kubeResources(ctx, &changed), nil
}

// changedResources is one of a project's two maps after a change. Only cpu and
// memory change: whatever else the pod gets by this map it gets afterwards, so
// a map of the project's own starts with what it took from the installation,
// and one that names more is not given up for the installation's.
func changedResources(list string, change *api.ProjectResourceMapChange, own, installation map[string]string) (map[string]string, error) {
	if change == nil {
		return own, nil
	}
	others := maps.Clone(own)
	if own == nil {
		others = maps.Clone(installation)
	}
	editable := func(name, _ string) bool { return slices.Contains(kubeEditable, name) }
	maps.DeleteFunc(others, editable)
	if change.Inherit {
		if len(change.Values) > 0 {
			return nil, status.Errorf(codes.InvalidArgument, "%s: either inherit the installation's or name values, not both", list)
		}
		for _, name := range slices.Sorted(maps.Keys(others)) {
			if !sameQuantity(others[name], installation[name]) {
				return nil, status.Errorf(codes.FailedPrecondition, "%s: the project has %s %s of its own, which inheriting the installation's %s would lose; only cpu and memory can be changed here, so name those instead", list, name, others[name], list)
			}
		}
		return nil, nil
	}
	out := map[string]string{}
	maps.Copy(out, others)
	for _, name := range slices.Sorted(maps.Keys(change.Values)) {
		if !editable(name, "") {
			return nil, status.Errorf(codes.InvalidArgument, "%s.%s: only cpu and memory can be changed; any other resource is chosen when the project is added", list, name)
		}
		out[name] = change.Values[name]
	}
	if len(out) == 0 {
		// A map with nothing in it has always meant the installation's.
		return nil, status.Errorf(codes.InvalidArgument, "%s: name cpu or memory, or inherit the installation's; a project cannot name none", list)
	}
	return out, nil
}

func (r resourceMaps) String() string {
	list := func(name string, values map[string]string) string {
		if values == nil {
			return name + " inherited"
		}
		var out []string
		for _, k := range slices.Sorted(maps.Keys(values)) {
			out = append(out, k+"="+values[k])
		}
		return name + " " + strings.Join(out, ",")
	}
	return list("requests", r.requests) + " and " + list("limits", r.limits)
}

// kubeSettled refuses settings sent for a project that is there already, when
// they are not the ones it has: they would otherwise be dropped without a word.
// The same ones are sent again by a client that adds and starts in one go. What
// a build recorded is not theirs to repeat.
func kubeSettled(p *Project, config string) error {
	if strings.TrimSpace(config) == "" {
		return nil
	}
	given, err := parseKubeProject(config)
	if err != nil {
		return status.Errorf(codes.InvalidArgument, "project settings: %v", err)
	}
	has := KubeProject{}
	if p.Kube != nil {
		has = *p.Kube
	}
	if given.Built == "" {
		given.Built = has.Built
	}
	if given.Build == nil {
		given.Build = has.Build
	}
	if sameQuantities(given.Requests, has.Requests) && (given.Requests == nil) == (has.Requests == nil) {
		given.Requests = has.Requests
	}
	if sameQuantities(given.Limits, has.Limits) && (given.Limits == nil) == (has.Limits == nil) {
		given.Limits = has.Limits
	}
	a, err := normalized(given)
	if err != nil {
		return err
	}
	b, err := normalized(has)
	if err != nil {
		return err
	}
	if reflect.DeepEqual(a, b) {
		return nil
	}
	var differ []string
	x, y := a.(map[string]any), b.(map[string]any)
	for name := range x {
		if !reflect.DeepEqual(x[name], y[name]) {
			differ = append(differ, name)
		}
	}
	for name := range y {
		if _, ok := x[name]; !ok {
			differ = append(differ, name)
		}
	}
	slices.Sort(differ)
	return status.Errorf(codes.FailedPrecondition, "project %s is there already with other settings (%s), and starting or adding it again does not change them: change its CPU and memory with cxz project resources or on its page, its image with cxz project build, and leave the settings out to use the ones it has", p.Name, strings.Join(differ, ", "))
}
