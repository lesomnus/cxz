package sessionfork

import (
	"fmt"
	"strings"
	"time"
)

// Deadline bounds one fork, from its snapshot to a finished child. It bounds
// the copy and not a lock: while it runs, only input to the forked session
// waits. See cxz#396.
//
// The work is linear in the conversation. Measured there, an 846MB codex
// history took 24s to copy, a 238MB one 6s to flush, and 60,051 events 4.4s to
// load; the largest archive on that installation is 888MB, which those rates
// put at about a minute. Three times that leaves room for a loaded host and
// still ends a copy that is not going to finish.
const Deadline = 3 * time.Minute

// Timing is where one fork spent its time. A nil Timing records nothing. It is
// used by the one goroutine that runs the fork.
type Timing struct {
	started time.Time
	phases  []phase
}

type phase struct {
	name string
	took time.Duration
}

func NewTiming() *Timing { return &Timing{started: time.Now()} }

// Phase starts a phase and answers with what ends it. A phase that fails is
// ended like any other, so the record of a failure says how far it got.
func (t *Timing) Phase(name string) func() {
	if t == nil {
		return func() {}
	}
	started := time.Now()
	return func() { t.phases = append(t.phases, phase{name, time.Since(started)}) }
}

// Line is the fork as one line of a log.
func (t *Timing) Line(source, child string, err error) string {
	var b strings.Builder
	fmt.Fprintf(&b, "fork %s -> %s:", source, child)
	if err == nil {
		b.WriteString(" done")
	} else {
		b.WriteString(" failed")
	}
	if t != nil {
		for _, p := range t.phases {
			fmt.Fprintf(&b, " %s=%s", p.name, p.took.Round(time.Millisecond))
		}
		fmt.Fprintf(&b, " total=%s", time.Since(t.started).Round(time.Millisecond))
	}
	if err != nil {
		b.WriteString(": " + strings.TrimSpace(err.Error()))
	}
	return b.String()
}
