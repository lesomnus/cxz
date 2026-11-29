package sessionarchive

import (
	"context"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/resource"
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

type Importer interface {
	ImportSession(ctx context.Context, target Target, recv Recv) (*api.Session, error)
}
