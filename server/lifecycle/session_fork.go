package lifecycle

import (
	"bytes"
	"context"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/sessionalias"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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
	target, elsewhere := projectid.String(source.GetProject().GetId()), false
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
		if elsewhere = target != projectid.String(source.GetProject().GetId()); elsewhere {
			// The two runtimes know only their own sessions. What the child
			// could not be registered under is refused before it is made.
			if err = s.forkIsFree(ctx, project, r.GetClientId(), r.GetAlias()); err != nil {
				return nil, err
			}
		}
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
	saved, err := s.saveSession(ctx, child, r.GetClientId(), r.GetAlias())
	if err != nil || !elsewhere || r.GetAlias() == "" || saved.GetAlias() == r.GetAlias() {
		return saved, err
	}
	// A sweep found the child first, as for an import: see publishImported.
	return s.Next().Session().Patch(projectionContext(ctx), resource.SessionPatchRequest_builder{Ref: sessionRef(child.Id), Alias: ptr(r.GetAlias()), DateUpdatedForce: ptr(true)}.Build())
}

// forkIsFree refuses an alias that is taken and a client id of a session in
// another project than the one the child is for.
func (s SessionServer) forkIsFree(ctx context.Context, project *resource.Project, client, alias string) error {
	if err := s.aliasIsFree(ctx, alias, client); err != nil {
		return err
	}
	v, err := s.Next().Session().Get(ctx, resource.SessionGetRequest_builder{Ref: resource.SessionRef_builder{ClientId: &client}.Build(), Select: resource.SessionSelect_builder{All: ptr(true)}.Build()}.Build())
	if status.Code(err) == codes.NotFound {
		return nil
	}
	if err == nil && !bytes.Equal(v.GetProject().GetId(), project.GetId()) {
		err = status.Error(codes.AlreadyExists, "client_id reused")
	}
	return err
}
