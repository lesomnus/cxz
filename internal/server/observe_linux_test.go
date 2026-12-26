package server

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/testwait"
)

// observed runs the observer over one session directory and returns it.
func observed(t *testing.T, changed func(string) error) (dir, id string) {
	t.Helper()
	root := t.TempDir()
	id = strings.Repeat("a", 24)
	dir = core.Dir(root, id)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- observeJournals(ctx, root, changed) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return dir, id
}

// The observer forgot a session before trying to project it, so one failure
// lost that change until something else wrote to the session. See cxz#397.
func TestObserverRetriesAFailedProjection(t *testing.T) {
	calls := make(chan string, 16)
	var n atomic.Int32
	_, id := observed(t, func(id string) error {
		calls <- id
		if n.Add(1) == 1 {
			return errors.New("not this time")
		}
		return nil
	})
	stuck := testwait.Context(t)
	for i := range 2 {
		select {
		case got := <-calls:
			if got != id {
				t.Fatal("projected another session", got)
			}
		case <-stuck.Done():
			t.Fatalf("attempt %d never came", i+1)
		}
	}
	// Projected now, and nothing has written since.
	select {
	case <-calls:
		t.Fatal("a projected session was projected again")
	case <-time.After(3 * projectionRetryFirst):
	}
}

// A session that keeps failing while it keeps recording is what a loaded host
// looks like, and retrying on every write would add to the load.
func TestObserverBacksOffWhileASessionKeepsWriting(t *testing.T) {
	attempts := make(chan time.Time, 16)
	dir, _ := observed(t, func(string) error { attempts <- time.Now(); return errors.New("never") })
	// The intervals, and not how many attempts fit in a time: a busy host makes
	// an attempt late but never early.
	var at []time.Time
	if !testwait.Until(t, func() bool {
		if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
		for {
			select {
			case v := <-attempts:
				at = append(at, v)
			default:
				return len(at) >= 4
			}
		}
	}) {
		t.Fatal("a failing session stopped being tried after", len(at))
	}
	want := projectionRetryFirst
	for i := 1; i < 4; i++ {
		if got := at[i].Sub(at[i-1]); got < want {
			t.Fatalf("attempt %d came %v after the last, want at least %v", i+1, got, want)
		}
		want *= 2
	}
}
