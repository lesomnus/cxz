package server

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionfork"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/internal/supervisor"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The keys a fork in flight is known by. Its source, because input to that
// session has to come after it; its client id, because that names the child and
// the child's profile, whichever session it is forked from.
func forkSource(id string) string     { return "source:" + id }
func forkClient(client string) string { return "client:" + client }

// lockAfterFork takes mu once none of these keys belongs to a fork being
// copied. It waits without mu, so what waits here holds up nobody else.
func (s *Server) lockAfterFork(ctx context.Context, keys ...string) error {
	for {
		s.mu.Lock()
		var busy chan struct{}
		for _, key := range keys {
			if busy = s.forks[key]; busy != nil {
				break
			}
		}
		if busy == nil {
			return nil
		}
		s.mu.Unlock()
		select {
		case <-busy:
		case <-ctx.Done():
			return status.FromContextError(ctx.Err()).Err()
		}
	}
}

// claimFork marks the keys as belonging to a fork until release. It is called
// with mu held; release takes mu itself.
func (s *Server) claimFork(keys ...string) (release func()) {
	done := make(chan struct{})
	if s.forks == nil {
		s.forks = map[string]chan struct{}{}
	}
	for _, key := range keys {
		s.forks[key] = done
	}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, key := range keys {
			delete(s.forks, key)
		}
		close(done)
	}
}

// ForkSession holds mu to look the request up and to register the child, and
// not for the copy between them: every command of the project takes mu, and the
// copy is as long as the conversation. See cxz#396.
func (s *Server) ForkSession(ctx context.Context, r *api.SessionForkInput) (*api.Session, error) {
	if s.manager != nil {
		return s.manager.ForkSession(ctx, r)
	}
	if r.ClientId == "" || len(r.ClientId) > 1024 || r.RunId == "" {
		return nil, status.Error(codes.InvalidArgument, "run_id and client_id required")
	}
	keys := []string{forkSource(r.SessionId), forkClient(r.ClientId)}
	if err := s.lockAfterFork(ctx, keys...); err != nil {
		return nil, err
	}
	child, found, err := s.forkedChild(ctx, r)
	var source core.Session
	if err == nil && !found {
		source, err = s.manifest(ctx, r.SessionId)
	}
	if err != nil || found {
		s.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return s.snapshot(ctx, child)
	}
	release := s.claimFork(keys...)
	s.mu.Unlock()
	defer release()

	sum := sha256.Sum256([]byte("cxz.fork:" + source.ID + "\x00" + r.ClientId))
	id := hex.EncodeToString(sum[:12])
	timing := sessionfork.NewTiming()
	child, err = s.copyFork(ctx, source, id, r, timing)
	if err == nil {
		registered := timing.Phase("register")
		child, err = s.registerFork(ctx, source, child, r.Title)
		registered()
	}
	fmt.Fprintln(os.Stderr, timing.Line(source.ID, id, err))
	if err != nil {
		return nil, err
	}
	return s.snapshot(ctx, child)
}

// forkedChild is the child an earlier request with this client id registered.
func (s *Server) forkedChild(ctx context.Context, r *api.SessionForkInput) (child core.Session, found bool, err error) {
	var raw []byte
	err = s.db.QueryRowContext(ctx, "SELECT manifest FROM sessions WHERE create_id=?", r.ClientId).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return child, false, nil
	}
	if err != nil {
		return child, false, err
	}
	if err = json.Unmarshal(raw, &child); err != nil {
		return child, false, err
	}
	if child.Fork == nil || child.Fork.SessionID != r.SessionId || child.Fork.RunID != r.RunId {
		return child, false, status.Error(codes.AlreadyExists, "client_id reused")
	}
	return child, true, nil
}

func (s *Server) registerFork(ctx context.Context, source, child core.Session, title string) (core.Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A fork of a conversation is still about what the conversation was about,
	// so the parent's title is what it keeps unless one was asked for.
	child.Title = source.Title
	if title != "" {
		child.Title = title
	}
	if err := core.WriteJSON(filepath.Join(core.Dir(s.root, child.ID), "session.json"), child); err != nil {
		return child, err
	}
	raw, err := json.Marshal(child)
	if err != nil {
		return child, err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO sessions VALUES(?,?,?)", child.ID, raw, child.CreateID)
	return child, err
}

// copyFork makes the child's files, through the source's supervisor when it has
// one and under the supervisor's lease when it does not.
func (s *Server) copyFork(ctx context.Context, source core.Session, id string, r *api.SessionForkInput, timing *sessionfork.Timing) (child core.Session, err error) {
	// A lost supervisor reply may have completed the snapshot before the manager
	// registered it. The deterministic identity recovers that exact snapshot.
	raw, err := os.ReadFile(filepath.Join(core.Dir(s.root, id), "session.json"))
	if err == nil {
		if err = json.Unmarshal(raw, &child); err != nil {
			return child, err
		}
		if child.ID != id || child.CreateID != r.ClientId || child.Fork == nil || child.Fork.SessionID != source.ID || child.Fork.RunID != r.RunId {
			return child, status.Error(codes.AlreadyExists, "fork identity reused")
		}
		return child, nil
	} else if !os.IsNotExist(err) {
		return child, err
	}
	request := sessionfork.Request{ID: id, ClientID: r.ClientId, RunID: r.RunId, Timing: timing}
	// A placement travels as part of the request, including to a running
	// supervisor, which is why it is in the request rather than beside it.
	if r.ProjectId != "" {
		request.Placement = &sessionfork.Placement{
			ProjectID: r.ProjectId, Workspace: r.Workspace, Account: r.Account,
			AuthBackend: r.AuthBackend, AuthBinding: r.AuthBinding,
		}
	}
	var live core.Snapshot
	if supervisor.Call(ctx, s.root, source.ID, "status", nil, &live) == nil {
		// Its own phases are in the supervisor's log; this is their sum.
		defer timing.Phase("supervisor")()
		if err = supervisor.Call(ctx, s.root, source.ID, "fork", request, &child); err != nil {
			if strings.Contains(err.Error(), "unknown command") {
				return child, status.Error(codes.FailedPrecondition, "this supervisor predates Fork; restart the session after updating the project runtime")
			}
			return child, status.Error(codes.FailedPrecondition, err.Error())
		}
		return child, nil
	}
	lock, err := core.Lock(filepath.Join(core.Dir(s.root, source.ID), "supervisor.lock"))
	if err != nil {
		return child, status.Error(codes.FailedPrecondition, "session is starting or stopping; retry when settled")
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeoutCause(ctx, sessionfork.Deadline, fmt.Errorf("the fork did not finish within %s", sessionfork.Deadline))
	defer cancel()
	// From the parent's store, which is the record. The parent is not
	// running -- that is why this branch exists -- so nothing is
	// appending to it while it is read. See cxz#278.
	taken := timing.Phase("snapshot")
	events, err := storedEvents(ctx, s.root, source.ID)
	taken()
	if err != nil {
		return child, err
	}
	child, err = sessionfork.Prepare(ctx, s.root, source, supervisor.Replay(events), events, request)
	if err != nil {
		return child, status.Error(codes.FailedPrecondition, err.Error())
	}
	return child, nil
}

func storedEvents(ctx context.Context, root, id string) ([]core.Event, error) {
	store, err := sessionstore.Open(ctx, sessionstore.Path(core.Dir(root, id)), id, false)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	return store.Events(ctx)
}
