package workspace

import (
	"context"
	"errors"
	"fmt"
	"net"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/projectspec"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	inProgress   = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IN_PROGRESS
	waiting      = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_WAITING_FOR_ROOM
	impossible   = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_IMPOSSIBLE_ON_NODE
	refused      = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_REFUSED
	noPermission = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_NO_PERMISSION
	tooOld       = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_CLUSTER_TOO_OLD
	belowUse     = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_BELOW_USE
	needsNew     = api.ProjectResourcesState_PROJECT_RESOURCES_STATE_NEEDS_NEW_POD

	inPlace  = api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_IN_PLACE
	whenIdle = api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_WHEN_IDLE
	none     = api.ProjectResourcesApply_PROJECT_RESOURCES_APPLY_NONE
)

// What Kubernetes 1.37 answered to a resize, word for word.
const (
	saysNoPermission = `{"message":"pods \"p\" is forbidden: User \"system:serviceaccount:cxz:cxz-manager\" cannot patch resource \"pods/resize\" in API group \"\" in the namespace \"cxz\"","reason":"Forbidden","details":{"name":"p","kind":"pods"},"code":403}`
	saysQuota        = `{"message":"pods \"p\" is forbidden: exceeded quota: q, requested: requests.cpu=2800m, used: requests.cpu=400m, limited: requests.cpu=1","reason":"Forbidden","details":{"name":"p","kind":"pods"},"code":403}`
	saysLimitRange   = `{"message":"pods \"p\" is forbidden: maximum memory usage per Container is 1Gi, but limit is 2Gi","reason":"Forbidden","details":{"name":"p","kind":"pods"},"code":403}`
	saysNode         = `{"message":"pods \"p\" is forbidden: node didn't have enough allocatable resources: cpu, requested: 9000, allocatable: 8000","reason":"Forbidden","details":{"name":"p","kind":"pods","causes":[{"reason":"NodeCapacity"}]},"code":403}`
	saysQoS          = `{"message":"Pod \"p\" is invalid: spec: Invalid value: \"Burstable\": Pod QOS Class may not change as a result of resizing","reason":"Invalid","details":{"name":"p","kind":"Pod","causes":[{"reason":"FieldValueInvalid","field":"spec"}]},"code":422}`
	saysOverLimit    = `{"message":"Pod \"p\" is invalid: spec.containers[0].resources.requests: Invalid value: \"3\": must be less than or equal to cpu limit of 1","reason":"Invalid","details":{"name":"p","kind":"Pod"},"code":422}`
	saysNoSuchPath   = `{"message":"the server could not find the requested resource","reason":"NotFound","details":{},"code":404}`

	saysDeferred = "Node didn't have enough resource: cpu, requested: 7900, used: 350, capacity: 8000"
	saysBelowUse = `cannot decrease memory limits: [attempting to set pod memory limit (104857600) below current usage (216768512), attempting to set container "runtime" memory limit (104857600) below current usage (216768512)]`
)

