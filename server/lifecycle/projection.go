package lifecycle

import (
	"context"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/projectstate"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
	"strings"
	"time"
)

func event(e *api.Event) *resource.SessionEvent {
	v := resource.SessionEvent_builder{RunId: e.RunId, Seq: e.Seq, TimeMs: e.TimeMs, Kind: e.Kind, Text: e.Text, RequestId: e.RequestId, Payload: e.Payload, Heartbeat: e.Heartbeat}.Build()
	if r := e.Response; r != nil {
		v.SetResponse(resource.ResponseMetadata_builder{Model: r.Model, Effort: r.Effort, ModelSource: r.ModelSource, EffortSource: r.EffortSource, TurnId: r.TurnId, Phase: r.Phase, CompletionJson: r.CompletionJson}.Build())
	}
	if a := e.Agent; a != nil {
		v.SetAgent(resource.EventAgent_builder{Id: a.Id, Type: a.Type}.Build())
	}
	return v
}
func sessionStatus(v *api.Session, previous *resource.SessionStatus) *resource.SessionStatus {
	pending := make([]*resource.SessionEvent, 0, len(v.Pending))
	for _, e := range v.Pending {
		pending = append(pending, event(e))
	}
	// A runtime knows a session that has not run only from a start it refused,
	// and has to be asked to forget it.
	asked := v.State == "created" && v.RunId == ""
	// The project may only have seen the login challenge. A registration
	// cannot supersede the Manager's start in progress or its last failure.
	if asked && previous.GetRunId() == "" {
		switch previous.GetState() {
		case "starting":
			return proto.CloneOf(previous)
		case "failed":
			state := proto.CloneOf(previous)
			state.SetLoginAsked(true)
			return state
		}
	}
	return resource.SessionStatus_builder{LoginAsked: asked, State: v.State, PermissionMode: v.PermissionMode, RunId: v.RunId, VendorId: v.VendorId, LastSeq: v.LastSeq, Queued: v.Queued, Pending: pending, ActiveAt: v.ActiveAt}.Build()
}
func projectStatus(v *api.Project) *resource.ProjectStatus {
	return resource.ProjectStatus_builder{ContainerState: projectstate.Of(v.State), ContainerId: v.ContainerId, ContainerName: v.ContainerName, RuntimeOutdated: v.RuntimeOutdated, RemoteUser: v.RemoteUser, RemoteWorkspace: v.RemoteWorkspace, ProvisionState: v.ProvisionState, ProvisionStep: v.ProvisionStep, ProvisionAttempt: v.ProvisionAttempt, Error: v.Error}.Build()
}

