package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/sessionfork"
	"github.com/lesomnus/cxz/internal/supervisor"
	"github.com/lesomnus/cxz/internal/workspace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// importStaging names the directories arriving files wait in, so that one an
// import was killed over can be told from a session.
const importStaging = ".cxz-import-"

func init() { sessionarchive.Replay = supervisor.Replay }

// An archive becomes a child the same way a fork does, because it is one: what
// Prepare consumes is exactly what an archive carries. The difference is where
// it comes from -- a link rather than a profile on this filesystem -- and that
// the child is placed rather than inheriting the source's project and login.
// ImportArchive is the Manager's half: it knows which project runtime to hand
// the frames to, and which agent has to be there to run what they become.
func (s *Server) ImportArchive(ctx context.Context, project, agent string, recv sessionarchive.Recv) (*api.Session, error) {
	if s.manager == nil {
		return nil, status.Error(codes.Unimplemented, "only a Manager relays an archive")
	}
	return s.manager.ImportSession(ctx, project, agent, recv)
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
	defer read.Close()
	// Staged beside the session directories rather than in a temporary folder
	// elsewhere, so the move into the child's profile stays on one filesystem
	// and does not copy several hundred megabytes a second time.
	staging, err := os.MkdirTemp(filepath.Join(s.root, "sessions"), importStaging)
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
	id := sessionarchive.ChildID(source.ID, client)
	if err = s.lockAfterFork(ctx, forkClient(client)); err != nil {
		return nil, err
	}
	defer s.mu.Unlock()
	// Before anything is written or cleared. The client id alone names the
	// child's profile, so what Prepare takes for the debris of an unfinished
	// import may be the history of whichever session has that id. See cxz#447.
	child, found, err := s.importedChild(ctx, id, client)
	if err != nil {
		return nil, err
	}
	if found {
		if !sameImport(child, id, target, source, snapshot) {
			return nil, status.Error(codes.AlreadyExists, "client_id reused")
		}
		// The same answer for the same request: a retry after a lost reply
		// finds the child that was already made.
		return s.snapshot(ctx, child)
	}
	bin, err := s.importedAgent(source.Kind)
	if err != nil {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
	profile := accounts.SessionRoot(s.root, client)
	_, statErr := os.Lstat(profile)
	child, err = sessionfork.Prepare(ctx, s.root, source, snapshot, read.Events, sessionfork.Request{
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
	// Prepare undoes its own failures. Past it the child is whole on disk, and a
	// failure to register it has to take it away again: a restart would find it
	// and present a session whose import was reported as failed.
	registered := false
	defer func() {
		if !registered {
			os.RemoveAll(core.Dir(s.root, id))
			if os.IsNotExist(statErr) {
				os.RemoveAll(profile)
			}
		}
	}()
	if target.Name != "" {
		child.Title = target.Name
	}
	// The archive names the executable where it came from. It is this
	// installation's that will run the session.
	child.Agent = bin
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
	// Registered, and so no longer this call's to take back. Whoever asked may
	// have hung up by now, which does not make the session any less real.
	registered = true
	return s.snapshot(context.WithoutCancel(ctx), child)
}

func (s *Server) importedAgent(kind string) (string, error) {
	if os.Getenv("CXZ_PROJECT_ID") == "" {
		if kind != "claude" {
			return "", errors.New("Codex requires an owned devcontainer")
		}
		return s.agent, nil
	}
	runtime, err := workspace.LoadRuntime(s.root)
	if err != nil {
		return "", err
	}
	return runtime.AgentBinary(kind)
}

// importedChild is the session that already has this client id, whoever made it:
// the one registered under it, or the one an import left whole on disk without
// having registered it.
func (s *Server) importedChild(ctx context.Context, id, client string) (child core.Session, found bool, err error) {
	var raw []byte
	err = s.db.QueryRowContext(ctx, "SELECT manifest FROM sessions WHERE create_id=?", client).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		raw, err = os.ReadFile(filepath.Join(core.Dir(s.root, id), "session.json"))
		if os.IsNotExist(err) {
			return child, false, nil
		}
	}
	if err != nil {
		return child, false, err
	}
	return child, true, json.Unmarshal(raw, &child)
}

// sameImport says whether a session is what this archive would become. The
// origin recorded in it names the conversation and how far it went, and a
// settled conversation only grows, so the same origin is the same conversation.
// The account is not compared: a session may have been moved to another since,
// which cannot be told from one that was asked for differently.
func sameImport(child core.Session, id string, target sessionarchive.Target, source core.Session, snapshot core.Snapshot) bool {
	from := child.Fork
	return from != nil && child.ID == id && child.CreateID == target.ClientID &&
		projectid.Same(child.ProjectID, target.ProjectID) &&
		from.SessionID == source.ID && from.Installation == source.Installation &&
		from.RunID == snapshot.RunID && from.VendorID == snapshot.VendorID && from.ThroughSeq == snapshot.LastSeq
}
