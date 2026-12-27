// Package resourceclient adapts the existing TUI view models to the payday
// resource API. Runtime view models are not a public wire API.
package resourceclient

import (
	"context"
	"fmt"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/attachmenthttp"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/sessionalias"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"sync"
	"time"
)

type Client struct {
	projects      resource.ProjectServiceClient
	sessions      resource.SessionServiceClient
	accounts      resource.AccountServiceClient
	installation  resource.InstallationServiceClient
	skills        resource.SkillServiceClient
	activations   resource.SkillActivationServiceClient
	mcpServers    resource.McpServerServiceClient
	mcpConnection resource.McpConnectionServiceClient
	Accounts      resource.AccountServiceClient
	Bindings      resource.AuthBindingServiceClient
	uploads       *attachmenthttp.Client
	notifications resource.NotificationServiceClient
	readMu        sync.Mutex
	readStates    map[string]*resource.SessionReadState
	connection    grpc.ClientConnInterface
}

func New(conn grpc.ClientConnInterface, uploads ...*attachmenthttp.Client) *Client {
	c := &Client{
		projects:      resource.NewProjectServiceClient(conn),
		sessions:      resource.NewSessionServiceClient(conn),
		accounts:      resource.NewAccountServiceClient(conn),
		installation:  resource.NewInstallationServiceClient(conn),
		skills:        resource.NewSkillServiceClient(conn),
		activations:   resource.NewSkillActivationServiceClient(conn),
		mcpServers:    resource.NewMcpServerServiceClient(conn),
		mcpConnection: resource.NewMcpConnectionServiceClient(conn),
		Accounts:      resource.NewAccountServiceClient(conn),
		Bindings:      resource.NewAuthBindingServiceClient(conn),
		notifications: resource.NewNotificationServiceClient(conn),
		readStates:    map[string]*resource.SessionReadState{},
		connection:    conn,
	}
	if len(uploads) > 0 {
		c.uploads = uploads[0]
	}
	return c
}
func (c *Client) Close() {
	if c.uploads != nil {
		c.uploads.Close()
	}
}

var _ api.SessionsClient = (*Client)(nil)