func apply(t *testing.T, m *Manager, p *Project, how api.ProjectResourcesApply) *api.ProjectResources {
	t.Helper()
	v, err := m.SetProjectResources(t.Context(), &api.ProjectResourcesChange{Workspace: p.ID, Apply: how})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// node changes the pod there is as its node, or somebody else, would.
func (f *fakePods) node(change func(pod, spec, status map[string]any)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, pod := range f.pods {
		list, _ := obj(pod, "status")["containerStatuses"].([]any)
		change(pod, named(obj(pod, "spec")["containers"], "name", runtimeContainer), list[0].(map[string]any))
	}
}

// gives makes the node give the pod what it asks for.
func (f *fakePods) gives() {
	f.node(func(pod, spec, status map[string]any) {
		status["resources"], _ = normalized(spec["resources"])
		delete(obj(pod, "status"), "conditions")
	})
}

func (f *fakePods) says(kind, reason, message string) {
	f.node(func(pod, _, _ map[string]any) {
		obj(pod, "status")["conditions"] = []any{map[string]any{"type": kind, "status": "True", "reason": reason, "message": message, "observedGeneration": obj(pod, "metadata")["generation"]}}
	})
}

func (f *fakePods) refuses(code int, refusal string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.code, f.refusal = code, refusal
}

func (f *fakePods) resizes() (sent, dry int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.sent, f.dry
}

// idleProbe answers for a project's runtime.
type idleProbe struct {
	mu      sync.Mutex
	idle    bool
	asked   []string
	running map[string]bool
}

func (i *idleProbe) probe() kubeProbe {
	return kubeProbe{
		ask: func(_ context.Context, _ *Project, action, _ string) (cxzupdate.Health, error) {
			i.mu.Lock()
			defer i.mu.Unlock()
			i.asked = append(i.asked, action)
			if !i.idle && action == "prepare" {
				return cxzupdate.Health{}, errors.New("busy")
			}
			return cxzupdate.Health{Ready: true, Sessions: map[string]string{"s1": "r1", "s2": "r2"}}, nil
		},
		running: func(context.Context, *Project) (map[string]bool, error) { return i.running, nil },
	}
}

func resizeProject(t *testing.T, config string) (*Manager, *templatePods, *Project) {
	t.Helper()
	f := &templatePods{fakePods: fakePods{pods: map[string]map[string]any{}, created: readyStatus, slow: true}}
	m := kubeManager(t, f)
	p, err := m.kubeRegister(t.Context(), "web", config)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.kubeUp(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	p.Sessions = []*api.Session{{Id: "s1", Title: "Fix\nit"}, {Id: "s2"}}
	p.Job.State, p.Job.Step = "complete", "ready"
	if err = m.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	f.gives()
	return m, f, p
}

func (f *templatePods) wrote(reason string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, e := range f.events {
		if strings.HasPrefix(e, reason+": ") {
			n++
		}
	}
	return n
}

func stored(t *testing.T, m *Manager, p *Project) *Project {
	t.Helper()
	p, err := m.resolve(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A change reaches the pod without another pod, and is done when the node says
// so and not before. A manager that restarts in between reads the same.
func TestKubeResizeInPlace(t *testing.T) {
	m, f, p := resizeProject(t, `limits: {memory: 1Gi}`)
	_, before := f.count()
	idle := (&idleProbe{}).probe()
	v := change(t, m, p, values("cpu", "2"), values("cpu", "4", "memory", "2Gi"))
	if v.State != inProgress || v.Apply != inPlace || v.Requests.Running["cpu"] != "1" {
		t.Fatal(v)
	}
	if got, want := f.resources(t), (resourceMaps{map[string]string{"cpu": "2", "memory": "2Gi"}, map[string]string{"cpu": "4", "memory": "2Gi"}}); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	again := &Manager{DB: m.DB, Root: m.Root, Owner: m.Owner, kube: m.kube, kubeSettings: m.kubeSettings}
	if v = resourcesOf(t, again, p); v.State != inProgress || v.Apply != inPlace {
		t.Fatal(v)
	}
	again.kubeRolloutStep(t.Context(), time.Now(), idle, idle)
	if stored(t, m, p).Apply != applyInPlace {
		t.Fatal("taken for done before the node said so")
	}
	f.gives()
	if v = resourcesOf(t, again, p); v.State != inStep || v.Apply != none {
		t.Fatal(v)
	}
	again.kubeRolloutStep(t.Context(), time.Now(), idle, idle)
	if stored(t, m, p).Apply != "" || f.wrote("ResourcesApplied") != 1 {
		t.Fatal(stored(t, m, p).Apply, f.events)
	}
	if sent, _ := f.resizes(); sent != 1 {
		t.Fatal(sent, "resizes")
	}
	if pods, applies := f.count(); pods != 1 || applies != before {
		t.Fatal("the pod was made again")
	}
}

// Everything that a pod can say of a resize it asks for, whoever asked.
func TestKubeResizeStates(t *testing.T) {
	m, f, p := resizeProject(t, "")
	change(t, m, p, values("cpu", "2"), nil)
	state := func(why string, want api.ProjectResourcesState, detail string) {
		t.Helper()
		if v := resourcesOf(t, m, p); v.State != want || v.Detail != detail {
			t.Fatalf("%s: %v %q", why, v.State, v.Detail)
		}
	}
	f.says("PodResizePending", "Deferred", saysDeferred)
	state("no room", waiting, saysDeferred)
	f.says("PodResizePending", "Infeasible", "too big")
	state("never", impossible, "too big")
	f.says("PodResizeInProgress", "", "")
	state("under way", inProgress, "")
	f.says("PodResizeInProgress", "Error", saysBelowUse)
	state("in use", belowUse, saysBelowUse)
	f.says("PodResizeInProgress", "Error", "runtime is away")
	state("another failure of the node", inProgress, "runtime is away")
	// What was said of an earlier one is not about this one.
	f.says("PodResizePending", "Infeasible", "too big")
	f.node(func(pod, _, _ map[string]any) { obj(pod, "metadata")["generation"] = float64(9) })
	state("not looked at yet", inProgress, "")
	f.says("PodResizePending", "Deferred", saysDeferred)
	state("no room again", waiting, saysDeferred)
	f.gives()
	state("room was made", inStep, "")
	if sent, _ := f.resizes(); sent != 1 {
		t.Fatal(sent, "resizes; the node tries again by itself")
	}
	f.node(func(_, spec, status map[string]any) {
		delete(status, "resources")
	})
	if v := resourcesOf(t, m, p); v.State != inProgress || !strings.Contains(v.Detail, "older than Kubernetes 1.33") {
		t.Fatal("a node that says nothing was taken to have done it", v)
	}
	f.gives()

	// Somebody else patched it, and patched it back.
	f.node(func(_, spec, _ map[string]any) { obj(spec["resources"].(map[string]any), "requests")["cpu"] = "3" })
	if v := resourcesOf(t, m, p); v.State != differs || v.Detail != "" {
		t.Fatal(v)
	}
	f.gives()
	if v := resourcesOf(t, m, p); v.State != differs || v.Requests.Running["cpu"] != "3" {
		t.Fatal(v)
	}
	f.node(func(_, spec, _ map[string]any) { obj(spec["resources"].(map[string]any), "requests")["cpu"] = "2" })
	f.gives()
	state("patched back", inStep, "")
}

// A refusal leaves nothing on the pod; reading asks again, and tells the three
// that are a 403 apart. The pass sends it again, later and later, until it is
// granted.
func TestKubeResizeRefused(t *testing.T) {
	for _, c := range []struct {
		name string
		code int
		says string
		want api.ProjectResourcesState
	}{
		{"role", 403, saysNoPermission, noPermission},
		{"quota", 403, saysQuota, refused},
		{"limit range", 403, saysLimitRange, refused},
		{"node", 403, saysNode, impossible},
		{"class", 422, saysQoS, needsNew},
		{"over a LimitRange's limit", 422, saysOverLimit, refused},
		{"old cluster", 404, saysNoSuchPath, tooOld},
		{"old cluster, another way", 405, `{}`, tooOld},
		{"away", 500, `{"message":"etcd is away"}`, differs},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, f, p := resizeProject(t, "")
			busy := &idleProbe{}
			f.refuses(c.code, c.says)
			v := change(t, m, p, values("cpu", "2"), nil)
			if v.State != c.want || v.Apply != inPlace || v.Requests.Running["cpu"] != "1" || v.Detail == "" && c.code != 405 {
				t.Fatal(v)
			}
			if stored(t, m, p).Kube.Requests["cpu"] != "2" {
				t.Fatal("refused, and not saved for the next pod")
			}
			// The same without anything having been kept about it.
			m = &Manager{DB: m.DB, Root: m.Root, Owner: m.Owner, kube: m.kube, kubeSettings: m.kubeSettings}
			if again := resourcesOf(t, m, p); again.State != c.want || again.Detail != v.Detail {
				t.Fatal(again)
			}
			if sent, _ := f.resizes(); sent != 1 {
				t.Fatal("reading sent it", sent)
			}
			_, dry := f.resizes()
			start := time.Now()
			for i := range 120 { // two hours
				m.kubeRolloutStep(t.Context(), start.Add(time.Duration(i)*time.Minute), busy.probe(), busy.probe())
			}
			if sent, now := f.resizes(); sent < 6 || sent > 12 || now != dry {
				t.Fatal(sent, now-dry, "requests in two hours of being refused")
			}
			if len(busy.asked) != 0 {
				t.Fatal("asked whether it is idle, and nobody wants another pod")
			}
			f.refuses(0, "")
			m.kubeRolloutStep(t.Context(), start.Add(3*time.Hour), busy.probe(), busy.probe())
			f.gives()
			if v = resourcesOf(t, m, p); v.State != inStep {
				t.Fatal(v)
			}
		})
	}
}

// What a running pod cannot be given is known before Kubernetes is asked.
func TestKubeResizeNeedsNewPod(t *testing.T) {
	spec := func(f *templatePods, change func(spec map[string]any)) {
		f.node(func(pod, runtime, _ map[string]any) { change(runtime) })
		f.gives()
	}
	for _, c := range []struct {
		name, config     string
		before           func(m *Manager, f *templatePods, p *Project)
		requests, limits *api.ProjectResourceMapChange
		want             string
	}{
		{"a class it did not have", "", func(m *Manager, f *templatePods, p *Project) {
			spec(f, func(spec map[string]any) { spec["resources"] = map[string]any{} })
		}, values("cpu", "2"), nil, "QoS class would change from BestEffort to Burstable"},
		{"guaranteed", "", func(m *Manager, f *templatePods, p *Project) {
			f.node(func(pod, _, _ map[string]any) { delete(obj(pod, "spec"), "initContainers") })
		}, nil, values("cpu", "1", "memory", "1Gi"), "from Burstable to Guaranteed"},
		{"a limit taken away", `limits: {cpu: "2", memory: 1Gi}`, nil, nil, values("memory", "1Gi"), "limits.cpu would be taken away"},
		{"a request taken away", `requests: {cpu: "2", memory: 1Gi}`, nil, values("cpu", "2"), nil, "requests.memory would be taken away"},
		{"a restart", "", func(m *Manager, f *templatePods, p *Project) {
			spec(f, func(spec map[string]any) {
				spec["resizePolicy"] = []any{map[string]any{"resourceName": "cpu", "restartPolicy": "RestartContainer"}, map[string]any{"resourceName": "memory", "restartPolicy": "NotRequired"}}
			})
		}, values("cpu", "2"), nil, "resizePolicy restarts it for another cpu"},
		{"a GPU", "", func(m *Manager, f *templatePods, p *Project) {
			spec(f, func(spec map[string]any) {
				spec["resources"].(map[string]any)["limits"] = map[string]any{"nvidia.com/gpu": "1"}
			})
		}, values("cpu", "2"), nil, "limits.nvidia.com/gpu differs"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, f, p := resizeProject(t, c.config)
			if c.before != nil {
				c.before(m, f, p)
			}
			v := change(t, m, p, c.requests, c.limits)
			if v.State != needsNew || !strings.Contains(v.Detail, c.want) {
				t.Fatal(v)
			}
			busy := &idleProbe{idle: true}
			m.kubeRolloutStep(t.Context(), time.Now(), busy.probe(), busy.probe())
			if sent, dry := f.resizes(); sent+dry != 0 {
				t.Fatal("asked nevertheless")
			}
			if _, applies := f.count(); applies != 1 || len(busy.asked) != 0 {
				t.Fatal("the pod was made again without anybody asking")
			}
		})
	}
	// Every cxz pod has init containers without resources, so that requests
	// which equal the limits are no other class.
	m, _, p := resizeProject(t, "")
	if v := change(t, m, p, nil, values("cpu", "1", "memory", "1Gi")); v.State != inProgress {
		t.Fatal(v)
	}
	// Of a resource whose change needs no restart, a policy says nothing.
	m, f, p := resizeProject(t, "")
	spec(f, func(spec map[string]any) {
		spec["resizePolicy"] = []any{map[string]any{"resourceName": "memory", "restartPolicy": "RestartContainer"}}
	})
	if v := change(t, m, p, values("cpu", "2"), nil); v.State != inProgress {
		t.Fatal(v)
	}
}

// A LimitRange fills in defaults for a resize too, and says so only on new pods.
func TestKubeResizeUnderALimitRange(t *testing.T) {
	m, f, p := resizeProject(t, "")
	f.ranged = map[string]any{"cpu": "4"}
	change(t, m, p, values("cpu", "2"), values("memory", "1Gi"))
	f.gives()
	v := resourcesOf(t, m, p)
	if v.State != inStep || !reflect.DeepEqual(v.Limits.ClusterSet, []string{"cpu"}) || v.Limits.Running["cpu"] != "4" {
		t.Fatal(v)
	}
	// It is the project's once it names one.
	change(t, m, p, nil, values("memory", "1Gi", "cpu", "3"))
	f.gives()
	if v = resourcesOf(t, m, p); v.State != inStep || len(v.Limits.ClusterSet) != 0 {
		t.Fatal(v)
	}
}

// A node rounds what it cannot give a part of, which is not a difference.
func TestKubeResizeRounds(t *testing.T) {
	m, f, p := resizeProject(t, "")
	change(t, m, p, values("cpu", "1", "memory", "0.3Gi"), nil)
	f.gives()
	f.node(func(_, _, status map[string]any) {
		obj(status["resources"].(map[string]any), "requests")["memory"] = "322122548"
	})
	if v := resourcesOf(t, m, p); v.State != inStep {
		t.Fatal(v)
	}
	if sameResource("memory", "1Gi", "1073741825") || sameResource("cpu", "1", "1001m") || !sameResource("cpu", "0.5", "500m") {
		t.Fatal("rounded too far")
	}
}

// A default of the installation that moved is shown, and applied only once
// somebody says so.
func TestKubeResizeInherited(t *testing.T) {
	m, f, p := resizeProject(t, "")
	idle := &idleProbe{idle: true}
	m.kubeSettings.Requests = map[string]string{"cpu": "2"}
	pass := func() { m.kubeRolloutStep(t.Context(), time.Now(), idle.probe(), idle.probe()) }
	pass()
	if v := resourcesOf(t, m, p); v.State != differs || v.Apply != none {
		t.Fatal(v)
	}
	if sent, _ := f.resizes(); sent != 0 {
		t.Fatal("applied by itself")
	}
	if v := apply(t, m, p, inPlace); v.State != inProgress || v.Apply != inPlace || !v.Requests.Inherited {
		t.Fatal(v)
	}
	f.gives()
	pass()
	if stored(t, m, p).Apply != "" {
		t.Fatal("still wanted")
	}
	// And the next one is again only shown.
	m.kubeSettings.Requests = map[string]string{"cpu": "3"}
	pass()
	if sent, _ := f.resizes(); sent != 1 {
		t.Fatal(sent)
	}
	if v := apply(t, m, p, none); v.State != differs || v.Apply != none {
		t.Fatal(v)
	}
}

// replaceRuntime is a pod's runtime with two sessions, of which one can fail.
type replaceRuntime struct {
	resource.UnimplementedSessionServiceServer
	resource.UnimplementedInstallationServiceServer
	mu     sync.Mutex
	calls  []string
	broken bool
}

func (r *replaceRuntime) Get(_ context.Context, in *resource.SessionGetRequest) (*resource.Session, error) {
	id := in.GetRef().GetRuntimeId()
	return resource.Session_builder{RuntimeId: id, Status: resource.SessionStatus_builder{RunId: "r" + strings.TrimPrefix(id, "s"), State: "stopped"}.Build()}.Build(), nil
}

func (r *replaceRuntime) Resume(_ context.Context, in *resource.SessionControl) (*resource.Session, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, "resume "+in.GetRunId())
	if r.broken {
		return nil, status.Error(codes.FailedPrecondition, "no login\nfor work")
	}
	return resource.Session_builder{RuntimeId: in.GetRef().GetRuntimeId(), Status: resource.SessionStatus_builder{RunId: "next", State: "starting"}.Build()}.Build(), nil
}

