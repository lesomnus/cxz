package webui

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/connectioncatalog"
	"github.com/lesomnus/cxz/internal/hubstore"
	"github.com/lesomnus/cxz/internal/publicfetch"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillsource"
	"github.com/lesomnus/cxz/internal/testwait"
	"github.com/lesomnus/cxz/resource"
)

// nodeSkills is a node's SkillService over a real library on disk. It keeps to
// what server/lifecycle/skills.go does with one, without the Manager around it.
type nodeSkills struct {
	// older is a node that does not record who brought a skill.
	older bool
	// sent counts the times it was given contents.
	sent int
	// garble, when set, changes contents on their way to the node.
	garble  func(*api.SkillPutInput)
	fetcher publicfetch.Fetcher
	// stage takes archives ahead; without one the node is too old for that.
	stage *skillsource.Stage
	resource.UnimplementedSkillServiceServer
	root string
	mu   sync.Mutex
	// before, when set, is asked first by every call that changes something.
	before func(ctx context.Context, method string) error
	// listing, when set, is asked first by every call that lists.
	listing func(ctx context.Context) error
	// after is what a change answers with once it is done.
	after func(method string) error
	wrote []string
}

func newNodeSkills(t *testing.T) *nodeSkills {
	stage, err := skillsource.NewStage(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &nodeSkills{root: t.TempDir(), stage: stage}
}

func (s *nodeSkills) sources() skillsource.Sources {
	return skillsource.Sources{Fetcher: s.fetcher, Stage: s.stage}
}

func (s *nodeSkills) Upload(stream grpc.ClientStreamingServer[resource.SkillUpload, resource.SkillSource]) error {
	if s.stage == nil {
		return s.UnimplementedSkillServiceServer.Upload(stream)
	}
	next, err := stream.Recv()
	if err != nil {
		return err
	}
	v, err := s.stage.Put("", next.GetSize(), skillsource.Pieces(func() ([]byte, error) {
		m := next
		if next = nil; m == nil {
			if m, err = stream.Recv(); err != nil {
				return nil, err
			}
		}
		return m.GetData(), nil
	}))
	if err != nil {
		return err
	}
	return stream.SendAndClose(skillsource.Ref(v))
}

func (s *nodeSkills) change(ctx context.Context, method string, do func() (*resource.Skill, error)) (*resource.Skill, error) {
	s.mu.Lock()
	before, after := s.before, s.after
	s.mu.Unlock()
	if before != nil {
		if err := before(ctx, method); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.wrote = append(s.wrote, method)
	v, err := do()
	if err == nil && after != nil {
		err = after(method)
	}
	return v, err
}

func (s *nodeSkills) set(change func(*nodeSkills)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(s)
}

// has is what the library holds: each skill's text, and whether it is on.
func (s *nodeSkills) has(t *testing.T) map[string]string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	all, _, err := skillconfig.Records(s.root)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for name, v := range all {
		out[name] = fmt.Sprint(v.Description, " ", v.Enabled)
	}
	return out
}

// edit changes a skill on the node itself, as cxz skill add does there.
func (s *nodeSkills) edit(t *testing.T, name, text string) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, _, err := skillconfig.Put(s.root, name, skillOf(name, text)); err != nil {
		t.Fatal(err)
	}
}

func (s *nodeSkills) changes() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.wrote)
}

func skillOf(name, text string) []skillconfig.File {
	return []skillconfig.File{
		{Path: "SKILL.md", Data: []byte("---\nname: " + name + "\ndescription: " + text + "\n---\n")},
		{Path: "scripts/run.sh", Data: []byte("#!/bin/sh\n"), Executable: true},
	}
}

func (s *nodeSkills) record(name string, v skillconfig.Skill) *resource.Skill {
	source := skillsource.Of(v.Source)
	return resource.Skill_builder{Source: skillsource.Ref(source), SourcePath: source.GetPath(), Dropped: skillconfig.Dropped(s.root, name), Id: resourceUUID(v.ID), Name: name, Desc: v.Description, Digest: v.Digest, Enabled: v.Enabled, Hub: v.Hub, DateUpdated: timestamppb.New(time.UnixMilli(v.Updated))}.Build()
}

func (s *nodeSkills) List(ctx context.Context, _ *resource.SkillListRequest) (*resource.SkillListResponse, error) {
	s.mu.Lock()
	listing := s.listing
	s.mu.Unlock()
	if listing != nil {
		if err := listing(ctx); err != nil {
			return nil, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	all, _, err := skillconfig.Records(s.root)
	if err != nil {
		return nil, err
	}
	out := resource.SkillListResponse_builder{}
	for name, v := range all {
		out.Items = append(out.Items, s.record(name, v))
	}
	sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].GetName() < out.Items[j].GetName() })
	return out.Build(), nil
}

// given is contents as a request has them.
type given interface {
	GetFiles() []*resource.SkillFile
	GetSource() *resource.SkillSource
	GetSourcePath() string
	GetContentsDigest() string
	GetPacked() bool
}

func (s *nodeSkills) put(name string, in given, enabled *bool, hub bool) (*resource.Skill, error) {
	r := &api.SkillPutInput{Name: name, Packed: in.GetPacked()}
	for _, f := range in.GetFiles() {
		r.Files = append(r.Files, &api.SkillFile{Path: f.GetPath(), Data: f.GetData(), Executable: f.GetExecutable()})
	}
	if v := in.GetSource(); v != nil {
		r.Archive = &api.SkillArchive{Data: v.GetEmbedded(), Url: v.GetRef().GetUrl(), Digest: v.GetRef().GetDigest(), Path: in.GetSourcePath()}
	}
	if !s.older {
		r.Digest = in.GetContentsDigest()
	}
	var v skillconfig.Skill
	var err error
	if len(r.Files) > 0 || r.Archive != nil {
		s.sent++
		if s.garble != nil {
			s.garble(r)
		}
		_, files, from, err := s.sources().Contents(context.Background(), r)
		if err != nil {
			return nil, err
		}
		if v, _, err = skillconfig.PutFrom(s.root, name, files, from, skillconfig.Expect{}); err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
	}
	if enabled != nil {
		if v, err = skillconfig.SetEnabled(s.root, name, *enabled); err != nil {
			return nil, err
		}
	}
	if hub && !s.older {
		if v, err = skillconfig.SetHub(s.root, name, true); err != nil {
			return nil, err
		}
	}
	return s.record(name, v), nil
}

