package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/sessionfork"
	"github.com/lesomnus/cxz/internal/supervisor"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func init() { sessionarchive.Replay = supervisor.Replay }

// An archive becomes a child the same way a fork does, because it is one: what
// Prepare consumes is exactly what an archive carries. The difference is where
// it comes from -- a link rather than a profile on this filesystem -- and that
// the child is placed rather than inheriting the source's project and login.
// ImportArchive is the Manager's half: it knows which project runtime to hand
// the frames to and nothing else about them.
func (s *Server) ImportArchive(ctx context.Context, project string, recv sessionarchive.Recv) (*api.Session, error) {
	if s.manager == nil {
		return nil, status.Error(codes.Unimplemented, "only a Manager relays an archive")
	}
	return s.manager.ImportSession(ctx, project, recv)
}

func (s *Server) ImportSession(ctx context.Context, target sessionarchive.Target, recv sessionarchive.Recv) (*api.Session, error) {
	client := target.ClientID
	if client == "" || len(client) > 1024 {
		return nil, status.Error(codes.InvalidArgument, "client_id required")
	}
	if target.ProjectID == "" || target.Account == "" || target.AuthBinding == "" {
		return nil, status.Error(codes.InvalidArgument, "an archive is placed on a project and an account")
	}
	read := sessionarchive.NewRead()
	// Staged beside the session directories rather than in a temporary folder
	// elsewhere, so the move into the child's profile stays on one filesystem
	// and does not copy several hundred megabytes a second time.
	staging, err := os.MkdirTemp(filepath.Join(s.root, "sessions"), ".cxz-import-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(staging)
	read.Stage(filepath.Join(staging, "history"))
	for {
		frame, err := recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if err = read.Frame(ctx, frame); err != nil {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
	}
	if err = read.Complete(); err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	snapshot, err := read.Accept()
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	source := read.Session
	id := importedID(source.ID, client)
	s.mu.Lock()
	defer s.mu.Unlock()
	// The same answer for the same request: a retry after a lost reply finds
	// the child that was already made rather than making a second one.
	if raw, err := os.ReadFile(filepath.Join(core.Dir(s.root, id), "session.json")); err == nil {
		var child core.Session
		if err = json.Unmarshal(raw, &child); err != nil {
			return nil, err
		}
		if child.CreateID != client {
			return nil, status.Error(codes.AlreadyExists, "client_id reused")
		}
		return s.snapshot(ctx, child)
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	child, err := sessionfork.Prepare(ctx, s.root, source, snapshot, read.Events, sessionfork.Request{
		ID: id, ClientID: client, RunID: snapshot.RunID,
		Placement: &sessionfork.Placement{
			ProjectID: target.ProjectID, Workspace: target.Workspace,
			Account: target.Account, AuthBackend: target.AuthBackend, AuthBinding: target.AuthBinding,
		},
		History: read.History(),
	})
	if err != nil {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
	if target.Name != "" {
		child.Title = target.Name
	}
	if err = core.WriteJSON(filepath.Join(core.Dir(s.root, id), "session.json"), child); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(child)
	if err != nil {
		return nil, err
	}
	if _, err = s.db.ExecContext(ctx, "INSERT INTO sessions VALUES(?,?,?)", child.ID, raw, child.CreateID); err != nil {
		return nil, err
	}
	return s.snapshot(ctx, child)
}

// Derived from the conversation it came from and the request that brought it,
// as a fork's child is, so a retry lands on the same identity.
func importedID(source, client string) string {
	sum := sha256.Sum256([]byte("cxz.import:" + source + "\x00" + client))
	return hex.EncodeToString(sum[:12])
}
