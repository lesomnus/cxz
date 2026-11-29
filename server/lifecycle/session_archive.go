package lifecycle

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/sessionalias"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The account travels with the conversation because the arriving side cannot
// derive it: which provider account an alias means is a fact about the account,
// not about the session. Carrying it is what lets an import make the account
// exist already pinned instead of leaving its first login to pin whatever it
// reaches.
func (s SessionServer) Export(r *resource.SessionRef, stream grpc.ServerStreamingServer[resource.Archive]) error {
	if err := s.effect(); err != nil {
		return err
	}
	exporter, ok := s.shared.runtime.(sessionarchive.Exporter)
	if !ok {
		return status.Error(codes.Unimplemented, "session export requires an updated Manager")
	}
	v, err := s.Get(stream.Context(), resource.SessionGetRequest_builder{Ref: r, Select: resource.SessionSelect_builder{All: ptr(true), Account: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build()}.Build())
	if err != nil {
		return err
	}
	var account *resource.ArchiveAccount
	if a := v.GetAccount(); a != nil {
		alias, name, desc := a.GetAlias(), a.GetName(), a.GetDesc()
		agent, backend, pin := a.GetAgent(), a.GetAuthBackend(), a.GetLoginIdentity()
		account = resource.ArchiveAccount_builder{
			Alias: &alias, Name: &name, Desc: &desc,
			Agent: &agent, AuthBackend: &backend, LoginIdentity: &pin,
		}.Build()
	}
	return exporter.ExportSession(stream.Context(), v.GetRuntimeId(), account, stream.Send)
}

// A Manager relays an archive to the project it is being placed in; the runtime
// there resolves the placement out of its own replica and restores it. Both
// roles run this handler, as session login's do, so the first frame is read
// before either knows which of the two it is being, and is put back in front of
// the rest for whichever side goes on to read them.
func (s SessionServer) Import(stream grpc.ClientStreamingServer[resource.Archive, resource.Session]) error {
	if err := s.effect(); err != nil {
		return err
	}
	first, err := stream.Recv()
	if err != nil {
		return status.Error(codes.InvalidArgument, "an archive begins with where it is to be placed")
	}
	if first.WhichPart() != resource.Archive_Target_case {
		return status.Error(codes.InvalidArgument, "an archive begins with where it is to be placed")
	}
	target := first.GetTarget()
	if alias := target.GetAlias(); alias != "" && !sessionalias.Valid(alias) {
		return status.Error(codes.InvalidArgument, sessionalias.Rule)
	}
	project, err := s.Next().Project().Get(stream.Context(), resource.ProjectGetRequest_builder{Ref: target.GetProject(), Select: resource.ProjectSelect_builder{All: ptr(true)}.Build()}.Build())
	if err != nil {
		return err
	}
	frames := rest(first, stream.Recv)
	if s.shared.manager {
		relay, ok := s.shared.runtime.(interface {
			ImportArchive(context.Context, string, sessionarchive.Recv) (*api.Session, error)
		})
		if !ok {
			return status.Error(codes.Unimplemented, "session import requires an updated Manager")
		}
		child, err := relay.ImportArchive(stream.Context(), projectid.String(project.GetId()), frames)
		if err != nil {
			return err
		}
		s.shared.mu.Lock()
		defer s.shared.mu.Unlock()
		saved, err := s.saveSession(stream.Context(), child, target.GetClientId(), target.GetAlias())
		if err != nil {
			return err
		}
		return stream.SendAndClose(saved)
	}
	importer, ok := s.shared.runtime.(sessionarchive.Importer)
	if !ok {
		return status.Error(codes.Unimplemented, "session import requires an updated project runtime")
	}
	// The account the conversation was running on travels in front of the
	// events, and is made to exist here before anything else reads them --
	// saveSession would otherwise create it later, pinned to nothing, and leave
	// its first login to claim whichever provider account it reached.
	held, arriving, err := accountFrame(frames)
	if err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	if arriving != nil {
		if err = s.ensureAccount(stream.Context(), arriving.GetAlias(), arriving.GetAgent(), arriving.GetAuthBackend(), arriving.GetLoginIdentity()); err != nil {
			return err
		}
	}
	frames = replay(held, frames)
	account, err := s.Next().Account().Get(stream.Context(), resource.AccountGetRequest_builder{Ref: target.GetAccount(), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
	if err != nil {
		return err
	}
	key, err := s.accountProfile(stream.Context(), account)
	if err != nil {
		return err
	}
	binding, err := s.ensureBinding(stream.Context(), projectid.String(project.GetId()), key, account.GetAgent(), account.GetAuthBackend())
	if err != nil {
		return err
	}
	child, err := importer.ImportSession(stream.Context(), sessionarchive.Target{
		ProjectID: projectid.String(project.GetId()), Workspace: project.GetWorkspace(),
		Account: key, AuthBackend: account.GetAuthBackend(), AuthBinding: binding.GetBindingId(),
		ClientID: target.GetClientId(), Name: target.GetName(), Alias: target.GetAlias(),
	}, frames)
	if err != nil {
		return err
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	saved, err := s.saveSession(stream.Context(), child, target.GetClientId(), target.GetAlias())
	if err != nil {
		return err
	}
	return stream.SendAndClose(saved)
}

// rest puts a frame already taken off the stream back in front of the ones
// still to come, so a reader downstream sees the archive whole.
func rest(first *resource.Archive, next func() (*resource.Archive, error)) sessionarchive.Recv {
	sent := false
	return func() (*resource.Archive, error) {
		if !sent {
			sent = true
			return first, nil
		}
		return next()
	}
}

// accountFrame reads as far as the account an archive carries, keeping what it
// passed so that nothing is lost: the frames are needed again, whole, by
// whoever restores them.
func accountFrame(next sessionarchive.Recv) ([]*resource.Archive, *resource.ArchiveAccount, error) {
	var held []*resource.Archive
	for range 4 {
		frame, err := next()
		if err != nil {
			return held, nil, nil
		}
		held = append(held, frame)
		switch frame.WhichPart() {
		case resource.Archive_Account_case:
			return held, frame.GetAccount(), nil
		case resource.Archive_Events_case, resource.Archive_File_case, resource.Archive_Trailer_case:
			// An archive without an account; older ones have none.
			return held, nil, nil
		}
	}
	return held, nil, nil
}

// replay puts frames already taken back in front of the ones still to come.
func replay(held []*resource.Archive, next sessionarchive.Recv) sessionarchive.Recv {
	i := 0
	return func() (*resource.Archive, error) {
		if i < len(held) {
			i++
			return held[i-1], nil
		}
		return next()
	}
}
