package lifecycle

import (
	"bytes"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/publicfetch"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillsource"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// skillFixture is a runtime whose library is a real one, in a directory: what
// the entity servers are written over, minus the manager around it.
type skillFixture struct {
	fixture
	root    string
	fetcher publicfetch.Fetcher
	decided []*api.RepositoryDecision
}

func (f *skillFixture) scope(project, session string) skillconfig.Scope {
	if session != "" {
		return skillconfig.Scope{Project: f.p.Id, Session: session}
	}
	return skillconfig.Scope{Project: project}
}

func (f *skillFixture) ListSkills(context.Context, *api.Empty) (*api.SkillRecords, error) {
	skills, activations, err := skillconfig.Records(f.root)
	if err != nil {
		return nil, err
	}
	out := &api.SkillRecords{}
	for name, s := range skills {
		out.Skills = append(out.Skills, &api.SkillRecord{Id: s.ID, Name: name, Description: s.Description, Digest: s.Digest, Enabled: s.Enabled, Hub: s.Hub, Source: skillsource.Of(s.Source), Dropped: skillconfig.Dropped(f.root, name), CreatedMs: s.Created, UpdatedMs: s.Updated})
	}
	for _, a := range activations {
		out.Activations = append(out.Activations, &api.SkillActivationRecord{Id: a.ID, Skill: a.Skill, Project: a.Project, Session: a.Session, Enabled: a.Enabled, CreatedMs: a.Created, UpdatedMs: a.Updated})
	}
	return out, nil
}

func (f *skillFixture) skillRec(name string, s skillconfig.Skill) *api.SkillRecord {
	return &api.SkillRecord{Id: s.ID, Name: name, Description: s.Description, Digest: s.Digest, Enabled: s.Enabled, Hub: s.Hub, Source: skillsource.Of(s.Source), Dropped: skillconfig.Dropped(f.root, name), CreatedMs: s.Created, UpdatedMs: s.Updated}
}

func activationRec(a skillconfig.Activation) *api.SkillActivationRecord {
	return &api.SkillActivationRecord{Id: a.ID, Skill: a.Skill, Project: a.Project, Session: a.Session, Enabled: a.Enabled, CreatedMs: a.Created, UpdatedMs: a.Updated}
}

func (f *skillFixture) PutSkill(ctx context.Context, r *api.SkillPutInput) (*api.SkillPutReply, error) {
	name, files, from, err := f.sources().Contents(ctx, r)
	if err != nil {
		return nil, err
	}
	s, created, err := skillconfig.PutFrom(f.root, name, files, from, skillconfig.Expect{New: r.Add, Updated: r.UpdatedMs})
	if err == nil && r.Hub {
		s, err = skillconfig.SetHub(f.root, name, true)
	}
	if err != nil {
		return nil, err
	}
	return &api.SkillPutReply{Skill: f.skillRec(name, s), Created: created}, nil
}

func (f *skillFixture) InspectSkill(ctx context.Context, r *api.SkillArchive) (*api.SkillInspection, error) {
	return f.sources().Inspect(ctx, r)
}

func (f *skillFixture) sources() skillsource.Sources {
	return skillsource.Sources{Fetcher: f.fetcher}
}

func (f *skillFixture) SetSkillEnabled(_ context.Context, r *api.SkillEnabledInput) (*api.SkillRecord, error) {
	s, err := skillconfig.SetEnabled(f.root, r.Name, r.Enabled)
	if err == nil && r.Hub != nil {
		s, err = skillconfig.SetHub(f.root, r.Name, *r.Hub)
	}
	return f.skillRec(r.Name, s), err
}

func (f *skillFixture) EraseSkill(_ context.Context, r *api.SkillNameInput) (*api.SkillRecord, error) {
	s, err := skillconfig.Erase(f.root, r.Name)
	return f.skillRec(r.Name, s), err
}

func (f *skillFixture) GetSkill(_ context.Context, r *api.SkillGetInput) (*api.SkillFiles, error) {
	files, digest, err := skillconfig.Get(f.root, r.Name)
	if err != nil {
		return nil, err
	}
	out := &api.SkillFiles{Name: r.Name, Digest: digest}
	for _, x := range files {
		out.Files = append(out.Files, &api.SkillFile{Path: x.Path, Data: x.Data, Executable: x.Executable})
	}
	return out, nil
}

func (f *skillFixture) SetSkillActivation(_ context.Context, r *api.SkillActivationInput) (*api.SkillActivationRecord, error) {
	a, err := skillconfig.Activate(f.root, r.Skill, f.scope(r.Project, r.Session), r.Enabled)
	return activationRec(a), err
}

func (f *skillFixture) PatchSkillActivation(_ context.Context, r *api.SkillActivationPatchInput) (*api.SkillActivationRecord, error) {
	a, err := skillconfig.SetActivation(f.root, r.Id, r.Enabled)
	return activationRec(a), err
}

func (f *skillFixture) EraseSkillActivation(_ context.Context, r *api.SkillActivationEraseInput) (*api.SkillActivationRecord, error) {
	a, err := skillconfig.EraseActivation(f.root, r.Id, r.Skill, f.scope(r.Project, r.Session))
	return activationRec(a), err
}

func (f *skillFixture) ResolveSkills(_ context.Context, r *api.SkillsInput) (*api.SkillsReply, error) {
	l, err := skillconfig.List(f.root, f.scope(r.Project, r.Session))
	if err != nil {
		return nil, err
	}
	out := &api.SkillsReply{}
	for _, e := range l.Entries {
		out.Entries = append(out.Entries, &api.SkillEntry{Name: e.Name, Description: e.Description, Digest: e.Digest, Effective: e.Effective, Override: e.Override, SessionOverride: e.SessionOverride})
	}
	return out, nil
}

func skillStack(t *testing.T) (*skillFixture, Layer) {
	t.Helper()
	ctx := context.Background()
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db"), MaxOpenConns: 1}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	f := &skillFixture{root: t.TempDir(), fixture: fixture{
		p: &api.Project{Id: "01a2188b-f6f9-8fb3-8007-a874daa89723", Workspace: "/work", Name: "work", State: "running"},
		s: &api.Session{Id: "session", ProjectId: "01a2188b-f6f9-8fb3-8007-a874daa89723", Workspace: "/work", Agent: "codex", Account: "work", CreateId: "create", CreatedAt: time.Now().UnixMilli(), AuthBackend: accounts.ProjectLocalOAuth},
	}}
	f.s.AuthBinding = accounts.BindingID(f.p.Id, f.s.Account, f.s.AuthBackend)
	stack, err := Build(ctx, db, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = stack.Project().Add(ctx, resource.ProjectAddRequest_builder{Workspace: f.p.Workspace}.Build()); err != nil {
		t.Fatal(err)
	}
	return f, layerOf(t, stack)
}

