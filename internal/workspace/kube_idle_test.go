package workspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/configtrust"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/projectspec"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func TestParseIdleStop(t *testing.T) {
	for s, want := range map[string]time.Duration{"": 0, "never": 0, "30m": 30 * time.Minute} {
		if got, err := parseIdleStop(s); err != nil || got != want {
			t.Error(s, got, err)
		}
	}
	for _, s := range []string{"30", "5s", "-1h", "0", "soon"} {
		if _, err := parseIdleStop(s); err == nil {
			t.Error(s, "accepted")
		}
	}
	m := kubeManager(t, nil)
	p := &Project{Kube: &KubeProject{}}
	if m.kubeIdleStop(p) != 0 {
		t.Fatal("projects sleep without being asked to")
	}
	m.kubeSettings.IdleStop = "1h"
	if m.kubeIdleStop(p) != time.Hour {
		t.Fatal("the installation's setting is ignored")
	}
	p.Kube.IdleStop = "never"
	if m.kubeIdleStop(p) != 0 {
		t.Fatal("a project cannot stay awake")
	}
}

func TestKubeSleepsAndWakes(t *testing.T) {
	m, f, p := startedProject(t, `{"idle_stop":"10m"}`)
	idle := true
	var asked []string
	probe := kubeProbe{
		ask: func(_ context.Context, _ *Project, action, _ string) (cxzupdate.Health, error) {
			asked = append(asked, action)
			return cxzupdate.Health{Ready: idle, Sessions: map[string]string{"s1": "r1", "s2": "r2"}}, nil
		},
		running: func(context.Context, *Project) (map[string]bool, error) {
			return map[string]bool{"s1": true, "s2": false}, nil
		},
	}
	now := time.Now()
	step := func(after time.Duration) int {
		m.kubeIdleStep(t.Context(), now.Add(after), probe)
		pods, _ := f.count()
		return pods
	}
	if step(0) != 1 || step(9*time.Minute) != 1 {
		t.Fatal("slept too early")
	}
	idle = false
	step(11 * time.Minute)
	idle = true
	if step(12*time.Minute) != 1 || step(21*time.Minute) != 1 {
		t.Fatal("the time did not start again after it was busy")
	}
	if step(23*time.Minute) != 0 {
		t.Fatal("an idle project kept its pod")
	}
	if asked[len(asked)-1] != "prepare" {
		t.Fatal("deleted without closing admission first", asked)
	}
	p, err := m.resolve(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if p.Asleep == nil || len(p.Asleep.Sessions) != 1 || p.Asleep.Sessions["s1"] != "r1" {
		t.Fatalf("%+v", p.Asleep)
	}
	if v := seen(t, m); v.State != "stopped" || v.ProvisionStep != stepAsleep {
		t.Fatal(v)
	}
	// Reading does not wake it, and neither does input to a session that was
	// not running.
	if _, _, err = m.ClientFor(t.Context(), "s1"); err == nil || !strings.Contains(err.Error(), "asleep") {
		t.Fatal(err)
	}
	if _, _, _, err = m.ClientForInput(t.Context(), "s2", "r2"); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if pods, _ := f.count(); pods != 0 {
		t.Fatal("woken by reading")
	}
	// Many at once are one start.
	_, before := f.count()
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() {
			if err := m.kubeWake(t.Context(), p); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	if pods, applies := f.count(); pods != 1 || applies != before+1 {
		t.Fatal(pods, applies-before)
	}
	if p, err = m.resolve(t.Context(), p.ID); err != nil || p.Asleep != nil {
		t.Fatal(p.Asleep, err)
	}
	// Its pod has no runtime that could resume the session, which it says.
	if v := seen(t, m); v.State != "running" || v.ProvisionStep != "session" || !strings.HasPrefix(v.Error, "session s1 was running before") {
		t.Fatal(v)
	}
}

// wokenRuntime is a runtime of a pod that was just started: its session is there
// and has no agent.
type wokenRuntime struct {
	resource.UnimplementedSessionServiceServer
	resource.UnimplementedInstallationServiceServer
	mu    sync.Mutex
	calls []string
}

func (r *wokenRuntime) called(s string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, s)
}

func (r *wokenRuntime) Get(_ context.Context, _ *resource.SessionGetRequest) (*resource.Session, error) {
	return wokenSession("r1", "stopped"), nil
}

func (r *wokenRuntime) Resume(_ context.Context, in *resource.SessionControl) (*resource.Session, error) {
	r.called("resume " + in.GetRunId())
	return wokenSession("r2", "starting"), nil
}

func (r *wokenRuntime) SaveMcpServers(context.Context, *resource.SaveMcpServersRequest) (*resource.InstallationReceipt, error) {
	r.called("mcp")
	return &resource.InstallationReceipt{}, nil
}

func (r *wokenRuntime) OfferSkills(_ context.Context, in *resource.OfferSkillsRequest) (*resource.OfferSkillsReply, error) {
	var p skillconfig.Plan
	if err := json.Unmarshal(in.GetPlan(), &p); err != nil {
		return nil, err
	}
	r.called(fmt.Sprint("repository ", !p.RepositoryOff))
	return &resource.OfferSkillsReply{}, nil
}

func wokenSession(run, state string) *resource.Session {
	return resource.Session_builder{RuntimeId: "s1", Status: resource.SessionStatus_builder{RunId: run, State: state}.Build()}.Build()
}

// A session that is woken starts its agent as any resume does, which reads the
// repository again (TestLifecycle), and is told before what was decided about the
// repository while it slept.
func TestKubeWakeDeliversBeforeItResumes(t *testing.T) {
	const ip = "127.73.48.1"
	l, err := net.Listen("tcp", fmt.Sprintf("%s:%d", ip, projectspec.Port))
	if err != nil {
		t.Skip("no loopback address of its own:", err)
	}
	runtime, g := &wokenRuntime{}, grpc.NewServer()
	resource.RegisterSessionServiceServer(g, runtime)
	resource.RegisterInstallationServiceServer(g, runtime)
	go g.Serve(l)
	t.Cleanup(g.Stop)

	m, f, p := startedProject(t, "")
	f.created = func(name string) map[string]any {
		s := readyStatus(name)
		s["podIP"] = ip
		return s
	}
	if err := m.kubeDeletePod(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	p.Asleep = &KubeSleep{Sessions: map[string]string{"s1": "r1"}}
	if err := m.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetRepositoryInstructions(t.Context(), &api.RepositoryInstructionsInput{Project: p.ID, Enabled: proto.Bool(false)}); err != nil {
		t.Fatal(err)
	}
	if err := m.kubeWake(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	runtime.mu.Lock()
	defer runtime.mu.Unlock()
	if !slices.Equal(runtime.calls, []string{"mcp", "repository false", "resume r1"}) {
		t.Fatal(runtime.calls)
	}
}

func TestKubeStoppedStaysStopped(t *testing.T) {
	m, f, p := startedProject(t, "")
	if _, err := m.StopContainer(t.Context(), &api.ProjectRequest{Workspace: p.ID, ClientId: "c"}); err != nil {
		t.Fatal(err)
	}
	p, _ = m.resolve(t.Context(), p.ID)
	if err := m.kubeWake(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if pods, _ := f.count(); pods != 0 {
		t.Fatal("a project a person stopped was started by using it")
	}
	if v := seen(t, m); v.State != "stopped" || v.ProvisionStep != "stopped" {
		t.Fatal(v)
	}
}

// A person who stops a project that sleeps means it.
func TestKubeStopWhileAsleep(t *testing.T) {
	m, _, p := startedProject(t, "")
	p.Asleep = &KubeSleep{Sessions: map[string]string{"s1": "r1", "s2": "r2"}}
	if err := m.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if was, err := m.StopAsleep(t.Context(), "s1"); err != nil || !was {
		t.Fatal(was, err)
	}
	p, _ = m.resolve(t.Context(), p.ID)
	if _, left := p.Asleep.Sessions["s1"]; left || len(p.Asleep.Sessions) != 1 {
		t.Fatal(p.Asleep.Sessions)
	}
	if _, err := m.StopContainer(t.Context(), &api.ProjectRequest{Workspace: p.ID, ClientId: "c"}); err != nil {
		t.Fatal(err)
	}
	if p, _ = m.resolve(t.Context(), p.ID); p.Asleep != nil {
		t.Fatal("still asleep")
	}
}

func TestKubeSleepRefused(t *testing.T) {
	m, f, p := startedProject(t, "")
	f.refuse = true
	released := false
	probe := kubeProbe{
		ask: func(_ context.Context, _ *Project, action, _ string) (cxzupdate.Health, error) {
			released = action == "release"
			return cxzupdate.Health{Ready: true, Sessions: map[string]string{"s1": "r1"}}, nil
		},
		running: func(context.Context, *Project) (map[string]bool, error) { return map[string]bool{"s1": true}, nil },
	}
	if err := m.kubeSleep(t.Context(), p, time.Hour, probe); err == nil {
		t.Fatal("a refused deletion was not reported")
	}
	p, _ = m.resolve(t.Context(), p.ID)
	if !released || p.Asleep != nil || p.Job.Step != "ready" {
		t.Fatal("a pod that still runs was left closed or recorded asleep", released, p.Asleep, p.Job.Step)
	}
	// Not knowing is not idle.
	probe.ask = func(context.Context, *Project, string, string) (cxzupdate.Health, error) {
		return cxzupdate.Health{}, errors.New("no answer")
	}
	m.kubeSettings.IdleStop = "1m"
	m.kubeIdleStep(t.Context(), time.Now(), probe)
	if len(m.idleSince) != 0 {
		t.Fatal(m.idleSince)
	}
}

// Using a project is not agreeing to what its settings ask of the node.
func TestKubeWakeAsksForTrust(t *testing.T) {
	m, f, p := startedProject(t, "")
	if err := m.kubeDeletePod(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	p.Asleep = &KubeSleep{Sessions: map[string]string{"s1": "r1"}}
	p.Kube.PodTemplate = map[string]any{"spec": map[string]any{"volumes": []any{map[string]any{"name": "host", "hostPath": map[string]any{"path": "/srv"}}}}}
	if err := m.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := m.ClientForInput(t.Context(), "s1", "r1"); err == nil || !strings.Contains(err.Error(), "hostPath") {
		t.Fatal(err)
	}
	if pods, _ := f.count(); pods != 0 {
		t.Fatal("started without asking")
	}
	if p, _ = m.resolve(t.Context(), p.ID); p.Asleep == nil {
		t.Fatal("a refused wake forgot the sessions")
	}
}

// A check answers for a sleeping project as for any other, and is not using it.
// Neither is an answer to the question using it: a wake has none to give.
func TestKubeCheckLeavesAProjectAsleep(t *testing.T) {
	m, f, p := startedProject(t, "")
	if err := m.kubeDeletePod(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	p.Asleep = &KubeSleep{Sessions: map[string]string{}}
	p.Kube.PodTemplate = map[string]any{"spec": map[string]any{"hostNetwork": true}}
	if err := m.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	record := func() string {
		t.Helper()
		p, err := m.resolve(t.Context(), p.ID)
		if err != nil {
			t.Fatal(err)
		}
		b, err := json.Marshal(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	was := record()
	still := func(after string) {
		t.Helper()
		if pods, _ := f.count(); pods != 0 || record() != was {
			t.Fatalf("%s: %d pods, %s, was %s", after, pods, record(), was)
		}
	}
	check := func(yes bool) error {
		return m.CheckContainer(t.Context(), &api.ProjectRequest{Workspace: p.ID, TrustConfig: yes})
	}
	if err := check(false); !configtrust.IsRequired(err) {
		t.Fatal(err)
	}
	still("a check")
	if err := check(true); err != nil {
		t.Fatal(err)
	}
	still("a check with a yes")
	if err := m.kubeWake(t.Context(), p); !configtrust.IsRequired(err) {
		t.Fatal("the yes to a check was taken for a wake's:", err)
	}
	still("a refused wake")

	if _, err := m.StartContainer(t.Context(), &api.ProjectRequest{Workspace: p.ID, TrustConfig: true}); err != nil {
		t.Fatal(err)
	}

	// What was agreed to is not asked about for having slept.
	p, err := m.resolve(t.Context(), p.ID)
	if err != nil || p.TrustedConfig == "" || p.Asleep != nil {
		t.Fatal(p, err)
	}
	if err = m.kubeDeletePod(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	p.Asleep = &KubeSleep{Sessions: map[string]string{}}
	if err = m.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if err = errors.Join(check(false), m.kubeWake(t.Context(), p)); err != nil {
		t.Fatal(err)
	}
	if pods, _ := f.count(); pods != 1 {
		t.Fatal("not woken")
	}
}

// Whoever uses a sleeping project while somebody starts it with a yes waits for
// that start, and is not refused for a question that was answered. One who came
// before the yes is refused, and is not in the way of the start.
//
// Which comes first is which operation is the project's, and not who gets its
// lock: the lock is held here until both are where the case wants them.
func TestKubeWakeAndATrustedStart(t *testing.T) {
	for _, first := range []string{"start", "wake"} {
		t.Run(first+" first", func(t *testing.T) {
			m, f, p := startedProject(t, "")
			if err := m.kubeDeletePod(t.Context(), p); err != nil {
				t.Fatal(err)
			}
			p.Asleep = &KubeSleep{Sessions: map[string]string{}}
			p.Kube.PodTemplate = map[string]any{"spec": map[string]any{"hostNetwork": true}}
			if err := m.save(t.Context(), p); err != nil {
				t.Fatal(err)
			}
			calls := map[string]func(context.Context) error{
				"start": func(ctx context.Context) error {
					_, err := m.StartContainer(ctx, &api.ProjectRequest{Workspace: p.ID, TrustConfig: true})
					return err
				},
				"wake": func(ctx context.Context) error { return m.kubeWake(ctx, p) },
			}
			second := map[string]string{"start": "wake", "wake": "start"}[first]

			lock := m.projectLock(p.ID)
			lock.Lock()
			held := true
			defer func() {
				if held {
					lock.Unlock()
				}
			}()
			one, two := make(chan error, 1), make(chan error, 1)
			go func() { one <- calls[first](t.Context()) }()
			for claimed := ""; claimed != first; time.Sleep(time.Millisecond) {
				m.operations.mu.Lock()
				if op := m.operations.running[p.ID]; op != nil {
					claimed = op.name
				}
				m.operations.mu.Unlock()
				select {
				case err := <-one:
					t.Fatal("over before it had the project:", err)
				default:
				}
			}
			if first == "start" {
				// It is not answered while the start has the project.
				short, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
				defer cancel()
				if err := m.kubeWake(short, p); status.Code(err) != codes.DeadlineExceeded {
					t.Fatal("the wake did not wait for the start:", err)
				}
			}
			go func() { two <- calls[second](t.Context()) }()
			lock.Unlock()
			held = false

			got := map[string]error{first: <-one, second: <-two}
			if got["start"] != nil {
				t.Error("start:", got["start"])
			}
			if refused := configtrust.IsRequired(got["wake"]); refused != (first == "wake") || !refused && got["wake"] != nil {
				t.Error("wake:", got["wake"])
			}
			if pods, _ := f.count(); pods != 1 {
				t.Error(pods, "pods")
			}
			if p, err := m.resolve(t.Context(), p.ID); err != nil || p.Asleep != nil || p.TrustedConfig == "" {
				t.Error(p, err)
			}
		})
	}
}