func (r *replaceRuntime) SaveMcpServers(context.Context, *resource.SaveMcpServersRequest) (*resource.InstallationReceipt, error) {
	return &resource.InstallationReceipt{}, nil
}

func (r *replaceRuntime) OfferSkills(context.Context, *resource.OfferSkillsRequest) (*resource.OfferSkillsReply, error) {
	return &resource.OfferSkillsReply{}, nil
}

func (r *replaceRuntime) called() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.calls)
}

func serveRuntime(t *testing.T, f *templatePods, ip string) *replaceRuntime {
	t.Helper()
	l, err := net.Listen("tcp", fmt.Sprintf("%s:%d", ip, projectspec.Port))
	if err != nil {
		t.Skip("no loopback address of its own:", err)
	}
	r := &replaceRuntime{}
	g := grpc.NewServer(grpc.UnaryInterceptor(func(ctx context.Context, in any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if strings.HasSuffix(info.FullMethod, "/Send") {
			t.Error("a prompt was sent")
		}
		return next(ctx, in)
	}))
	resource.RegisterSessionServiceServer(g, r)
	resource.RegisterInstallationServiceServer(g, r)
	go g.Serve(l)
	t.Cleanup(g.Stop)
	f.created = func(name string) map[string]any {
		s := readyStatus(name)
		s["podIP"] = ip
		return s
	}
	return r
}