func (s *nodeSkills) find(ref *resource.SkillRef) (skillconfig.Skill, error) {
	all, _, err := skillconfig.Records(s.root)
	if err != nil {
		return skillconfig.Skill{}, err
	}
	v, ok := all[ref.GetName()]
	if !ok {
		return v, status.Error(codes.NotFound, "skill not found")
	}
	return v, nil
}

func (s *nodeSkills) Get(_ context.Context, r *resource.SkillGetRequest) (*resource.Skill, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, err := s.find(r.GetRef())
	if err != nil {
		return nil, err
	}
	return s.record(r.GetRef().GetName(), v), nil
}

func (s *nodeSkills) Add(ctx context.Context, r *resource.SkillAddRequest) (*resource.Skill, error) {
	return s.change(ctx, "add "+r.GetName(), func() (*resource.Skill, error) {
		if _, err := s.find(skillNamed(r.GetName())); err == nil {
			return nil, status.Error(codes.AlreadyExists, "already in the library")
		}
		if len(r.GetFiles()) == 0 && r.GetSource() == nil {
			return nil, status.Error(codes.InvalidArgument, "no files")
		}
		return s.put(r.GetName(), r, proto.Bool(r.GetEnabled()), r.GetHub())
	})
}

func (s *nodeSkills) Patch(ctx context.Context, r *resource.SkillPatchRequest) (*resource.Skill, error) {
	return s.change(ctx, "patch "+r.GetRef().GetName(), func() (*resource.Skill, error) {
		v, err := s.find(r.GetRef())
		if err != nil {
			return nil, err
		}
		if r.GetDateUpdatedForce() || r.GetDateUpdated().AsTime().UnixMilli() != v.Updated {
			return nil, status.Error(codes.Aborted, "changed since it was read")
		}
		var enabled *bool
		if r.HasEnabled() {
			enabled = proto.Bool(r.GetEnabled())
		}
		if r.HasHub() && !r.GetHub() {
			if _, err := skillconfig.SetHub(s.root, r.GetRef().GetName(), false); err != nil {
				return nil, err
			}
		}
		return s.put(r.GetRef().GetName(), r, enabled, r.GetHub())
	})
}

func (s *nodeSkills) Erase(ctx context.Context, r *resource.SkillRef) (*resource.SkillEraseResponse, error) {
	_, err := s.change(ctx, "erase "+r.GetName(), func() (*resource.Skill, error) {
		if _, err := s.find(r); err != nil {
			return nil, err
		}
		_, err := skillconfig.Erase(s.root, r.GetName())
		return nil, err
	})
	if err != nil {
		return nil, err
	}
	return resource.SkillEraseResponse_builder{Erased: proto.Bool(true)}.Build(), nil
}

func (s *nodeSkills) Inspect(ctx context.Context, r *resource.SkillInspectRequest) (*resource.SkillInspection, error) {
	v, err := s.sources().Inspect(ctx, &api.SkillArchive{Data: r.GetSource().GetEmbedded(), Digest: r.GetSource().GetRef().GetDigest(), Url: r.GetSource().GetRef().GetUrl(), Path: r.GetSourcePath()})
	if err != nil {
		return nil, err
	}
	return skillsource.Message(v), nil
}

func (s *nodeSkills) Export(_ context.Context, r *resource.SkillRef) (*resource.SkillSource, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	files, _, err := skillconfig.Get(s.root, r.GetName())
	if err != nil {
		return nil, status.Error(codes.NotFound, err.Error())
	}
	b, err := skillconfig.Pack(files)
	return resource.SkillSource_builder{Embedded: b}.Build(), err
}

func (s *nodeSkills) Download(_ context.Context, r *resource.SkillRef) (*resource.SkillContent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.find(r); err != nil {
		return nil, err
	}
	files, digest, err := skillconfig.Get(s.root, r.GetName())
	return resource.SkillContent_builder{Digest: &digest, Files: skillFiles(files)}.Build(), err
}

// The smallest thing the mirror stands on: a call the hub itself makes, over the
// connection the node opened, answered by the node's Manager.
func TestTheHubCallsANodesManagerItself(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte(attachToken), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := newHub([]connectioncatalog.Remote{{Name: "far", Attach: true, TokenFile: tokenFile}}, func(connectioncatalog.Remote) string { return "" })
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(h.accept))
	defer server.Close()
	defer h.close()
	origin, _ := url.Parse(server.URL)

	g := grpc.NewServer()
	resource.RegisterSkillServiceServer(g, newNodeSkills(t))
	attachGateway(t, origin, "far", attachToken, nil, testManagerRPC(t, g))
	far := h.find("far")
	for deadline := time.Now().Add(10 * time.Second); far.detached(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("never attached")
		}
	}

	client := &http.Client{Transport: far.slot}
	add := connect.NewClient[resource.SkillAddRequest, resource.Skill](client, far.target.String()+resource.SkillService_Add_FullMethodName)
	big := make([]byte, skillconfig.InlineBytes-1024)
	made, err := add.CallUnary(t.Context(), connect.NewRequest(resource.SkillAddRequest_builder{Name: "review", Enabled: true, Files: []*resource.SkillFile{
		resource.SkillFile_builder{Path: proto.String("SKILL.md"), Data: []byte("---\nname: review\ndescription: d\n---\n")}.Build(),
		resource.SkillFile_builder{Path: proto.String("assets/big"), Data: big}.Build(),
	}}.Build()))
	if err != nil {
		t.Fatal(err)
	}
	list := connect.NewClient[resource.SkillListRequest, resource.SkillListResponse](client, far.target.String()+resource.SkillService_List_FullMethodName)
	got, err := list.CallUnary(t.Context(), connect.NewRequest(&resource.SkillListRequest{}))
	if err != nil || len(got.Msg.GetItems()) != 1 || got.Msg.GetItems()[0].GetDigest() != made.Msg.GetDigest() || !got.Msg.GetItems()[0].GetEnabled() {
		t.Fatalf("%v %v", got, err)
	}

	// What a Manager without the call says, by either of the ways it can be
	// without it.
	resolve := connect.NewClient[resource.SkillResolveRequest, resource.SkillResolution](client, far.target.String()+resource.SkillService_Resolve_FullMethodName)
	if _, err = resolve.CallUnary(t.Context(), connect.NewRequest(&resource.SkillResolveRequest{})); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatal("a method it does not have:", err)
	}
	other := connect.NewClient[resource.SkillRef, resource.SkillEraseResponse](client, far.target.String()+"/cxz.NoSuchService/Erase")
	if _, err = other.CallUnary(t.Context(), connect.NewRequest(&resource.SkillRef{})); connect.CodeOf(err) != connect.CodeUnimplemented {
		t.Fatal("a service it does not have:", err)
	}
}

