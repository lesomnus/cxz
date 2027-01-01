//go:build !windows

package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/tui"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// What a move carries and what it does not, as the help and a dry run say it.
const (
	moveCarries = "the conversation and the provider's transcript"
	moveLeaves  = "logins, workspace files, containers, attachments and trust in a project's configuration"
)

func sessionMoveCommand() *xli.Command {
	c := &xli.Command{
		Name: "move", Brief: "Move a stopped session to a project of another connection",
		Synop: "DEST is a connection's name, or CONNECTION::PROJECT. Without a project the connection's\n" +
			"only one is used.\n\n" +
			"What moves is " + moveCarries + ", through this client.\n" +
			"The session is marked as moved where it was only after the destination has all of it, and is kept\n" +
			"there as a record that cannot be started, unless --erase-source is given.\n\n" +
			"If it is interrupted, run the same command again. If the connection it comes from is\n" +
			"gone for good, cxz session move --finish CONNECTION::SESSION lets what arrived be started.\n\n" +
			"Not moved are " + moveLeaves + ".\n" +
			"Sessions of Kubernetes projects cannot be moved yet, in either direction.",
		Flags: flg.Flags{
			stringFlag("account", "Account of the destination to continue under (default: the same account, where both connections have it)", ""),
			switchFlag("dry-run", "Show what would be moved, where to and under which account, without changing anything"),
			switchFlag("finish", "Let SESSION, which arrived, be started without asking where it came from; takes no DEST"),
			switchFlag("erase-source", "Permanently delete the session where it was, with its login, once it has moved"),
		},
		Args: arg.Args{stringArg("SESSION", false), stringArg("DEST", true)},
	}
	c.Handler = onRun(sessionMove)
	return c
}

func sessionMove(ctx context.Context, c *xli.Command) error {
	session, none := arg.MustGet[string](c, "SESSION"), ""
	dry := flg.MustGet[bool](c, "dry-run")
	if dry && (flg.MustGet[bool](c, "finish") || flg.MustGet[bool](c, "erase-source")) {
		return fmt.Errorf("--dry-run cannot be used with --finish or --erase-source")
	}
	if flg.MustGet[bool](c, "finish") {
		return sessionMoveFinish(ctx, c, session)
	}
	connection, project := multiclient.Split(arg.MustGet[string](c, "DEST"))
	if connection == "" {
		connection, project = project, ""
	}
	if connection == "" || strings.ContainsAny(connection, "/:") {
		return fmt.Errorf("name a configured connection, or CONNECTION::PROJECT; list them with cxz connection ls")
	}
	m := sessionMover{c: c, from: arg.MustGet[string](c, "SESSION"), connection: connection, dry: dry}
	if name, _, err := remoteTarget(c); err == nil && name != "" {
		_, id := multiclient.Split(session)
		m.from = multiclient.Scope(name, id)
	}
	connected, closeSource, err := configConnect(ctx, c, &none, &session)
	if err != nil {
		return err
	}
	defer closeSource()
	m.source = connected.(*resourceclient.Client)
	scoped := multiclient.Scope(connection, cmp.Or(project, " "))
	connected, closeDestination, err := configConnect(ctx, c, &scoped, &none)
	if err != nil {
		return fmt.Errorf("destination: %w", err)
	}
	defer closeDestination()
	m.destination = connected.(*resourceclient.Client)

	moved, err := m.move(ctx, session, project)
	if err != nil || dry {
		return err
	}
	erased := false
	if flg.MustGet[bool](c, "erase-source") {
		if err = m.erase(ctx, session); err != nil {
			return fmt.Errorf("the session was moved to %s, but could not be erased where it was; run the same command again: %w", m.to(moved), err)
		}
		erased = true
	}
	return m.report(moved, erased)
}