// A pod that has to be made again is, once somebody asked for it and the project
// is idle, whatever runtime_rollout says. The sessions that were running are
// resumed; the one that was not is left.
func TestKubeReplaceWhenIdle(t *testing.T) {
	m, f, p := resizeProject(t, `limits: {cpu: "2"}`)
	runtime := serveRuntime(t, f, "127.73.48.2")
	m.kubeSettings.RuntimeRollout = rolloutManual
	probe := &idleProbe{running: map[string]bool{"s1": true}}
	pass := func() (applies int) {
		m.kubeRolloutStep(t.Context(), time.Now(), probe.probe(), probe.probe())
		_, applies = f.count()
		return applies
	}
	if v := change(t, m, p, nil, values("memory", "1Gi")); v.State != needsNew || v.Apply != inPlace {
		t.Fatal(v)
	}
	probe.idle = true
	if pass() != 1 {
		t.Fatal("made again without being asked")
	}
	if v := apply(t, m, p, whenIdle); v.State != needsNew || v.Apply != whenIdle {
		t.Fatal(v)
	}
	// Taken back.
	if v := apply(t, m, p, none); v.Apply != none || pass() != 1 {
		t.Fatal("cancelled, and done", v)
	}
	apply(t, m, p, whenIdle)
	probe.idle = false
	if pass() != 1 || stored(t, m, p).Apply != applyWhenIdle {
		t.Fatal("a busy project was interrupted, or forgotten")
	}
	// Another change does not take back what was asked for.
	if v := change(t, m, p, nil, values("memory", "2Gi")); v.Apply != whenIdle {
		t.Fatal(v)
	}
	probe.idle = true
	if pass() != 2 {
		t.Fatal("an idle project was not replaced")
	}
	now := stored(t, m, p)
	if now.Apply != "" || now.Asleep != nil || now.Error != "" || now.Job.State != "complete" {
		t.Fatalf("%+v", now)
	}
	if got := f.resources(t); !reflect.DeepEqual(got.limits, map[string]string{"memory": "2Gi"}) {
		t.Fatal(got)
	}
	if v := resourcesOf(t, m, p); v.State != inStep || v.Apply != none {
		t.Fatal(v)
	}
	if got := runtime.called(); !slices.Equal(got, []string{"resume r1"}) {
		t.Fatal(got)
	}
	if f.erased != 0 {
		t.Fatal("its volume went with the pod")
	}
	if f.wrote("ResourcesReplaced") != 1 || f.wrote("RuntimeReplaced") != 0 {
		t.Fatal(f.events)
	}
	if pass() != 2 {
		t.Fatal("made again for nothing")
	}
}