// skillsHub is a hub whose nodes are compared often.
type skillsHub struct{ *nodesFixture }

func newSkillsHub(t *testing.T) skillsHub {
	t.Helper()
	compareOften(t)
	return skillsHub{newNodesFixture(t)}
}

// compareOften goes before the hub is started, so that it is undone after the
// hub has stopped.
func compareOften(t *testing.T) {
	interval, retry := mirrorInterval, mirrorRetry
	mirrorInterval, mirrorRetry = 50*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { mirrorInterval, mirrorRetry = interval, retry })
}

// machine is a node somebody has, and the library on it.
type machine struct {
	id, credential string
	skills         *nodeSkills
	rpc            http.Handler
	// conn is how the node's own gateway reaches its Manager.
	conn grpc.ClientConnInterface
}

func (f skillsHub) machine(t *testing.T, session, name string) *machine {
	t.Helper()
	node := f.create(t, session, name)
	m := &machine{id: node.ID, credential: f.join(t, node.Token).Token, skills: newNodeSkills(t)}
	g := grpc.NewServer()
	resource.RegisterSkillServiceServer(g, m.skills)
	m.rpc = testManagerRPC(t, g)
	own, l := grpc.NewServer(), listenLoopback(t)
	resource.RegisterSkillServiceServer(own, m.skills)
	go own.Serve(l)
	t.Cleanup(own.Stop)
	conn, err := grpc.NewClient(l.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	m.conn = conn
	return m
}

func (f skillsHub) attach(t *testing.T, m *machine) (stop func()) {
	t.Helper()
	return attachGateway(t, f.url, m.id, m.credential, m.conn, m.rpc)
}

func (f skillsHub) put(t *testing.T, session, name, text string, enabled bool) {
	t.Helper()
	if w := f.ask(http.MethodPut, "/hub/skills/"+name, skillBody(skillOf(name, text), &enabled), session); w.Code != http.StatusNoContent {
		t.Fatalf("put %s: %d %s", name, w.Code, w.Body)
	}
}

func skillBody(files []skillconfig.File, enabled *bool) string {
	type file struct {
		Path       string `json:"path"`
		Data       []byte `json:"data"`
		Executable bool   `json:"executable"`
	}
	v := struct {
		Files   []file `json:"files"`
		Enabled *bool  `json:"enabled,omitempty"`
	}{Enabled: enabled}
	for _, f := range files {
		v.Files = append(v.Files, file(f))
	}
	raw, _ := json.Marshal(v)
	return string(raw)
}

func (f skillsHub) do(t *testing.T, session, method, path, body string) {
	t.Helper()
	if w := f.ask(method, "/hub/skills/"+path, body, session); w.Code != http.StatusNoContent {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
}

type skillList struct {
	Skills []skillView
	Nodes  []skillHostView
}

func (f skillsHub) skills(t *testing.T, session string) skillList {
	t.Helper()
	w := f.get("/hub/skills", session)
	var v skillList
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	return v
}

// at is a skill's status at a node, "" when it is not told of.
func (v skillList) at(skill string, m *machine) skillNodeView {
	for _, s := range v.Skills {
		if i := slices.IndexFunc(s.Nodes, func(n skillNodeView) bool { return n.Node.String() == m.id }); s.Name == skill && i >= 0 {
			return s.Nodes[i]
		}
	}
	return skillNodeView{}
}

func (f skillsHub) waitSkill(t *testing.T, session, skill string, m *machine, want string) skillNodeView {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		v := f.skills(t, session)
		if got := v.at(skill, m); got.Status == want {
			return got
		} else if time.Now().After(deadline) {
			t.Fatalf("%s never became %q: %+v", skill, want, v)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (m *machine) holds(t *testing.T, want map[string]string) {
	t.Helper()
	if got := m.skills.has(t); !maps.Equal(got, want) {
		t.Fatalf("holds %v, want %v", got, want)
	}
}

func TestASkillIsBroughtToEveryNodeOfItsOwner(t *testing.T) {
	f := newSkillsHub(t)
	box, laptop, theirs := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "laptop"), f.machine(t, f.bob, "box")
	f.put(t, f.alice, "review", "one", true)
	f.waitSkill(t, f.alice, "review", box, "detached")

	// By attaching, and by a write while attached.
	f.attach(t, box)
	f.attach(t, theirs)
	f.waitSkill(t, f.alice, "review", box, "synced")
	box.holds(t, map[string]string{"review": "one true"})
	f.put(t, f.alice, "deploy", "ship it", false)
	f.waitSkill(t, f.alice, "deploy", box, "synced")
	f.put(t, f.alice, "review", "two", true)
	f.waitSkill(t, f.alice, "review", box, "synced")
	f.do(t, f.alice, http.MethodPatch, "deploy", `{"enabled":true}`)
	f.waitSkill(t, f.alice, "deploy", box, "synced")
	want := map[string]string{"review": "two true", "deploy": "ship it true"}
	box.holds(t, want)
	files, _, err := skillconfig.Get(box.skills.root, "review")
	if err != nil || skillconfig.Digest(files) != skillconfig.Digest(skillOf("review", "two")) {
		t.Fatal(files, err)
	}

	// One that comes later catches up at once with all of it.
	f.waitSkill(t, f.alice, "review", laptop, "detached")
	f.attach(t, laptop)
	f.waitSkill(t, f.alice, "review", laptop, "synced")
	f.waitSkill(t, f.alice, "deploy", laptop, "synced")
	laptop.holds(t, want)

	// Nothing more is asked of a node that has it all.
	before := box.skills.changes()
	time.Sleep(5 * mirrorInterval)
	if after := box.skills.changes(); after != before {
		t.Fatal("keeps writing:", box.skills.wrote)
	}
	// The hub owns whether it is on, and what is missing.
	box.skills.set(func(s *nodeSkills) {
		if _, err := skillconfig.SetEnabled(s.root, "review", false); err != nil {
			t.Error(err)
		}
		if _, err := skillconfig.Erase(s.root, "deploy"); err != nil {
			t.Error(err)
		}
	})
	for deadline := time.Now().Add(10 * time.Second); !maps.Equal(box.skills.has(t), want); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(box.skills.has(t))
		}
	}

	f.waitState(t, f.bob, theirs.id, "attached")
	theirs.holds(t, map[string]string{})
	if v := f.skills(t, f.bob); len(v.Skills) != 0 || len(v.Nodes) != 1 || !v.Nodes[0].Attached {
		t.Fatalf("%+v", v)
	}
}

// A node can say which of its skills a hub brought. One that a hub brought
// before it could is told once, and one that is too old to is not told again and
// again.
func TestANodeIsToldWhichSkillsAreTheHubs(t *testing.T) {
	f := newSkillsHub(t)
	box, old := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "old")
	old.skills.set(func(s *nodeSkills) { s.older = true })
	brought := func(m *machine) (out string) {
		m.skills.set(func(s *nodeSkills) {
			all, _, err := skillconfig.Records(s.root)
			if err != nil {
				t.Error(err)
			}
			out = fmt.Sprint(all["review"].Hub, all["mine"].Hub)
		})
		return out
	}
	for _, m := range []*machine{box, old} {
		m.skills.edit(t, "review", "one")
		m.skills.edit(t, "mine", "own")
		f.attach(t, m)
	}
	f.put(t, f.alice, "review", "one", false)
	f.waitSkill(t, f.alice, "review", box, "synced")
	f.waitSkill(t, f.alice, "review", old, "synced")
	if a, b := brought(box), brought(old); a != "true false" || b != "false false" {
		t.Fatal(a, b)
	}
	before := old.skills.changes()
	time.Sleep(5 * mirrorInterval)
	if after := old.skills.changes(); after != before {
		t.Fatal("keeps telling a node that cannot remember:", old.skills.wrote)
	}
}

