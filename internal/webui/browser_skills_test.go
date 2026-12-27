package webui

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
)

func resourceUUID(id string) []byte {
	v, err := uuid.Parse(id)
	if err != nil {
		return nil
	}
	return v[:]
}

// watchAll tells of everything there is and then of what differs, asking again
// all the time, so that a change made around the service is told of too.
func watchAll[T proto.Message](ctx context.Context, read func() (map[string]T, error), send func(map[string]T, []string) error) error {
	before := map[string]T{}
	for first := true; ; first = false {
		now, err := read()
		if err != nil {
			return err
		}
		changed, gone := map[string]T{}, []string{}
		for id, v := range now {
			if old, ok := before[id]; !ok || !proto.Equal(old, v) {
				changed[id] = v
			}
		}
		for id := range before {
			if _, ok := now[id]; !ok {
				gone = append(gone, id)
			}
		}
		if first || len(changed)+len(gone) > 0 {
			if err := send(changed, gone); err != nil {
				return err
			}
		}
		before = now
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// fixtureSkills is a library that can be watched, which a hub does not do.
type fixtureSkills struct{ *nodeSkills }

func (s fixtureSkills) Watch(_ *resource.SkillWatchRequest, stream grpc.ServerStreamingServer[resource.SkillWatchResponse]) error {
	read := func() (map[string]*resource.Skill, error) {
		list, err := s.List(stream.Context(), nil)
		out := map[string]*resource.Skill{}
		for _, v := range list.GetItems() {
			out[string(v.GetId())] = v
		}
		return out, err
	}
	return watchAll(stream.Context(), read, func(changed map[string]*resource.Skill, gone []string) error {
		out := resource.SkillWatchResponse_builder{}
		for id, v := range changed {
			out.Items = append(out.Items, resource.SkillWatchItem_builder{Id: []byte(id), Value: v}.Build())
		}
		for _, id := range gone {
			out.Items = append(out.Items, resource.SkillWatchItem_builder{Id: []byte(id)}.Build())
		}
		return stream.Send(out.Build())
	})
}

// fixtureActivations are what projects decided about that library.
type fixtureActivations struct {
	resource.UnimplementedSkillActivationServiceServer
	nodeSkills *nodeSkills
}

func fixtureActivation(a skillconfig.Activation) *resource.SkillActivation {
	return resource.SkillActivation_builder{
		Id: resourceUUID(a.ID), Enabled: a.Enabled, DateUpdated: timestamppb.New(time.UnixMilli(a.Updated)),
		Skill:   resource.Skill_builder{Name: a.Skill}.Build(),
		Project: resource.Project_builder{Id: resourceUUID(projectid.Canonical(a.Project))}.Build(),
	}.Build()
}

func (s fixtureActivations) read() (map[string]*resource.SkillActivation, error) {
	s.nodeSkills.mu.Lock()
	defer s.nodeSkills.mu.Unlock()
	_, all, err := skillconfig.Records(s.nodeSkills.root)
	out := map[string]*resource.SkillActivation{}
	for _, a := range all {
		out[string(resourceUUID(a.ID))] = fixtureActivation(a)
	}
	return out, err
}

func (s fixtureActivations) Add(_ context.Context, r *resource.SkillActivationAddRequest) (*resource.SkillActivation, error) {
	s.nodeSkills.mu.Lock()
	defer s.nodeSkills.mu.Unlock()
	project, err := uuid.FromBytes(r.GetProject().GetId())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "a project is needed")
	}
	a, err := skillconfig.Activate(s.nodeSkills.root, r.GetSkill().GetName(), skillconfig.Scope{Project: project.String()}, r.GetEnabled())
	return fixtureActivation(a), err
}

func (s fixtureActivations) Patch(_ context.Context, r *resource.SkillActivationPatchRequest) (*resource.SkillActivation, error) {
	s.nodeSkills.mu.Lock()
	defer s.nodeSkills.mu.Unlock()
	id, _ := uuid.FromBytes(r.GetRef().GetId())
	a, err := skillconfig.SetActivation(s.nodeSkills.root, id.String(), r.GetEnabled())
	return fixtureActivation(a), err
}

func (s fixtureActivations) Erase(_ context.Context, r *resource.SkillActivationRef) (*resource.SkillActivationEraseResponse, error) {
	s.nodeSkills.mu.Lock()
	defer s.nodeSkills.mu.Unlock()
	id, _ := uuid.FromBytes(r.GetId())
	_, err := skillconfig.EraseActivation(s.nodeSkills.root, id.String(), "", skillconfig.Scope{})
	return resource.SkillActivationEraseResponse_builder{Erased: proto.Bool(err == nil)}.Build(), err
}

func (s fixtureActivations) Watch(_ *resource.SkillActivationWatchRequest, stream grpc.ServerStreamingServer[resource.SkillActivationWatchResponse]) error {
	return watchAll(stream.Context(), s.read, func(changed map[string]*resource.SkillActivation, gone []string) error {
		out := resource.SkillActivationWatchResponse_builder{}
		for id, v := range changed {
			out.Items = append(out.Items, resource.SkillActivationWatchItem_builder{Id: []byte(id), Value: v}.Build())
		}
		for _, id := range gone {
			out.Items = append(out.Items, resource.SkillActivationWatchItem_builder{Id: []byte(id)}.Build())
		}
		return stream.Send(out.Build())
	})
}

// serveFixtureSkill is https://example.com to the fixture's Manager. The skill
// there is another one with ?new.
func serveFixtureSkill(w http.ResponseWriter, r *http.Request) {
	text := "Takes notes"
	if r.URL.RawQuery == "new" {
		text = "Takes better notes"
	}
	b, err := skillconfig.Pack([]skillconfig.File{
		{Path: "SKILL.md", Data: []byte("---\nname: notes\ndescription: " + text + "\n---\n")},
		{Path: "scripts/note.sh", Data: []byte("#!/bin/sh\n"), Executable: true},
	})
	if err != nil || r.URL.Path != "/notes.zip" {
		http.NotFound(w, r)
		return
	}
	_, _ = w.Write(b)
}