func (c *Client) Attach(ctx context.Context, r *api.AttachmentInput, opts ...grpc.CallOption) (*api.Attachment, error) {
	v, err := c.sessions.Attach(ctx, resource.SessionAttachRequest_builder{Ref: sr(r.SessionId), RunId: &r.RunId, Content: r.Content}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.Attachment{Path: v.GetPath()}, nil
}

func ptr[T any](v T) *T { return &v }
func sr(id string) *resource.SessionRef {
	if sessionalias.Valid(id) {
		return resource.SessionRef_builder{Alias: &id}.Build()
	}
	return resource.SessionRef_builder{RuntimeId: &id}.Build()
}
func pr(id string) *resource.ProjectRef { return projectid.Ref(id) }
func (c *Client) view(ctx context.Context, s *resource.Session, opts ...grpc.CallOption) (*api.Session, error) {
	p := s.GetProject()
	if p != nil && len(p.GetId()) > 0 && p.GetWorkspace() == "" {
		var err error
		p, err = c.projects.Get(ctx, resource.ProjectGetRequest_builder{Ref: resource.ProjectRef_builder{Id: p.GetId()}.Build(), Select: resource.ProjectSelect_builder{All: ptr(true)}.Build()}.Build(), opts...)
		if err != nil {
			return nil, err
		}
	}
	v := state(s)
	v.Agent, v.Model, v.CreateId, v.ProjectId, v.Workspace = s.GetAgent(), s.GetModel(), s.GetClientId(), projectid.String(p.GetId()), p.GetWorkspace()
	v.Move, v.MoveLabel = s.GetMove().GetState(), s.GetMove().GetLabel()
	v.ProjectName = p.GetName()
	v.Alias = s.GetAlias()
	v.ProjectAlias = p.GetAlias()
	if a := s.GetAccount(); a != nil {
		if a.GetAlias() == "" {
			var err error
			a, err = c.Accounts.Get(ctx, resource.AccountGetRequest_builder{Ref: resource.AccountRef_builder{Id: a.GetId()}.Build(), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build(), opts...)
			if err != nil {
				return nil, err
			}
		}
		v.Account = a.GetAlias()
		v.AuthBackend = a.GetAuthBackend()
	}
	if b := s.GetAuthBinding(); b != nil {
		if b.GetBindingId() == "" {
			var err error
			b, err = c.Bindings.Get(ctx, resource.AuthBindingGetRequest_builder{Ref: resource.AuthBindingRef_builder{Id: b.GetId()}.Build(), Select: resource.AuthBindingSelect_builder{All: ptr(true)}.Build()}.Build(), opts...)
			if err != nil {
				return nil, err
			}
		}
		v.AuthBinding = b.GetBindingId()
		if b.GetAuthBackend() != "" {
			// The account may log in another way by now; the session does as it was
			// bound until it starts again.
			v.AuthBackend = b.GetAuthBackend()
		}
	}
	if s.GetDateCreated() != nil {
		v.CreatedAt = s.GetDateCreated().AsTime().UnixMilli()
	}
	return v, nil
}

// state is what a session is doing, with nothing that has to be looked up.
func state(s *resource.Session) *api.Session {
	st := s.GetStatus()
	v := &api.Session{Id: s.GetRuntimeId(), Title: s.GetName(), State: st.GetState(), PermissionMode: st.GetPermissionMode(), RunId: st.GetRunId(), VendorId: st.GetVendorId(), LastSeq: st.GetLastSeq(), Queued: st.GetQueued(), ActiveAt: st.GetActiveAt()}
	for _, e := range st.GetPending() {
		v.Pending = append(v.Pending, event(v.Id, e))
	}
	return v
}
func (c *Client) Create(ctx context.Context, r *api.CreateRequest, opts ...grpc.CallOption) (*api.Session, error) {
	if r.Account == "" {
		return nil, ErrAccountRequired
	}
	p, err := c.projects.Add(ctx, resource.ProjectAddRequest_builder{Workspace: r.Workspace}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	if p.GetStatus().GetContainerState() != resource.ContainerState_CONTAINER_STATE_RUNNING {
		if _, err = c.projects.Start(ctx, resource.ProjectStartRequest_builder{Ref: pr(projectid.String(p.GetId())), ClientId: &r.ClientId, Agent: &r.Agent}.Build(), opts...); err != nil {
			return nil, err
		}
	}
	if err = c.ensureAccount(ctx, r.Account, r.Agent, r.AuthBackend, opts...); err != nil {
		return nil, err
	}
	b, err := c.Bind(ctx, projectid.String(p.GetId()), r.Account)
	if err != nil {
		return nil, err
	}
	if (r.AuthBinding != "" && r.AuthBinding != b.GetBindingId()) || (r.AuthBackend != "" && r.AuthBackend != b.GetAuthBackend()) {
		return nil, fmt.Errorf("auth binding/backend mismatch")
	}
	s, err := c.sessions.Add(ctx, resource.SessionAddRequest_builder{Project: pr(projectid.String(p.GetId())), Name: r.Title, ClientId: r.ClientId, Agent: r.Agent, Model: r.Model, Account: ar(r.Account), AuthBinding: br(b.GetBindingId())}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return c.startAdded(ctx, s, r.ClientId, opts...)
}

func (c *Client) startAdded(ctx context.Context, s *resource.Session, clientID string, opts ...grpc.CallOption) (*api.Session, error) {
	state := s.GetStatus()
	// A creation retry returns a previously started session as-is. Restarting a
	// stopped run belongs to an explicit Start/Resume, never an Add retry.
	if state.GetState() == "created" || (state.GetRunId() == "" && (state.GetState() == "failed" || state.GetState() == "starting")) {
		var err error
		s, err = c.sessions.Start(ctx, resource.SessionControl_builder{Ref: resource.SessionRef_builder{Id: s.GetId()}.Build(), RunId: ptr(state.GetRunId()), ClientId: &clientID}.Build(), opts...)
		if err != nil {
			return nil, err
		}
	}
	return c.view(ctx, s, opts...)
}
func (c *Client) Get(ctx context.Context, r *api.SessionRef, opts ...grpc.CallOption) (*api.Session, error) {
	s, err := c.sessions.Get(ctx, resource.SessionGetRequest_builder{Ref: sr(r.Id), Select: resource.SessionSelect_builder{All: ptr(true), Project: resource.ProjectSelect_builder{All: ptr(true)}.Build()}.Build()}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return c.view(ctx, s, opts...)
}
func (c *Client) List(ctx context.Context, _ *api.Empty, opts ...grpc.CallOption) (*api.SessionList, error) {
	out, _, err := c.ListUpdated(ctx, opts...)
	return out, err
}

// ListUpdated is List with when something was last said or done in each session,
// by ID. For one whose runtime does not say it is when the session last changed,
// which cxz's own polling moves too.
func (c *Client) ListUpdated(ctx context.Context, opts ...grpc.CallOption) (*api.SessionList, map[string]time.Time, error) {
	out := &api.SessionList{}
	updated := map[string]time.Time{}
	after := ""
	for {
		page, err := c.sessions.List(ctx, resource.SessionListRequest_builder{Size: 200, After: after}.Build(), opts...)
		if err != nil {
			return nil, nil, err
		}
		for _, s := range page.GetItems() {
			v, err := c.view(ctx, s, opts...)
			if err != nil {
				return nil, nil, err
			}
			out.Sessions = append(out.Sessions, v)
			if v.ActiveAt > 0 {
				updated[v.Id] = time.UnixMilli(v.ActiveAt)
			} else if s.GetDateUpdated() != nil {
				updated[v.Id] = s.GetDateUpdated().AsTime()
			}
		}
		after = page.GetNext()
		if after == "" {
			return out, updated, nil
		}
	}
}
func control(r *api.Control) *resource.SessionControl {
	return resource.SessionControl_builder{Ref: sr(r.SessionId), RunId: &r.RunId, ClientId: &r.ClientId}.Build()
}
func receipt(v *resource.SessionReceipt, err error) (*api.Receipt, error) {
	if err != nil {
		return nil, err
	}
	return &api.Receipt{ClientId: v.GetClientId(), Status: v.GetStatus()}, nil
}
func (c *Client) Resume(ctx context.Context, r *api.Control, opts ...grpc.CallOption) (*api.Session, error) {
	s, err := c.sessions.Resume(ctx, control(r), opts...)
	if err != nil {
		return nil, err
	}
	return c.view(ctx, s, opts...)
}
func (c *Client) Stop(ctx context.Context, r *api.Control, opts ...grpc.CallOption) (*api.Receipt, error) {
	_, err := c.sessions.Stop(ctx, control(r), opts...)
	if err != nil {
		return nil, err
	}
	return &api.Receipt{ClientId: r.ClientId, Status: "accepted"}, nil
}
func (c *Client) Interrupt(ctx context.Context, r *api.Control, opts ...grpc.CallOption) (*api.Receipt, error) {
	return receipt(c.sessions.Interrupt(ctx, control(r), opts...))
}
func (c *Client) Send(ctx context.Context, r *api.Input, opts ...grpc.CallOption) (*api.Receipt, error) {
	return receipt(c.sessions.Send(ctx, resource.SessionSendRequest_builder{Ref: sr(r.SessionId), RunId: &r.RunId, ClientId: &r.ClientId, Text: &r.Text, Cancel: &r.Cancel}.Build(), opts...))
}
func (c *Client) Activity(ctx context.Context, r *api.ActivityInput, opts ...grpc.CallOption) (*api.Receipt, error) {
	return receipt(c.sessions.Activity(ctx, resource.SessionActivityRequest_builder{Ref: sr(r.SessionId), RunId: &r.RunId, ClientId: &r.ClientId, Busy: &r.Busy}.Build(), opts...))
}
func (c *Client) UpdateAgent(ctx context.Context, r *api.AgentUpdateInput, opts ...grpc.CallOption) (*api.AgentUpdateStatus, error) {
	v, e := c.sessions.UpdateAgent(ctx, resource.SessionUpdateRequest_builder{Ref: sr(r.SessionId), RunId: &r.RunId, Binary: &r.Binary, Apply: &r.Apply, SupervisorBinary: &r.SupervisorBinary}.Build(), opts...)
	if e != nil {
		return nil, e
	}
	return &api.AgentUpdateStatus{Ready: v.GetReady(), Reason: v.GetReason(), Binary: v.GetBinary(), State: v.GetState(), SupervisorBinary: v.GetSupervisorBinary(), Revision: v.GetRevision(), Protocol: v.GetProtocol()}, nil
}
func (c *Client) Reply(ctx context.Context, r *api.Answer, opts ...grpc.CallOption) (*api.Receipt, error) {
	return receipt(c.sessions.Reply(ctx, resource.SessionReplyRequest_builder{Ref: sr(r.SessionId), RunId: &r.RunId, ClientId: &r.ClientId, RequestId: &r.RequestId, Allow: &r.Allow, AnswersJson: &r.AnswersJson}.Build(), opts...))
}
func event(id string, e *resource.SessionEvent) *api.Event {
	v := &api.Event{SessionId: id, RunId: e.GetRunId(), Seq: e.GetSeq(), TimeMs: e.GetTimeMs(), Kind: e.GetKind(), Text: e.GetText(), RequestId: e.GetRequestId(), Payload: e.GetPayload(), Heartbeat: e.GetHeartbeat()}
	if r := e.GetResponse(); r != nil {
		v.Response = &api.ResponseMetadata{Model: r.GetModel(), Effort: r.GetEffort(), ModelSource: r.GetModelSource(), EffortSource: r.GetEffortSource(), TurnId: r.GetTurnId(), Phase: r.GetPhase(), CompletionJson: r.GetCompletionJson()}
	}
	return v
}

type stream struct {
	grpc.ServerStreamingClient[resource.SessionEvent]
	id string
}

func (s stream) Recv() (*api.Event, error) {
	e, err := s.ServerStreamingClient.Recv()
	if err != nil {
		return nil, err
	}
	return event(s.id, e), nil
}
func (c *Client) Watch(ctx context.Context, r *api.WatchRequest, opts ...grpc.CallOption) (grpc.ServerStreamingClient[api.Event], error) {
	s, err := c.sessions.Events(ctx, resource.SessionEventsRequest_builder{Ref: sr(r.SessionId), AfterSeq: &r.AfterSeq, ClientId: &r.ClientId}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return stream{s, r.SessionId}, nil
}
func (c *Client) History(ctx context.Context, r *api.WatchRequest, opts ...grpc.CallOption) (*api.EventBatch, error) {
	b, err := c.sessions.History(ctx, resource.SessionEventsRequest_builder{Ref: sr(r.SessionId), AfterSeq: &r.AfterSeq, Limit: &r.Limit}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	v := &api.EventBatch{}
	for _, e := range b.GetEvents() {
		v.Events = append(v.Events, event(r.SessionId, e))
	}
	return v, nil
}

func (c *Client) Models(ctx context.Context, r *api.ModelsRequest, opts ...grpc.CallOption) (*api.ModelsReply, error) {
	v, err := c.sessions.Models(ctx, resource.SessionModelsRequest_builder{Ref: sr(r.SessionId), Refresh: &r.Refresh, RunId: &r.RunId, ClientId: &r.ClientId}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.ModelsReply{LastSeq: v.GetLastSeq(), Data: v.GetData(), RunId: v.GetRunId(),
		CatalogSeq: v.GetCatalogSeq(), CatalogMs: v.GetCatalogMs(), Refreshing: v.GetRefreshing(), Status: v.GetStatus()}, nil
}

func (c *Client) Background(ctx context.Context, r *api.SessionRef, opts ...grpc.CallOption) (*api.BackgroundReply, error) {
	v, err := c.sessions.Background(ctx, resource.SessionBackgroundRequest_builder{Ref: sr(r.Id)}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.BackgroundReply{LastSeq: v.GetLastSeq(), Data: v.GetData()}, nil
}

func (c *Client) Permission(ctx context.Context, r *api.PermissionInput, opts ...grpc.CallOption) (*api.Receipt, error) {
	return receipt(c.sessions.Permission(ctx, resource.SessionPermissionRequest_builder{Ref: sr(r.SessionId), RunId: &r.RunId, ClientId: &r.ClientId, Mode: &r.Mode}.Build(), opts...))
}

func (c *Client) Logs(ctx context.Context, r *api.LogsRequest, opts ...grpc.CallOption) (*api.LogsReply, error) {
	v, err := c.sessions.Logs(ctx, resource.SessionLogsRequest_builder{Ref: sr(r.SessionId), Project: &r.Project}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.LogsReply{Text: v.GetText()}, nil
}

func (c *Client) SessionStorage(ctx context.Context, r *api.SessionRef, opts ...grpc.CallOption) (*api.StorageUsage, error) {
	v, err := c.sessions.Storage(ctx, sr(r.Id), opts...)
	if err != nil {
		return nil, err
	}
	return &api.StorageUsage{
		JournalBytes:  v.GetJournalBytes(),
		ProviderBytes: v.GetProviderBytes(),
		ProfileBytes:  v.GetProfileBytes(),
		TotalBytes:    v.GetTotalBytes(),
	}, nil
}

func (c *Client) FileMappings(ctx context.Context, r *api.FileMappingsInput, opts ...grpc.CallOption) (*api.Receipt, error) {
	out, err := c.installation.SaveSharedFiles(ctx, resource.SaveSharedFilesRequest_builder{Bundle: r.Bundle}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.Receipt{Status: out.GetStatus()}, nil
}

func (c *Client) Memory(ctx context.Context, r *api.MemoryRequest, opts ...grpc.CallOption) (*api.MemoryReply, error) {
	out, err := c.sessions.ReadAgentData(ctx, resource.SessionReadAgentDataRequest_builder{Ref: sr(r.SessionId), Path: &r.Path}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.MemoryReply{Data: out.GetData()}, nil
}

func (c *Client) CopyMemory(ctx context.Context, r *api.CopyMemoryRequest, opts ...grpc.CallOption) (*api.Receipt, error) {
	out, err := c.sessions.CopyAgentData(ctx, resource.SessionCopyAgentDataRequest_builder{Ref: sr(r.SessionId), Path: &r.Path, Target: sr(r.TargetId), TargetPath: &r.TargetPath}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.Receipt{Status: out.GetStatus()}, nil
}

// Conn is what the calls go over, for a caller that makes its own.
func (c *Client) Conn() grpc.ClientConnInterface { return c.connection }
