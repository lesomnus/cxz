package server

import (
	"context"
	"io"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/supervisor"
	"github.com/lesomnus/cxz/internal/workspace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The library and who sees what are the installation's, so they are answered
// by the manager. A project runtime answers SyncSkills, being the side that is
// told, already resolved, and InspectRepository, having the workspace.

func (s *Server) requireManagerSkills() error {
	if s.manager == nil {
		return status.Error(codes.FailedPrecondition, "the skills library belongs to an installed host manager")
	}
	return nil
}

func (s *Server) ListSkills(ctx context.Context, r *api.Empty) (*api.SkillRecords, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.ListSkills(ctx, r)
}

func (s *Server) PutSkill(ctx context.Context, r *api.SkillPutInput) (*api.SkillPutReply, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.PutSkill(ctx, r)
}

func (s *Server) InspectSkill(ctx context.Context, r *api.SkillArchive) (*api.SkillInspection, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.InspectSkill(ctx, r)
}

func (s *Server) UploadSkill(ctx context.Context, size int64, r io.Reader) (*api.SkillArchive, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.UploadSkill(ctx, size, r)
}

func (s *Server) SetSkillEnabled(ctx context.Context, r *api.SkillEnabledInput) (*api.SkillRecord, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.SetSkillEnabled(ctx, r)
}

func (s *Server) EraseSkill(ctx context.Context, r *api.SkillNameInput) (*api.SkillRecord, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.EraseSkill(ctx, r)
}

func (s *Server) GetSkill(ctx context.Context, r *api.SkillGetInput) (*api.SkillFiles, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.GetSkill(ctx, r)
}

func (s *Server) SetSkillActivation(ctx context.Context, r *api.SkillActivationInput) (*api.SkillActivationRecord, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.SetSkillActivation(ctx, r)
}

func (s *Server) PatchSkillActivation(ctx context.Context, r *api.SkillActivationPatchInput) (*api.SkillActivationRecord, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.PatchSkillActivation(ctx, r)
}

func (s *Server) EraseSkillActivation(ctx context.Context, r *api.SkillActivationEraseInput) (*api.SkillActivationRecord, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.EraseSkillActivation(ctx, r)
}

func (s *Server) ResolveSkills(ctx context.Context, r *api.SkillsInput) (*api.SkillsReply, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.ResolveSkills(ctx, r)
}

// SyncSkills stores what the manager decided this project may see, for the
// next agent launch to lay out: the skills, and which session gets which.
// A manager has nothing to store: it is the caller, and answering here would
// mean an installation delivering to itself.
func (s *Server) SyncSkills(ctx context.Context, r *api.SyncSkillsInput) (*api.Receipt, error) {
	if s.manager != nil {
		return s.manager.SyncSkills(ctx, r)
	}
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	b, err := filemap.Decode(r.Bundle)
	if err != nil {
		return nil, err
	}
	if err = skillconfig.SaveRuntime(s.root, b); err != nil {
		return nil, err
	}
	// A manager that sends no plan clears the old one: every session then
	// gets everything delivered, as before plans existed.
	err = skillconfig.SavePlan(s.root, r.Plan)
	return &api.Receipt{Status: "Skills saved for new agent launches"}, err
}

// OfferSkills and ReceiveSkill are the same from a manager that sends only what
// is not here yet; see [skillconfig.Receiver].
func (s *Server) OfferSkills(_ context.Context, offer skillconfig.Offer) ([]string, error) {
	if s.manager != nil {
		return nil, errDeliversSkills
	}
	s.skillsMu.Lock()
	defer s.skillsMu.Unlock()
	return skillconfig.Accept(s.root, offer)
}

func (s *Server) ReceiveSkill(_ context.Context, digest string, next func() (skillconfig.Part, error)) error {
	if s.manager != nil {
		return errDeliversSkills
	}
	return skillconfig.Receive(s.root, digest, next)
}

var errDeliversSkills = status.Error(codes.FailedPrecondition, "skills are delivered to a project, and this is what delivers them")

// RenderDevcontainer reads files the manager host wrote, which a project
// runtime cannot see.
func (s *Server) RenderDevcontainer(ctx context.Context, r *api.RenderDevcontainerInput) (*api.RenderDevcontainerReply, error) {
	if s.manager == nil {
		return nil, status.Error(codes.FailedPrecondition, "the devcontainer a project runs under is read by an installed host manager")
	}
	return s.manager.RenderDevcontainer(ctx, r)
}

func (s *Server) GetRepositoryInstructions(ctx context.Context, r *api.Empty) (*api.RepositoryInstructions, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.GetRepositoryInstructions(ctx, r)
}

func (s *Server) SetRepositoryInstructions(ctx context.Context, r *api.RepositoryInstructionsInput) (*api.RepositoryInstructions, error) {
	if err := s.requireManagerSkills(); err != nil {
		return nil, err
	}
	return s.manager.SetRepositoryInstructions(ctx, r)
}

// InspectRepository reads the workspace where the sessions run, the way the
// next agent start will.
func (s *Server) InspectRepository(ctx context.Context, r *api.SkillsInput) (*api.RepositoryContents, error) {
	if s.manager != nil {
		return s.manager.InspectRepository(ctx, r)
	}
	var session core.Session
	if r.Session != "" {
		var err error
		if session, err = s.manifest(ctx, r.Session); err != nil {
			return nil, err
		}
	} else {
		runtime, err := workspace.LoadRuntime(s.root)
		if err != nil {
			return nil, err
		}
		session.Kind, session.Workspace = "claude", runtime.Workspace
	}
	state, content, err := supervisor.Repository(s.root, session)
	if err != nil {
		return nil, err
	}
	out := &api.RepositoryContents{State: state}
	for _, v := range content.Items {
		out.Items = append(out.Items, &api.RepositoryItem{Kind: v.Kind, Name: v.Name, Description: v.Description, Path: v.Path, ShadowedBy: v.ShadowedBy, Note: v.Note, Delivered: v.Delivered})
	}
	return out, nil
}
