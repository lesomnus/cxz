package webui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/cxz/internal/mcpconfig"
	"github.com/lesomnus/cxz/internal/mcpkind"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/resource"
)

// fixtureMcp is a Manager's own registrations on disk, and one session of the
// demo project that started with what was saved when the fixture did.
type fixtureMcp struct {
	resource.UnimplementedMcpServerServiceServer
	root     string
	launched mcpconfig.Snapshot
	mu       sync.Mutex
	states   map[string]string
}

type fixtureMcpConnections struct {
	resource.UnimplementedMcpConnectionServiceServer
	*fixtureMcp
}

var registerFixtureBuiltin = sync.OnceFunc(func() { mcpconfig.RegisterBuiltin("cxz_tasks", "cxz tasks") })

func registerFixtureMcp(t *testing.T, g *grpc.Server) *fixtureMcp {
	t.Helper()
	registerFixtureBuiltin()
	f := &fixtureMcp{root: t.TempDir(), states: map[string]string{"cxz_tasks": "connected", "files": "failed", "remote": "agent-managed HTTP"}}
	for id, s := range map[string]mcpconfig.Server{
		"files":  {Name: "Files", Kind: mcpkind.Stdio, Enabled: true, Command: "serve-files", Args: []string{"--root", "/work dir"}, Env: map[string]string{"FILES_TOKEN": "a stored secret", "MODE": "fast"}},
		"remote": {Name: "Remote", Kind: mcpkind.HTTP, Enabled: true, URL: "https://example.test/mcp", Headers: map[string]string{"Authorization": "Bearer stored"}},
	} {
		if _, err := mcpconfig.Put(f.root, id, s, mcpconfig.Keep{}); err != nil {
			t.Fatal(err)
		}
	}
	c, err := mcpconfig.Load(f.root)
	if err != nil {
		t.Fatal(err)
	}
	f.launched = c.Resolve(projectid.Canonical("project"))
	resource.RegisterMcpServerServiceServer(g, f)
	resource.RegisterMcpConnectionServiceServer(g, fixtureMcpConnections{fixtureMcp: f})
	return f
}

func fixtureMcpList(v mcpconfig.Listing, err error) (*resource.McpServerList, error) {
	if err != nil {
		return nil, err
	}
	out := resource.McpServerList_builder{Message: &v.Message, Keeps: proto.Bool(true)}
	for _, e := range v.Entries {
		s := e.Server
		out.Entries = append(out.Entries, resource.McpEntry_builder{
			Id: &e.ID, Override: e.Override, Effective: &e.Effective, EnvKeys: e.EnvKeys, HeaderKeys: e.HeaderKeys,
			Server: resource.McpServer_builder{
				Name: &s.Name, Kind: mcpkind.Of(s.Kind).Enum(), Enabled: &s.Enabled,
				Command: &s.Command, Args: s.Args, Env: s.Env, Url: &s.URL, Headers: s.Headers,
			}.Build(),
		}.Build())
	}
	return out.Build(), nil
}

func (f *fixtureMcp) List(_ context.Context, r *resource.McpServerListRequest) (*resource.McpServerList, error) {
	return fixtureMcpList(mcpconfig.List(f.root, r.GetIn()))
}

func (f *fixtureMcp) Put(_ context.Context, r *resource.McpServerPutRequest) (*resource.McpServerList, error) {
	s := r.GetServer()
	return fixtureMcpList(mcpconfig.Put(f.root, r.GetId(), mcpconfig.Server{
		Name: s.GetName(), Kind: mcpkind.Name(s.GetKind()), Enabled: s.GetEnabled(),
		Command: s.GetCommand(), Args: s.GetArgs(), Env: s.GetEnv(), URL: s.GetUrl(), Headers: s.GetHeaders(),
	}, mcpconfig.Keep{Env: r.GetKeepEnv(), Headers: r.GetKeepHeaders()}))
}

func (f *fixtureMcp) Remove(_ context.Context, r *resource.McpServerRemoveRequest) (*resource.McpServerList, error) {
	return fixtureMcpList(mcpconfig.Remove(f.root, r.GetId()))
}

func (f *fixtureMcp) SetDefault(_ context.Context, r *resource.McpServerDefaultRequest) (*resource.McpServerList, error) {
	return fixtureMcpList(mcpconfig.SetDefault(f.root, r.GetId(), r.GetEnabled()))
}

func (f *fixtureMcp) Enable(_ context.Context, r *resource.McpServerEnableRequest) (*resource.McpServerList, error) {
	return fixtureMcpList(mcpconfig.SetProject(f.root, r.GetIn(), r.GetId(), r.GetEnabled()))
}

func (f *fixtureMcp) Clear(_ context.Context, r *resource.McpServerClearRequest) (*resource.McpServerList, error) {
	return fixtureMcpList(mcpconfig.ClearProject(f.root, r.GetIn(), r.GetId()))
}

func (f fixtureMcpConnections) List(_ context.Context, r *resource.McpConnectionListRequest) (*resource.McpConnectionList, error) {
	c, err := mcpconfig.Load(f.root)
	if err != nil {
		return nil, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	digest := f.launched.Digest()
	return resource.McpConnectionList_builder{Connections: []*resource.McpConnection{resource.McpConnection_builder{
		Session: proto.String("session"), Title: proto.String("Demo conversation"), LaunchDigest: &digest,
		Pending: proto.Bool(c.Resolve(r.GetProject()).Digest() != digest), Servers: f.states,
	}.Build()}}.Build(), nil
}

// McpLogs tells how long each stored value is, which is how a browser can see
// that an edit kept one.
func (f *browserFixture) McpLogs(_ context.Context, r *resource.SessionMcpRequest) (*resource.SessionMcpLogsReply, error) {
	if r.GetRef().GetRuntimeId() != "session" {
		return nil, status.Error(codes.NotFound, "session unavailable")
	}
	c, err := mcpconfig.Load(f.mcp.root)
	if err != nil {
		return nil, err
	}
	lines := []string{"cannot open /work dir"}
	for k, v := range c.Servers[r.GetId()].Env {
		lines = append(lines, fmt.Sprintf("%s has %d characters", k, len(v)))
	}
	slices.Sort(lines[1:])
	return resource.SessionMcpLogsReply_builder{Text: proto.String(strings.Join(lines, "\n"))}.Build(), nil
}

func (f *browserFixture) RestartMcp(_ context.Context, r *resource.SessionMcpRequest) (*resource.SessionReceipt, error) {
	f.mcp.mu.Lock()
	defer f.mcp.mu.Unlock()
	f.mcp.states = map[string]string{"cxz_tasks": "connected", "remote": "agent-managed HTTP", r.GetId(): "disconnected"}
	return resource.SessionReceipt_builder{Status: proto.String("MCP connection closed; the next request reconnects.")}.Build(), nil
}
