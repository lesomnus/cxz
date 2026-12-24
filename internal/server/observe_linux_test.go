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
	for i := range 2 {
		select {
		case got := <-calls:
			if got != id {
				t.Fatal("projected another session", got)
			}
		case <-time.After(5 * time.Second):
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
	var n atomic.Int32
	dir, _ := observed(t, func(string) error { n.Add(1); return errors.New("never") })
	// Attempts fall at 0, 0.5s and 1.5s, each up to a tick late.
	for end := time.Now().Add(4 * projectionRetryFirst); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got := n.Load(); got < 2 || got > 3 {
		t.Fatal("attempts did not back off:", got)
	}
}
