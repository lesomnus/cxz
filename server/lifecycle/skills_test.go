package lifecycle

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/config"
	"google.golang.org/protobuf/proto"
)

type skillFixture struct {
	fixture
	scopes []string
	put    *api.SkillPutInput
	ses    []string
}

func (f *skillFixture) GetSkills(_ context.Context, r *api.SkillsInput) (*api.SkillsReply, error) {
	f.scopes = append(f.scopes, r.Project)
	if r.Session != "" {
		f.ses = append(f.ses, "list:"+r.Session)
	}
	on := true
	return &api.SkillsReply{Entries: []*api.SkillEntry{
		{Name: "review", Description: "Review a diff.", Effective: true, Override: &on},
		{Name: "deploy", Description: "Ship a release."},
	}}, nil
}

func (f *skillFixture) SetProjectSkill(_ context.Context, r *api.ProjectSkillInput) (*api.SkillsReply, error) {
	f.scopes = append(f.scopes, r.Project)
	return &api.SkillsReply{Message: r.Name}, nil
}

func skillStack(t *testing.T) (*skillFixture, resource.Server, func()) {
	t.Helper()
	ctx := context.Background()
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db"), MaxOpenConns: 1}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	f := &skillFixture{fixture: fixture{
		p: &api.Project{Id: "project", Workspace: "/work", Name: "work", State: "running"},
		s: &api.Session{Id: "session", ProjectId: "project", Workspace: "/work"},
	}}
	stack, err := Build(ctx, db, f, nil)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	if _, err = stack.Project().Add(ctx, resource.ProjectAddRequest_builder{Workspace: f.p.Workspace}.Build()); err != nil {
		db.Close()
		t.Fatal(err)
	}
	return f, stack, func() { db.Close() }
}

