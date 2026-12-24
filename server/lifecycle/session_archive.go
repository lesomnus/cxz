package lifecycle

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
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
	if !target.HasProject() || !target.HasAccount() {
		return status.Error(codes.InvalidArgument, "an archive is placed on a project and an account")
	}
	if err = s.ensureSnapshot(stream.Context()); err != nil {
		return err
	}
	if alias := target.GetAlias(); alias != "" && !sessionalias.Valid(alias) {
		return status.Error(codes.InvalidArgument, sessionalias.Rule)
	}
	project, err := s.Next().Project().Get(stream.Context(), resource.ProjectGetRequest_builder{Ref: target.GetProject(), Select: resource.ProjectSelect_builder{All: ptr(true)}.Build()}.Build())
	if err != nil {
		return err
	}
	if err = s.aliasIsFree(stream.Context(), target.GetAlias(), target.GetClientId()); err != nil {
		return err
	}
	frames := rest(first, stream.Recv)
	if s.shared.manager {
		return s.relayImport(stream, project, target, frames)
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
	if comesWith(target.GetAccount(), arriving) {
		if err = s.ensureAccount(stream.Context(), arriving.GetAlias(), arriving.GetAgent(), arriving.GetAuthBackend(), arriving.GetLoginIdentity()); err != nil {
			return err
		}
	}
	frames = replay(held, frames)
	account, err := s.Next().Account().Get(stream.Context(), resource.AccountGetRequest_builder{Ref: target.GetAccount(), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
	if err != nil {
		return err
	}
	if err := inUse(account); err != nil {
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
	saved, err := s.publishImported(context.WithoutCancel(stream.Context()), child, target)
	if err != nil {
		return err
	}
	return stream.SendAndClose(saved)
}

// relayImport is the Manager's half. The references a client gives mean
// something here and may not where the archive is going: a project runtime keeps
// its own replica, knows only the accounts its sessions have run on, and gives
// its sessions names of its own. So the placement is settled here, against the
// authoritative rows, and what is sent on says it in the terms the two share.
func (s SessionServer) relayImport(stream grpc.ClientStreamingServer[resource.Archive, resource.Session], project *resource.Project, target *resource.ArchiveTarget, frames sessionarchive.Recv) error {
	ctx := stream.Context()
	relay, ok := s.shared.runtime.(interface {
		ImportArchive(ctx context.Context, project, agent string, recv sessionarchive.Recv) (*api.Session, error)
	})
	if !ok {
		return status.Error(codes.Unimplemented, "session import requires an updated Manager")
	}
	held, arriving, err := accountFrame(frames)
	if err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	var header *resource.ArchiveHeader
	for _, frame := range held {
		if frame.WhichPart() == resource.Archive_Header_case {
			header = frame.GetHeader()
		}
	}
	agent, err := sessionarchive.Agent(header)
	if err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	account, key, err := s.importAccount(ctx, target.GetAccount(), arriving)
	if err != nil {
		return err
	}
	create := account == nil
	if create {
		account = resource.Account_builder{Alias: arriving.GetAlias(), Name: arriving.GetName(), Desc: arriving.GetDesc(), Agent: arriving.GetAgent(), AuthBackend: arriving.GetAuthBackend(), LoginIdentity: arriving.GetLoginIdentity()}.Build()
	}
	if account.GetAgent() != agent {
		return status.Errorf(codes.InvalidArgument, "account %s is for %s and this is a %s conversation", account.GetAlias(), account.GetAgent(), agent)
	}
	id := projectid.String(project.GetId())
	name, client, backend := target.GetName(), target.GetClientId(), account.GetAuthBackend()
	// No pin: a login is checked against the row kept here, and a replica
	// holding an older one would refuse the archive over it.
	placed := []*resource.Archive{resource.Archive_builder{Target: resource.ArchiveTarget_builder{
		Project: projectRef(id), Account: accountRef(key), ClientId: &client, Name: &name,
	}.Build()}.Build()}
	for _, frame := range held {
		switch frame.WhichPart() {
		case resource.Archive_Target_case, resource.Archive_Account_case:
			continue
		}
		placed = append(placed, frame)
		if frame.WhichPart() == resource.Archive_Header_case {
			placed = append(placed, resource.Archive_builder{Account: resource.ArchiveAccount_builder{
				Alias: &key, Agent: &agent, AuthBackend: &backend,
			}.Build()}.Build())
		}
	}
	child, err := relay.ImportArchive(ctx, id, agent, replay(placed, frames))
	if err != nil {
		return err
	}
	// The session exists from here on, so it is published even to a caller who
	// has stopped listening.
	ctx = context.WithoutCancel(ctx)
	if create {
		// Only now, so that an import that fails does not leave an account
		// nobody asked for by itself.
		if err = s.adoptAccount(ctx, key, account); err != nil {
			return err
		}
	}
	saved, err := s.publishImported(ctx, child, target)
	if err != nil {
		return err
	}
	return stream.SendAndClose(saved)
}

// publishImported makes the session's record. A sweep looks at the runtime by
// itself and may have made it a moment earlier, under a word of its choosing;
// the alias that was asked for still wins.
func (s SessionServer) publishImported(ctx context.Context, child *api.Session, target *resource.ArchiveTarget) (*resource.Session, error) {
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	saved, err := s.saveSession(ctx, child, target.GetClientId(), target.GetAlias())
	if err != nil || target.GetAlias() == "" || saved.GetAlias() == target.GetAlias() {
		return saved, err
	}
	return s.Next().Session().Patch(projectionContext(ctx), resource.SessionPatchRequest_builder{Ref: sessionRef(child.Id), Alias: ptr(target.GetAlias()), DateUpdatedForce: ptr(true)}.Build())
}

// comesWith says whether a placement means the account an archive carries. A
// client that means one of this installation's own names it by id, which an
// archive cannot; a shared alias is then a coincidence and is not a reason to
// compare the two.
func comesWith(ref *resource.AccountRef, arriving *resource.ArchiveAccount) bool {
	return arriving != nil && len(ref.GetId()) == 0 && ref.GetAlias() != "" && ref.GetAlias() == arriving.GetAlias()
}

// importAccount answers the account an archive is placed on and the profile key
// its login is kept under. No account means that it is the one the archive
// carries and that it does not exist here yet.
func (s SessionServer) importAccount(ctx context.Context, ref *resource.AccountRef, arriving *resource.ArchiveAccount) (*resource.Account, string, error) {
	account, err := s.Next().Account().Get(ctx, resource.AccountGetRequest_builder{Ref: ref, Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
	if status.Code(err) == codes.NotFound && comesWith(ref, arriving) {
		if err = accounts.Validate(arriving.GetAlias(), arriving.GetAgent()); err != nil {
			return nil, "", status.Error(codes.InvalidArgument, err.Error())
		}
		if _, err = accounts.Resolve(arriving.GetAgent(), arriving.GetAuthBackend()); err != nil {
			return nil, "", status.Error(codes.InvalidArgument, err.Error())
		}
		key, err := s.newAccountProfile(ctx, arriving.GetAlias())
		return nil, key, err
	}
	if err != nil {
		return nil, "", err
	}
	if err := inUse(account); err != nil {
		return nil, "", err
	}
	if comesWith(ref, arriving) {
		here, there := account.GetLoginIdentity(), arriving.GetLoginIdentity()
		if here != "" && there != "" && here != there {
			return nil, "", status.Error(codes.FailedPrecondition, "this connection's account "+account.GetAlias()+" is a different provider account from the one the session ran on; name the account to use here to continue under it")
		}
	}
	key, err := s.accountProfile(ctx, account)
	return account, key, err
}

// adoptAccount makes an archive's account exist here, pinned as it was where it
// came from. A sweep may have found the session first and made the account from
// its manifest, which says nothing of the pin; that one is pinned instead.
func (s SessionServer) adoptAccount(ctx context.Context, key string, a *resource.Account) error {
	pin := a.GetLoginIdentity()
	_, err := s.Account().Add(ctx, resource.AccountAddRequest_builder{Alias: a.GetAlias(), Name: a.GetName(), Desc: a.GetDesc(), Agent: a.GetAgent(), AuthBackend: a.GetAuthBackend(), LoginIdentity: &pin}.Build())
	if status.Code(err) != codes.AlreadyExists {
		return err
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	return s.ensureAccount(ctx, key, a.GetAgent(), a.GetAuthBackend(), pin)
}

// aliasIsFree refuses a name that is taken before a conversation is sent rather
// than after it has been restored. The same request made again finds its own
// session, which is not a conflict.
func (s SessionServer) aliasIsFree(ctx context.Context, alias, client string) error {
	if alias == "" {
		return nil
	}
	v, err := s.Next().Session().Get(ctx, resource.SessionGetRequest_builder{Ref: resource.SessionRef_builder{Alias: &alias}.Build(), Select: resource.SessionSelect_builder{All: ptr(true)}.Build()}.Build())
	if status.Code(err) == codes.NotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if client != "" && v.GetClientId() == client {
		return nil
	}
	return status.Error(codes.AlreadyExists, "session alias is already in use")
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