// sessionMoveFinish releases what a move left held. Whether its source is marked
// cannot be asked, so it is for a person to know that it will not be used.
func sessionMoveFinish(ctx context.Context, c *xli.Command, session string) error {
	if arg.MustGet[string](c, "DEST") != "" || flg.MustGet[bool](c, "erase-source") || flg.MustGet[string](c, "account") != "" {
		return fmt.Errorf("--finish takes only the session that arrived")
	}
	none, name := "", session
	connected, closeClient, err := configConnect(ctx, c, &none, &session)
	if err != nil {
		return err
	}
	defer closeClient()
	client := connected.(*resourceclient.Client)
	v, err := client.Session(ctx, session)
	if err != nil {
		return err
	}
	if v.GetMove().GetState() != "arriving" {
		return fmt.Errorf("session %s is not one that is arriving", name)
	}
	if _, err = client.MoveSession(ctx, resource.SessionMoveRequest_builder{Ref: runtimeRef(v), Digest: v.GetMove().GetDigest(), Arrived: &resource.SessionArrived{}}.Build()); err != nil {
		return err
	}
	_, err = fmt.Fprintf(c.Writer, "Session %s can be started. Do not go on with it at %s, where it may still be usable.\n", name, cmp.Or(v.GetMove().GetLabel(), "its source"))
	return err
}

type sessionMover struct {
	c                   *xli.Command
	source, destination *resourceclient.Client
	// from is the session as the person names it, and connection where it goes.
	from, connection string
	// dry is to say what would be done instead of doing it.
	dry bool
}

func (m *sessionMover) to(v *resource.Session) string {
	return multiclient.Scope(m.connection, cmp.Or(v.GetAlias(), v.GetRuntimeId()))
}

// move brings the session over and answers it as the destination has it. Each
// step finds what an earlier attempt already did. A dry run takes the same way up
// to the first step that changes something, so it is refused as the move would be.
func (m *sessionMover) move(ctx context.Context, session, project string) (*resource.Session, error) {
	source, err := m.source.Session(ctx, session)
	if err != nil {
		return nil, err
	}
	if err = m.supported(ctx); err != nil {
		return nil, err
	}
	switch source.GetMove().GetState() {
	case "moved":
		return m.finish(ctx, source)
	case "arriving":
		return nil, fmt.Errorf("session %s is itself still arriving from %s; finish that move first", m.from, source.GetMove().GetLabel())
	}
	if !m.dry {
		if source, err = m.settled(ctx, session, source); err != nil {
			return nil, err
		}
	}
	switch state := source.GetStatus().GetState(); state {
	case "stopped", "interrupted", "failed":
	case "created":
		return nil, fmt.Errorf("session %s has not started, so there is no conversation to move; make a new one with cxz session new", m.from)
	default:
		if m.dry && state == "stopping" {
			break // The move waits for it.
		}
		return nil, fmt.Errorf("session %s is %s, and a running session is not moved; stop it first: cxz session stop %s", m.from, state, m.from)
	}
	place, err := m.project(ctx, project)
	if err != nil {
		return nil, err
	}
	if place.Id == projectid.String(source.GetProject().GetId()) {
		return nil, fmt.Errorf("session %s is already in that project", m.from)
	}
	account, err := m.account(ctx, source)
	if err != nil {
		return nil, err
	}
	if m.dry {
		return nil, m.plan(source, place, account)
	}
	id, digest, err := m.transfer(ctx, session, place, account)
	if err != nil {
		return nil, fmt.Errorf("the session was not moved and is still usable where it is; run the same command again: %w", err)
	}
	there, err := m.destination.Session(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("the session is still usable where it is; run the same command again: %w", err)
	}
	if !bytes.Equal(there.GetMove().GetDigest(), digest) {
		return nil, fmt.Errorf("%s does not hold what was sent; the session is still usable where it is. Erase that copy and move it again", m.to(there))
	}
	// Copies of attempts before the session went on where it is. They were never
	// started, and what they hold is in this one.
	stale, err := m.destination.ArrivingFrom(ctx, there.GetMove().GetInstallation(), there.GetMove().GetSession())
	if err != nil {
		return nil, fmt.Errorf("the session is still usable where it is; run the same command again: %w", err)
	}
	for _, old := range stale {
		if old == id {
			continue
		}
		if _, err = m.destination.EraseSession(ctx, &api.SessionEraseInput{SessionId: old}); err != nil {
			return nil, fmt.Errorf("remove what an earlier attempt left at the destination: %w", err)
		}
	}
	label := m.to(there)
	source, err = m.source.MoveSession(ctx, resource.SessionMoveRequest_builder{
		Ref: runtimeRef(source), Digest: digest, Moved: resource.SessionMovedTo_builder{Session: &id, Label: &label}.Build(),
	}.Build())
	if err != nil {
		return nil, fmt.Errorf("the session was copied to %s and is held there, because it could not be marked as moved where it was; run the same command again: %w", label, err)
	}
	return m.finish(ctx, source)
}