// `in` scopes the library rather than selecting a row to act on. With one, the
// answer is what that project sees; without one it is the installation's own
// defaults -- which is a scope, not a missing argument, so it is not refused.
// The layer passes it through: resolving a handle is the client's (see
// `projectHandle`) and refusing an unknown one is the runtime's (see
// `TestAnUnknownScopeIsRefused` in internal/workspace).
func TestSkillsScopeIsPassedThrough(t *testing.T) {
	ctx := context.Background()
	f, stack, done := skillStack(t)
	defer done()

	if _, err := layerOf(t, stack).Skill().List(ctx, resource.SkillListRequest_builder{}.Build()); err != nil {
		t.Fatal("the installation's own scope was refused:", err)
	}
	if len(f.scopes) != 1 || f.scopes[0] != "" {
		t.Fatal("an absent scope did not reach the runtime as no project:", f.scopes)
	}

	out, err := layerOf(t, stack).Skill().List(ctx, resource.SkillListRequest_builder{In: ptr("project")}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if len(f.scopes) != 2 || f.scopes[1] != "project" {
		t.Fatal("the scope did not reach the runtime as it was given:", f.scopes)
	}

	// A project's own decision has to survive the trip, because absent means
	// inherited and that is a different answer from switched off.
	var review, deploy *resource.SkillEntry
	for _, e := range out.GetEntries() {
		switch e.GetName() {
		case "review":
			review = e
		case "deploy":
			deploy = e
		}
	}
	if review == nil || !review.HasOverride() || !review.GetOverride() {
		t.Fatal("a project's own decision was lost")
	}
	if deploy == nil || deploy.HasOverride() {
		t.Fatal("an inherited entry came back as a decision")
	}
}

// A write names the skill and the project separately, and the project is the
// scope rather than the subject: switching one on for a project reaches the
// runtime with both, and neither can stand in for the other.
func TestEnableNamesTheSkillAndTheScope(t *testing.T) {
	ctx := context.Background()
	f, stack, done := skillStack(t)
	defer done()
	out, err := layerOf(t, stack).Skill().Enable(ctx, resource.SkillEnableRequest_builder{
		Name: ptr("review"), In: ptr("project"), Enabled: ptr(true),
	}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if out.GetMessage() != "review" {
		t.Fatal("the skill did not reach the runtime:", out.GetMessage())
	}
	if len(f.scopes) != 1 || f.scopes[0] != "project" {
		t.Fatal("the scope did not reach the runtime:", f.scopes)
	}
}

func (f *skillFixture) PutSkill(_ context.Context, r *api.SkillPutInput) (*api.SkillsReply, error) {
	f.put = r
	off := false
	return &api.SkillsReply{Entries: []*api.SkillEntry{{Name: r.Name, Digest: "sha256:x", SessionOverride: &off}}}, nil
}

func (f *skillFixture) GetSkill(_ context.Context, r *api.SkillGetInput) (*api.SkillFiles, error) {
	return &api.SkillFiles{Name: r.Name, Digest: "sha256:x", Files: []*api.SkillFile{{Path: "scripts/run.sh", Data: []byte("x"), Executable: true}}}, nil
}

func (f *skillFixture) SetSessionSkill(_ context.Context, r *api.SessionSkillInput) (*api.SkillsReply, error) {
	f.ses = append(f.ses, "set:"+r.Session+":"+r.Name+":"+map[bool]string{true: "on", false: "off"}[r.Enabled])
	return &api.SkillsReply{}, nil
}

func (f *skillFixture) ClearSessionSkill(_ context.Context, r *api.ClearSessionSkillInput) (*api.SkillsReply, error) {
	f.ses = append(f.ses, "clear:"+r.Session+":"+r.Name)
	return &api.SkillsReply{}, nil
}

// The contents and the session's decisions travel through the layer as they
// were given, and what comes back keeps the digest and whose decision it is.
func TestSkillContentsAndSessionDecisionsPassThrough(t *testing.T) {
	ctx := context.Background()
	f, stack, done := skillStack(t)
	defer done()
	skills := layerOf(t, stack).Skill()

	out, err := skills.Put(ctx, resource.SkillPutRequest_builder{Name: ptr("review"), In: ptr("project"), Files: []*resource.SkillFile{
		resource.SkillFile_builder{Path: ptr("SKILL.md"), Data: []byte("md")}.Build(),
		resource.SkillFile_builder{Path: ptr("scripts/run.sh"), Data: []byte("sh"), Executable: ptr(true)}.Build(),
	}}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if f.put == nil || f.put.Project != "project" || len(f.put.Files) != 2 || !f.put.Files[1].Executable || string(f.put.Files[1].Data) != "sh" {
		t.Fatalf("put reached the runtime as %+v", f.put)
	}
	if e := out.GetEntries()[0]; e.GetDigest() != "sha256:x" || !e.HasSessionOverride() || e.GetSessionOverride() {
		t.Fatalf("the reply lost the digest or the session's decision: %v", e)
	}

	got, err := skills.Get(ctx, resource.SkillGetRequest_builder{Name: ptr("review")}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if got.GetDigest() != "sha256:x" || len(got.GetFiles()) != 1 || !got.GetFiles()[0].GetExecutable() {
		t.Fatalf("get came back as %v", got)
	}

	if _, err := skills.EnableSession(ctx, resource.SkillSessionEnableRequest_builder{Name: ptr("review"), Session: ptr("s1"), Enabled: ptr(true)}.Build()); err != nil {
		t.Fatal(err)
	}
	if _, err := skills.ClearSession(ctx, resource.SkillSessionClearRequest_builder{Name: ptr("review"), Session: ptr("s1")}.Build()); err != nil {
		t.Fatal(err)
	}
	if _, err := skills.List(ctx, resource.SkillListRequest_builder{Session: ptr("s1")}.Build()); err != nil {
		t.Fatal(err)
	}
	if want := "set:s1:review:on,clear:s1:review,list:s1"; strings.Join(f.ses, ",") != want {
		t.Fatalf("session calls reached the runtime as %v", f.ses)
	}
}

type deliveryFixture struct {
	skillFixture
	skills *api.SyncSkillsInput
	mcp    *api.SyncMcpServersInput
}

func (f *deliveryFixture) SyncSkills(_ context.Context, r *api.SyncSkillsInput) (*api.Receipt, error) {
	f.skills = r
	return &api.Receipt{Status: "saved"}, nil
}

func (f *deliveryFixture) SyncMcpServers(_ context.Context, r *api.SyncMcpServersInput) (*api.Receipt, error) {
	f.mcp = r
	return &api.Receipt{Status: "saved"}, nil
}

// A manager reaches a project's runtime through this API, so delivering skills
// and MCP servers has to be a call here. They were refused on the client side
// instead, and the refusal read as a runtime too old to take them: nothing was
// delivered, and nothing said so.
func TestDeliveryReachesTheProjectRuntime(t *testing.T) {
	ctx := context.Background()
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db"), MaxOpenConns: 1}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := &deliveryFixture{skillFixture: skillFixture{fixture: fixture{
		p: &api.Project{Id: "project", Workspace: "/work", Name: "work", State: "running"},
		s: &api.Session{Id: "session", ProjectId: "project", Workspace: "/work"},
	}}}
	stack, err := Build(ctx, db, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	installation := layerOf(t, stack).Installation()

	out, err := installation.SaveSkills(ctx, resource.SaveSkillsRequest_builder{Bundle: []byte(`{"files":[]}`), Plan: []byte(`{"default":["review"]}`)}.Build())
	if err != nil || out.GetStatus() != "saved" {
		t.Fatal(out, err)
	}
	if f.skills == nil || string(f.skills.Bundle) != `{"files":[]}` || string(f.skills.Plan) != `{"default":["review"]}` {
		t.Fatalf("skills reached the runtime as %+v", f.skills)
	}

	servers, err := proto.Marshal(&api.SyncMcpServersInput{Servers: map[string]*api.McpServer{"docs": {Name: "docs", Kind: "http", Enabled: true, Url: "https://mcp.example"}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = installation.SaveMcpServers(ctx, resource.SaveMcpServersRequest_builder{Servers: servers}.Build()); err != nil {
		t.Fatal(err)
	}
	if f.mcp == nil || f.mcp.Servers["docs"].GetUrl() != "https://mcp.example" {
		t.Fatalf("MCP servers reached the runtime as %+v", f.mcp)
	}
	if _, err = installation.SaveMcpServers(ctx, resource.SaveMcpServersRequest_builder{Servers: []byte{0xff}}.Build()); err == nil {
		t.Fatal("an unreadable MCP payload was accepted")
	}
}
