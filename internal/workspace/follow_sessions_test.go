package workspace

import (
	"context"
	"net/http"
	"path"
	"sync"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/testwait"
)

// Every attempt to reach a runtime asks Docker or Kubernetes for it, so a
// project that is stopped must not be asked for again and again, and one with
// no container not at all; starting it is what makes a follower look.
func TestAStoppedProjectIsNotLookedForAgainAndAgain(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]int{}
	m := kubeManager(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked[path.Base(r.URL.Path)]++
		mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"kind":"Status","reason":"NotFound","code":404}`))
	}))
	stopped := &Project{ID: projectid.New(), Name: "stopped", ContainerID: "pod"}
	fresh := &Project{ID: projectid.New(), Name: "fresh"}
	for _, p := range []*Project{stopped, fresh} {
		if err := m.save(t.Context(), p); err != nil {
			t.Fatal(err)
		}
	}
	count := func(p *Project) int {
		mu.Lock()
		defer mu.Unlock()
		return asked[m.kubeResource(p)]
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- m.FollowSessions(ctx, func(context.Context, *api.Session) error { return nil }) }()

	if !testwait.Until(t, func() bool { return count(stopped) == 1 }) {
		t.Fatal("never looked for the runtime")
	}
	time.Sleep(3 * followRetryMost)
	if n := count(stopped); n != 1 {
		t.Fatalf("looked for a stopped runtime %d times in %s", n, 3*followRetryMost)
	}
	if n := count(fresh); n != 0 {
		t.Fatal("looked for a runtime that never was")
	}
	// As a start does. What it starts takes a while to answer.
	fresh.ContainerID = "pod"
	for _, p := range []*Project{stopped, fresh} {
		before := count(p)
		if err := m.save(t.Context(), p); err != nil {
			t.Fatal(err)
		}
		if !testwait.Until(t, func() bool { return count(p) > before }) {
			t.Fatal("a project that changed was not looked at", p.Name)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	// Nobody follows now, and saving is all this does.
	if err := m.save(t.Context(), stopped); err != nil {
		t.Fatal(err)
	}
}
