package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/lesomnus/cxz/internal/sessionfork"
)

// forkState is a fork whose files are being copied.
type forkState struct {
	// done is closed when nothing of the fork is running any more and its
	// caller has been answered.
	done   chan struct{}
	cancel context.CancelCauseFunc
}

var errForkStopped = errors.New("the session was stopped during the fork")

const forkBusy = "fork in progress"

// forkGrace is what a connection carrying a fork, or input waiting for one,
// gets past the fork's own deadline. A flush already handed to the disk does
// not stop when the deadline passes.
const forkGrace = 15 * time.Second

// WaitsForFork names the commands that would carry the conversation past the
// point a fork in progress was taken at. They wait for it and then run, as they
// did when the fork held the lock. The others do not: reads change nothing,
// stop ends the fork, and interrupt, unqueue and a catalog refresh put nothing
// into the conversation.
func WaitsForFork(op string) bool {
	switch op {
	case "send", "reply", "permission":
		return true
	}
	return false
}

// serveFork takes the snapshot under mu and copies it without. The agent may
// go on meanwhile: the events are a copy, and the provider history is read only
// as far as it reached at the snapshot.
func (s *Supervisor) serveFork(w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/fork" {
		return false
	}
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", 405)
		return true
	}
	var request sessionfork.Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&request); err != nil {
		http.Error(w, "invalid fork request", 400)
		return true
	}
	extendForFork(w)
	timing := sessionfork.NewTiming()
	request.Timing = timing

	s.mu.Lock()
	// Another fork of this session, asked for by another client.
	if err := s.awaitFork(r.Context()); err != nil {
		s.mu.Unlock()
		http.Error(w, err.Error(), 409)
		return true
	}
	if s.forkClosed {
		s.mu.Unlock()
		http.Error(w, "session is stopping", 409)
		return true
	}
	if s.settingPending != "" || len(s.pending) != 0 {
		s.mu.Unlock()
		http.Error(w, "resolve pending settings or questions before forking", 409)
		return true
	}
	taken := timing.Phase("snapshot")
	session, snap := s.session, s.snap
	spoken := false
	for e := range s.log.Outline() {
		spoken = spoken || e.Kind == "input"
	}
	request, err := sessionfork.Snapshot(s.quotaRoot, session, snap, spoken, request)
	taken()
	if err != nil {
		s.mu.Unlock()
		http.Error(w, err.Error(), 409)
		return true
	}
	if s.forkHistory != nil {
		request.History = s.forkHistory(request.History)
	}
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	ctx, stop := context.WithTimeoutCause(ctx, sessionfork.Deadline, fmt.Errorf("the fork did not finish within %s", sessionfork.Deadline))
	defer stop()
	f := &forkState{done: make(chan struct{}), cancel: cancel}
	s.forking = f
	s.mu.Unlock()
	// Last, after the answer is written: a stopping process waits for this
	// before it closes the connection the answer goes out on.
	defer func() {
		s.mu.Lock()
		s.forking = nil
		s.mu.Unlock()
		close(f.done)
	}()

	// Read outside the lock: a conversation takes long enough to read that a
	// status or an interrupt should not wait for it. Nothing through the snapshot's
	// last record is added to meanwhile.
	reading := timing.Phase("read")
	events, err := s.log.Copy(ctx, snap.LastSeq)
	reading()
	if err != nil {
		http.Error(w, err.Error(), 409)
		return true
	}
	child, err := sessionfork.Prepare(ctx, s.quotaRoot, session, snap, events, request)
	fmt.Fprintln(os.Stderr, timing.Line(session.ID, request.ID, err))
	if err != nil {
		http.Error(w, err.Error(), 409)
	} else {
		json.NewEncoder(w).Encode(child)
	}
	_ = http.NewResponseController(w).Flush()
	return true
}

// extendForFork gives a request that may outlive the server's ordinary limits
// as long as a fork may take.
func extendForFork(w http.ResponseWriter) {
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(sessionfork.Deadline + forkGrace))
}

// awaitFork returns once no fork is being copied. It is called with mu held and
// returns with it held, having let go of it while it waited. An error means the
// caller left first, and then nothing may be done on its behalf.
func (s *Supervisor) awaitFork(ctx context.Context) error {
	for s.forking != nil {
		done := s.forking.done
		s.mu.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
		}
		s.mu.Lock()
		if ctx.Err() != nil {
			return errors.New("canceled while waiting for a fork; nothing was sent")
		}
	}
	return nil
}

// cancelFork ends the copy, if there is one, without waiting for it to clean
// up. Called with mu held.
func (s *Supervisor) cancelFork(cause error) {
	if s.forking != nil {
		s.forking.cancel(cause)
	}
}

// settleFork keeps the process until a fork has finished or taken back what it
// made. An agent that died on its own does not end the fork, whose snapshot is
// already taken; a stop has canceled it by now, and ctx cancels it here.
func (s *Supervisor) settleFork(ctx context.Context) {
	s.mu.Lock()
	s.forkClosed = true
	f := s.forking
	s.mu.Unlock()
	if f == nil {
		return
	}
	select {
	case <-f.done:
	case <-ctx.Done():
		f.cancel(errForkStopped)
		<-f.done
	}
}
