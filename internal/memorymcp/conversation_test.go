//go:build !windows

package memorymcp

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/internal/conversation"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/resource"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"google.golang.org/grpc"
)

type conversationSessions struct {
	resource.UnimplementedSessionServiceServer
	items []*resource.Session
}

func (s *conversationSessions) List(context.Context, *resource.SessionListRequest) (*resource.SessionListResponse, error) {
	return resource.SessionListResponse_builder{Items: s.items}.Build(), nil
}

// conversationClient calls the tools the way session's agent would.
func conversationClient(t *testing.T, root, socket string, session core.Session) func(string, map[string]any) conversation.Reply {
	t.Helper()
	st, ct := mcp.NewInMemoryTransports()
	provider := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	conversationTools(provider, root, socket, session)
	server, err := provider.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { server.Close() })
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return func(name string, args map[string]any) conversation.Reply {
		t.Helper()
		result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError {
			t.Fatal(result, err)
		}
		raw, err := json.Marshal(result.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		var reply conversation.Reply
		if err = json.Unmarshal(raw, &reply); err != nil {
			t.Fatal(err)
		}
		return reply
	}
}

func TestConversationMCPMetadataThenFile(t *testing.T) {
	root := t.TempDir()
	a := core.Session{ID: core.ID(), ProjectID: "project", Kind: "codex"}
	b := core.Session{ID: core.ID(), ProjectID: "project", Kind: "codex"}
	if err := core.Prepare(root); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(core.Dir(root, b.ID), 0700); err != nil {
		t.Fatal(err)
	}
	dir := core.Dir(root, b.ID)
	if err := core.WriteJSON(filepath.Join(dir, "session.json"), b); err != nil {
		t.Fatal(err)
	}
	db, err := sessionstore.Open(t.Context(), sessionstore.Path(dir), b.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Append(t.Context(), []core.Event{
		{SessionID: b.ID, Seq: 1, Kind: "assistant", Text: "distinctive response"},
		{SessionID: b.ID, Seq: 2, Kind: "input", Text: "continue"},
		{SessionID: b.ID, Seq: 3, Kind: "tool_result", Text: "tool output"},
		{SessionID: b.ID, Seq: 4, Kind: "assistant", Text: "latest answer"},
	}); err != nil {
		t.Fatal(err)
	}
	id := uuid.New()
	g := grpc.NewServer()
	resource.RegisterSessionServiceServer(g, &conversationSessions{items: []*resource.Session{resource.Session_builder{Id: id[:], Alias: "seal", RuntimeId: b.ID, Agent: "codex", Project: resource.Project_builder{Id: projectid.Bytes("project")}.Build(), Status: resource.SessionStatus_builder{State: "stopped"}.Build()}.Build()}})
	ln, err := net.Listen("unix", transport.Socket(root))
	if err != nil {
		t.Fatal(err)
	}
	go g.Serve(ln)
	defer g.Stop()
	call := conversationClient(t, root, "", a)
	found := call("session_lookup", map[string]any{"session": "seal"})
	if found.ID != id.String() || found.State != "stopped" || found.FirstSeq != 1 || found.SnapshotSeq != 4 {
		t.Fatal(found)
	}
	hits := call("conversation_search", map[string]any{"session": found.ID, "query": "distinctive"})
	if len(hits.Hits) != 1 || len(hits.Bodies) != 0 {
		t.Fatal(hits)
	}
	recent := call("conversation_read", map[string]any{"session": found.ID, "tail": 2})
	if len(recent.Bodies) != 2 || recent.Bodies[0].Text != "continue" || recent.Bodies[1].Text != "latest answer" {
		t.Fatal(recent)
	}
	file := call("conversation_read", map[string]any{"session": found.ID, "seqs": []uint64{1}, "snapshot_seq": hits.SnapshotSeq, "output": "file"})
	if file.Path == "" || len(file.Bodies) != 0 {
		t.Fatal(file)
	}
	raw, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatal(err)
	}
	var event conversation.Event
	if err = json.Unmarshal(raw, &event); err != nil || event.Text != "distinctive response" {
		t.Fatal(event, err)
	}
	if filepath.Dir(file.Path) != filepath.Join(core.Dir(root, a.ID), "conversation-exports") {
		t.Fatal("export not owned by caller")
	}
}

// In an installed project the runtime manifest sits above the data directory
// and sessions are named by the Manager's registry. Nothing listens on the
// runtime's own resource socket here, so only that path can answer.
func TestInstalledConversationMCP(t *testing.T) {
	state := t.TempDir()
	root := filepath.Join(state, "data")
	if err := core.Prepare(root); err != nil {
		t.Fatal(err)
	}
	const token = "project-token"
	if err := core.WriteJSON(filepath.Join(state, "runtime.json"), map[string]string{"ProjectID": "project", "Token": token}); err != nil {
		t.Fatal(err)
	}
	var registered []conversation.Session
	add := func(alias string) core.Session {
		t.Helper()
		v := core.Session{ID: core.ID(), ProjectID: "project", Kind: "codex"}
		if err := os.MkdirAll(core.Dir(root, v.ID), 0700); err != nil {
			t.Fatal(err)
		}
		if err := core.WriteJSON(filepath.Join(core.Dir(root, v.ID), "session.json"), v); err != nil {
			t.Fatal(err)
		}
		registered = append(registered, conversation.Session{ID: uuid.NewString(), Alias: alias, Agent: "codex", State: "idle", RuntimeID: v.ID, ProjectID: "project"})
		return v
	}
	record := func(v core.Session, text string) {
		t.Helper()
		db, err := sessionstore.Open(t.Context(), sessionstore.Path(core.Dir(root, v.ID)), v.ID, true)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { db.Close() })
		if err = db.Append(t.Context(), []core.Event{{SessionID: v.ID, Seq: 1, Kind: "assistant", Text: text}}); err != nil {
			t.Fatal(err)
		}
	}
	caller := add("reed")
	record(caller, "said by the caller")
	record(add("seal"), "said by another")
	add("fresh")

	socket := filepath.Join(state, "registry.sock")
	registry, err := conversation.StartRegistry(socket, func(_ context.Context, q conversation.RegistryRequest, got string) bool {
		return got == token && q.Caller == caller.ID && projectid.Same(q.Project, "project")
	}, func(context.Context, string) ([]conversation.Session, error) { return registered, nil })
	if err != nil {
		t.Fatal(err)
	}
	defer registry.Close()
	call := conversationClient(t, root, socket, caller)

	// A session may read its own conversation as well as another's.
	for alias, text := range map[string]string{"reed": "said by the caller", "seal": "said by another"} {
		if hits := call("conversation_search", map[string]any{"session": alias, "query": "said by"}); len(hits.Hits) != 1 || hits.Message != "" {
			t.Fatal(alias, hits)
		}
		if read := call("conversation_read", map[string]any{"session": alias}); len(read.Bodies) != 1 || read.Bodies[0].Text != text {
			t.Fatal(alias, read)
		}
	}
	for name, args := range map[string]map[string]any{
		"session_lookup":      {"session": "fresh"},
		"conversation_search": {"session": "fresh", "query": "said by"},
		"conversation_read":   {"session": "fresh"},
	} {
		if r := call(name, args); r.Alias != "fresh" || r.SnapshotSeq != 0 || !strings.Contains(r.Message, "No conversation store or journal") {
			t.Fatal(name, "did not say there is no history", r)
		}
	}
}