func (s Layer) sync(ctx context.Context) error {
	if s.bound {
		return nil
	}
	ctx = projectionContext(ctx)
	release, err := s.shared.projections.all(ctx)
	if err != nil {
		return err
	}
	defer release()
	// No DB transaction or shared.mu is held across Docker/RPC calls.
	projects, sessions, err := s.shared.runtime.ResourceSnapshot(ctx)
	if err != nil {
		return err
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	for _, p := range projects.Projects {
		if p.Id == "" || p.State == "foreign" {
			continue
		}
		if s.shared.retainedMemory {
			_, e := s.Next().Project().Get(ctx, resource.ProjectGetRequest_builder{Ref: projectRef(p.Id)}.Build())
			if e == nil {
				continue
			}
			if status.Code(e) != codes.NotFound {
				return e
			}
		}
		if _, err = s.saveProject(ctx, p); err != nil {
			return err
		}
	}
	for _, v := range sessions.Sessions {
		if s.shared.retainedMemory {
			_, e := s.Next().Session().Get(ctx, resource.SessionGetRequest_builder{Ref: sessionRef(v.Id)}.Build())
			if e == nil {
				continue
			}
			if status.Code(e) != codes.NotFound {
				return e
			}
		}
		if _, err = s.saveSession(ctx, v, ""); err != nil {
			return err
		}
	}
	return nil
}

// Bootstrap once; ordinary resource reads never reconcile Docker/runtime.
// Keep errors retryable rather than poisoning initialization with sync.Once.
// observeWindow is how stale a container observation may be when a read is
// answered. The 30-second reconciliation loop is a safety net for subscribers,
// not a freshness guarantee: a project page that asks is asking now.
//
// It is a window rather than an observation per read because the answer costs a
// Docker inventory. Polling clients share one look; what they cannot do is read
// a conclusion from minutes ago as though it were current -- which is the whole
// reason the state is derived. See docs/plans/project-lifecycle-api.md.
// A variable so a test can close the window rather than wait out the clock.
var observeWindow = 2 * time.Second

// observeProjects refreshes what is known about every project's container, if
// what is known is older than the window. Sessions are not touched: this is the
// container inventory, which is cheap, and not the per-project session calls.
func (s Layer) observeProjects(ctx context.Context) error {
	if s.bound || s.shared.retainedMemory {
		return nil
	}
	s.shared.observedMu.Lock()
	defer s.shared.observedMu.Unlock()
	if time.Since(s.shared.observedAt) < observeWindow {
		return nil
	}
	projects, err := s.shared.runtime.Projects(ctx, &api.Empty{})
	if err != nil {
		// A look that failed leaves the previous one in place, and leaves the
		// window open so the next read tries again. The projects themselves are
		// still answered from the database.
		return nil
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	for _, p := range projects.Projects {
		if p.Id == "" || p.State == "foreign" {
			continue
		}
		if err = s.observeStatus(ctx, p); err != nil {
			return err
		}
	}
	s.shared.observedAt = time.Now()
	return nil
}

// observeStatus updates what is known about a project's container and nothing
// else. It cannot register a project: a container that exists is not a reason
// for a resource to exist, and a project that was erased must not come back
// because its container was still around when the look happened. Registration
// belongs to Add and the initial runtime inventory.
func (s Layer) observeStatus(ctx context.Context, v *api.Project) error {
	srv := s.Next().Project()
	ref := projectRef(v.Id)
	old, err := srv.Get(ctx, resource.ProjectGetRequest_builder{Ref: ref, Select: resource.ProjectSelect_builder{All: ptr(true)}.Build()}.Build())
	if status.Code(err) == codes.NotFound {
		return nil
	}
	if err != nil {
		return err
	}
	state := projectStatus(v)
	if proto.Equal(old.GetStatus(), state) {
		return nil
	}
	_, err = srv.Patch(projectionContext(ctx), resource.ProjectPatchRequest_builder{Ref: ref, Status: state, DateUpdatedForce: ptr(true)}.Build())
	return err
}

func (s Layer) ensureSnapshot(ctx context.Context) error {
	if s.bound {
		return nil
	}
	s.shared.initialMu.Lock()
	defer s.shared.initialMu.Unlock()
	if s.shared.initialized {
		return nil
	}
	if err := s.sync(ctx); err != nil {
		return err
	}
	s.shared.initialized = true
	return nil
}

// RefreshSession projects one local journal change without scanning inventory.
func (s Layer) RefreshSession(ctx context.Context, id string) error {
	ctx = projectionContext(ctx)
	release, err := s.shared.projections.session(ctx, id)
	if err != nil {
		return err
	}
	defer release()
	v, err := s.shared.runtime.Get(ctx, &api.SessionRef{Id: id})
	if err != nil {
		return err
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	old, readErr := s.Next().Session().Get(ctx, resource.SessionGetRequest_builder{Ref: sessionRef(id), Select: resource.SessionSelect_builder{All: ptr(true)}.Build()}.Build())
	if readErr == nil {
		state := sessionStatus(v, old.GetStatus())
		state.SetLastSeq(old.GetStatus().GetLastSeq())
		state.SetActiveAt(old.GetStatus().GetActiveAt())
		// Token/chunk cursors travel on Events. They must not invalidate the
		// resource list on every output fragment while state is unchanged.
		if proto.Equal(old.GetStatus(), state) {
			return nil
		}
	}
	_, err = s.saveSession(ctx, v, "")
	return err
}

// SaveSessionStatus records what a project's runtime says a session is doing,
// without asking anything. It only changes a session there is, so it need not
// wait for a sweep of every project to be over; and since a sweep may have
// recorded something later, what is older than that is left out.
func (s Layer) SaveSessionStatus(ctx context.Context, v *api.Session) error {
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	srv := s.Next().Session()
	old, err := srv.Get(ctx, resource.SessionGetRequest_builder{Ref: sessionRef(v.Id), Select: resource.SessionSelect_builder{All: ptr(true)}.Build()}.Build())
	if status.Code(err) == codes.NotFound {
		return nil // erased, or for a sweep to register
	}
	if err != nil {
		return err
	}
	state := sessionStatus(v, old.GetStatus())
	if old.GetStatus().GetLastSeq() > state.GetLastSeq() || proto.Equal(old.GetStatus(), state) {
		return nil
	}
	_, err = srv.Patch(projectionContext(ctx), resource.SessionPatchRequest_builder{Ref: sessionRef(v.Id), Status: state, DateUpdatedForce: ptr(true)}.Build())
	return err
}
func (s Layer) saveProject(ctx context.Context, v *api.Project) (*resource.Project, error) {
	srv := s.Next().Project()
	ref := projectRef(v.Id)
	old, err := srv.Get(ctx, resource.ProjectGetRequest_builder{Ref: ref, Select: resource.ProjectSelect_builder{All: ptr(true)}.Build()}.Build())
	state := projectStatus(v)
	if status.Code(err) == codes.NotFound {
		alias, err := s.alias(ctx, v.Id, v.Name, v.Alias)
		if err != nil {
			return nil, err
		}
		return srv.Add(ctx, resource.ProjectAddRequest_builder{Id: projectid.Bytes(v.Id), Alias: alias, Name: v.Name, Workspace: v.Workspace, Config: v.Config, Status: state}.Build())
	}
	if err != nil {
		return nil, err
	}
	if proto.Equal(old.GetStatus(), state) && old.GetConfig() == v.Config {
		return old, nil
	}
	return srv.Patch(ctx, resource.ProjectPatchRequest_builder{Ref: ref, Config: &v.Config, Status: state, DateUpdatedForce: ptr(true)}.Build())
}

// madeAt is when the runtime made a session.
func madeAt(v *api.Session) *timestamppb.Timestamp {
	return timestamppb.New(time.UnixMilli(v.CreatedAt))
}

func (s Layer) saveSession(ctx context.Context, v *api.Session, clientID string) (*resource.Session, error) {
	return s.saveCopy(ctx, v, clientID, "", nil)
}

// saveCopy saves a session that may hold another one's records, under the alias
// that was asked for. bound is the time before which those records are of an
// account other than the session's; nil when there is none.
func (s Layer) saveCopy(ctx context.Context, v *api.Session, clientID, alias string, bound *timestamppb.Timestamp) (*resource.Session, error) {
	srv := s.Next().Session()
	ref := sessionRef(v.Id)
	old, err := srv.Get(ctx, resource.SessionGetRequest_builder{Ref: ref, Select: resource.SessionSelect_builder{All: ptr(true)}.Build()}.Build())
	state := sessionStatus(v, old.GetStatus())
	if status.Code(err) == codes.NotFound {
		if clientID == "" {
			clientID = v.CreateId
		}
		if clientID == "" {
			clientID = "recovered:" + v.Id
		}
		var account *resource.AccountRef
		if v.Account != "" {
			if err := s.ensureAccount(ctx, v.Account, v.Agent, v.AuthBackend); err != nil {
				return nil, err
			}
			account = runtimeAccountRef(v.Account)
		}
		binding, err := s.ensureBinding(ctx, v.ProjectId, v.Account, v.Agent, v.AuthBackend, v.AuthBinding)
		if err != nil {
			return nil, err
		}
		if binding.GetBindingId() != v.AuthBinding {
			return nil, status.Error(codes.FailedPrecondition, "runtime auth binding mismatch")
		}
		// A name that was asked for, or a word nobody is using. The unique
		// index is what refuses a collision either way.
		if alias == "" {
			alias, err = s.newSessionAlias(ctx)
			if err != nil {
				return nil, err
			}
		}
		var move *resource.SessionMove
		if s.shared.manager && strings.HasPrefix(v.CreateId, arrivingClient) {
			move = resource.SessionMove_builder{State: moveArriving, Date: timestamppb.Now()}.Build()
			if bound == nil {
				bound = madeAt(v)
			}
		}
		return srv.Add(ctx, resource.SessionAddRequest_builder{Move: move, Id: resourceID(8, v.Id), Alias: &alias, Name: v.Title, Project: projectRef(v.ProjectId), Agent: v.Agent, Model: v.Model, Account: account, AuthBinding: bindingRef(v.AuthBinding), RuntimeId: v.Id, ClientId: clientID, DateCreated: madeAt(v), DateAccountBound: bound, Status: state}.Build())
	}
	if err != nil {
		return nil, err
	}
	// Existing sessions are updated here only from runtime state. Explicit
	// metadata edits write through their own handler.
	ctx = projectionContext(ctx)
	if bound != nil && !old.HasDateAccountBound() {
		// A sweep found the copy first, and it cannot tell one.
		if old, err = srv.Patch(ctx, resource.SessionPatchRequest_builder{Ref: ref, DateAccountBound: bound, DateUpdatedForce: ptr(true)}.Build()); err != nil {
			return nil, err
		}
	}
	if old.GetStatus().GetLastSeq() > state.GetLastSeq() || (proto.Equal(old.GetStatus(), state) && old.GetName() == v.Title) {
		return old, nil
	}
	return srv.Patch(ctx, resource.SessionPatchRequest_builder{Ref: ref, Name: ptr(v.Title), Status: state, DateUpdatedForce: ptr(true)}.Build())
}
