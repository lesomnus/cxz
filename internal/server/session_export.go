package server

import (
	"context"

	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/cxz/resource"
)

var _ sessionarchive.Exporter = (*Server)(nil)
var _ sessionarchive.Importer = (*Server)(nil)

// A Manager reads the session out of the project that holds it; a server without
// one holds its sessions itself.
func (s *Server) ExportSession(ctx context.Context, session string, account *resource.ArchiveAccount, send sessionarchive.Sink) error {
	if s.manager != nil {
		return s.manager.ExportSession(ctx, session, account, send)
	}
	return workspace.ArchiveSource{Root: s.root, Session: session}.Write(ctx, account, send)
}