func TestWhatWasEditedOnANodeIsNotReplaced(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	box.skills.edit(t, "notes", "mine since before")
	f.attach(t, box)
	f.put(t, f.alice, "review", "one", true)
	f.waitSkill(t, f.alice, "review", box, "synced")

	resolve := func(skill, use string) {
		t.Helper()
		f.do(t, f.alice, http.MethodPost, skill+"/resolve", `{"node":"`+box.id+`","use":"`+use+`"}`)
	}
	// Edited after the hub brought it, and there before the hub had one.
	box.skills.edit(t, "review", "edited here")
	f.waitSkill(t, f.alice, "review", box, "conflict")
	f.put(t, f.alice, "review", "two", true)
	f.put(t, f.alice, "notes", "the hub's", false)
	f.waitSkill(t, f.alice, "notes", box, "conflict")
	time.Sleep(3 * mirrorInterval)
	f.waitSkill(t, f.alice, "review", box, "conflict")
	box.holds(t, map[string]string{"review": "edited here true", "notes": "mine since before false"})

	// Kept, it is left alone whatever either side does, until taken back.
	resolve("review", "node")
	f.waitSkill(t, f.alice, "review", box, "kept")
	f.put(t, f.alice, "review", "three", true)
	box.skills.edit(t, "review", "edited again")
	time.Sleep(3 * mirrorInterval)
	f.waitSkill(t, f.alice, "review", box, "kept")
	box.holds(t, map[string]string{"review": "edited again true", "notes": "mine since before false"})
	resolve("review", "hub")
	resolve("notes", "hub")
	f.waitSkill(t, f.alice, "review", box, "synced")
	f.waitSkill(t, f.alice, "notes", box, "synced")
	box.holds(t, map[string]string{"review": "three true", "notes": "the hub's false"})
	if w := f.ask(http.MethodPost, "/hub/skills/review/resolve", `{"node":"`+box.id+`","use":"hub"}`, f.alice); w.Code != http.StatusConflict {
		t.Fatal(w.Code, w.Body)
	}
}

