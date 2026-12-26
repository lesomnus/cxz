package lifecycle

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/config"
)

// slowSession answers for one session only when it is let go.
type slowSession struct {
	*fixture
	other   *api.Session
	asked   chan struct{}
	release chan struct{}
}

func (f *slowSession) ResourceSnapshot(context.Context) (*api.ProjectList, *api.SessionList, error) {
	return &api.ProjectList{Projects: []*api.Project{f.p}}, &api.SessionList{Sessions: []*api.Session{f.s, f.other}}, nil
}

func (f *slowSession) Get(ctx context.Context, r *api.SessionRef) (*api.Session, error) {
	if r.Id != f.s.Id {
		return f.other, nil
	}
	f.asked <- struct{}{}
	select {
	case <-f.release:
		return f.s, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Reading one session waits for its supervisor. Every other session waited for
// that too, and gave up with it. See cxz#397.
func TestOneSlowSessionDoesNotHoldUpAnother(t *testing.T) {
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "db"), MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	session := func(id string) *api.Session {
		return &api.Session{Id: id, ProjectId: "project", Agent: "codex", Account: "work", CreateId: id, State: "idle",
			AuthBackend: accounts.ProjectLocalOAuth, AuthBinding: accounts.BindingID("project", "work", accounts.ProjectLocalOAuth)}
	}
	f := &slowSession{fixture: &fixture{p: &api.Project{Id: "project", Workspace: "/w", State: "running"}, s: session("slow")}, other: session("other"),
		asked: make(chan struct{}, 1), release: make(chan struct{})}
	stack, err := Build(t.Context(), db, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	layer, _ := resource.Find[Layer](stack)
	if err = layer.Reconcile(t.Context()); err != nil {
		t.Fatal(err)
	}
	slow := make(chan error, 1)
	go func() { slow <- layer.RefreshSession(t.Context(), "slow") }()
	<-f.asked

	f.other.State = "working"
	other := make(chan error, 1)
	go func() { other <- layer.RefreshSession(t.Context(), "other") }()
	select {
	case err = <-other:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Error("a session waited for another one's supervisor")
	}
	close(f.release)
	if err = <-slow; err != nil {
		t.Fatal(err)
	}
	v, err := stack.Session().Get(t.Context(), resource.SessionGetRequest_builder{Ref: sessionRef("other")}.Build())
	if err != nil || v.GetStatus().GetState() != "working" {
		t.Fatal(v, err)
	}
}

func TestProjectionLock(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		l := newProjectionLock()
		type held struct {
			release func()
			err     error
		}
		start := func(f func() (func(), error)) chan held {
			c := make(chan held, 1)
			go func() { r, err := f(); c <- held{r, err} }()
			synctest.Wait()
			return c
		}
		session := func(id string) func() (func(), error) {
			return func() (func(), error) { return l.session(t.Context(), id) }
		}
		all := func() (func(), error) { return l.all(t.Context()) }
		take := func(c chan held) func() {
			t.Helper()
			synctest.Wait()
			select {
			case h := <-c:
				if h.err != nil {
					t.Fatal(h.err)
				}
				return h.release
			default:
				t.Fatal("waited")
				return nil
			}
		}
		waits := func(c chan held) {
			t.Helper()
			synctest.Wait()
			if len(c) != 0 {
				t.Fatal("did not wait")
			}
		}

		a := take(start(session("a")))
		b := take(start(session("b"))) // another session does not wait
		a2 := start(session("a"))      // the same one does
		waits(a2)
		whole := start(all)
		waits(whole)
		a()
		b()
		w := take(whole) // before the later projection of a
		waits(a2)
		c := start(session("c"))
		waits(c)

		// Giving up leaves nothing behind.
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		for _, f := range []func() (func(), error){
			func() (func(), error) { return l.all(ctx) },
			func() (func(), error) { return l.session(ctx, "a") },
			func() (func(), error) { return l.session(ctx, "d") },
		} {
			if _, err := f(); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatal(err)
			}
		}
		w()
		take(a2)()
		take(c)()
		take(start(all))()
		if len(l.sessions) != 0 {
			t.Fatal("sessions left behind", len(l.sessions))
		}
	})
}
