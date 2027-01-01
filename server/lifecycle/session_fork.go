package lifecycle

import (
	"bytes"
	"context"
	"time"

	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/sessionalias"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func (s SessionServer) Fork(ctx context.Context, r *resource.SessionForkRequest) (*resource.Session, error) {
	s.shared.transition.RLock()
	defer s.shared.transition.RUnlock()
	if r.GetClientId() == "" || r.GetRunId() == "" {
		return nil, status.Error(codes.InvalidArgument, "run_id and client_id required")
	}
	if r.HasProject() != r.HasAccount() {
		// A project the source's account cannot be used in would leave the
		// child unable to start, and an account without a project has nowhere
		// to be bound. Neither is a fork worth beginning.
		return nil, status.Error(codes.InvalidArgument, "a fork into another project needs the account to use there")
	}
	if alias := r.GetAlias(); alias != "" && !sessionalias.Valid(alias) {
		return nil, status.Error(codes.InvalidArgument, sessionalias.Rule)
	}
	source, err := s.resolve(ctx, r.GetRef())
	if err != nil {
		return nil, err
	}
	input := &api.SessionForkInput{SessionId: source.GetRuntimeId(), RunId: r.GetRunId(), ClientId: r.GetClientId(), Title: r.GetName()}
	target := projectid.String(source.GetProject().GetId())
	if r.HasProject() {
		project, err := s.Next().Project().Get(ctx, resource.ProjectGetRequest_builder{Ref: r.GetProject(), Select: resource.ProjectSelect_builder{All: ptr(true)}.Build()}.Build())
		if err != nil {
			return nil, err
		}
		account, err := s.Next().Account().Get(ctx, resource.AccountGetRequest_builder{Ref: r.GetAccount(), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
		if err != nil {
			return nil, err
		}
		if err := inUse(account); err != nil {
			return nil, err
		}
		if account.GetAgent() != source.GetAgent() {
			return nil, status.Error(codes.InvalidArgument, "the account is for another agent")
		}
		key := account.GetProfileKey()
		target = projectid.String(project.GetId())
		binding, err := s.ensureBinding(ctx, target, key, account.GetAgent(), account.GetAuthBackend())
		if err != nil {
			return nil, err
		}
		input.ProjectId, input.Workspace = target, project.GetWorkspace()
		input.Account, input.Agent, input.AuthBackend, input.AuthBinding = key, account.GetAgent(), account.GetAuthBackend(), binding.GetBindingId()
	} else if id := source.GetAccount().GetId(); len(id) > 0 {
		// The child is a new session on the source's own account.
		account, err := s.Next().Account().Get(ctx, resource.AccountGetRequest_builder{Ref: resource.AccountRef_builder{Id: id}.Build(), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
		if err != nil {
			return nil, err
		}
		if err := inUse(account); err != nil {
			return nil, err
		}
	}
	child, err := s.shared.runtime.ForkSession(ctx, input)
	if err != nil {
		return nil, err
	}
	if !projectid.Same(child.ProjectId, target) {
		return nil, status.Error(codes.FailedPrecondition, "fork project mismatch")
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	return s.saveCopy(ctx, child, r.GetClientId(), r.GetAlias(), forkBound(source, child))
}

// forkBound is the time before which the records a child took from its source
// are of another account than the child's: on the source's account what it was
// for the source, and on any other all of them. Never after the child was made,
// for a fork asked for again once the source was switched.
func forkBound(source *resource.Session, child *api.Session) *timestamppb.Timestamp {
	made := timestamppb.New(time.UnixMilli(child.CreatedAt))
	if child.Account == "" {
		return nil
	}
	if !bytes.Equal(resourceID(9, child.Account), source.GetAccount().GetId()) {
		return made
	}
	if bound := source.GetDateAccountBound(); bound == nil || bound.AsTime().Before(made.AsTime()) {
		return bound
	}
	return made
}
