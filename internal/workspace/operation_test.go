package workspace

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/configtrust"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type startRig struct {
	*Manager
	id, dir string
}

// newStartRig is a manager with one project whose container exists. Its
// devcontainer CLI says it started, then does as the given script says.
func newStartRig(t *testing.T, devcontainer string) *startRig {
	t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec(`CREATE TABLE projects(id TEXT PRIMARY KEY,data BLOB NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	owner, work, dir := strings.Repeat("o", 24), t.TempDir(), t.TempDir()
	config := filepath.Join(work, ".devcontainer.json")
	if err = os.WriteFile(config, []byte(`{"image":"x"}`), 0600); err != nil {
		t.Fatal(err)
	}
	docker := `#!/bin/sh
case "$1" in
ps) echo c;;
inspect) echo '[{"Id":"c","Config":{"Labels":{"cxz.owner":"` + owner + `","cxz.project":"p","devcontainer.local_folder":"` + work + `"}},"State":{"Running":true}}]';;
esac
`
	devcontainer = "#!/bin/sh\necho run >> " + dir + "/runs\n" + devcontainer + "\necho '{\"containerId\":\"c\"}'\n"
	for name, script := range map[string]string{"docker": docker, "devcontainer": devcontainer} {
		if err = os.WriteFile(filepath.Join(dir, name), []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("RIG", dir)
	m := &Manager{DB: db, Root: t.TempDir(), Owner: owner, WorkspaceRoot: filepath.Dir(work)}
	t.Cleanup(m.Close)
	p := &Project{ID: "p", Name: "p", Workspace: work, Config: config, ContainerID: "c", RemoteUser: "root"}
	if err = m.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	return &startRig{m, p.ID, dir}
}

const untilReleased = `while [ ! -e "$RIG/release" ]; do sleep 0.02; done`

func (r *startRig) runs() int {
	b, _ := os.ReadFile(filepath.Join(r.dir, "runs"))
	return strings.Count(string(b), "run")
}

func (r *startRig) release(t *testing.T) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(r.dir, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
}

func (r *startRig) project(t *testing.T) *Project {
	t.Helper()
	p, err := r.resolve(context.Background(), r.id)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never: " + what)
		}
	}
}

type startAnswer struct {
	receipt *api.Receipt
	err     error
}

func (r *startRig) start(ctx context.Context, client string) <-chan startAnswer {
	out := make(chan startAnswer, 1)
	go func() {
		v, err := r.StartContainer(ctx, &api.ProjectRequest{Workspace: r.id, ClientId: client})
		out <- startAnswer{v, err}
	}()
	return out
}

func TestStartOutlivesItsCaller(t *testing.T) {
	r := newStartRig(t, untilReleased)
	ctx, leave := context.WithCancel(t.Context())
	started := r.start(ctx, "tab")
	eventually(t, "the CLI ran", func() bool { return r.runs() == 1 })
	leave()
	if a := <-started; status.Code(a.err) != codes.Canceled {
		t.Fatal("the caller that left was not let go", a.err)
	}
	if p := r.project(t); p.Job.State != "running" || p.Error != "" {
		t.Fatalf("the start did not go on: %+v %q", p.Job, p.Error)
	}
	if _, err := r.QuietForUpdate(t.Context()); err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatal("an update could replace the manager during a start", err)
	}
	r.release(t)
	eventually(t, "the start completed", func() bool { return r.project(t).Job.State == "complete" })
	if p := r.project(t); p.Job.Step != "ready" || p.Error != "" {
		t.Fatalf("%+v %q", p.Job, p.Error)
	}
}

func TestStartFailureIsRecordedForACallerThatLeft(t *testing.T) {
	r := newStartRig(t, untilReleased+"\necho 'no space left on device' >&2; exit 1")
	ctx, leave := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer leave()
	started := r.start(ctx, "tab")
	eventually(t, "the CLI ran", func() bool { return r.runs() == 1 })
	if a := <-started; status.Code(a.err) != codes.DeadlineExceeded {
		t.Fatal(a.err)
	}
	r.release(t)
	eventually(t, "the start failed", func() bool { return r.project(t).Job.State == "failed" })
	list, err := r.Projects(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if v := list.Projects[0]; v.ProvisionState != "failed" || !strings.Contains(v.Error, "no space left on device") {
		t.Fatal("clients cannot see why", v)
	}
}

func TestSecondStartJoinsTheRunningOne(t *testing.T) {
	r := newStartRig(t, untilReleased)
	first := r.start(t.Context(), "one")
	eventually(t, "the CLI ran", func() bool { return r.runs() == 1 })
	second := r.start(t.Context(), "two")
	select {
	case a := <-second:
		t.Fatal("the second start did not wait", a)
	case <-time.After(50 * time.Millisecond):
	}
	r.release(t)
	for client, c := range map[string]<-chan startAnswer{"one": first, "two": second} {
		if a := <-c; a.err != nil || a.receipt.ClientId != client || a.receipt.Status != "started" {
			t.Fatal(client, a.receipt, a.err)
		}
	}
	if n := r.runs(); n != 1 {
		t.Fatalf("the CLI ran %d times", n)
	}
	// It is over, so another start is another start.
	if a := <-r.start(t.Context(), "three"); a.err != nil || r.runs() != 2 {
		t.Fatal(a.err, r.runs())
	}
}

// A start that asks for something else must not be answered with the running
// one's result, and must not start if its caller is gone by its turn.
func TestDifferentStartWaitsItsTurn(t *testing.T) {
	r := newStartRig(t, untilReleased)
	first := r.start(t.Context(), "one")
	eventually(t, "the CLI ran", func() bool { return r.runs() == 1 })
	other := &api.ProjectRequest{Workspace: r.id, ClientId: "two", TrustConfig: true}
	ctx, leave := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer leave()
	if _, err := r.StartContainer(ctx, other); status.Code(err) != codes.DeadlineExceeded {
		t.Fatal(err)
	}
	r.release(t)
	if a := <-first; a.err != nil || r.runs() != 1 {
		t.Fatal(a.err, r.runs())
	}
	if _, err := r.StartContainer(t.Context(), other); err != nil || r.runs() != 2 {
		t.Fatal(err, r.runs())
	}
}

func (r *startRig) configure(t *testing.T, config string) {
	t.Helper()
	if err := os.WriteFile(r.project(t).Config, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
}

// Waiting with a start is to be told how it went. One that was said yes to is
// not for a caller who did not say so.
func TestStartWithoutTrustNeitherStartsNorJoins(t *testing.T) {
	// The first yes is held before it is recorded, by the project's lock.
	r := newStartRig(t, untilReleased)
	r.configure(t, `{"image":"x","privileged":true}`)
	lock := r.projectLock(r.id)
	lock.Lock()
	trusted := make(chan startAnswer, 1)
	go func() {
		v, err := r.StartContainer(t.Context(), &api.ProjectRequest{Workspace: r.id, ClientId: "one", TrustConfig: true})
		trusted <- startAnswer{v, err}
	}()
	eventually(t, "the trusted start was accepted", func() bool { return r.working() == 1 })
	refused := func(when string) {
		t.Helper()
		select {
		case a := <-r.start(t.Context(), "two"):
			if !configtrust.IsRequired(a.err) || a.receipt != nil {
				t.Fatal(when, a)
			}
		case <-time.After(10 * time.Second):
			t.Fatal(when, "it waited with the start that was trusted")
		}
	}
	refused("before the trusted start ran:")
	if p := r.project(t); p.TrustedConfig != "" || p.Job.State != "" || p.Error != "" || r.runs() != 0 {
		t.Fatalf("a refused start left something: %+v", p)
	}
	lock.Unlock()
	eventually(t, "the CLI ran", func() bool { return r.runs() == 1 })

	// Changed since: the recorded yes is to something else.
	r.configure(t, `{"image":"x","privileged":true,"runArgs":["--pid=host"]}`)
	refused("after the configuration changed:")
	r.release(t)
	if a := <-trusted; a.err != nil {
		t.Fatal(a.err)
	}
	if n := r.runs(); n != 1 {
		t.Fatalf("the CLI ran %d times", n)
	}
}

// A yes to a changed configuration is no part of a start that is already
// running, and does not become its record.
func TestJoiningAStartDoesNotAddTrust(t *testing.T) {
	r := newStartRig(t, untilReleased)
	first := r.start(t.Context(), "one")
	eventually(t, "the CLI ran", func() bool { return r.runs() == 1 })
	r.configure(t, `{"image":"x","privileged":true}`)
	ctx, leave := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer leave()
	if _, err := r.StartContainer(ctx, &api.ProjectRequest{Workspace: r.id, TrustConfig: true}); status.Code(err) != codes.DeadlineExceeded {
		t.Fatal("it did not wait its turn", err)
	}
	r.release(t)
	if a := <-first; a.err != nil {
		t.Fatal(a.err)
	}
	if p := r.project(t); p.TrustedConfig != "" {
		t.Fatal("the running start took over a yes that was not for it", p.TrustedConfig)
	}
}

// What was said yes to is what was read then, not what is there by the time
// the start's turn comes.
func TestTrustIsForWhatWasAsked(t *testing.T) {
	r := newStartRig(t, "")
	r.configure(t, `{"image":"x","privileged":true}`)
	lock := r.projectLock(r.id)
	lock.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := r.StartContainer(t.Context(), &api.ProjectRequest{Workspace: r.id, TrustConfig: true})
		done <- err
	}()
	eventually(t, "the start was accepted", func() bool { return r.working() == 1 })
	r.configure(t, `{"image":"x","privileged":true,"runArgs":["--pid=host"]}`)
	lock.Unlock()
	if err := <-done; !configtrust.IsRequired(err) || !strings.Contains(err.Error(), "/runArgs/0") {
		t.Fatal(err)
	}
	if r.runs() != 0 || r.project(t).TrustedConfig != "" {
		t.Fatal("it went on")
	}
}

func TestKubeStartWithoutTrustNeitherStartsNorJoins(t *testing.T) {
	asked, release := make(chan struct{}, 1), make(chan struct{})
	m := kubeManager(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case asked <- struct{}{}:
		default:
		}
		<-release
		http.Error(w, "quota exceeded", http.StatusForbidden)
	}))
	t.Cleanup(m.Close)
	m.kubeSettings.Build = KubeBuild{BuildKit: "tcp://builder.invalid:1", Registry: "registry.invalid/x"}
	p, err := m.kubeRegister(t.Context(), "web", `{"image":"node:24","pod_template":{"spec":{"hostNetwork":true}}}`)
	if err != nil {
		t.Fatal(err)
	}
	lock := m.projectLock(p.ID)
	lock.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := m.StartContainer(t.Context(), &api.ProjectRequest{Workspace: "web", TrustConfig: true})
		done <- err
	}()
	eventually(t, "the trusted start was accepted", func() bool { return m.working() == 1 })
	ctx, leave := context.WithTimeout(t.Context(), 10*time.Second)
	defer leave()
	if _, err = m.StartContainer(ctx, &api.ProjectRequest{Workspace: "web"}); !configtrust.IsRequired(err) {
		t.Fatal(err)
	}
	if _, err = m.BuildProject(ctx, &api.BuildProjectInput{Workspace: "web"}); !configtrust.IsRequired(err) {
		t.Fatal("a build made the pod without asking:", err)
	}
	lock.Unlock()
	<-asked
	close(release)
	if err = <-done; err == nil || !strings.Contains(err.Error(), "quota exceeded") {
		t.Fatal(err)
	}
}

func TestStopInterruptsAStart(t *testing.T) {
	// The CLI's children do the work; they have to go with it.
	r := newStartRig(t, `sleep 300 & echo $! > "$RIG/child.next"; mv "$RIG/child.next" "$RIG/child"; wait`)
	started := r.start(t.Context(), "tab")
	var child int
	eventually(t, "the CLI ran", func() bool {
		b, err := os.ReadFile(filepath.Join(r.dir, "child"))
		if err == nil {
			child, err = strconv.Atoi(strings.TrimSpace(string(b)))
		}
		return err == nil
	})
	if _, err := r.StopContainer(t.Context(), &api.ProjectRequest{Workspace: r.id}); err != nil {
		t.Fatal(err)
	}
	if a := <-started; status.Code(a.err) != codes.Aborted || !strings.Contains(a.err.Error(), "request to stop") {
		t.Fatal("the start does not say who ended it", a.err)
	}
	if p := r.project(t); p.Job.State != "complete" || p.Job.Step != "stopped" || p.Error != "" {
		t.Fatalf("%+v %q", p.Job, p.Error)
	}
	eventually(t, "the CLI's child ended", func() bool {
		b, err := os.ReadFile("/proc/" + strconv.Itoa(child) + "/stat")
		return err != nil && syscall.Kill(child, 0) != nil || strings.Contains(string(b), ") Z ")
	})
}

func TestCloseInterruptsAStartAndSaysSo(t *testing.T) {
	r := newStartRig(t, "exec sleep 300")
	ctx, leave := context.WithCancel(t.Context())
	started := r.start(ctx, "tab")
	eventually(t, "the CLI ran", func() bool { return r.runs() == 1 })
	leave()
	<-started
	r.Close()
	if p := r.project(t); p.Job.State != "interrupted" || !strings.Contains(p.Error, "manager stopped during start") {
		t.Fatalf("%+v %q", p.Job, p.Error)
	}
	if a := <-r.start(t.Context(), "late"); status.Code(a.err) != codes.Unavailable {
		t.Fatal("a manager that is stopping accepted a start", a.err)
	}
}

func TestStartHasALimitOfItsOwn(t *testing.T) {
	previous := provisionLimit
	provisionLimit = 300 * time.Millisecond
	t.Cleanup(func() { provisionLimit = previous })
	r := newStartRig(t, "exec sleep 300")
	a := <-r.start(t.Context(), "tab")
	if status.Code(a.err) != codes.DeadlineExceeded || !strings.Contains(a.err.Error(), "gave up after 300ms") {
		t.Fatal(a.err)
	}
	if p := r.project(t); p.Job.State != "failed" || !strings.Contains(p.Error, "gave up after") {
		t.Fatalf("%+v %q", p.Job, p.Error)
	}
}

func TestKubeStartOutlivesItsCaller(t *testing.T) {
	asked, release := make(chan struct{}, 1), make(chan struct{})
	m := kubeManager(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case asked <- struct{}{}:
		default:
		}
		<-release
		http.Error(w, "quota exceeded", http.StatusForbidden)
	}))
	t.Cleanup(m.Close)
	p, err := m.kubeRegister(t.Context(), "web", "node:24")
	if err != nil {
		t.Fatal(err)
	}
	ctx, leave := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := m.StartContainer(ctx, &api.ProjectRequest{Workspace: "web"})
		done <- err
	}()
	<-asked
	leave()
	if err = <-done; status.Code(err) != codes.Canceled {
		t.Error(err)
	}
	close(release)
	eventually(t, "the start failed", func() bool {
		p, err = m.resolve(t.Context(), p.ID)
		return err == nil && p.Job.State == "failed"
	})
	if !strings.Contains(p.Error, "quota exceeded") {
		t.Fatal(p.Error)
	}
}

// A runtime that answers disproves a failed start, but not a failed build: it
// answers from the image before.
func TestSettleKeepsAFailedBuild(t *testing.T) {
	p := Project{Error: "image build failed", Job: ProvisionJob{State: "failed", Step: "build"}}
	if p.settle() || p.Error == "" || p.Job.State != "failed" {
		t.Fatalf("%+v %q", p.Job, p.Error)
	}
}
