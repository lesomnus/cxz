package resourceclient

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/mcpkind"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

func (c *Client) GetMcpServers(ctx context.Context, r *api.McpServersInput, opts ...grpc.CallOption) (*api.McpServersReply, error) {
	in, err := c.projectHandle(ctx, r.Project, opts...)
	if err != nil {
		return nil, err
	}
	return mcpServersReply(c.mcpServers.List(ctx, resource.McpServerListRequest_builder{In: &in}.Build(), opts...))
}

func (c *Client) PutMcpServer(ctx context.Context, r *api.PutMcpServerInput, opts ...grpc.CallOption) (*api.McpServersReply, error) {
	return mcpServersReply(c.mcpServers.Put(ctx, resource.McpServerPutRequest_builder{
		Id: &r.Id, Server: resourceMcpServer(r.Server),
		KeepEnv: r.KeepEnv, KeepHeaders: r.KeepHeaders,
	}.Build(), opts...))
}

func (c *Client) RemoveMcpServer(ctx context.Context, r *api.McpServerInput, opts ...grpc.CallOption) (*api.McpServersReply, error) {
	return mcpServersReply(c.mcpServers.Remove(ctx, resource.McpServerRemoveRequest_builder{Id: &r.Id}.Build(), opts...))
}

func (c *Client) SetMcpServerDefault(ctx context.Context, r *api.McpServerDefaultInput, opts ...grpc.CallOption) (*api.McpServersReply, error) {
	return mcpServersReply(c.mcpServers.SetDefault(ctx, resource.McpServerDefaultRequest_builder{
		Id: &r.Id, Enabled: &r.Enabled,
	}.Build(), opts...))
}

func (c *Client) SetProjectMcpServer(ctx context.Context, r *api.ProjectMcpServerInput, opts ...grpc.CallOption) (*api.McpServersReply, error) {
	in, err := c.projectHandle(ctx, r.Project, opts...)
	if err != nil {
		return nil, err
	}
	return mcpServersReply(c.mcpServers.Enable(ctx, resource.McpServerEnableRequest_builder{
		Id: &r.Id, In: &in, Enabled: &r.Enabled,
	}.Build(), opts...))
}

func (c *Client) ClearProjectMcpServer(ctx context.Context, r *api.ClearProjectMcpServerInput, opts ...grpc.CallOption) (*api.McpServersReply, error) {
	in, err := c.projectHandle(ctx, r.Project, opts...)
	if err != nil {
		return nil, err
	}
	return mcpServersReply(c.mcpServers.Clear(ctx, resource.McpServerClearRequest_builder{
		Id: &r.Id, In: &in,
	}.Build(), opts...))
}

func (c *Client) McpSessions(ctx context.Context, r *api.McpSessionsInput, opts ...grpc.CallOption) (*api.McpSessionsReply, error) {
	project, err := c.projectHandle(ctx, r.Project, opts...)
	if err != nil {
		return nil, err
	}
	v, err := c.mcpConnection.List(ctx, resource.McpConnectionListRequest_builder{Project: &project}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	out := &api.McpSessionsReply{Message: v.GetMessage()}
	for _, s := range v.GetConnections() {
		out.Sessions = append(out.Sessions, &api.McpSessionStatus{
			SessionId: s.GetSession(), Title: s.GetTitle(), Pending: s.GetPending(),
			LaunchDigest: s.GetLaunchDigest(), Servers: s.GetServers(),
		})
	}
	return out, nil
}

// SyncMcpServers is the manager's call to a project container, for the same
// reason SyncSkills is. See that one.
// SyncMcpServers is a manager delivering to a project, whose runtime it
// reaches through this client: the project's installation service takes it.
func (c *Client) SyncMcpServers(ctx context.Context, r *api.SyncMcpServersInput, opts ...grpc.CallOption) (*api.Receipt, error) {
	b, err := proto.Marshal(r)
	if err != nil {
		return nil, err
	}
	out, err := c.installation.SaveMcpServers(ctx, resource.SaveMcpServersRequest_builder{Servers: b}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.Receipt{Status: out.GetStatus()}, nil
}

func (c *Client) McpLogs(ctx context.Context, r *api.McpLogsInput, opts ...grpc.CallOption) (*api.McpLogsReply, error) {
	v, err := c.sessions.McpLogs(ctx, resource.SessionMcpRequest_builder{
		Ref: sr(r.SessionId), Id: &r.Id,
	}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.McpLogsReply{Text: v.GetText(), Message: v.GetMessage()}, nil
}

func (c *Client) RestartMcp(ctx context.Context, r *api.RestartMcpInput, opts ...grpc.CallOption) (*api.Receipt, error) {
	v, err := c.sessions.RestartMcp(ctx, resource.SessionMcpRequest_builder{
		Ref: sr(r.SessionId), Id: &r.Id,
	}.Build(), opts...)
	if err != nil {
		return nil, err
	}
	return &api.Receipt{Status: v.GetStatus()}, nil
}

func mcpServersReply(v *resource.McpServerList, err error) (*api.McpServersReply, error) {
	if err != nil {
		return nil, err
	}
	out := &api.McpServersReply{Message: v.GetMessage()}
	for _, e := range v.GetEntries() {
		entry := &api.McpEntry{
			Id: e.GetId(), Server: runtimeMcpServer(e.GetServer()), Effective: e.GetEffective(),
			EnvKeys: e.GetEnvKeys(), HeaderKeys: e.GetHeaderKeys(),
		}
		if e.HasOverride() {
			override := e.GetOverride()
			entry.Override = &override
		}
		out.Entries = append(out.Entries, entry)
	}
	return out, nil
}

func resourceMcpServer(v *api.McpServer) *resource.McpServer {
	if v == nil {
		return nil
	}
	kind := mcpkind.Of(v.Kind)
	return resource.McpServer_builder{
		Name: &v.Name, Kind: &kind, Enabled: &v.Enabled,
		Command: &v.Command, Args: v.Args, Env: v.Env,
		Url: &v.Url, Headers: v.Headers,
	}.Build()
}

func runtimeMcpServer(v *resource.McpServer) *api.McpServer {
	if v == nil {
		return nil
	}
	return &api.McpServer{
		Name: v.GetName(), Kind: mcpkind.Name(v.GetKind()), Enabled: v.GetEnabled(),
		Command: v.GetCommand(), Args: v.GetArgs(), Env: v.GetEnv(),
		Url: v.GetUrl(), Headers: v.GetHeaders(),
	}
}