// stopWait is how long a session may take to be known as stopped: a manager can
// need its next look at the project for it, which is every 30 seconds.
var stopWait, stopPoll = 45 * time.Second, 500 * time.Millisecond

// settled waits for a session that is stopping, since `session stop` answers
// before the session has.
func (m *sessionMover) settled(ctx context.Context, session string, v *resource.Session) (*resource.Session, error) {
	for end := time.Now().Add(stopWait); v.GetStatus().GetState() == "stopping" && time.Now().Before(end); {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(stopPoll):
		}
		var err error
		if v, err = m.source.Session(ctx, session); err != nil {
			return nil, err
		}
	}
	return v, nil
}

// supported asks both ends for a step without saying which, before anything is
// sent. One that knows of moves refuses the request, and one that does not would
// leave two sessions.
func (m *sessionMover) supported(ctx context.Context) error {
	for where, client := range map[string]*resourceclient.Client{"where the session is": m.source, m.connection: m.destination} {
		_, err := client.MoveSession(ctx, &resource.SessionMoveRequest{})
		switch status.Code(err) {
		case codes.InvalidArgument:
		case codes.Unimplemented:
			return fmt.Errorf("the cxz on %s cannot move sessions; update it", where)
		default:
			return fmt.Errorf("%s: %w", where, err)
		}
	}
	return nil
}

// finish releases the session at the destination, which its source says it is.
func (m *sessionMover) finish(ctx context.Context, source *resource.Session) (*resource.Session, error) {
	move := source.GetMove()
	there, err := m.destination.Session(ctx, move.GetSession())
	if status.Code(err) == codes.NotFound {
		return nil, fmt.Errorf("session %s was already moved to %s, and %s does not have it", m.from, move.GetLabel(), m.connection)
	}
	if err == nil && m.dry {
		return there, m.planFinish(source, there)
	}
	if err == nil && there.GetMove().GetState() == "arriving" {
		there, err = m.destination.MoveSession(ctx, resource.SessionMoveRequest_builder{
			Ref: runtimeRef(there), Digest: move.GetDigest(), Arrived: &resource.SessionArrived{},
		}.Build())
	}
	if err != nil {
		return nil, fmt.Errorf("the session is whole at %s, but cannot be started at either end yet; run the same command again: %w", move.GetLabel(), err)
	}
	return there, nil
}

func (m *sessionMover) project(ctx context.Context, name string) (*api.Project, error) {
	if name != "" {
		p, err := m.destination.ResolveProject(ctx, name)
		if status.Code(err) == codes.NotFound {
			return nil, fmt.Errorf("%s has no project %q; list them with cxz --endpoint %s project ls", m.connection, name, m.connection)
		}
		return p, err
	}
	list, err := m.destination.RegisteredProjects(ctx)
	if err != nil {
		return nil, err
	}
	switch len(list.Projects) {
	case 1:
		return list.Projects[0], nil
	case 0:
		return nil, fmt.Errorf("%s has no project to put the session in; make one there with cxz project up", m.connection)
	}
	var names []string
	for _, p := range list.Projects {
		names = append(names, multiclient.Scope(m.connection, cmp.Or(p.Alias, p.Name, p.Id)))
	}
	return nil, fmt.Errorf("say which project of %s to put the session in: %s", m.connection, strings.Join(names, ", "))
}

// account is the destination's account the session continues under: the one that
// was named, or the same account there. An id says that two are the same, which
// is what one kept at a hub has on every node; two that merely share an alias
// may be different people's.
func (m *sessionMover) account(ctx context.Context, source *resource.Session) (*resource.Account, error) {
	was := source.GetAccount()
	if name := flg.MustGet[string](m.c, "account"); name != "" {
		a, err := m.destination.Account(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("account %s at %s: %w", name, m.connection, err)
		}
		if a.GetAgent() != source.GetAgent() {
			return nil, fmt.Errorf("account %s is for %s and this is a %s conversation", name, a.GetAgent(), source.GetAgent())
		}
		return a, nil
	}
	choose := fmt.Sprintf("name the account to continue under with --account; list those of %s with cxz --endpoint %s account ls", m.connection, m.connection)
	if len(was.GetId()) == 0 {
		return nil, fmt.Errorf("the session says no account; %s", choose)
	}
	a, err := m.destination.Accounts.Get(ctx, resource.AccountGetRequest_builder{Ref: resource.AccountRef_builder{Id: was.GetId()}.Build(), Select: resource.AccountSelect_builder{All: ptr(true)}.Build()}.Build())
	if status.Code(err) == codes.NotFound {
		return nil, fmt.Errorf("%s does not have the account %s the session runs on; %s", m.connection, was.GetAlias(), choose)
	}
	if err != nil {
		return nil, err
	}
	here, there := was.GetLoginIdentity(), a.GetLoginIdentity()
	if !accounts.SameAccount(a.GetAgent(), a.GetAuthBackend(), was.GetAgent(), was.GetAuthBackend()) || (here != "" && there != "" && here != there) {
		return nil, fmt.Errorf("the account %s of %s is a different provider account from the one the session runs on; %s", a.GetAlias(), m.connection, choose)
	}
	return a, nil
}

