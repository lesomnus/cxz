package lifecycle

import (
	"bytes"
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// A move is an export, an import that is held, and then a mark on each end.
// Whoever moves the session makes the calls; the installations do not know each
// other. The order is what keeps one session from becoming two:
//
//  1. the destination takes the archive whole and holds what it made of it;
//  2. the source, still what was archived, is marked and can no longer start;
//  3. the destination lets go.
//
// Up to 2 the source is the session, and from 3 on the destination is. Every
// step can be asked for again.
const (
	moveArriving = "arriving"
	moveArrived  = "arrived"
	moveMoved    = "moved"
)

// arrivingClient begins the client id of what is imported to be held. The
// project's runtime makes the session and the Manager holds it, so between the
// two the Manager may lose its caller, its runtime's answer or itself. It finds
// the session later by itself, and this is how it knows not to let it start.
const arrivingClient = "cxz.move:"

// startable refuses to run a copy that is not the session.
func startable(v *resource.Session) error {
	move := v.GetMove()
	where := move.GetLabel()
	switch move.GetState() {
	case moveMoved:
		if where == "" {
			where = "another installation"
		}
		return status.Error(codes.FailedPrecondition, "this session was moved to "+where+"; continue it there. What is here is a record, which can be read, exported, forked or erased")
	case moveArriving:
		if where == "" {
			where = "where it comes from"
		}
		return status.Error(codes.FailedPrecondition, "this session has not finished moving from "+where+"; run the same cxz session move again. If that place is gone for good, let it be started with cxz session move --finish")
	}
	return nil
}

func (s SessionServer) Move(ctx context.Context, r *resource.SessionMoveRequest) (*resource.Session, error) {
	s.shared.transition.RLock()
	defer s.shared.transition.RUnlock()
	// One that was found by itself has no digest, and can be released as that.
	if !r.HasRef() || !r.HasStep() || (len(r.GetDigest()) == 0 && !r.HasArrived()) {
		return nil, status.Error(codes.InvalidArgument, "session, digest and step required")
	}
	v, err := s.resolve(ctx, r.GetRef())
	if err != nil {
		return nil, err
	}
	release, err := s.startGuard(ctx, v)
	if err != nil {
		return nil, err
	}
	defer release()
	if v, err = s.movable(ctx, v.GetId()); err != nil {
		return nil, err
	}
	move := v.GetMove()
	switch r.WhichStep() {
	case resource.SessionMoveRequest_Moved_case:
		to := r.GetMoved()
		if to.GetSession() == "" || !plainLabel(to.GetSession()) || !plainLabel(to.GetLabel()) {
			return nil, status.Error(codes.InvalidArgument, "name the session it was moved to")
		}
		if move.GetState() == moveMoved && move.GetSession() == to.GetSession() && bytes.Equal(move.GetDigest(), r.GetDigest()) {
			return v, nil
		}
		if err = startable(v); err != nil {
			return nil, err
		}
		if err = s.unchanged(ctx, v, r.GetDigest()); err != nil {
			return nil, err
		}
		move = resource.SessionMove_builder{State: moveMoved, Session: to.GetSession(), Label: to.GetLabel(), Digest: r.GetDigest(), Date: timestamppb.Now()}.Build()
	case resource.SessionMoveRequest_Arrived_case:
		if move.GetState() != moveArriving && move.GetState() != moveArrived {
			return nil, status.Error(codes.FailedPrecondition, "this session is not one that is arriving")
		}
		if !bytes.Equal(move.GetDigest(), r.GetDigest()) {
			return nil, status.Error(codes.FailedPrecondition, "this session was made from something else than what was moved")
		}
		if move.GetState() == moveArrived {
			return v, nil
		}
		move.SetState(moveArrived)
		move.SetDate(timestamppb.Now())
	default:
		return nil, status.Error(codes.InvalidArgument, "unknown step")
	}
	// Decided, and so not to be given up on because the caller left.
	ctx = context.WithoutCancel(ctx)
	s.shared.mu.Lock()
	defer s.shared.mu.Unlock()
	if _, err = s.Next().Session().Patch(ctx, resource.SessionPatchRequest_builder{Ref: resource.SessionRef_builder{Id: v.GetId()}.Build(), Move: move, DateUpdatedForce: ptr(true)}.Build()); err != nil {
		return nil, err
	}
	return s.movable(ctx, v.GetId())
}

func (s SessionServer) movable(ctx context.Context, id []byte) (*resource.Session, error) {
	return s.Next().Session().Get(ctx, resource.SessionGetRequest_builder{Ref: resource.SessionRef_builder{Id: id}.Build(), Select: resource.SessionSelect_builder{All: ptr(true), Project: resource.ProjectSelect_builder{All: ptr(true)}.Build(), Account: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build()}.Build())
}

// unchanged asks whether a stopped session is still the archive with this
// digest, by archiving it again. That reads the conversation once more, and it
// is the only answer that covers everything an archive carries.
func (s SessionServer) unchanged(ctx context.Context, v *resource.Session, digest []byte) error {
	switch v.GetStatus().GetState() {
	case "stopped", "interrupted", "failed":
	default:
		return status.Error(codes.FailedPrecondition, "stop the session before moving it")
	}
	exporter, ok := s.shared.runtime.(sessionarchive.Exporter)
	if !ok {
		return status.Error(codes.Unimplemented, "moving a session requires an updated Manager")
	}
	var now []byte
	if err := exporter.ExportSession(ctx, v.GetRuntimeId(), archiveAccount(v.GetAccount()), func(frame *resource.Archive) error {
		if frame.WhichPart() == resource.Archive_Trailer_case {
			now = frame.GetTrailer().GetDigest()
		}
		return nil
	}); err != nil {
		return err
	}
	if !bytes.Equal(now, digest) {
		return status.Error(codes.Aborted, "the session changed after it was copied; move it again")
	}
	return nil
}

// arrivalFrom is the mark for a session being moved here, but for what the
// archive itself says, which noted adds.
func arrivalFrom(r *resource.ArchiveArrival) (*resource.SessionMove, error) {
	if !plainLabel(r.GetFrom()) {
		return nil, status.Error(codes.InvalidArgument, "invalid name of where the session comes from")
	}
	return resource.SessionMove_builder{State: moveArriving, Label: r.GetFrom(), Date: timestamppb.Now()}.Build(), nil
}

// noted passes an archive on and keeps in arrival which session it is of and
// its digest. An archive refused on the way leaves no session to be marked.
func noted(next sessionarchive.Recv, arrival *resource.SessionMove) sessionarchive.Recv {
	return func() (*resource.Archive, error) {
		frame, err := next()
		if err != nil {
			return nil, err
		}
		switch frame.WhichPart() {
		case resource.Archive_Header_case:
			source, err := sessionarchive.Manifest(frame.GetHeader())
			if err != nil {
				return nil, status.Error(codes.InvalidArgument, err.Error())
			}
			if !plainLabel(source.ID) || !plainLabel(source.Installation) {
				return nil, status.Error(codes.InvalidArgument, "archive names no session")
			}
			arrival.SetSession(source.ID)
			arrival.SetInstallation(source.Installation)
		case resource.Archive_Trailer_case:
			arrival.SetDigest(frame.GetTrailer().GetDigest())
		}
		return frame, nil
	}
}

// plainLabel is text of somebody else's that is kept and shown.
func plainLabel(v string) bool {
	return len(v) <= 256 && utf8.ValidString(v) && !strings.ContainsFunc(v, unicode.IsControl)
}
