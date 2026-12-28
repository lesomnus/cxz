package workspace

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	inStep  = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IN_STEP
	differs = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_DIFFERS
	noPod   = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_NO_POD
	untold  = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_UNSPECIFIED

	fromProject      = api.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_PROJECT
	fromInstallation = api.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_INSTALLATION
	fromTemplate     = api.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_POD_TEMPLATE
	fromLimit        = api.ProjectResourceSource_PROJECT_RESOURCE_SOURCE_LIMIT
)

func values(pairs ...string) *api.ProjectResourceMapChange {
	out := &api.ProjectResourceMapChange{Values: map[string]string{}}
	for i := 0; i < len(pairs); i += 2 {
		out.Values[pairs[i]] = pairs[i+1]
	}
	return out
}

var inherit = &api.ProjectResourceMapChange{Inherit: true}

func change(t *testing.T, m *Manager, p *Project, requests, limits *api.ProjectResourceMapChange) *api.ProjectResources {
	t.Helper()
	v, err := m.SetProjectResources(t.Context(), &api.ProjectResourcesChange{Workspace: p.ID, Requests: requests, Limits: limits})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func resourcesOf(t *testing.T, m *Manager, p *Project) *api.ProjectResources {
	t.Helper()
	v, err := m.ProjectResources(t.Context(), &api.ProjectResourcesInput{Workspace: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// container is the runtime container of the one pod there is.
func (f *fakePods) container(t *testing.T) (spec, status map[string]any) {
	t.Helper()
	for _, pod := range f.pods {
		list, _ := obj(pod, "status")["containerStatuses"].([]any)
		return named(obj(pod, "spec")["containers"], "name", runtimeContainer), list[0].(map[string]any)
	}
	t.Fatal("there is no pod")
	return nil, nil
}

func (f *fakePods) resources(t *testing.T) resourceMaps {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	spec, _ := f.container(t)
	return containerResources(obj(spec, "resources"))
}

// Saving neither makes nor touches a pod, and every way a pod is made again
// afterwards makes it with what was saved.
func TestKubeResourcesReachEveryLaterPod(t *testing.T) {
	want := resourceMaps{map[string]string{"cpu": "2", "memory": "3Gi"}, map[string]string{"memory": "6Gi"}}
	save := func(t *testing.T, m *Manager, p *Project) *api.ProjectResources {
		return change(t, m, p, values("cpu", "2", "memory", "3Gi"), values("memory", "6Gi"))
	}
	settled := func(t *testing.T, m *Manager, f *fakePods, p *Project) {
		t.Helper()
		if got := f.resources(t); !reflect.DeepEqual(got, want) {
			t.Fatalf("the new pod has %v, want %v", got, want)
		}
		if v := resourcesOf(t, m, p); v.State != inStep || v.Problem != "" {
			t.Fatal(v)
		}
	}
	start := func(t *testing.T, m *Manager, p *Project) {
		t.Helper()
		if _, err := m.StartContainer(t.Context(), &api.ProjectRequest{Workspace: p.ID}); err != nil {
			t.Fatal(err)
		}
	}
	idle := kubeProbe{
		ask: func(context.Context, *Project, string, string) (cxzupdate.Health, error) {
			return cxzupdate.Health{Ready: true}, nil
		},
		running: func(context.Context, *Project) (map[string]bool, error) { return nil, nil },
	}

	t.Run("stop and start", func(t *testing.T) {
		m, f, p := startedProject(t, "")
		_, before := f.count()
		if v := save(t, m, p); v.State != differs || v.Requests.Running["cpu"] != "1" || v.Requests.Effective["cpu"].Value != "2" {
			t.Fatal(v)
		}
		if pods, applies := f.count(); pods != 1 || applies != before {
			t.Fatal("saving touched the pod", pods, applies-before)
		}
		if _, err := m.StopContainer(t.Context(), &api.ProjectRequest{Workspace: p.ID}); err != nil {
			t.Fatal(err)
		}
		if v := resourcesOf(t, m, p); v.State != noPod || len(v.Requests.Running) != 0 {
			t.Fatal(v)
		}
		start(t, m, p)
		settled(t, m, f, p)
	})
	t.Run("changed while stopped, through a manager restart", func(t *testing.T) {
		m, f, p := startedProject(t, "")
		if _, err := m.StopContainer(t.Context(), &api.ProjectRequest{Workspace: p.ID}); err != nil {
			t.Fatal(err)
		}
		if v := save(t, m, p); v.State != noPod {
			t.Fatal(v)
		}
		if pods, _ := f.count(); pods != 0 {
			t.Fatal("saving started a stopped project")
		}
		if v := seen(t, m); v.State != "stopped" || v.ProvisionStep == stepAsleep {
			t.Fatal(v)
		}
		again := &Manager{DB: m.DB, Root: m.Root, Owner: m.Owner, kube: m.kube, kubeSettings: m.kubeSettings}
		start(t, again, p)
		settled(t, again, f, p)
	})
	t.Run("changed while asleep", func(t *testing.T) {
		m, f, p := startedProject(t, "")
		if err := m.kubeSleep(t.Context(), p, time.Minute, idle); err != nil {
			t.Fatal(err)
		}
		if v := save(t, m, p); v.State != noPod {
			t.Fatal(v)
		}
		if pods, _ := f.count(); pods != 0 {
			t.Fatal("saving woke a sleeping project")
		}
		p, err := m.resolve(t.Context(), p.ID)
		if err != nil || p.Asleep == nil {
			t.Fatal("it no longer knows it is asleep", err)
		}
		if err = m.kubeWake(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		settled(t, m, f, p)
	})
	t.Run("a runtime replaced", func(t *testing.T) {
		m, f, p := startedProject(t, "")
		save(t, m, p)
		m.kubeSettings.ToolsImage = "cxz:newer"
		if _, err := m.kubeReplaceOutdated(t.Context(), p, idle.ask); err != nil {
			t.Fatal(err)
		}
		if _, applies := f.count(); applies != 2 {
			t.Fatal("it was not replaced")
		}
		settled(t, m, f, p)
	})
}

func TestKubeResourcesChange(t *testing.T) {
	m := kubeManager(t, &fakePods{pods: map[string]map[string]any{}})
	m.kubeSettings.Requests = map[string]string{"cpu": "500m", "memory": "1Gi", "ephemeral-storage": "5Gi"}
	m.kubeSettings.Limits = map[string]string{"memory": "4Gi"}
	add := func(name, config string) *Project {
		t.Helper()
		p, err := m.kubeRegister(t.Context(), name, config)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	stored := func(p *Project) resourceMaps {
		t.Helper()
		p, err := m.resolve(t.Context(), p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return resourceMaps{p.Kube.Requests, p.Kube.Limits}
	}

	p := add("web", "image: node:24\npod_template: {metadata: {labels: {team: web}}}")
	if v := resourcesOf(t, m, p); !v.Requests.Inherited || !v.Limits.Inherited || v.State != noPod || v.Requests.Effective["cpu"].Source != fromInstallation {
		t.Fatal(v)
	}
	// One map alone leaves the other, and what the installation gave beside cpu
	// and memory stays.
	v := change(t, m, p, values("cpu", "2"), nil)
	if v.Requests.Inherited || !v.Limits.Inherited || v.Requests.Effective["cpu"].Source != fromProject {
		t.Fatal(v)
	}
	if got, want := stored(p), (resourceMaps{map[string]string{"cpu": "2", "ephemeral-storage": "5Gi"}, nil}); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	// Back again; it has nothing that is lost with it.
	if v = change(t, m, p, inherit, nil); !v.Requests.Inherited || v.Requests.Effective["memory"].Value != "1Gi" {
		t.Fatal(v)
	}
	if p, _ = m.resolve(t.Context(), p.ID); p.Kube.Image != "node:24" || obj(obj(p.Kube.PodTemplate, "metadata"), "labels")["team"] != "web" {
		t.Fatal("something else changed", p.Kube)
	}

	gpu := add("ml", `limits: {memory: 8Gi, nvidia.com/gpu: "1"}`)
	change(t, m, gpu, nil, values("cpu", "4"))
	if got := stored(gpu).limits; !reflect.DeepEqual(got, map[string]string{"cpu": "4", "nvidia.com/gpu": "1"}) {
		t.Fatal("the GPU did not stay", got)
	}
	change(t, m, gpu, nil, values())

	for _, c := range []struct {
		name             string
		p                *Project
		requests, limits *api.ProjectResourceMapChange
		code             codes.Code
		want             string
	}{
		{"nothing", p, nil, nil, codes.InvalidArgument, "name the requests or the limits"},
		{"empty", p, nil, values(), codes.InvalidArgument, "limits: name cpu or memory"},
		{"both", p, &api.ProjectResourceMapChange{Inherit: true, Values: map[string]string{"cpu": "1"}}, nil, codes.InvalidArgument, "not both"},
		{"another resource", p, nil, values("nvidia.com/gpu", "8"), codes.InvalidArgument, "limits.nvidia.com/gpu: only cpu and memory"},
		{"no quantity", p, values("memory", "2GB"), nil, codes.InvalidArgument, `requests.memory: "2GB" is not a Kubernetes quantity`},
		{"negative", p, values("cpu", "-1"), nil, codes.InvalidArgument, "is negative"},
		{"over the installation's limit", p, values("memory", "8Gi"), nil, codes.InvalidArgument, "requests.memory 8Gi is more than limits.memory 4Gi; the limits are the installation's"},
		{"under the installation's request", p, nil, values("memory", "512Mi"), codes.InvalidArgument, "the requests are the installation's"},
		{"losing a GPU", gpu, nil, inherit, codes.FailedPrecondition, "nvidia.com/gpu 1 of its own"},
	} {
		before := stored(c.p)
		_, err := m.SetProjectResources(t.Context(), &api.ProjectResourcesChange{Workspace: c.p.ID, Requests: c.requests, Limits: c.limits})
		if status.Code(err) != c.code || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if !reflect.DeepEqual(stored(c.p), before) {
			t.Errorf("%s: refused, and saved", c.name)
		}
	}

	docker := &Manager{DB: m.DB, Root: m.Root}
	if _, err := docker.ProjectResources(t.Context(), &api.ProjectResourcesInput{Workspace: "web"}); status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "Kubernetes") {
		t.Fatal(err)
	}
	if _, err := docker.SetProjectResources(t.Context(), &api.ProjectResourcesChange{Workspace: "web", Limits: inherit}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
}

// templatePods is fakePods with PodTemplates, and the events that were written.
type templatePods struct {
	fakePods
	templates map[string]map[string]any
	broken    bool // pods cannot be read
	mu        sync.Mutex
	events    []string
}

func (f *templatePods) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if _, name, ok := strings.Cut(r.URL.Path, "/podtemplates/"); ok && f.templates[name] != nil {
		json.NewEncoder(w).Encode(map[string]any{"template": f.templates[name]})
		return
	}
	if strings.Contains(r.URL.Path, "/events/") {
		var event struct{ Reason, Message string }
		json.NewDecoder(r.Body).Decode(&event)
		f.mu.Lock()
		f.events = append(f.events, event.Reason+": "+event.Message)
		f.mu.Unlock()
		w.Write([]byte(`{}`))
		return
	}
	if f.broken && strings.Contains(r.URL.Path, "/pods/") {
		http.Error(w, "etcd is away", 500)
		return
	}
	f.fakePods.ServeHTTP(w, r)
}

func runtimeResources(resources any) map[string]any {
	return map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "runtime", "resources": resources}}}}
}

func TestKubeResourcesSources(t *testing.T) {
	f := &templatePods{fakePods: fakePods{pods: map[string]map[string]any{}, created: readyStatus}, templates: map[string]map[string]any{
		"size":  runtimeResources(map[string]any{"requests": map[string]any{"memory": 2 << 30}, "limits": map[string]any{"nvidia.com/gpu": "1"}}),
		"other": {"metadata": map[string]any{"labels": map[string]any{"a": "b"}}},
	}}
	m := kubeManager(t, f)
	m.kubeSettings.Requests = map[string]string{"cpu": "1", "memory": "1Gi"}
	m.kubeSettings.Limits = map[string]string{"memory": "4Gi"}
	p, err := m.kubeRegister(t.Context(), "web", `{"pod_templates":["size","other"]}`)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.kubeUp(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if err = m.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	// The fake API server does not default a request to its limit, as one does.
	spec, _ := f.container(t)
	obj(obj(spec, "resources"), "requests")["nvidia.com/gpu"] = "1"

	v := change(t, m, p, nil, values("cpu", "4", "memory", "4Gi"))
	for name, want := range map[string]struct {
		got    *api.ProjectResourceValue
		value  string
		source api.ProjectResourceSource
		by     string
	}{
		"requests.cpu":    {v.Requests.Effective["cpu"], "1", fromInstallation, ""},
		"requests.memory": {v.Requests.Effective["memory"], "2147483648", fromTemplate, "PodTemplate size"},
		"requests.gpu":    {v.Requests.Effective["nvidia.com/gpu"], "1", fromLimit, ""},
		"limits.cpu":      {v.Limits.Effective["cpu"], "4", fromProject, ""},
		"limits.gpu":      {v.Limits.Effective["nvidia.com/gpu"], "1", fromTemplate, "PodTemplate size"},
	} {
		if want.got.GetValue() != want.value || want.got.GetSource() != want.source || want.got.GetTemplate() != want.by {
			t.Errorf("%s: %v", name, want.got)
		}
	}
	if v.State != differs {
		t.Fatal(v.State)
	}
	if len(f.events) != 1 || !strings.Contains(f.events[0], "ResourcesChanged: project web's resources were changed from requests inherited and limits inherited to requests inherited and limits cpu=4,memory=4Gi") {
		t.Fatal(f.events)
	}
	// The same again is no change.
	if change(t, m, p, nil, values("cpu", "4", "memory", "4Gi")); len(f.events) != 1 {
		t.Fatal(f.events)
	}
	// Refused for the pod it would make, naming both sources.
	_, err = m.SetProjectResources(t.Context(), &api.ProjectResourcesChange{Workspace: p.ID, Limits: values("memory", "1536Mi")})
	if err == nil || !strings.Contains(err.Error(), "requests.memory is from PodTemplate size and limits.memory is from the project's own settings") {
		t.Fatal(err)
	}
	if change(t, m, p, nil, inherit).State != inStep {
		t.Fatal(resourcesOf(t, m, p))
	}

	// A template takes away, and Kubernetes takes the request from the limit.
	f.templates["other"] = runtimeResources(map[string]any{"requests": nil})
	v = resourcesOf(t, m, p)
	if cpu := v.Requests.Effective["cpu"]; cpu.GetValue() != "" || cpu.GetTemplate() != "PodTemplate other" || v.Requests.Effective["memory"].GetSource() != fromLimit || v.State != differs {
		t.Fatal(v)
	}
	// What cannot be told is said, with the rest.
	delete(f.templates, "other")
	if v = resourcesOf(t, m, p); v.State != untold || !strings.Contains(v.Problem, `PodTemplate "other" is not in this namespace`) || v.Requests.Running["cpu"] != "1" {
		t.Fatal(v)
	}
	if _, err = m.SetProjectResources(t.Context(), &api.ProjectResourcesChange{Workspace: p.ID, Limits: values("memory", "3Gi")}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	f.templates["other"] = map[string]any{}
	f.broken = true
	if v = resourcesOf(t, m, p); v.State != untold || !strings.Contains(v.Problem, "etcd is away") || v.Requests.Effective["cpu"].Value != "1" {
		t.Fatal(v)
	}
}

// Whether a pod is in step is read off the pod.
func TestKubeResourcesInStep(t *testing.T) {
	m, f, p := startedProject(t, `limits: {cpu: "2"}`)
	state := func(why string, want api.ProjectResourcesState) *api.ProjectResources {
		t.Helper()
		v := resourcesOf(t, m, p)
		if v.State != want {
			t.Fatalf("%s: %v", why, v)
		}
		return v
	}
	state("as it was made", inStep)
	spec, reported := f.container(t)
	resources := obj(spec, "resources")
	resources["requests"], resources["limits"] = map[string]any{"cpu": "1000m"}, map[string]any{"cpu": "2"}
	state("the same quantity in other words", inStep)

	// The installation's default moved; the project inherits it.
	m.kubeSettings.Requests = map[string]string{"cpu": "1500m"}
	if v := state("a changed default", differs); v.Requests.Running["cpu"] != "1000m" || v.Requests.Effective["cpu"].Value != "1500m" || !v.Requests.Inherited {
		t.Fatal(v)
	}
	m.kubeSettings.Requests = map[string]string{"cpu": "1"}

	// Somebody asked the pod for more, and its node has not given it.
	reported["resources"] = map[string]any{"requests": map[string]any{"cpu": "1"}, "limits": map[string]any{"cpu": "2"}}
	state("reported by the node", inStep)
	resources["limits"] = map[string]any{"cpu": "3"}
	if v := state("a resize under way", differs); v.Limits.Running["cpu"] != "2" {
		t.Fatal(v)
	}
	resources["limits"] = map[string]any{"cpu": "2"}

	// What a LimitRange filled in is not a difference, and anything else is.
	resources["limits"] = map[string]any{"cpu": "2", "memory": "1Gi"}
	state("a limit nobody wants", differs)
	pod := f.pods[m.kubeResource(p)]
	obj(pod, "metadata")["annotations"] = map[string]any{annotationLimitRanger: "LimitRanger plugin set: cpu request for init container prepare; memory limit for container runtime; cpu, memory limit for container sidecar"}
	if v := state("a LimitRange's", inStep); !reflect.DeepEqual(v.Limits.ClusterSet, []string{"memory"}) || v.Limits.Running["memory"] != "1Gi" {
		t.Fatal(v)
	}
	if v := change(t, m, p, nil, values("cpu", "2", "memory", "2Gi")); v.State != differs || len(v.Limits.ClusterSet) != 0 {
		t.Fatal(v)
	}

	obj(pod, "metadata")["deletionTimestamp"] = "now"
	state("a pod on its way out", noPod)
}

func TestKubeResourcesWaitForTheProject(t *testing.T) {
	m, _, p := startedProject(t, "")
	was := kubeChangeWait
	kubeChangeWait = 50 * time.Millisecond
	t.Cleanup(func() { kubeChangeWait = was })
	lock := m.projectLock(p.ID)
	lock.Lock()
	_, err := m.SetProjectResources(t.Context(), &api.ProjectResourcesChange{Workspace: p.ID, Limits: values("cpu", "2")})
	lock.Unlock()
	if status.Code(err) != codes.Unavailable || !strings.Contains(err.Error(), "nothing was changed") {
		t.Fatal(err)
	}
	if v := resourcesOf(t, m, p); !v.Limits.Inherited {
		t.Fatal(v)
	}
}

// Settings sent for a project that is there are not dropped without a word.
func TestKubeStartRefusesOtherSettings(t *testing.T) {
	config := `{"image":"node:24","requests":{"cpu":"1"},"pod_template":{"spec":{"priority":5}}}`
	m, _, p := startedProject(t, config)
	ctx := t.Context()
	for _, same := range []string{"", " \n", config, "image: node:24\nrequests: {cpu: 1000m}\nlimits: {}\npod_template: {spec: {priority: 5}}"} {
		// As a start asks; one of a running pod would go on into it.
		if err := m.CheckContainer(ctx, &api.ProjectRequest{Workspace: p.ID, Config: same}); err != nil {
			t.Errorf("%q: %v", same, err)
		}
		if _, err := m.Register(ctx, "web", same); err != nil {
			t.Errorf("%q: %v", same, err)
		}
	}
	for other, want := range map[string]string{
		"node:24": "(pod_template, requests)",
		strings.Replace(config, `"cpu":"1"`, `"cpu":"2"`, 1): "(requests)",
	} {
		for name, err := range map[string]error{
			"start": func() error {
				_, err := m.StartContainer(ctx, &api.ProjectRequest{Workspace: p.ID, Config: other})
				return err
			}(),
			"check": m.CheckContainer(ctx, &api.ProjectRequest{Workspace: p.ID, Config: other}),
			"add":   func() error { _, err := m.Register(ctx, "web", other); return err }(),
		} {
			if status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "cxz project resources") {
				t.Errorf("%s %q: %v", name, other, err)
			}
		}
	}
	// What a build recorded is not the client's to send again.
	p, err := m.resolve(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	p.Kube.Built, p.Kube.Build = "r/web@sha256:1", &ProjectBuild{Dockerfile: "Dockerfile"}
	if err = m.save(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err = m.CheckContainer(ctx, &api.ProjectRequest{Workspace: p.ID, Config: config}); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(p.Kube.Requests, map[string]string{"cpu": "1"}) {
		t.Fatal(p.Kube)
	}
}