func TestARemovedSkillIsTakenAwayOnlyAsTheHubGaveIt(t *testing.T) {
	f := newSkillsHub(t)
	box, laptop := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "laptop")
	f.attach(t, box)
	stop := f.attach(t, laptop)
	for _, name := range []string{"plain", "edited", "both"} {
		f.put(t, f.alice, name, "one", true)
		f.waitSkill(t, f.alice, name, box, "synced")
		f.waitSkill(t, f.alice, name, laptop, "synced")
	}
	stop()
	f.waitState(t, f.alice, laptop.id, "detached")
	box.skills.edit(t, "edited", "mine now")
	box.skills.edit(t, "both", "mine now")
	f.do(t, f.alice, http.MethodDelete, "plain", "")
	f.do(t, f.alice, http.MethodDelete, "edited", "")
	f.do(t, f.alice, http.MethodDelete, "both", "")
	f.waitSkill(t, f.alice, "edited", box, "conflict")
	f.waitSkill(t, f.alice, "both", box, "conflict")
	f.waitSkill(t, f.alice, "plain", box, "")
	box.holds(t, map[string]string{"edited": "mine now true", "both": "mine now true"})
	if w := f.ask(http.MethodDelete, "/hub/skills/plain", "", f.alice); w.Code != http.StatusNotFound {
		t.Fatal("removed twice:", w.Code)
	}
	// It is remembered for the node that was away, and removed there too.
	v := f.skills(t, f.alice)
	if len(v.Skills) != 3 || !v.Skills[2].Erased {
		t.Fatalf("%+v", v)
	}
	f.waitSkill(t, f.alice, "plain", laptop, "detached")
	f.attach(t, laptop)
	f.waitSkill(t, f.alice, "plain", laptop, "")
	f.waitSkill(t, f.alice, "edited", laptop, "")
	f.waitSkill(t, f.alice, "both", laptop, "")
	laptop.holds(t, map[string]string{})

	f.do(t, f.alice, http.MethodPost, "edited/resolve", `{"node":"`+box.id+`","use":"node"}`)
	f.do(t, f.alice, http.MethodPost, "both/resolve", `{"node":"`+box.id+`","use":"hub"}`)
	f.waitSkill(t, f.alice, "both", box, "")
	box.holds(t, map[string]string{"edited": "mine now true"})
	if v = f.skills(t, f.alice); len(v.Skills) != 0 || len(v.Nodes[0].Local) != 1 || v.Nodes[0].Local[0].Name != "edited" {
		t.Fatalf("%+v", v)
	}
}

// What the hub just erased from a node is not told as the node's own, though the
// node has not been asked since what it holds.
func TestWhatTheHubErasedIsNotTheNodesOwn(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	f.attach(t, box)
	f.put(t, f.alice, "review", "one", true)
	f.waitSkill(t, f.alice, "review", box, "synced")
	box.skills.set(func(s *nodeSkills) {
		s.after = func(string) error {
			// Under the lock of a change already.
			s.listing = func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
			return nil
		}
	})
	f.do(t, f.alice, http.MethodDelete, "review", "")
	f.waitSkill(t, f.alice, "review", box, "")
	if v := f.skills(t, f.alice); len(v.Skills) != 0 || len(v.Nodes[0].Local) != 0 {
		t.Fatalf("%+v", v)
	}
}

// Nor at any moment in between, whoever is asking while skills come and go.
func TestASkillOfTheHubIsNeverToldAsANodesOwn(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	f.attach(t, box)
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-done:
				return
			default:
			}
			var v skillList
			if w := f.get("/hub/skills", f.alice); json.Unmarshal(w.Body.Bytes(), &v) != nil || len(v.Nodes) != 1 || len(v.Nodes[0].Local) != 0 {
				t.Errorf("%d %s", w.Code, w.Body)
				return
			}
		}
	})
	defer wg.Wait()
	defer close(done)
	for range 5 {
		f.put(t, f.alice, "review", "one", true)
		f.waitSkill(t, f.alice, "review", box, "synced")
		f.do(t, f.alice, http.MethodDelete, "review", "")
		f.waitSkill(t, f.alice, "review", box, "")
	}
}

// An answer that is lost after the node did what it was asked must not make the
// hub's own contents look like somebody's edit, whatever the hub has by then.
func TestALostAnswerIsNotAConflict(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	lost := make(chan struct{}, 8)
	box.skills.after = func(string) error {
		lost <- struct{}{}
		return status.Error(codes.Unavailable, "lost")
	}
	f.attach(t, box)
	f.put(t, f.alice, "review", "one", true)
	<-lost
	box.skills.set(func(s *nodeSkills) { s.after = nil })
	f.put(t, f.alice, "review", "two", true)
	f.waitSkill(t, f.alice, "review", box, "synced")
	box.holds(t, map[string]string{"review": "two true"})
}

func TestANodeThatRefusesASkillGetsTheOthers(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	box.skills.before = func(_ context.Context, method string) error {
		if method == "add bad" {
			return status.Error(codes.InvalidArgument, "installation already holds 64 skills")
		}
		return nil
	}
	f.put(t, f.alice, "bad", "one", true)
	f.put(t, f.alice, "good", "one", true)
	f.attach(t, box)
	f.waitSkill(t, f.alice, "good", box, "synced")
	if got := f.waitSkill(t, f.alice, "bad", box, "failed"); got.Error != "installation already holds 64 skills" {
		t.Fatalf("%+v", got)
	}
	// It is tried again when something changes, not all the time.
	var tries int
	box.skills.set(func(s *nodeSkills) {
		s.before = func(context.Context, string) error { s.set(func(*nodeSkills) { tries++ }); return nil }
	})
	time.Sleep(5 * mirrorInterval)
	box.skills.set(func(*nodeSkills) {
		if tries != 0 {
			t.Error("tried again by itself:", tries)
		}
	})
	f.do(t, f.alice, http.MethodPatch, "good", `{"enabled":true}`)
	f.waitSkill(t, f.alice, "bad", box, "synced")
}

// oldManager is a Manager from before there were skills.
func oldManager() *grpc.Server {
	g := grpc.NewServer()
	resource.RegisterProjectServiceServer(g, &fixtureProjects{})
	return g
}

func TestANodeWithoutSkillsNeedsAnUpdate(t *testing.T) {
	f := newSkillsHub(t)
	node := f.create(t, f.alice, "old")
	old := &machine{id: node.ID, credential: f.join(t, node.Token).Token}
	old.rpc = testManagerRPC(t, oldManager())
	f.put(t, f.alice, "review", "one", true)
	f.attach(t, old)
	f.waitSkill(t, f.alice, "review", old, "needs_update")
	if v := f.skills(t, f.alice); !v.Nodes[0].Outdated || v.Nodes[0].Error != "" || v.at("review", old).Error != "" {
		t.Fatalf("%+v", v)
	}
	if w := f.ask(http.MethodPost, "/hub/skills/other/adopt", `{"node":"`+old.id+`"}`, f.alice); w.Code != http.StatusConflict {
		t.Fatal(w.Code, w.Body)
	}

	// Its Manager may be updated without the gateway attaching again.
	node = f.create(t, f.alice, "updated")
	updated := &machine{id: node.ID, credential: f.join(t, node.Token).Token, skills: newNodeSkills(t)}
	g := grpc.NewServer()
	resource.RegisterSkillServiceServer(g, updated.skills)
	var now sync.Map
	now.Store("rpc", testManagerRPC(t, oldManager()))
	updated.rpc = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h, _ := now.Load("rpc")
		h.(http.Handler).ServeHTTP(w, r)
	})
	f.attach(t, updated)
	f.waitSkill(t, f.alice, "review", updated, "needs_update")
	now.Store("rpc", testManagerRPC(t, g))
	f.waitSkill(t, f.alice, "review", updated, "synced")
}

