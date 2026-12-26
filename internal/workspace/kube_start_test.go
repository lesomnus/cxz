package workspace

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/lesomnus/cxz/api"
)

// fakePods is an API server that has pods, and accepts everything else.
type fakePods struct {
	mu      sync.Mutex
	pods    map[string]map[string]any
	created func(name string) map[string]any // status of a new pod
	refuse  bool                             // deletions
	applies int
}

func readyStatus(string) map[string]any {
	return map[string]any{"phase": "Running", "podIP": "127.0.0.1", "containerStatuses": []any{map[string]any{"name": "runtime", "ready": true, "state": map[string]any{"running": map[string]any{"startedAt": "x"}}}}}
}

func (f *fakePods) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, name, ok := strings.Cut(r.URL.Path, "/pods/")
	missing := func() {
		w.WriteHeader(404)
		w.Write([]byte(`{"reason":"NotFound"}`))
	}
	switch {
	case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/pods"):
		items := []any{}
		for _, pod := range f.pods {
			items = append(items, pod)
		}
		json.NewEncoder(w).Encode(map[string]any{"items": items})
	case !ok && r.Method == "GET":
		missing()
	case !ok:
		w.Write([]byte(`{}`))
	case r.Method == "GET":
		if f.pods[name] == nil {
			missing()
			return
		}
		json.NewEncoder(w).Encode(f.pods[name])
	case r.Method == "DELETE" && f.refuse:
		w.WriteHeader(403)
		w.Write([]byte(`{"reason":"Forbidden","message":"no"}`))
	case r.Method == "DELETE":
		delete(f.pods, name)
		w.Write([]byte(`{}`))
	default:
		var pod map[string]any
		json.NewDecoder(r.Body).Decode(&pod)
		pod["status"] = f.created(name)
		f.pods[name] = pod
		f.applies++
		w.Write([]byte(`{}`))
	}
}

func (f *fakePods) count() (pods, applies int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.pods), f.applies
}

func startedProject(t *testing.T, config string) (*Manager, *fakePods, *Project) {
	t.Helper()
	f := &fakePods{pods: map[string]map[string]any{}, created: readyStatus}
	m := kubeManager(t, f)
	p, err := m.kubeRegister(t.Context(), "web", config)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.kubeUp(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	p.Job.State, p.Job.Step = "complete", "ready"
	p.Sessions = []*api.Session{{Id: "s1"}, {Id: "s2"}}
	if err = m.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	return m, f, p
}

func seen(t *testing.T, m *Manager) *api.Project {
	t.Helper()
	list, err := m.Projects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return list.Projects[0]
}

func TestKubeFailedStartLeavesNoPod(t *testing.T) {
	waiting := func(reason, message string) map[string]any {
		return map[string]any{"waiting": map[string]any{"reason": reason, "message": message}}
	}
	for _, v := range []struct {
		name   string
		status map[string]any
		want   string
		kept   int
	}{
		{name: "image", want: "prepare: ImagePullBackOff: no such tag",
			status: map[string]any{"phase": "Pending", "initContainerStatuses": []any{map[string]any{"name": "prepare", "state": waiting("ImagePullBackOff", "no such tag")}}}},
		{name: "prepare", want: "prepare: Error (exit 1): unknown user nosuch",
			status: map[string]any{"phase": "Pending", "initContainerStatuses": []any{map[string]any{"name": "prepare", "state": waiting("CrashLoopBackOff", "back-off 10s"), "lastState": map[string]any{"terminated": map[string]any{"reason": "Error", "exitCode": 1, "message": "unknown user nosuch\n"}}}}}},
		{name: "no room", want: "was not placed on a node within 1s: Unschedulable: 2 Insufficient cpu",
			status: map[string]any{"phase": "Pending", "conditions": []any{map[string]any{"type": "PodScheduled", "status": "False", "reason": "Unschedulable", "message": "2 Insufficient cpu"}}}},
		// Its log is worth reading, and it may recover.
		{name: "crashing", want: "runtime: Error (exit 2): panic", kept: 1,
			status: map[string]any{"phase": "Running", "containerStatuses": []any{map[string]any{"name": "runtime", "restartCount": 1, "state": waiting("CrashLoopBackOff", "back-off"), "lastState": map[string]any{"terminated": map[string]any{"reason": "Error", "exitCode": 2, "message": "panic"}}}}}},
	} {
		t.Run(v.name, func(t *testing.T) {
			f := &fakePods{pods: map[string]map[string]any{}, created: func(string) map[string]any { return v.status }}
			m := kubeManager(t, f)
			p, err := m.kubeRegister(t.Context(), "web", "")
			if err != nil {
				t.Fatal(err)
			}
			if err = m.kubeUp(t.Context(), p); err == nil || !strings.Contains(err.Error(), v.want) {
				t.Fatal(err)
			}
			if pods, _ := f.count(); pods != v.kept {
				t.Fatalf("%d pods left, want %d", pods, v.kept)
			}
		})
	}
}

// Stopping deletes the pod, so the absence of one has to be told apart from a
// project that never had any.
func TestKubeStateWithoutPod(t *testing.T) {
	m, _, p := startedProject(t, "")
	if _, err := m.StopContainer(t.Context(), &api.ProjectRequest{Workspace: p.ID, ClientId: "c"}); err != nil {
		t.Fatal(err)
	}
	if v := seen(t, m); v.State != "stopped" {
		t.Fatal(v)
	}
	if _, err := m.RemoveContainer(t.Context(), &api.ProjectRequest{Workspace: p.ID, ClientId: "c"}); err != nil {
		t.Fatal(err)
	}
	if v := seen(t, m); v.State != "absent" {
		t.Fatal(v)
	}
}

// The time to become ready can run out while the pod is being asked about. That
// said "context deadline exceeded", and not what the pod was waiting for.
func TestKubeStartOutOfTimeSaysWhy(t *testing.T) {
	f := &fakePods{pods: map[string]map[string]any{}, created: func(string) map[string]any {
		return map[string]any{"phase": "Pending", "conditions": []any{map[string]any{"type": "PodScheduled", "status": "False", "reason": "Unschedulable", "message": "2 Insufficient cpu"}}}
	}}
	var asked atomic.Int32
	m := kubeManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" && strings.Contains(r.URL.Path, "/pods/") {
			f.mu.Lock()
			started := f.applies > 0
			f.mu.Unlock()
			if started && asked.Add(1) == 1 {
				<-r.Context().Done()
				return
			}
		}
		f.ServeHTTP(w, r)
	}))
	p, err := m.kubeRegister(t.Context(), "web", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = m.kubeUp(t.Context(), p); err == nil || !strings.Contains(err.Error(), "was not placed on a node within 1s: Unschedulable: 2 Insufficient cpu") {
		t.Fatal(err)
	}
}