func testSkillFiles(name string) []*resource.SkillFile {
	return []*resource.SkillFile{
		resource.SkillFile_builder{Path: proto.String("SKILL.md"), Data: []byte("---\nname: " + name + "\ndescription: Test " + name + ".\n---\n")}.Build(),
		resource.SkillFile_builder{Path: proto.String("scripts/run.sh"), Data: []byte("#!/bin/sh\n"), Executable: proto.Bool(true)}.Build(),
	}
}

func byName(name string) *resource.SkillRef {
	return resource.SkillRef_builder{Name: proto.String(name)}.Build()
}

// A skill is an entity: added with its contents, read by id or by name,
// patched under the version it was read at, listed a page at a time and
// erased -- and its contents read back whole.
func TestSkillIsAnEntity(t *testing.T) {
	ctx := context.Background()
	_, layer := skillStack(t)
	skills := layer.Skill()

	added, err := skills.Add(ctx, resource.SkillAddRequest_builder{Name: "review", Files: testSkillFiles("review")}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if len(added.GetId()) != 16 || added.GetDesc() != "Test review." || !strings.HasPrefix(added.GetDigest(), "sha256:") || added.GetEnabled() || added.GetDateCreated() == nil {
		t.Fatalf("added as %v", added)
	}
	if _, err := skills.Add(ctx, resource.SkillAddRequest_builder{Name: "review", Files: testSkillFiles("review")}.Build()); status.Code(err) != codes.AlreadyExists {
		t.Fatal("added a skill that is already there:", err)
	}
	if _, err := skills.Add(ctx, resource.SkillAddRequest_builder{Name: "bad", Desc: "mine"}.Build()); status.Code(err) != codes.InvalidArgument {
		t.Fatal("a description was taken from the caller:", err)
	}
	if _, err := skills.Add(ctx, resource.SkillAddRequest_builder{Name: "other", Files: testSkillFiles("review")}.Build()); status.Code(err) != codes.InvalidArgument {
		t.Fatal("contents naming another skill were accepted:", err)
	}
	byID, err := skills.Get(ctx, resource.SkillGetRequest_builder{Ref: resource.SkillRef_builder{Id: added.GetId()}.Build()}.Build())
	if err != nil || byID.GetName() != "review" {
		t.Fatal(byID, err)
	}

	// A patch carries the version it was read at, or says it does not care.
	if _, err := skills.Patch(ctx, resource.SkillPatchRequest_builder{Ref: byName("review"), Enabled: proto.Bool(true)}.Build()); status.Code(err) != codes.InvalidArgument {
		t.Fatal("a patch with no version was taken:", err)
	}
	stale := timestamppb.New(added.GetDateUpdated().AsTime().Add(-time.Second))
	if _, err := skills.Patch(ctx, resource.SkillPatchRequest_builder{Ref: byName("review"), Enabled: proto.Bool(true), DateUpdated: stale}.Build()); status.Code(err) != codes.Aborted {
		t.Fatal("a stale patch was taken:", err)
	}
	on, err := skills.Patch(ctx, resource.SkillPatchRequest_builder{Ref: byName("review"), Enabled: proto.Bool(true), DateUpdated: added.GetDateUpdated()}.Build())
	if err != nil || !on.GetEnabled() || string(on.GetId()) != string(added.GetId()) {
		t.Fatal(on, err)
	}
	// Files in a patch replace the contents whole.
	replaced, err := skills.Patch(ctx, resource.SkillPatchRequest_builder{Ref: byName("review"), Files: testSkillFiles("review")[:1], DateUpdatedForce: proto.Bool(true)}.Build())
	if err != nil || replaced.GetDigest() == added.GetDigest() || !replaced.GetEnabled() {
		t.Fatal("replacing the contents lost the activation or kept the digest:", replaced, err)
	}
	content, err := skills.Download(ctx, byName("review"))
	if err != nil || len(content.GetFiles()) != 1 || content.GetDigest() != replaced.GetDigest() {
		t.Fatal(content, err)
	}

	// A page at a time, by name.
	for _, n := range []string{"alpha", "zulu"} {
		if _, err := skills.Add(ctx, resource.SkillAddRequest_builder{Name: n, Files: testSkillFiles(n)}.Build()); err != nil {
			t.Fatal(err)
		}
	}
	first, err := skills.List(ctx, resource.SkillListRequest_builder{Size: 2}.Build())
	if err != nil || len(first.GetItems()) != 2 || first.GetItems()[0].GetName() != "alpha" || first.GetNext() == "" {
		t.Fatal(first, err)
	}
	second, err := skills.List(ctx, resource.SkillListRequest_builder{Size: 2, After: first.GetNext()}.Build())
	if err != nil || len(second.GetItems()) != 1 || second.GetItems()[0].GetName() != "zulu" || second.GetNext() != "" {
		t.Fatal(second, err)
	}

	if _, err := skills.Erase(ctx, byName("review")); err != nil {
		t.Fatal(err)
	}
	if _, err := skills.Get(ctx, resource.SkillGetRequest_builder{Ref: byName("review")}.Build()); status.Code(err) != codes.NotFound {
		t.Fatal("an erased skill is still there:", err)
	}
}

// A decision is an entity too: a project's or a session's, changed with a
// patch, and erased to inherit again. Resolve says what a scope sees and whose
// decision that is.
func TestSkillActivationIsAnEntity(t *testing.T) {
	ctx := context.Background()
	f, layer := skillStack(t)
	skills, activations := layer.Skill(), layer.SkillActivation()
	for _, n := range []string{"review", "deploy"} {
		if _, err := skills.Add(ctx, resource.SkillAddRequest_builder{Name: n, Files: testSkillFiles(n)}.Build()); err != nil {
			t.Fatal(err)
		}
	}
	project := resource.ProjectRef_builder{Workspace: proto.String(f.p.Workspace)}.Build()
	session := resource.SessionRef_builder{RuntimeId: proto.String("session")}.Build()

	if _, err := activations.Add(ctx, resource.SkillActivationAddRequest_builder{Skill: byName("review"), Enabled: true}.Build()); status.Code(err) != codes.InvalidArgument {
		t.Fatal("a decision with no scope was taken:", err)
	}
	if _, err := activations.Add(ctx, resource.SkillActivationAddRequest_builder{Skill: byName("review"), Project: project, Session: session, Enabled: true}.Build()); status.Code(err) != codes.InvalidArgument {
		t.Fatal("a decision with two scopes was taken:", err)
	}
	mine, err := activations.Add(ctx, resource.SkillActivationAddRequest_builder{Skill: byName("review"), Project: project, Enabled: true}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if mine.GetSkill().GetName() != "review" || mine.GetProject() == nil || mine.GetSession() != nil || !mine.GetEnabled() {
		t.Fatalf("the decision reads as %v", mine)
	}
	if _, err := activations.Add(ctx, resource.SkillActivationAddRequest_builder{Skill: byName("review"), Project: project}.Build()); status.Code(err) != codes.AlreadyExists {
		t.Fatal("a project decided twice:", err)
	}
	theirs, err := activations.Add(ctx, resource.SkillActivationAddRequest_builder{Skill: byName("deploy"), Session: session, Enabled: true}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if theirs.GetSession() == nil || theirs.GetProject() != nil {
		t.Fatalf("a session's decision reads as %v", theirs)
	}

	resolve := func(r *resource.SkillResolveRequest) map[string]string {
		t.Helper()
		v, err := skills.Resolve(ctx, r)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, e := range v.GetEntries() {
			state := "off"
			if e.GetEffective() {
				state = "on"
			}
			out[e.GetSkill().GetName()] = state + "/" + e.GetSource()
		}
		return out
	}
	if got := resolve(resource.SkillResolveRequest_builder{Project: project}.Build()); got["review"] != "on/project" || got["deploy"] != "off/default" {
		t.Fatal("project view:", got)
	}
	if got := resolve(resource.SkillResolveRequest_builder{Session: session}.Build()); got["review"] != "on/project" || got["deploy"] != "on/session" {
		t.Fatal("session view:", got)
	}

	off, err := activations.Patch(ctx, resource.SkillActivationPatchRequest_builder{Ref: resource.SkillActivationRef_builder{Id: mine.GetId()}.Build(), Enabled: proto.Bool(false), DateUpdatedForce: proto.Bool(true)}.Build())
	if err != nil || off.GetEnabled() {
		t.Fatal(off, err)
	}
	list, err := activations.List(ctx, resource.SkillActivationListRequest_builder{}.Build())
	if err != nil || len(list.GetItems()) != 2 {
		t.Fatal(list, err)
	}
	if _, err := activations.Erase(ctx, resource.SkillActivationRef_builder{Id: mine.GetId()}.Build()); err != nil {
		t.Fatal(err)
	}
	if got := resolve(resource.SkillResolveRequest_builder{Project: project}.Build()); got["review"] != "off/default" {
		t.Fatal("erasing the decision did not hand the project back to the default:", got)
	}
	// Erasing a skill takes the decisions about it.
	if _, err := skills.Erase(ctx, byName("deploy")); err != nil {
		t.Fatal(err)
	}
	if list, _ := activations.List(ctx, resource.SkillActivationListRequest_builder{}.Build()); len(list.GetItems()) != 0 {
		t.Fatal("decisions about an erased skill remained:", list.GetItems())
	}
}

// Watch sends everything first, then what changed -- a row as it is now, or a
// row that is gone with no value -- naming the RPC that changed it.
func TestSkillWatchSendsStateThenChanges(t *testing.T) {
	sh := &shared{}
	state := map[string]*resource.Skill{"a": resource.Skill_builder{Name: "a"}.Build()}
	read := func() (map[string]*resource.Skill, error) {
		out := map[string]*resource.Skill{}
		for k, v := range state {
			out[k] = v
		}
		return out, nil
	}
	got := make(chan []watched[*resource.Skill], 4)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- watchRecords(ctx, sh, false, read, func(items []watched[*resource.Skill]) error { got <- items; return nil })
	}()
	first := <-got
	if len(first) != 1 || first[0].value.GetName() != "a" || first[0].action != "" {
		t.Fatal("first message:", first)
	}
	state["b"] = resource.Skill_builder{Name: "b"}.Build()
	delete(state, "a")
	// Wait for the watcher to subscribe before saying something changed.
	for {
		sh.skills.mu.Lock()
		n := len(sh.skills.subs)
		sh.skills.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	sh.skills.changed("/cxz.SkillService/Add")
	next := <-got
	seen := map[string]watched[*resource.Skill]{}
	for _, it := range next {
		seen[it.value.GetName()] = it
	}
	if len(next) != 2 || seen["b"].action != "/cxz.SkillService/Add" || seen[""].value != nil {
		t.Fatal("changes:", next)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

type deliveryFixture struct {
	skillFixture
	skills skillconfig.Offer
	mcp    *api.SyncMcpServersInput
}

func (f *deliveryFixture) OfferSkills(_ context.Context, offer skillconfig.Offer) ([]string, error) {
	f.skills = offer
	return skillconfig.Accept(f.root, offer)
}

func (f *deliveryFixture) ReceiveSkill(_ context.Context, digest string, next func() (skillconfig.Part, error)) error {
	return skillconfig.Receive(f.root, digest, next)
}

func (f *deliveryFixture) SyncMcpServers(_ context.Context, r *api.SyncMcpServersInput) (*api.Receipt, error) {
	f.mcp = r
	return &api.Receipt{Status: "saved"}, nil
}

// A Manager sends both skill offers and MCP servers through the installation service.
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

	f.root = t.TempDir()
	name, digest := "review", skillconfig.Digest(nil)
	plan := []byte(`{"default":["review"]}`)
	out, err := installation.OfferSkills(ctx, resource.OfferSkillsRequest_builder{
		Skills: []*resource.OfferSkillsRequest_Offered{resource.OfferSkillsRequest_Offered_builder{Name: &name, Digest: &digest}.Build()},
		Plan:   plan,
	}.Build())
	if err != nil || !slices.Equal(out.GetMissing(), []string{digest}) {
		t.Fatal(out, err)
	}
	if !bytes.Equal(f.skills.Plan, plan) || !slices.Equal(f.skills.Skills, []skillconfig.Offered{{Name: name, Digest: digest}}) {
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

func (f *skillFixture) GetRepositoryInstructions(context.Context, *api.Empty) (*api.RepositoryInstructions, error) {
	return &api.RepositoryInstructions{Enabled: true, Projects: f.decided}, nil
}

func (f *skillFixture) SetRepositoryInstructions(ctx context.Context, r *api.RepositoryInstructionsInput) (*api.RepositoryInstructions, error) {
	f.decided = nil
	if r.Enabled != nil {
		f.decided = []*api.RepositoryDecision{{Project: r.Project, Enabled: *r.Enabled}}
	}
	return f.GetRepositoryInstructions(ctx, nil)
}

func (f *skillFixture) InspectRepository(_ context.Context, r *api.SkillsInput) (*api.RepositoryContents, error) {
	return &api.RepositoryContents{State: "on", Items: []*api.RepositoryItem{{Kind: "skill", Name: r.Project + r.Session, ShadowedBy: "library"}}}, nil
}

func TestRepositoryInstructionsOfAProject(t *testing.T) {
	ctx := t.Context()
	f, s := skillStack(t)
	project := projectid.Bytes(f.p.Id)
	save := resource.SaveRepositoryInstructionsRequest_builder{Project: project, Enabled: proto.Bool(false)}
	v, err := s.Installation().SaveRepositoryInstructions(ctx, save.Build())
	if err != nil || !v.GetEnabled() || len(v.GetProjects()) != 1 || v.GetProjects()[0].GetEnabled() || !bytes.Equal(v.GetProjects()[0].GetProject(), project) {
		t.Fatal(v, err)
	}
	save.Enabled = nil
	if v, err = s.Installation().SaveRepositoryInstructions(ctx, save.Build()); err != nil || len(v.GetProjects()) != 0 {
		t.Fatal("a project did not follow the default again", v, err)
	}
	r, err := s.Installation().InspectRepository(ctx, resource.InspectRepositoryRequest_builder{Project: project}.Build())
	if err != nil || r.GetState() != "on" || r.GetItems()[0].GetName() != f.p.Id || r.GetItems()[0].GetShadowedBy() != "library" {
		t.Fatal(r, err)
	}
}

// Only what a hub stores is a hub's, and a change of anyone else's ends that.
func TestASkillSaysWhetherAHubBroughtIt(t *testing.T) {
	ctx := t.Context()
	_, s := skillStack(t)
	file := []*resource.SkillFile{resource.SkillFile_builder{Path: proto.String("SKILL.md"), Data: []byte("---\nname: review\ndescription: d\nhooks: {}\n---\n")}.Build()}
	ref := resource.SkillRef_builder{Name: proto.String("review")}.Build()
	v, err := s.Skill().Add(ctx, resource.SkillAddRequest_builder{Name: "review", Hub: proto.Bool(true), Files: file}.Build())
	if err != nil || !v.GetHub() || !slices.Equal(v.GetDropped(), []string{"hooks"}) {
		t.Fatal(v, err)
	}
	patch := func(b resource.SkillPatchRequest_builder, hub bool) {
		t.Helper()
		b.Ref, b.DateUpdatedForce = ref, proto.Bool(true)
		if v, err := s.Skill().Patch(ctx, b.Build()); err != nil || v.GetHub() != hub {
			t.Fatal(v, err)
		}
	}
	patch(resource.SkillPatchRequest_builder{Enabled: proto.Bool(true)}, true)
	patch(resource.SkillPatchRequest_builder{Files: file}, false)
	patch(resource.SkillPatchRequest_builder{Hub: proto.Bool(true)}, true)
	patch(resource.SkillPatchRequest_builder{Hub: proto.Bool(false)}, false) // Its hub let go of this node.
	if v, err = s.Skill().Get(ctx, resource.SkillGetRequest_builder{Ref: ref}.Build()); err != nil || !v.GetEnabled() {
		t.Fatal("marking a skill switched it off", v, err)
	}
}