// A gateway that goes away in the middle of being sent something takes its
// worker with it, and picks up where it was when it is back.
func TestANodeMayLeaveWhileItIsBroughtASkill(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	entered := make(chan struct{}, 1)
	box.skills.before = func(ctx context.Context, _ string) error {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	f.put(t, f.alice, "review", "one", true)
	stop := f.attach(t, box)
	<-entered
	if got := f.skills(t, f.alice).at("review", box); got.Status != "pending" {
		t.Fatalf("%+v", got)
	}
	stop()
	// Told only while there is no worker.
	f.waitSkill(t, f.alice, "review", box, "detached")

	// Attached again before the hub noticed anything: the new one takes over.
	conn, err := (attach.Target{Origin: f.url, Token: box.credential}).Dial(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	box.skills.set(func(s *nodeSkills) { s.before = nil })
	f.attach(t, box)
	f.waitSkill(t, f.alice, "review", box, "synced")
	box.holds(t, map[string]string{"review": "one true"})
}

// A new name is nothing to the worker of a node, in the middle of a call or after.
func TestRenamingANodeKeepsItsSkillsComing(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	box.skills.before = func(ctx context.Context, _ string) error {
		once.Do(func() { close(entered) })
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.put(t, f.alice, "review", "one", true)
	f.attach(t, box)
	<-entered
	f.rename(t, f.alice, box.id, "laptop")
	close(release)
	f.waitSkill(t, f.alice, "review", box, "synced")
	if n := box.skills.changes(); n != 1 {
		t.Fatal("the call under way was made again:", n)
	}
	f.put(t, f.alice, "review", "two", true)
	f.waitSkill(t, f.alice, "review", box, "synced")
	box.holds(t, map[string]string{"review": "two true"})
}

// Stopping the hub waits for its workers, and none starts after.
func TestTheHubStopsWhileItBringsSkills(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	entered := make(chan struct{}, 1)
	box.skills.before = func(ctx context.Context, _ string) error {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-ctx.Done()
		return ctx.Err()
	}
	f.put(t, f.alice, "review", "one", true)
	f.attach(t, box)
	<-entered
	stopped := make(chan struct{})
	go func() { f.stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("waits for a node")
	}
}

func TestASkillOfOneNodeIsAdopted(t *testing.T) {
	f := newSkillsHub(t)
	box, laptop := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "laptop")
	box.skills.edit(t, "notes", "from the box")
	box.skills.set(func(s *nodeSkills) { _, _ = skillconfig.SetEnabled(s.root, "notes", true) })
	f.attach(t, box)
	f.attach(t, laptop)
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		v := f.skills(t, f.alice)
		if len(v.Nodes) == 2 && len(v.Nodes[0].Local) == 1 {
			if v.Nodes[0].Local[0] != (localSkillView{"notes", "from the box", true}) {
				t.Fatalf("%+v", v)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%+v", v)
		}
	}
	laptop.holds(t, map[string]string{})
	adopt := `{"node":"` + box.id + `"}`
	for _, tc := range []struct {
		name, session, body string
		code                int
	}{
		{"notes", f.bob, adopt, 404},
		{"notes", f.root, adopt, 404},
		{"other", f.alice, adopt, 404},
		{"notes", f.alice, adopt, 204},
		{"notes", f.alice, adopt, 409},
	} {
		if w := f.ask(http.MethodPost, "/hub/skills/"+tc.name+"/adopt", tc.body, tc.session); w.Code != tc.code {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body)
		}
	}
	f.waitSkill(t, f.alice, "notes", laptop, "synced")
	f.waitSkill(t, f.alice, "notes", box, "synced")
	laptop.holds(t, map[string]string{"notes": "from the box true"})
	// It has the contents, and is told once that they are the hub's now.
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		var wrote, sent int
		var hub bool
		box.skills.set(func(s *nodeSkills) {
			v, _ := s.find(skillNamed("notes"))
			wrote, sent, hub = len(s.wrote), s.sent, v.Hub
		})
		if sent != 0 || wrote > 1 {
			t.Fatal("was sent what it has:", sent, wrote)
		}
		if hub {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("was not told whose the skill is")
		}
	}
	away := f.machine(t, f.alice, "away")
	if w := f.ask(http.MethodPost, "/hub/skills/x/adopt", `{"node":"`+away.id+`"}`, f.alice); w.Code != http.StatusServiceUnavailable || w.Header().Get(connectionStateHeader) != connectionDetached {
		t.Fatal(w.Code, w.Header())
	}
}

func (m *machine) marks(t *testing.T) (hub []string) {
	t.Helper()
	m.skills.set(func(s *nodeSkills) {
		all, _, err := skillconfig.Records(s.root)
		if err != nil {
			t.Fatal(err)
		}
		for name, v := range all {
			if v.Hub {
				hub = append(hub, name)
			}
		}
	})
	sort.Strings(hub)
	return hub
}

func (m *machine) waitMarks(t *testing.T, want ...string) {
	t.Helper()
	if !testwait.Until(t, func() bool { return slices.Equal(m.marks(t), want) }) {
		t.Fatalf("marked %v, want %v", m.marks(t), want)
	}
}