// What makes a difference go away, or the pod, ends what was asked for.
func TestKubeReplaceNoLongerWanted(t *testing.T) {
	idle := (&idleProbe{idle: true}).probe()
	t.Run("put back", func(t *testing.T) {
		m, f, p := resizeProject(t, `limits: {cpu: "2"}`)
		change(t, m, p, nil, values("memory", "1Gi"))
		apply(t, m, p, whenIdle)
		if v := change(t, m, p, nil, values("cpu", "2")); v.State != inStep || v.Apply != none || stored(t, m, p).Apply != "" {
			t.Fatal(v)
		}
		m.kubeRolloutStep(t.Context(), time.Now(), idle, idle)
		if _, applies := f.count(); applies != 1 {
			t.Fatal("made again")
		}
	})
	t.Run("restarted by a person", func(t *testing.T) {
		m, f, p := resizeProject(t, `limits: {cpu: "2"}`)
		change(t, m, p, nil, values("memory", "1Gi"))
		apply(t, m, p, whenIdle)
		if _, err := m.StopContainer(t.Context(), &api.ProjectRequest{Workspace: p.ID}); err != nil {
			t.Fatal(err)
		}
		if v := resourcesOf(t, m, p); v.State != noPod || v.Apply != none {
			t.Fatal(v)
		}
		m.kubeRolloutStep(t.Context(), time.Now(), idle, idle)
		if pods, _ := f.count(); pods != 0 {
			t.Fatal("a stopped project was started")
		}
		if _, err := m.StartContainer(t.Context(), &api.ProjectRequest{Workspace: p.ID}); err != nil {
			t.Fatal(err)
		}
		if got := stored(t, m, p).Apply; got != "" {
			t.Fatal(got)
		}
	})
	t.Run("a runtime replaced", func(t *testing.T) {
		m, f, p := resizeProject(t, `limits: {cpu: "2"}`)
		change(t, m, p, nil, values("memory", "1Gi"))
		m.kubeSettings.ToolsImage = "cxz:newer"
		m.kubeRolloutStep(t.Context(), time.Now(), idle, idle)
		if _, applies := f.count(); applies != 2 || f.wrote("RuntimeReplaced") != 1 || stored(t, m, p).Apply != "" {
			t.Fatal(applies, f.events)
		}
	})
}

