package lifecycle

import (
	"bytes"
	"context"
	"strings"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// SwitchAccount rebinds a stopped session to another account of its agent.
//
// The account and auth binding edges are immutable to every generic write; this
// is the one path that changes them, and it changes them together, after the
// runtime has moved the provider history. A session that has never run has no
// runtime manifest and only its resource edges change.
func (s SessionServer) SwitchAccount(ctx context.Context, r *resource.SessionSwitchAccountRequest) (*resource.Session, error) {
	s.shared.transition.RLock()
	defer s.shared.transition.RUnlock()
	if !r.HasRef() || !r.HasAccount() {
		return nil, status.Error(codes.InvalidArgument, "session and account required")
	}
	if err := s.effect(); err != nil {
		return nil, err
	}
	if err := s.sync(ctx); err != nil {
		return nil, err
	}
	get := func(ref *resource.SessionRef) (*resource.Session, error) {
		return s.Next().Session().Get(ctx, resource.SessionGetRequest_builder{Ref: ref, Select: resource.SessionSelect_builder{All: ptr(true), Project: resource.ProjectSelect_builder{All: ptr(true)}.Build(), Account: resource.AccountSelect_builder{All: ptr(true)}.Build(), AuthBinding: resource.AuthBindingSelect_builder{All: ptr(true)}.Build()}.Build()}.Build())
	}
	v, err := get(r.GetRef())
	if err != nil {
		return nil, err
	}
	// Start holds this guard for the whole launch; a switch must not interleave.
	release, err := s.startGuard(ctx, v)
	if err != nil {
		return nil, err
	}
	defer release()
	if v, err = get(resource.SessionRef_builder{Id: v.GetId()}.Build()); err != nil {
		return nil, err
	}
	a, err := s.Next().Account().Get(ctx, resource.AccountGetRequest_builder{Ref: r.GetAccount(), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
	if err != nil {
		return nil, err
	}
	if bytes.Equal(a.GetId(), v.GetAccount().GetId()) && !changedLogin(v, a) {
		return v, nil
	}
	if err := inUse(a); err != nil {
		return nil, err
	}
	if a.GetAgent() != v.GetAgent() {
		return nil, status.Error(codes.InvalidArgument, "the account belongs to another agent")
	}
	if _, err = accounts.Resolve(a.GetAgent(), a.GetAuthBackend()); err != nil {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
	// A Stop answers before the supervisor has exited, so a switch made right
	// after one can still read "stopping". The runtime waits for the exit; it is
	// the one that holds the lock that says when.
	switch v.GetStatus().GetState() {
	case "created", "stopping", "stopped", "interrupted", "failed":
	default:
		return nil, status.Error(codes.FailedPrecondition, "stop the session before switching its account")
	}
	if err = s.rebind(ctx, v, a); err != nil {
		return nil, err
	}
	return get(resource.SessionRef_builder{Id: v.GetId()}.Build())
}

// changedLogin is whether a session's account logs in another way now than when
// the session was bound to it.
func changedLogin(v *resource.Session, a *resource.Account) bool {
	return accounts.ChoosesLogin(a.GetAgent()) && v.GetAuthBinding().GetAuthBackend() != "" && v.GetAuthBinding().GetAuthBackend() != a.GetAuthBackend()
}

// followAccount puts a session that is about to start on the login its account
// has now. One that is running keeps what it was started with. The caller holds
// startGuard, and says whether anything was changed.
func (s SessionServer) followAccount(ctx context.Context, v *resource.Session) (bool, error) {
	if !changedLogin(v, v.GetAccount()) {
		return false, nil
	}
	switch v.GetStatus().GetState() {
	case "created", "stopping", "stopped", "interrupted", "failed":
		return true, s.rebind(ctx, v, v.GetAccount())
	}
	return false, nil
}

// rebind puts a session that is not running on an account, or on its own
// account's present login.
func (s SessionServer) rebind(ctx context.Context, v *resource.Session, a *resource.Account) error {
	key := a.GetProfileKey()
	project := projectid.String(v.GetProject().GetId())
	s.shared.mu.Lock()
	binding, err := s.ensureBinding(ctx, project, key, a.GetAgent(), a.GetAuthBackend())
	s.shared.mu.Unlock()
	if err != nil {
		return err
	}
	// A first start that failed may still have saved its runtime manifest
	// (see Start), so only a session that never asked for one skips the runtime.
	if v.GetStatus().GetState() != "created" || v.GetStatus().GetLoginAsked() {
		var out *api.Session
		out, err = s.shared.runtime.SwitchSessionAccount(ctx, &api.SessionAccountInput{SessionId: v.GetRuntimeId(), Account: key, Agent: a.GetAgent(), AuthBackend: a.GetAuthBackend(), AuthBinding: binding.GetBindingId()})
		if err != nil && !(awaitingFirstRun(v) && runtimeSessionMissing(err)) {
			return err
		}
		if err == nil && out.GetAuthBinding() != "" && out.GetAuthBinding() != binding.GetBindingId() {
			// It came up on its own meanwhile, on the login it had.
			return nil
		}
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	// The generated store has no setter for an immutable edge. Write both
	// columns at once, then publish the change through the store so watchers,
	// the version column and the audit trail see an ordinary update.
	set, args := `account_id=?, auth_binding_id=?`, []any{projectid.String(a.GetId()), projectid.String(binding.GetId())}
	if !bytes.Equal(a.GetId(), v.GetAccount().GetId()) {
		// With the account, so that no reader takes what the session recorded
		// under the old one for the new one's. Another login of the same account
		// leaves it. Records are timed in milliseconds.
		set += `, date_account_bound=?`
		args = append(args, time.Now().UTC().Truncate(time.Millisecond))
	}
	if _, err = s.shared.db.ExecContext(ctx, `UPDATE session SET `+set+` WHERE id=?`, append(args, projectid.String(v.GetId()))...); err != nil {
		return err
	}
	if _, err = s.Next().Session().Patch(ctx, resource.SessionPatchRequest_builder{Ref: resource.SessionRef_builder{Id: v.GetId()}.Build(), DateUpdatedForce: ptr(true)}.Build()); err != nil {
		return err
	}
	return nil
}

// The project runtime answers NotFound; the host manager routing to it answers
// with an untyped error before it can ask.
func runtimeSessionMissing(err error) bool {
	return status.Code(err) == codes.NotFound || strings.Contains(err.Error(), "session not found")
}