// The skills stay, and become the node's own: at once when it is attached, and
// otherwise when it next dials.
func TestRemovingANodeLeavesItsSkills(t *testing.T) {
	for _, away := range []bool{false, true} {
		t.Run(fmt.Sprint("away ", away), func(t *testing.T) {
			f := newSkillsHub(t)
			box, other := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "other")
			stop := f.attach(t, box)
			f.attach(t, other)
			f.put(t, f.alice, "review", "one", true)
			f.waitSkill(t, f.alice, "review", box, "synced")
			f.waitSkill(t, f.alice, "review", other, "synced")
			box.skills.edit(t, "mine", "own")
			box.waitMarks(t, "review")
			if away {
				stop()
			}
			if w := f.ask(http.MethodDelete, "/hub/nodes/"+box.id, "", f.alice); w.Code != http.StatusNoContent {
				t.Fatal(w.Code, w.Body)
			}
			if away {
				if got := box.marks(t); !slices.Equal(got, []string{"review"}) {
					t.Fatal(got)
				}
				f.attach(t, box)
			}
			box.waitMarks(t)
			box.holds(t, map[string]string{"review": "one true", "mine": "own false"})
			other.waitMarks(t, "review")

			// Attached again, it holds what the hub has, and is only marked.
			node := f.create(t, f.alice, "again")
			again := &machine{id: node.ID, credential: f.join(t, node.Token).Token, skills: box.skills, rpc: box.rpc, conn: box.conn}
			sent := 0
			box.skills.set(func(s *nodeSkills) { sent = s.sent })
			f.attach(t, again)
			f.waitSkill(t, f.alice, "review", again, "synced")
			box.waitMarks(t, "review")
			box.skills.set(func(s *nodeSkills) {
				if s.sent != sent {
					t.Error("was sent what it has")
				}
			})
		})
	}
}

// A node that is away, or whose hub is, is still its hub's.
func TestAHubThatIsAwayKeepsItsMarks(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	stop := f.attach(t, box)
	f.put(t, f.alice, "review", "one", true)
	f.waitSkill(t, f.alice, "review", box, "synced")
	stop()
	for _, refuse := range []func(http.ResponseWriter){
		func(w http.ResponseWriter) { http.Error(w, "sign in first", http.StatusUnauthorized) },
		func(w http.ResponseWriter) { http.Error(w, attach.UnknownCredential, http.StatusBadGateway) },
	} {
		asked := make(chan struct{}, 8)
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			refuse(w)
			select {
			case asked <- struct{}{}:
			default:
			}
		}))
		at, _ := url.Parse(proxy.URL)
		stop := attachGateway(t, at, box.id, box.credential, box.conn, box.rpc)
		<-asked
		<-asked // The first answer was dealt with by then.
		stop()
		proxy.Close()
	}
	box.waitMarks(t, "review")
}

func TestManagingSkills(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	f.put(t, f.alice, "review", "one", false)
	good := skillBody(skillOf("x", "d"), nil)
	resolve := `{"node":"` + box.id + `","use":"hub"}`
	for _, tc := range []struct {
		name, method, path, body, session string
		code                              int
	}{
		{"list signed out", "GET", "", "", "", 401},
		{"put signed out", "PUT", "/x", good, "", 401},
		{"another user's: enable", "PATCH", "/review", `{"enabled":true}`, f.bob, 404},
		{"another user's: remove", "DELETE", "/review", "", f.bob, 404},
		{"another user's: resolve", "POST", "/review/resolve", resolve, f.bob, 404},
		{"administrator: enable", "PATCH", "/review", `{"enabled":true}`, f.root, 404},
		{"administrator: remove", "DELETE", "/review", "", f.root, 404},
		{"administrator: resolve", "POST", "/review/resolve", resolve, f.root, 404},
		{"nothing to resolve", "POST", "/review/resolve", resolve, f.alice, 409},
		{"a node nobody has", "POST", "/review/resolve", `{"node":"` + uuid.NewString() + `","use":"hub"}`, f.alice, 404},
		{"neither version", "POST", "/review/resolve", `{"node":"` + box.id + `"}`, f.alice, 400},
		{"wrong method", "POST", "", "", f.alice, 405},
		{"wrong method on one", "GET", "/review", "", f.alice, 405},
		{"nothing there", "POST", "/review/other", "", f.alice, 404},
		{"too deep", "POST", "/review/resolve/x", resolve, f.alice, 404},
		{"no such skill", "DELETE", "/x", "", f.alice, 404},
		{"no decision", "PATCH", "/review", `{}`, f.alice, 400},
		{"bad name", "PUT", "/My_Skill", good, f.alice, 400},
		{"another name inside", "PUT", "/y", good, f.alice, 400},
		{"no files", "PUT", "/x", `{}`, f.alice, 400},
		{"unknown field", "PUT", "/x", `{"files":[],"owner":"y"}`, f.alice, 400},
		{"outside", "PUT", "/x", skillBody(append(skillOf("x", "d"), skillconfig.File{Path: "../x"}), nil), f.alice, 400},
		{"more than a request takes", "PUT", "/x", skillBody(append(skillOf("x", "d"), skillconfig.File{Path: "big", Data: make([]byte, skillconfig.MaxBytes)}), nil), f.alice, 413},
		{"over the request limit", "PUT", "/x", `{"archive":"` + strings.Repeat("A", maxArchiveRequest) + `"}`, f.alice, 413},
		{"as much as a page sends in one", "PUT", "/x", skillBody(append(skillOf("x", "d"), skillconfig.File{Path: "big", Data: make([]byte, skillconfig.InlineBytes-1024)}), nil), f.alice, 204},
	} {
		if w := f.ask(tc.method, "/hub/skills"+tc.path, tc.body, tc.session); w.Code != tc.code {
			t.Errorf("%s: %d %s, want %d", tc.name, w.Code, w.Body, tc.code)
		}
	}
	r := httptest.NewRequest(http.MethodDelete, identityOrigin+"/hub/skills/review", nil)
	r.AddCookie(&http.Cookie{Name: cookieName, Value: f.alice})
	w := httptest.NewRecorder()
	if f.handler.ServeHTTP(w, r); w.Code != http.StatusForbidden {
		t.Fatal("removed without an origin:", w.Code)
	}
	for i := range hubstore.MaxSkills - 2 {
		f.put(t, f.alice, fmt.Sprintf("s%d", i), "d", false)
	}
	if w := f.ask("PUT", "/hub/skills/more", skillBody(skillOf("more", "d"), nil), f.alice); w.Code != http.StatusConflict {
		t.Fatal(w.Code, w.Body)
	}
}