// transfer sends the session's archive on as it arrives, holding one frame at a
// time, and answers the session made of it and the archive's digest.
func (m *sessionMover) transfer(ctx context.Context, session string, place *api.Project, account *resource.Account) (id string, digest []byte, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	frames, ended := make(chan *resource.Archive), make(chan error, 1)
	go func() {
		ended <- m.source.ExportSession(ctx, session, func(frame *resource.Archive) error {
			if size := proto.Size(frame); size > transport.MaxRecvMsgSize {
				return fmt.Errorf("the conversation has a record of %d MiB, and none over %d MiB can be moved", size>>20, transport.MaxRecvMsgSize>>20)
			}
			select {
			case frames <- frame:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		close(frames)
	}()
	next := sessionarchive.Verified(func() (*resource.Archive, error) {
		if frame, ok := <-frames; ok {
			return frame, nil
		}
		err := <-ended
		ended <- err
		return nil, cmp.Or(err, io.EOF)
	})
	header, err := next()
	if err != nil {
		return "", nil, err
	}
	second, err := next()
	if err != nil {
		return "", nil, err
	}
	// Made of what is moved and where to, so that the command run again is
	// answered with the session it already made.
	client := sessionarchive.RequestID(header, second, "move", place.Id, hex.EncodeToString(account.GetId()))
	target := resource.Archive_builder{Target: resource.ArchiveTarget_builder{
		Project: projectid.Ref(place.Id), Account: resource.AccountRef_builder{Id: account.GetId()}.Build(),
		ClientId: &client, Arriving: resource.ArchiveArrival_builder{From: &m.from}.Build(),
	}.Build()}.Build()
	info := header.GetHeader()
	fmt.Fprintf(m.c.ErrWriter, "cxz: moving %d events and %d provider files (%d KiB) to %s, project %s\n", info.GetEvents(), info.GetFiles(), info.GetBytes()>>10, m.connection, cmp.Or(place.Name, place.Alias, place.Id))
	held := []*resource.Archive{target, header, second}
	child, err := m.destination.ImportSession(ctx, func() (*resource.Archive, error) {
		if len(held) > 0 {
			frame := held[0]
			held = held[1:]
			return frame, nil
		}
		frame, err := next()
		if err == nil && frame.HasTrailer() {
			digest = frame.GetTrailer().GetDigest()
		}
		return frame, err
	})
	if err != nil {
		return "", nil, err
	}
	if len(digest) == 0 {
		return "", nil, errors.New("the destination answered before it had everything")
	}
	return child.Id, digest, nil
}

// plan says what a move of a session that is still at its source would do.
func (m *sessionMover) plan(source *resource.Session, place *api.Project, account *resource.Account) error {
	why := "the same account as at the source"
	if flg.MustGet[string](m.c, "account") != "" {
		why = "named with --account"
	}
	state, from := source.GetStatus().GetState(), source.GetProject()
	project, origin := cmp.Or(place.Alias, place.Name, place.Id), cmp.Or(from.GetAlias(), from.GetName(), projectid.String(from.GetId()))
	unchecked := "whether the conversation can be read and is within the limits of a move, whether the destination's project is running and takes it (one on Kubernetes does not), and whether the account is logged in there"
	if format, set := flg.Get[string](m.c, "format"); set && format == "json" {
		return writeJSON(m.c.Writer, map[string]any{
			"dry_run": true, "step": "move",
			"source":      map[string]any{"ref": m.from, "session": source.GetRuntimeId(), "alias": source.GetAlias(), "project": origin, "agent": source.GetAgent(), "state": state},
			"destination": map[string]any{"connection": m.connection, "project": project, "project_id": place.Id},
			"account":     account.GetAlias(), "account_reason": why,
			"moved": moveCarries, "not_moved": moveLeaves, "not_checked": unchecked,
		})
	}
	if state == "stopping" {
		state += "; the move waits for it to stop"
	}
	_, err := fmt.Fprintf(m.c.Writer, "Dry run: nothing was sent or changed.\n"+
		"Session: %s (%s), %s\nFrom project: %s\nAgent: %s\nTo: %s\nAccount there: %s (%s)\n"+
		"Moved: %s\nNot moved: %s\nNot checked until the transfer: %s\n",
		m.from, source.GetRuntimeId(), state, origin, source.GetAgent(), multiclient.Scope(m.connection, project), account.GetAlias(), why,
		moveCarries, moveLeaves, unchecked)
	return err
}

// planFinish says what is left of a move whose source is already marked. Where it
// went and its account are decided by then, whatever this command names.
func (m *sessionMover) planFinish(source, there *resource.Session) error {
	step, left := "none", "Nothing is left to do."
	if there.GetMove().GetState() == "arriving" {
		step, left = "finish", "It is held there. The move would let it be started, and send nothing again."
	}
	to := m.to(there)
	if format, set := flg.Get[string](m.c, "format"); set && format == "json" {
		return writeJSON(m.c.Writer, map[string]any{
			"dry_run": true, "step": step,
			"source":      map[string]any{"ref": m.from, "session": source.GetRuntimeId(), "alias": source.GetAlias(), "state": "moved"},
			"destination": map[string]any{"connection": m.connection, "ref": to, "session": there.GetRuntimeId()},
			"account":     there.GetAccount().GetAlias(),
		})
	}
	_, err := fmt.Fprintf(m.c.Writer, "Dry run: nothing was sent or changed.\nSession %s was already moved to %s (%s), under account %s. %s\n",
		m.from, to, there.GetRuntimeId(), there.GetAccount().GetAlias(), left)
	return err
}

func (m *sessionMover) erase(ctx context.Context, session string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	v, err := m.source.Session(ctx, session)
	if err != nil {
		return err
	}
	if _, err = m.source.EraseSession(ctx, &api.SessionEraseInput{SessionId: v.GetRuntimeId()}); err != nil {
		return err
	}
	if state, err := stateDirectory(m.c); err == nil {
		_ = tui.ForgetDraft(state, v.GetRuntimeId())
	}
	return nil
}

func (m *sessionMover) report(v *resource.Session, erased bool) error {
	to := m.to(v)
	if format, set := flg.Get[string](m.c, "format"); set && format == "json" {
		if err := writeJSON(m.c.Writer, map[string]any{"session": v.GetRuntimeId(), "alias": v.GetAlias(), "connection": m.connection, "ref": to, "source_erased": erased}); err != nil {
			return err
		}
	} else if _, err := fmt.Fprintf(m.c.Writer, "Moved session %s to %s (%s)\n", m.from, to, v.GetRuntimeId()); err != nil {
		return err
	}
	kept := "It is kept where it was as a record, with its login, and cannot be started there; remove it with cxz session erase --yes " + m.from
	if erased {
		kept = "It was erased where it was, with its login."
	}
	account := v.GetAccount()
	login := "Its login did not move. Continue with: cxz session resume " + to + "\nThat asks for a login of account " + account.GetAlias() + " on a terminal; through a hub, log in from the browser first."
	if account.GetAuthBackend() != accounts.ProjectLocalOAuth {
		login = "No login moved. Continue with: cxz session resume " + to + "\nThat installation's own login of account " + account.GetAlias() + " is used; make it there with cxz account login " + account.GetAlias() + " if there is none."
	}
	_, err := fmt.Fprintf(m.c.ErrWriter, "%s\n%s\nWorkspace files, attachments, shared memory, tasks and settings were not moved. Paths in the conversation are the ones it was held with.\n", kept, login)
	return err
}

func runtimeRef(v *resource.Session) *resource.SessionRef {
	return resource.SessionRef_builder{RuntimeId: ptr(v.GetRuntimeId())}.Build()
}
