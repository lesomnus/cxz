package lifecycle

import (
	"context"
	"errors"
	"io"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// The installation itself: its engine, its retention budgets, its agent
// profiles, the configuration it shares with every project, and what it can say
// about its own calls. None of it names a project, which is why none of it is
// on ProjectService any more -- see docs/plans/service-boundaries.md.
//
// It is not an entity, so there is no generated server under this one. A method
// left unimplemented refuses rather than reading a table that does not exist,
// which is what the embedded Unimplemented gives.
type InstallationServer struct {
	Layer
	resource.UnimplementedInstallationServiceServer
}

func (s Layer) Installation() resource.InstallationServiceServer {
	return InstallationServer{Layer: s}
}

func (s InstallationServer) ForeignContainers(ctx context.Context, _ *resource.ForeignContainersRequest) (*resource.ForeignContainersReply, error) {
	ps, err := s.shared.runtime.Projects(ctx, &api.Empty{})
	if err != nil {
		return nil, err
	}
	var items []*resource.ForeignContainer
	for _, p := range ps.Projects {
		if p.State == "foreign" {
			items = append(items, resource.ForeignContainer_builder{ContainerId: &p.ContainerId, Workspace: &p.Workspace, Name: &p.Name}.Build())
		}
	}
	return resource.ForeignContainersReply_builder{Items: items}.Build(), nil
}

func (s InstallationServer) SaveSharedFiles(ctx context.Context, r *resource.SaveSharedFilesRequest) (*resource.InstallationReceipt, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	out, err := s.shared.runtime.FileMappings(ctx, &api.FileMappingsInput{Bundle: r.GetBundle()})
	if err != nil {
		return nil, err
	}
	return resource.InstallationReceipt_builder{Status: &out.Status}.Build(), nil
}

// SaveSkills and SaveMcpServers are a manager telling a project: this layer
// on the project's runtime hands them to it as they came.
func (s InstallationServer) SaveSkills(ctx context.Context, r *resource.SaveSkillsRequest) (*resource.InstallationReceipt, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	out, err := s.shared.runtime.SyncSkills(ctx, &api.SyncSkillsInput{Bundle: r.GetBundle(), Plan: r.GetPlan()})
	if err != nil {
		return nil, err
	}
	return resource.InstallationReceipt_builder{Status: &out.Status}.Build(), nil
}

// receiver is this project's runtime taking skills by their digests. A Manager
// has none: it is the side that sends.
func (s InstallationServer) receiver() (skillconfig.Receiver, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	r, ok := s.shared.runtime.(skillconfig.Receiver)
	if !ok {
		return nil, status.Error(codes.Unimplemented, "skills are delivered to a project")
	}
	return r, nil
}

func (s InstallationServer) OfferSkills(ctx context.Context, r *resource.OfferSkillsRequest) (*resource.OfferSkillsReply, error) {
	to, err := s.receiver()
	if err != nil {
		return nil, err
	}
	offer := skillconfig.Offer{Plan: r.GetPlan()}
	for _, v := range r.GetSkills() {
		offer.Skills = append(offer.Skills, skillconfig.Offered{Name: v.GetName(), Digest: v.GetDigest()})
	}
	missing, err := to.OfferSkills(ctx, offer)
	if err != nil {
		return nil, refusedSkill(err)
	}
	return resource.OfferSkillsReply_builder{Missing: missing}.Build(), nil
}

func (s InstallationServer) SendSkill(stream grpc.ClientStreamingServer[resource.SkillPart, resource.InstallationReceipt]) error {
	to, err := s.receiver()
	if err != nil {
		return err
	}
	first, err := stream.Recv()
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = status.Error(codes.InvalidArgument, "a skill has files")
		}
		return err
	}
	digest, next := first.GetDigest(), first
	if err := to.ReceiveSkill(stream.Context(), digest, func() (skillconfig.Part, error) {
		m := next
		if next = nil; m == nil {
			if m, err = stream.Recv(); err != nil {
				return skillconfig.Part{}, err
			}
		}
		return skillconfig.Part{Path: m.GetPath(), Executable: m.GetExecutable(), Size: m.GetSize(), Data: m.GetData()}, nil
	}); err != nil {
		return refusedSkill(err)
	}
	return stream.SendAndClose(resource.InstallationReceipt_builder{Status: proto.String("Skill received")}.Build())
}

func (s InstallationServer) SaveMcpServers(ctx context.Context, r *resource.SaveMcpServersRequest) (*resource.InstallationReceipt, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	in := &api.SyncMcpServersInput{}
	if err := proto.Unmarshal(r.GetServers(), in); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "MCP servers: %v", err)
	}
	out, err := s.shared.runtime.SyncMcpServers(ctx, in)
	if err != nil {
		return nil, err
	}
	return resource.InstallationReceipt_builder{Status: &out.Status}.Build(), nil
}

func (s InstallationServer) SaveDevcontainer(ctx context.Context, r *resource.SaveDevcontainerRequest) (*resource.InstallationReceipt, error) {
	if err := s.effect(); err != nil {
		return nil, err
	}
	out, err := s.shared.runtime.Devcontainer(ctx, &api.DevcontainerInput{Spec: r.GetSpec()})
	if err != nil {
		return nil, err
	}
	return resource.InstallationReceipt_builder{Status: &out.Status}.Build(), nil
}

// RenderDevcontainer passes the handle through rather than resolving it. It
// may name a directory inside a workspace, and only the manager knows which
// registered workspace owns that directory -- a ref resolved here would have
// to be the workspace already, which is the thing the caller is asking about.
func (s InstallationServer) RenderDevcontainer(ctx context.Context, r *resource.RenderDevcontainerRequest) (*resource.RenderDevcontainerReply, error) {
	out, err := s.shared.runtime.RenderDevcontainer(ctx, &api.RenderDevcontainerInput{Handle: r.GetHandle(), Brief: r.GetBrief()})
	if err != nil {
		return nil, err
	}
	reply := resource.RenderDevcontainerReply_builder{
		Project: &out.Project, Name: &out.Name, Workspace: &out.Workspace, Note: &out.Note,
		DefaultTemplate: out.DefaultTemplate, Outdated: out.Outdated,
	}
	for _, f := range out.Files {
		reply.Files = append(reply.Files, resource.RenderedFile_builder{
			Name: &f.Name, Source: &f.Source, Role: &f.Role, Data: f.Data,
		}.Build())
	}
	return reply.Build(), nil
}
