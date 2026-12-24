package sessionarchive

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// These are hand-written rather than part of the runtime protocol, for the same
// reason session login is: a stream of frames has no session to route on -- an
// import's target is in its first frame -- so it does not belong on an
// interface whose every method is addressed by session id.
type Exporter interface {
	ExportSession(ctx context.Context, session string, account *resource.ArchiveAccount, send Sink) error
}

// Recv answers the next frame, and io.EOF when the archive is over.
type Recv func() (*resource.Archive, error)

// Verified passes on an archive that a client sent, refusing it unless it is
// whole and is what its source wrote. The trailer is what an importer takes as
// leave to restore, so it is passed on only once everything before it has been
// proved. The target in front is the client's own and is no part of that.
func Verified(next Recv) Recv {
	var o order
	var failed error
	return func() (*resource.Archive, error) {
		// A reader may go on past an error, and must not get past this one.
		if failed != nil {
			return nil, failed
		}
		frame, err := next()
		if errors.Is(err, io.EOF) {
			if failed = o.complete(); failed != nil {
				failed = status.Error(codes.InvalidArgument, failed.Error())
				return nil, failed
			}
		}
		if err != nil {
			return nil, err
		}
		if !o.begun && frame.WhichPart() == resource.Archive_Target_case {
			return frame, nil
		}
		if err = o.next(frame); err != nil {
			failed = status.Error(codes.InvalidArgument, err.Error())
			return nil, failed
		}
		return frame, nil
	}
}

// Sealed passes on an archive under a digest of its own. Whoever changes frames
// on the way -- a Manager says the account in its project's terms -- makes the
// source's digest wrong for what it sends, and has checked it already.
func Sealed(next Recv) Recv {
	digest := sha256.New()
	return func() (*resource.Archive, error) {
		frame, err := next()
		if err != nil {
			return nil, err
		}
		if frame.WhichPart() == resource.Archive_Trailer_case {
			events, files := frame.GetTrailer().GetEvents(), frame.GetTrailer().GetFiles()
			return resource.Archive_builder{Trailer: resource.ArchiveTrailer_builder{
				Events: &events, Files: &files, Digest: digest.Sum(nil),
			}.Build()}.Build(), nil
		}
		mix(digest, frame)
		return frame, nil
	}
}

// Target is what the Manager resolved out of an archive's first frame. The
// frame carries references, because that is what a client can name; what a
// runtime needs is the project, the account and the binding those refer to,
// which only the layer that holds those resources can work out. Keeping the two
// apart is what stops a client from naming a placement directly.
type Target struct {
	ProjectID, Workspace  string
	Account, AuthBackend  string
	AuthBinding           string
	ClientID, Name, Alias string
}

// Importer restores what recv answers, and takes it to be Verified.
type Importer interface {
	ImportSession(ctx context.Context, target Target, recv Recv) (*api.Session, error)
}