// Where a node has no room a new pod may find another, and in place it is done
// without one if the room comes first. What a quota refuses it refuses for a new
// pod as well, so the one there is stays.
func TestKubeReplaceOnlyWhereItHelps(t *testing.T) {
	for _, c := range []struct {
		name    string
		refusal string
		says    []string
		want    int
	}{
		{"no room", "", []string{"PodResizePending", "Deferred", saysDeferred}, 2},
		{"in use", "", []string{"PodResizeInProgress", "Error", saysBelowUse}, 2},
		{"node too small", saysNode, nil, 2},
		{"no permission", saysNoPermission, nil, 2},
		{"quota", saysQuota, nil, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, f, p := resizeProject(t, "")
			probe := &idleProbe{idle: true}
			if c.refusal != "" {
				f.refuses(403, c.refusal)
			}
			change(t, m, p, values("cpu", "2"), nil)
			if c.says != nil {
				f.says(c.says[0], c.says[1], c.says[2])
			}
			apply(t, m, p, whenIdle)
			m.kubeRolloutStep(t.Context(), time.Now(), probe.probe(), probe.probe())
			if _, applies := f.count(); applies != c.want {
				t.Fatal(applies)
			}
			err := m.kubeReplaceNow(t.Context(), p.ID, probe.probe())
			if c.want == 2 && err != nil || c.want == 1 && (status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "exceeded quota")) {
				t.Fatal(err)
			}
		})
	}
	m, f, p := resizeProject(t, "")
	probe := &idleProbe{idle: true}
	if v := apply(t, m, p, whenIdle); v.State != inStep || v.Apply != none {
		t.Fatal(v)
	}
	m.kubeSettings.Requests = map[string]string{"cpu": "2"}
	apply(t, m, p, whenIdle)
	f.gives()
	m.kubeRolloutStep(t.Context(), time.Now(), probe.probe(), probe.probe())
	if _, applies := f.count(); applies != 1 || stored(t, m, p).Apply != "" || len(probe.asked) != 0 {
		t.Fatal("made again although the pod had been given them")
	}
}

