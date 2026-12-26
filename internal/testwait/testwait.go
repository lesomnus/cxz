// Package testwait bounds what a test waits for by whether it is stuck, not by
// how long it should take.
//
// A budget chosen for what a test does on an idle machine fails on a busy one,
// and says nothing about the code: most of what the tests here wait for is
// SQLite and file syncs, and one sync on a contended disk has taken ten
// seconds. A test that is about time should measure that and nothing else.
package testwait

import (
	"context"
	"testing"
	"time"
)

const (
	// stuck is when a wait is taken for one that will never end.
	stuck = 3 * time.Minute
	// grace is what is left of the binary's -timeout, or a tenth of a short one,
	// to report the failure and clean up. Neither happens once it panics.
	grace = 20 * time.Second
)

// limit is when to give up a wait that starts now and may take most.
func limit(t testing.TB, most time.Duration) time.Time {
	end := time.Now().Add(most)
	if d, ok := t.(interface{ Deadline() (time.Time, bool) }); ok {
		if at, ok := d.Deadline(); ok {
			at = at.Add(-min(grace, time.Until(at)/10))
			if at.Before(end) {
				return at
			}
		}
	}
	return end
}

// Context is for one operation or a handful, and ends with the test.
func Context(t testing.TB) context.Context {
	t.Helper()
	return ContextFor(t, stuck)
}

// ContextFor is a Context for a test of many steps, each with a wait of its own.
func ContextFor(t testing.TB, most time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithDeadline(t.Context(), limit(t, most))
	t.Cleanup(cancel)
	return ctx
}

// Until waits for ok, and reports whether it came.
func Until(t testing.TB, ok func() bool) bool {
	t.Helper()
	for end := limit(t, stuck); ; time.Sleep(20 * time.Millisecond) {
		if ok() {
			return true
		}
		if t.Context().Err() != nil || !time.Now().Before(end) {
			return false
		}
	}
}