func TestAGatewayWithoutIdentitiesKeepsNoSkills(t *testing.T) {
	h, _, token := hubFixture(t)
	session := hubSession(t, h, token)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		r := httptest.NewRequest(method, "http://127.0.0.1:7350/hub/skills", nil)
		r.Header.Set("Origin", "http://127.0.0.1:7350")
		r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code < 400 && strings.Contains(w.Header().Get("Content-Type"), "json") {
			t.Fatal(method, w.Code, w.Body)
		}
	}
}

func archiveBody(t *testing.T, files []skillconfig.File, path string, enabled *bool) (string, []byte) {
	t.Helper()
	data, err := skillconfig.Pack(files)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(struct {
		Archive []byte `json:"archive"`
		Path    string `json:"path,omitempty"`
		Enabled *bool  `json:"enabled,omitempty"`
	}{data, path, enabled})
	return string(raw), data
}

// Uploaded once at the hub, a skill with a script is on every node as it was,
// and comes back as what was uploaded.
func TestAnArchiveIsBroughtToTheNodes(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	files := append(skillOf("review", "one"), skillconfig.File{Path: "tools/extra.sh", Data: []byte("#!/bin/sh\n"), Executable: true})
	on := true
	body, data := archiveBody(t, files, "", &on)

	look, _ := archiveBody(t, files, "", nil)
	w := f.ask("POST", "/hub/skill-archives", look, f.alice)
	if w.Code != 200 || !strings.Contains(w.Body.String(), skillconfig.ArchiveDigest(data)) || !strings.Contains(w.Body.String(), "tools/extra.sh") {
		t.Fatal(w.Code, w.Body)
	}
	if len(f.skills(t, f.alice).Skills) != 0 {
		t.Fatal("looking at an archive kept it")
	}
	if w := f.ask("PUT", "/hub/skills/review", body, f.alice); w.Code != http.StatusNoContent {
		t.Fatal(w.Code, w.Body)
	}
	f.attach(t, box)
	f.waitSkill(t, f.alice, "review", box, "synced")
	got, digest, err := skillconfig.Get(box.skills.root, "review")
	if err != nil || digest != skillconfig.Digest(files) {
		t.Fatal(got, err)
	}
	if i := slices.IndexFunc(got, func(f skillconfig.File) bool { return f.Path == "tools/extra.sh" }); i < 0 || !got[i].Executable {
		t.Fatal("the script is not one at the node", got)
	}
	w = f.get("/hub/skills/review/archive", f.alice)
	if w.Code != 200 || skillconfig.ArchiveDigest(w.Body.Bytes()) != skillconfig.ArchiveDigest(data) || w.Header().Get("Content-Type") != "application/zip" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(w.Code, w.Header())
	}
}

// What arrives at a node otherwise than the hub sent it is not stored there.
func TestANodeChecksWhatItIsBrought(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	box.skills.garble = func(r *api.SkillPutInput) {
		r.Files = append(r.Files, &api.SkillFile{Path: "scripts/extra.sh", Data: []byte("#!/bin/sh\n"), Executable: true})
	}
	f.put(t, f.alice, "review", "one", true)
	f.attach(t, box)
	if got := f.waitSkill(t, f.alice, "review", box, "failed"); !strings.Contains(got.Error, "did not arrive as it was sent") {
		t.Fatal(got)
	}
	box.holds(t, map[string]string{})
}

func TestWhoMayUseArchivesAtTheHub(t *testing.T) {
	f := newSkillsHub(t)
	f.put(t, f.alice, "review", "one", false)
	good, _ := archiveBody(t, skillOf("x", "d"), "", nil)
	outside := `{"archive":"` + base64.StdEncoding.EncodeToString([]byte("not an archive")) + `"}`
	token := f.makeToken(t, f.alice, `{"name":"a"}`).Token
	for _, tc := range []struct {
		name, method, path, body, session string
		code                              int
	}{
		{"look signed out", "POST", "/hub/skill-archives", good, "", 401},
		{"look by GET", "GET", "/hub/skill-archives", "", f.alice, 405},
		{"below it", "POST", "/hub/skill-archives/x", good, f.alice, 404},
		{"no archive", "POST", "/hub/skill-archives", outside, f.alice, 400},
		{"the largest that is read", "POST", "/hub/skill-archives", `{"archive":"` + base64.StdEncoding.EncodeToString(make([]byte, skillconfig.MaxInline)) + `"}`, f.alice, 400},
		{"a URL", "POST", "/hub/skill-archives", `{"url":"https://example.com/x.zip"}`, f.alice, 400},
		{"keep no archive", "PUT", "/hub/skills/x", outside, f.alice, 400},
		{"keep under another name", "PUT", "/hub/skills/y", good, f.alice, 400},
		{"keep signed out", "PUT", "/hub/skills/x", good, "", 401},
		{"too large", "POST", "/hub/skill-archives", `{"archive":"` + strings.Repeat("A", maxArchiveRequest) + `"}`, f.alice, 413},
		{"download signed out", "GET", "/hub/skills/review/archive", "", "", 401},
		{"download another's", "GET", "/hub/skills/review/archive", "", f.bob, 404},
		{"download as administrator", "GET", "/hub/skills/review/archive", "", f.root, 404},
		{"download none", "GET", "/hub/skills/x/archive", "", f.alice, 404},
	} {
		if w := f.ask(tc.method, tc.path, tc.body, tc.session); w.Code != tc.code {
			t.Errorf("%s: %d %.200s, want %d", tc.name, w.Code, w.Body, tc.code)
		}
	}
	for _, path := range []string{"/hub/skill-archives", "/hub/skills/review/archive"} {
		if w := f.program(t.Context(), "POST", path, token); w.Code != 403 {
			t.Errorf("%s with a token: %d %s", path, w.Code, w.Body)
		}
	}
}