// Now does not wait for idle, and says when it could not be done.
func TestKubeReplaceNow(t *testing.T) {
	m, f, p := resizeProject(t, `limits: {cpu: "2"}`)
	runtime := serveRuntime(t, f, "127.73.48.3")
	probe := &idleProbe{running: map[string]bool{"s1": true, "s2": true}}
	if err := m.kubeReplaceNow(t.Context(), p.ID, probe.probe()); err != nil || len(probe.asked) != 0 {
		t.Fatal("replaced a pod that is in step", err)
	}
	change(t, m, p, nil, values("memory", "1Gi"))
	if err := m.kubeReplaceNow(t.Context(), p.ID, probe.probe()); err != nil {
		t.Fatal(err)
	}
	if v := resourcesOf(t, m, p); v.State != inStep || !slices.Equal(runtime.called(), []string{"resume r1", "resume r2"}) || !slices.Equal(probe.asked, []string{"prepare-force"}) {
		t.Fatal(v, runtime.called(), probe.asked)
	}
	change(t, m, p, nil, values("cpu", "2"))
	gone := kubeProbe{running: probe.probe().running, ask: func(context.Context, *Project, string, string) (cxzupdate.Health, error) {
		return cxzupdate.Health{}, errors.New("no answer")
	}}
	if err := m.kubeReplaceNow(t.Context(), p.ID, gone); status.Code(err) != codes.Unavailable {
		t.Fatal(err)
	}
	if v := resourcesOf(t, m, p); v.State != needsNew || v.Apply != inPlace {
		t.Fatal(v)
	}
}

// A new pod that is not to be had does not cost the project its old one.
func TestKubeReplaceFallsBack(t *testing.T) {
	m, f, p := resizeProject(t, `{"requests":{"cpu":"1"},"limits":{"cpu":"2"}}`)
	runtime := serveRuntime(t, f, "127.73.48.4")
	probe := &idleProbe{idle: true, running: map[string]bool{"s1": true}}
	change(t, m, p, values("cpu", "3"), values("memory", "1Gi"))
	apply(t, m, p, whenIdle)
	f.unfit = "3"
	m.kubeRolloutStep(t.Context(), time.Now(), probe.probe(), probe.probe())
	if got, want := f.resources(t), (resourceMaps{map[string]string{"cpu": "1"}, map[string]string{"cpu": "2"}}); !reflect.DeepEqual(got, want) {
		t.Fatal(got)
	}
	now := stored(t, m, p)
	if now.Apply != "" || now.Asleep != nil || now.Job.Step != stepResources || !strings.Contains(now.Error, "has those it had before") || !strings.Contains(now.Error, "exceeded quota: q") {
		t.Fatalf("%+v", now)
	}
	if now.settle() {
		t.Fatal("a runtime that answers took the notice back")
	}
	if !slices.Equal(runtime.called(), []string{"resume r1"}) || f.wrote("ResourcesNotApplied") != 1 {
		t.Fatal(runtime.called(), f.events)
	}
	if v := resourcesOf(t, m, p); v.State != needsNew || v.Apply != none {
		t.Fatal(v)
	}
	// Changing it again retires what was said, but not of a session.
	now.notice("session", "session s1 was running")
	if now.retire(stepResources); now.Error != "session s1 was running" || now.Job.Step != "session" || !now.resumed("s1") || now.Error != "" || now.Job.State != "complete" {
		t.Fatalf("%+v", now)
	}
	if change(t, m, p, values("cpu", "1"), values("cpu", "2")); stored(t, m, p).Error != "" {
		t.Fatal(stored(t, m, p).Error)
	}

	// A deletion that is refused leaves everything as it was.
	change(t, m, p, nil, values("memory", "1Gi"))
	apply(t, m, p, whenIdle)
	f.refuse = true
	m.kubeRolloutStep(t.Context(), time.Now(), probe.probe(), probe.probe())
	if now = stored(t, m, p); now.Asleep != nil || now.Job.State != "complete" || now.Apply != applyWhenIdle || probe.asked[len(probe.asked)-1] != "release" {
		t.Fatalf("%+v %v", now, probe.asked)
	}
}

