package lifecycle

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"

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
	return exporter.ExportSession(stream.Context(), v.GetRuntimeId(), archiveAccount(v.GetAccount()), stream.Send)
}

func archiveAccount(a *resource.Account) *resource.ArchiveAccount {
	if a == nil {
		return nil
	}
	alias, name, desc := a.GetAlias(), a.GetName(), a.GetDesc()
	agent, backend, pin := a.GetAgent(), a.GetAuthBackend(), a.GetLoginIdentity()
	return resource.ArchiveAccount_builder{
		Alias: &alias, Name: &name, Desc: &desc,
		Agent: &agent, AuthBackend: &backend, LoginIdentity: &pin,
	}.Build()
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
	if target.HasArriving() && target.GetClientId() != "" && !strings.HasPrefix(target.GetClientId(), arrivingClient) {
		target.SetClientId(arrivingClient + target.GetClientId())
	}
	project, err := s.Next().Project().Get(stream.Context(), resource.ProjectGetRequest_builder{Ref: target.GetProject(), Select: resource.ProjectSelect_builder{All: ptr(true)}.Build()}.Build())
	if err != nil {
		return err
	}
	if err = s.aliasIsFree(stream.Context(), target.GetAlias(), target.GetClientId()); err != nil {
		return err
	}
	// Here, for every client: what the archive's trailer proves is proved again
	// by whoever is about to restore it.
	frames := sessionarchive.Verified(rest(first, stream.Recv))
	var arrival *resource.SessionMove
	if target.HasArriving() {
		if arrival, err = arrivalFrom(target.GetArriving()); err != nil {
			return err
		}
		frames = noted(frames, arrival)
	}
	if s.shared.manager {
		return s.relayImport(stream, project, target, arrival, frames)
	}
	importer, ok := s.shared.runtime.(sessionarchive.Importer)
	if !ok {
		return status.Error(codes.Unimplemented, "session import requires an updated project runtime")
	}
	held, arriving, err := accountFrame(frames)
	if err != nil {
		return err
	}
	if err = s.clientIsFree(stream.Context(), project, target.GetClientId(), headerOf(held)); err != nil {
		return err
	}
	frames = replay(held, frames)
	account, key, err := s.importAccount(stream.Context(), target.GetAccount(), arriving)
	if err != nil {
		return err
	}
	agent, backend := account.GetAgent(), account.GetAuthBackend()
	adopt := comesWith(target.GetAccount(), arriving)
	if adopt {
		if account == nil && key != arriving.GetAlias() {
			return status.Error(codes.FailedPrecondition, "the account "+arriving.GetAlias()+" has another name here; name the account to use here to continue under it")
		}
		if account != nil && !accounts.SameAccount(agent, backend, arriving.GetAgent(), arriving.GetAuthBackend()) {
			return status.Error(codes.FailedPrecondition, "account agent mismatch")
		}
		if account == nil {
			agent, backend = arriving.GetAgent(), arriving.GetAuthBackend()
		}
	}
	resolved, err := accounts.Resolve(agent, backend)
	if err != nil {
		return status.Error(codes.FailedPrecondition, err.Error())
	}
	binding, err := resolved.Binding(projectid.String(project.GetId()), key)
	if err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	child, err := importer.ImportSession(stream.Context(), sessionarchive.Target{
		ProjectID: projectid.String(project.GetId()), Workspace: project.GetWorkspace(),
		Account: key, AuthBackend: backend, AuthBinding: binding.ID,
		ClientID: target.GetClientId(), Name: target.GetName(), Alias: target.GetAlias(),
	}, frames)
	if err != nil {
		return err
	}
	ctx := context.WithoutCancel(stream.Context())
	if adopt {
		// Only now, so that an archive that is refused leaves no account and pins
		// none, and before the session is published: saveSession would create the
		// account pinned to nothing, and leave its first login to claim whichever
		// provider account it reached.
		s.shared.mu.Lock()
		err = s.ensureAccount(ctx, key, agent, backend, arriving.GetLoginIdentity())
		s.shared.mu.Unlock()
		if err != nil {
			return err
		}
	}
	saved, err := s.publishImported(ctx, child, target, arrival)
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
func (s SessionServer) relayImport(stream grpc.ClientStreamingServer[resource.Archive, resource.Session], project *resource.Project, target *resource.ArchiveTarget, arrival *resource.SessionMove, frames sessionarchive.Recv) error {
	ctx := stream.Context()
	relay, ok := s.shared.runtime.(interface {
		ImportArchive(ctx context.Context, project, agent string, recv sessionarchive.Recv) (*api.Session, error)
	})
	if !ok {
		return status.Error(codes.Unimplemented, "session import requires an updated Manager")
	}
	held, arriving, err := accountFrame(frames)
	if err != nil {
		return err
	}
	header := headerOf(held)
	agent, err := sessionarchive.Agent(header)
	if err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	if err = s.clientIsFree(ctx, project, target.GetClientId(), header); err != nil {
		return err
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
	child, err := relay.ImportArchive(ctx, id, agent, sessionarchive.Sealed(replay(placed, frames)))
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
	saved, err := s.publishImported(ctx, child, target, arrival)
	if err != nil {
		return err
	}
	return stream.SendAndClose(saved)
}

// publishImported makes the session's record. A sweep looks at the runtime by
// itself and may have made it a moment earlier, under a word of its choosing;
// the alias that was asked for still wins.
//
// What came with it was measured on an account of another installation. That
// account's pin may be this one's, but the archive does not say since when the
// session was on it, so none of it counts for the account here.
//
// arrival, when the session is moved here, is what keeps it from being started.
// A repeated import finds the mark already made, and one that was released since
// is not held again. A mark a sweep made says no more than that, and is completed.
func (s SessionServer) publishImported(ctx context.Context, child *api.Session, target *resource.ArchiveTarget, arrival *resource.SessionMove) (*resource.Session, error) {
	if arrival != nil && len(arrival.GetDigest()) == 0 {
		return nil, status.Error(codes.Internal, "the archive was answered before it was read")
	}
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	saved, err := s.saveCopy(ctx, child, target.GetClientId(), target.GetAlias(), madeAt(child))
	if err != nil {
		return nil, err
	}
	patch := resource.SessionPatchRequest_builder{Ref: sessionRef(child.Id), DateUpdatedForce: ptr(true)}
	if alias := target.GetAlias(); alias != "" && saved.GetAlias() != alias {
		patch.Alias = &alias
	}
	if arrival != nil && (!saved.HasMove() || saved.GetMove().GetState() == moveArriving && len(saved.GetMove().GetDigest()) == 0) {
		patch.Move = arrival
	}
	if patch.Alias == nil && patch.Move == nil {
		return saved, nil
	}
	return s.Next().Session().Patch(projectionContext(ctx), patch.Build())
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
	return account, account.GetProfileKey(), nil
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

// clientIsFree refuses a client id that belongs to a session this archive would
// not become, before the conversation is sent. The runtime holding the sessions
// decides it again; only here is it known that the id is another project's, or
// a session's that has not started and that no runtime has heard of.
func (s SessionServer) clientIsFree(ctx context.Context, project *resource.Project, client string, header *resource.ArchiveHeader) error {
	if client == "" {
		return status.Error(codes.InvalidArgument, "client_id required")
	}
	source, err := sessionarchive.Manifest(header)
	if err != nil {
		return status.Error(codes.InvalidArgument, err.Error())
	}
	v, err := s.Next().Session().Get(ctx, resource.SessionGetRequest_builder{Ref: resource.SessionRef_builder{ClientId: &client}.Build(), Select: resource.SessionSelect_builder{All: ptr(true)}.Build()}.Build())
	if status.Code(err) == codes.NotFound {
		return nil
	}
	if err != nil {
		return err
	}
	if v.GetRuntimeId() != sessionarchive.ChildID(source.ID, client) || !bytes.Equal(v.GetProject().GetId(), project.GetId()) {
		return status.Error(codes.AlreadyExists, "client_id reused")
	}
	return nil
}

// headerOf finds the header among frames already taken; nil when it is not
// there.
func headerOf(held []*resource.Archive) *resource.ArchiveHeader {
	for _, frame := range held {
		if frame.WhichPart() == resource.Archive_Header_case {
			return frame.GetHeader()
		}
	}
	return nil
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
		if errors.Is(err, io.EOF) {
			return held, nil, nil
		}
		if err != nil {
			return nil, nil, err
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
