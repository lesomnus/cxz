package workspace

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillconfig/skilltest"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

type skillRuntime struct {
	api.SessionsClient
	got *api.SyncSkillsInput
}

func (c *skillRuntime) SyncSkills(_ context.Context, r *api.SyncSkillsInput, _ ...grpc.CallOption) (*api.Receipt, error) {
	c.got = r
	return &api.Receipt{}, nil
}

func skillManager(t *testing.T, root string) *Manager {
	t.Helper()
	db, err := sql.Open("sqlite3", filepath.Join(root, "registry.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m, err := New(db, root)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func skillFiles(name string) []*api.SkillFile {
	return []*api.SkillFile{
		{Path: "SKILL.md", Data: []byte("---\nname: " + name + "\ndescription: Test " + name + ".\n---\n")},
		{Path: "scripts/run.sh", Data: []byte("#!/bin/sh\n"), Executable: true},
	}
}

// From the API to a session's directory: a skill stored through the manager,
// the three levels of decision, what is pushed to the project, and what each
// session lays out from it at its next start.
func TestSkillsFromTheAPIToEachSession(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	m := skillManager(t, root)
	p := &Project{ID: "01a2188b-f6f9-8fb3-8007-a874daa89723", Name: "demo", Workspace: "/w", Sessions: []*api.Session{{Id: "s1"}, {Id: "s2"}}}
	if err := m.save(ctx, p); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"review", "deploy"} {
		out, err := m.PutSkill(ctx, &api.SkillPutInput{Name: name, Files: skillFiles(name)})
		if err != nil || !out.Created || out.Skill.Id == "" {
			t.Fatal(out, err)
		}
	}
	if _, err := m.SetSkillEnabled(ctx, &api.SkillEnabledInput{Name: "review", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	a, err := m.SetSkillActivation(ctx, &api.SkillActivationInput{Session: "s1", Skill: "deploy", Enabled: true})
	if err != nil || a.Project != p.ID || a.Session != "s1" {
		t.Fatal("a session's decision is not recorded within its project", a, err)
	}
	view, err := m.ResolveSkills(ctx, &api.SkillsInput{Session: "s1"})
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range view.Entries {
		if e.Name == "deploy" && (e.SessionOverride == nil || !*e.SessionOverride || !e.Effective || e.Digest == "") {
			t.Fatal("s1's view does not report its own decision", e)
		}
	}
	if _, err := m.SetSkillActivation(ctx, &api.SkillActivationInput{Session: "nope", Skill: "deploy", Enabled: true}); err == nil {
		t.Fatal("decided for a session no project has")
	}

	rt := &skillRuntime{}
	if err := m.syncSkills(ctx, rt, p.ID); err != nil {
		t.Fatal(err)
	}
	// What the runtime does with it (internal/server SyncSkills), and then
	// what each session's agent start does (supervisor).
	runtime := t.TempDir()
	b, err := filemap.Decode(rt.got.Bundle)
	if err != nil {
		t.Fatal(err)
	}
	if err := skillconfig.SaveRuntime(runtime, b); err != nil {
		t.Fatal(err)
	}
	if got, err := skillconfig.Delivered(runtime); err != nil || len(got) != 2 || got[0].Name != "deploy" || got[1].Name != "review" {
		t.Fatalf("the project's delivery carries %v; s1 turned deploy on: %v", got, err)
	}
	if err := skillconfig.SavePlan(runtime, rt.got.Plan); err != nil {
		t.Fatal(err)
	}
	for session, want := range map[string]string{"s1": "deploy,review", "s2": "review"} {
		config := filepath.Join(t.TempDir(), session)
		if _, err := skillconfig.ApplyRuntime(runtime, session, config); err != nil {
			t.Fatal(err)
		}
		entries, _ := os.ReadDir(filepath.Join(config, "skills"))
		var got []string
		for _, e := range entries {
			got = append(got, e.Name())
		}
		if strings.Join(got, ",") != want {
			t.Fatalf("%s laid out %v, want %s", session, got, want)
		}
		if info, err := os.Stat(filepath.Join(config, "skills", "review", "scripts", "run.sh")); err != nil || info.Mode().Perm()&0100 == 0 {
			t.Fatal("a skill script lost its executable bit", err)
		}
	}

	// The content reads back as stored.
	files, err := m.GetSkill(ctx, &api.SkillGetInput{Name: "deploy"})
	if err != nil || len(files.Files) != 2 || files.Digest == "" {
		t.Fatal(files, err)
	}
	records, err := m.ListSkills(ctx, &api.Empty{})
	if err != nil || len(records.Skills) != 2 || len(records.Activations) != 1 {
		t.Fatal("the records do not say what was stored and decided", records, err)
	}
	// What Claude is not given is said, and stays in what is stored.
	files.Files[0].Data = []byte("---\nname: deploy\ndescription: d\nallowed-tools: WebFetch\n---\n")
	put, err := m.PutSkill(ctx, &api.SkillPutInput{Name: "deploy", Files: files.Files})
	if err != nil || !slices.Equal(put.Skill.Dropped, []string{"allowed-tools"}) {
		t.Fatal(put, err)
	}
	if view, err = m.ResolveSkills(ctx, &api.SkillsInput{}); err != nil || len(view.Entries) != 2 || len(view.Entries[0].Dropped) != 1 || len(view.Entries[1].Dropped) != 0 {
		t.Fatal(view, err)
	}
	if files, err = m.GetSkill(ctx, &api.SkillGetInput{Name: "deploy"}); err != nil || !strings.Contains(string(files.Files[0].Data), "WebFetch") {
		t.Fatal(files, err)
	}
	if _, err := m.EraseSkillActivation(ctx, &api.SkillActivationEraseInput{Session: "s1", Skill: "deploy"}); err != nil {
		t.Fatal(err)
	}
}

// A manager that starts over an installation from before the library was its
// own brings registered skills in from the share directory.
func TestAManagerBringsInSkillsFromTheShareDirectory(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(skillconfig.LegacyLibrary(root), "review")
	if err := os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(legacy, "SKILL.md"), []byte("---\nname: review\ndescription: Review.\n---\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := core.WriteJSON(filepath.Join(root, "skills.json"), map[string]any{"skills": map[string]any{"review": map[string]any{"description": "Review.", "enabled": true}}}); err != nil {
		t.Fatal(err)
	}
	m := skillManager(t, root)
	files, err := m.GetSkill(context.Background(), &api.SkillGetInput{Name: "review"})
	if err != nil || len(files.Files) != 1 {
		t.Fatal("the registered skill was not brought into the library:", files, err)
	}
}

// Off for a project reaches its runtime with the skills, and a project that is
// not running has nobody to read its repository.
func TestRepositoryInstructionsReachTheProject(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	m := skillManager(t, root)
	p := &Project{ID: "01a2188b-f6f9-8fb3-8007-a874daa89723", Name: "demo", Workspace: "/w", Sessions: []*api.Session{{Id: "s1"}}}
	if err := m.save(ctx, p); err != nil {
		t.Fatal(err)
	}
	off := func() bool {
		t.Helper()
		rt := &skillRuntime{}
		if err := m.syncSkills(ctx, rt, p.ID); err != nil {
			t.Fatal(err)
		}
		var plan skillconfig.Plan
		if err := json.Unmarshal(rt.got.Plan, &plan); err != nil {
			t.Fatal(err)
		}
		return plan.RepositoryOff
	}
	if off() {
		t.Fatal("off without anyone having said so")
	}
	no := false
	if v, err := m.SetRepositoryInstructions(ctx, &api.RepositoryInstructionsInput{Project: "/w", Enabled: &no}); err != nil || !v.Enabled || len(v.Projects) != 1 || v.Projects[0].Project != p.ID {
		t.Fatal(v, err)
	}
	if !off() {
		t.Fatal("the project was not told")
	}
	if _, err := m.SetRepositoryInstructions(ctx, &api.RepositoryInstructionsInput{}); err == nil {
		t.Fatal("the default has nothing to inherit")
	}
	for _, in := range []*api.SkillsInput{{Project: p.ID}, {Session: "s1"}} {
		if v, err := m.InspectRepository(ctx, in); err != nil || v.State != "unavailable" {
			t.Fatal(v, err)
		}
	}
}

// offeredRuntime is a runtime that keeps skills by their digests.
type offeredRuntime struct {
	skillRuntime
	skilltest.Runtime
	offers int
	// before is asked at each offer.
	before func()
}

func (r *offeredRuntime) OfferSkills(ctx context.Context, offer skillconfig.Offer) ([]string, error) {
	r.offers++
	if r.before != nil {
		r.before()
	}
	return r.Runtime.OfferSkills(ctx, offer)
}

func enabledSkill(t *testing.T, m *Manager, name string, files []*api.SkillFile) {
	t.Helper()
	if _, err := m.PutSkill(t.Context(), &api.SkillPutInput{Name: name, Files: files}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SetSkillEnabled(t.Context(), &api.SkillEnabledInput{Name: name, Enabled: true}); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyChangedSkillsAreSentToAProject(t *testing.T) {
	m := skillManager(t, t.TempDir())
	for i := range 5 {
		enabledSkill(t, m, fmt.Sprint("s", i), skillFiles(fmt.Sprint("s", i)))
	}
	rt := &offeredRuntime{Runtime: skilltest.Runtime{Root: t.TempDir()}}
	sync := func(sent, offers int) {
		t.Helper()
		rt.Sent, rt.offers = nil, 0
		if err := m.syncSkills(t.Context(), rt, "p"); err != nil {
			t.Fatal(err)
		}
		if len(rt.Sent) != sent || rt.offers != offers {
			t.Fatalf("sent %d in %d offers, want %d in %d", len(rt.Sent), rt.offers, sent, offers)
		}
	}
	sync(5, 2)
	sync(0, 1)
	files := skillFiles("s3")
	files[1].Data = []byte("#!/bin/sh\necho\n")
	enabledSkill(t, m, "s3", files)
	sync(1, 2)
	if rt.got != nil {
		t.Fatal("sent the bundle as well")
	}
	if has, err := skillconfig.GivenTo(rt.Root, "any"); err != nil || len(has) != 5 {
		t.Fatal(has, err)
	}
	// It changes again while it is on its way.
	rt.before = func() {
		if rt.offers == 1 {
			files[1].Data = []byte("#!/bin/sh\nexit\n")
			enabledSkill(t, m, "s3", files)
		}
	}
	files[1].Data = nil
	enabledSkill(t, m, "s3", files)
	sync(1, 3)
	// And all the time.
	n := 0
	rt.before = func() {
		n++
		files[1].Data = []byte(fmt.Sprint(n))
		enabledSkill(t, m, "s3", files)
	}
	rt.before()
	if err := m.syncSkills(t.Context(), rt, "p"); status.Code(err) != codes.Aborted {
		t.Fatal(err)
	}
}

// olderRuntime takes skills in one message, and answers the rest as a server
// that does not know it.
type olderRuntime struct {
	resource.UnimplementedInstallationServiceServer
	got *resource.SaveSkillsRequest
}

func (r *olderRuntime) SaveSkills(_ context.Context, in *resource.SaveSkillsRequest) (*resource.InstallationReceipt, error) {
	r.got = in
	return &resource.InstallationReceipt{}, nil
}

func TestAnOlderRuntimeIsDeliveredWhatItTakes(t *testing.T) {
	m := skillManager(t, t.TempDir())
	enabledSkill(t, m, "small", skillFiles("small"))
	enabledSkill(t, m, "big", append(skillFiles("big"), &api.SkillFile{Path: "x", Data: make([]byte, 3<<20)}))
	rt := &olderRuntime{}
	g := grpc.NewServer(grpc.MaxRecvMsgSize(8 << 20))
	resource.RegisterInstallationServiceServer(g, rt)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go g.Serve(l)
	defer g.Stop()
	conn, err := grpc.NewClient(l.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := m.syncSkills(t.Context(), resourceclient.New(conn), "p"); err != nil {
		t.Fatal("an older runtime does not work any more:", err)
	}
	b, err := filemap.Decode(rt.got.GetBundle())
	if err != nil || len(b.Files) != 2 || !strings.Contains(b.Files[0].Dst, "/skills/small/") {
		t.Fatal(b.Files, err)
	}
}