// A session that does not come back is said where a person looks, for either
// kind of replacement, until it is resumed.
func TestKubeReplaceTellsOfSessions(t *testing.T) {
	m, f, p := resizeProject(t, "")
	runtime := serveRuntime(t, f, "127.73.48.5")
	runtime.broken = true
	probe := &idleProbe{idle: true, running: map[string]bool{"s1": true, "s2": true}}
	m.kubeSettings.ToolsImage = "cxz:newer"
	m.kubeRolloutStep(t.Context(), time.Now(), probe.probe(), probe.probe())
	v := seen(t, m)
	lines := strings.Split(v.Error, "\n")
	if v.State != "running" || v.ProvisionStep != "session" || len(lines) != 2 || !strings.HasPrefix(lines[0], "session s1 (Fix it) was running") || !strings.Contains(lines[0], "no login for work") {
		t.Fatal(v)
	}
	if f.wrote("SessionNotResumed") != 2 || stored(t, m, p).settle() {
		t.Fatal(f.events)
	}
	runtime.mu.Lock()
	runtime.broken = false
	runtime.mu.Unlock()
	for i, left := range []string{lines[1], ""} {
		id := fmt.Sprint(i + 1)
		if _, err := m.ResumeSession(t.Context(), &api.Control{SessionId: "s" + id, RunId: "r" + id}); err != nil {
			t.Fatal(err)
		}
		if v = seen(t, m); v.Error != left {
			t.Fatal(v.Error)
		}
	}
	if v.ProvisionState != "complete" || v.ProvisionStep != "ready" {
		t.Fatal(v)
	}
}

// A manager that dies while the pod is away finds a project to wake.
func TestKubeReplaceInterrupted(t *testing.T) {
	m, f, p := resizeProject(t, `limits: {cpu: "2"}`)
	change(t, m, p, nil, values("memory", "1Gi"))
	apply(t, m, p, whenIdle)
	f.created = func(name string) map[string]any { go m.stopOperations(); return map[string]any{"phase": "Pending"} }
	probe := &idleProbe{idle: true, running: map[string]bool{"s1": true}}
	m.kubeRolloutStep(t.Context(), time.Now(), probe.probe(), probe.probe())
	now := stored(t, m, p)
	if now.Asleep == nil || !reflect.DeepEqual(now.Asleep.Sessions, map[string]string{"s1": "r1"}) {
		t.Fatalf("%+v", now)
	}
}

func TestKubeResizeAsksForLittle(t *testing.T) {
	m, f, p := resizeProject(t, "")
	if _, err := m.SetProjectResources(t.Context(), &api.ProjectResourcesChange{Workspace: p.ID}); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	if _, err := m.SetProjectResources(t.Context(), &api.ProjectResourcesChange{Workspace: p.ID, Apply: 99}); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	// In step: reading asks the cluster for nothing more than the pod.
	resourcesOf(t, m, p)
	if sent, dry := f.resizes(); sent+dry != 0 {
		t.Fatal(sent, dry)
	}
}

// Stopping a project whose new pod does not start ends the wait for it.
func TestKubeReplaceStopped(t *testing.T) {
	m, f, p := resizeProject(t, `limits: {cpu: "2"}`)
	change(t, m, p, nil, values("memory", "1Gi"))
	apply(t, m, p, whenIdle)
	made := make(chan struct{})
	f.created = func(string) map[string]any { close(made); return map[string]any{"phase": "Pending"} }
	probe := (&idleProbe{idle: true, running: map[string]bool{"s1": true}}).probe()
	done := make(chan struct{})
	go func() { defer close(done); m.kubeRolloutStep(t.Context(), time.Now(), probe, probe) }()
	<-made
	if _, err := m.StopContainer(t.Context(), &api.ProjectRequest{Workspace: p.ID}); err != nil {
		t.Fatal(err)
	}
	<-done
	now := stored(t, m, p)
	if pods, _ := f.count(); pods != 0 || now.Asleep != nil {
		t.Fatalf("%d pods, %+v", pods, now)
	}
	if v := resourcesOf(t, m, p); v.State != noPod || v.Apply != none {
		t.Fatal(v)
	}
}
