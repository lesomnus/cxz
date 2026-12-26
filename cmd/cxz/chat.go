package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/tui"
	"github.com/lesomnus/cxz/internal/versionpin"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// How long finding a session may take before the screen is taken over.
const chatLookup = 15 * time.Second

func chatCommand() *xli.Command {
	return &xli.Command{
		Name: "chat", Brief: "Open one session's conversation",
		Synop: "SESSION is an alias, an ID, or CONNECTION::SESSION. A bare one is looked for where\n" +
			"cxz session ls looks, and then in the other configured connections.\n\n" +
			"Ctrl-D leaves the conversation; the agent keeps running.\n" +
			"  cxz chat \"$(cxz session ls --format tsv | fzf | cut -f1)\"",
		Args:    arg.Args{stringArg("SESSION", false)},
		Flags:   flg.Flags{&flg.Uint64{Name: "at", Brief: "Open at this event sequence, such as a search result's #SEQ"}},
		Handler: onRun(chat),
	}
}

func chat(ctx context.Context, c *xli.Command) error {
	name := arg.MustGet[string](c, "SESSION")
	if strings.TrimSpace(name) == "" {
		// What a picker that was closed without a choice substitutes.
		return fmt.Errorf("SESSION must not be empty; list sessions with cxz session ls")
	}
	if at, set := flg.Get[uint64](c, "at"); set {
		if at == 0 {
			return fmt.Errorf("--at takes an event sequence, which starts at 1")
		}
		ctx = tui.WithPosition(ctx, at)
	}
	if !onTerminal(c.ReadCloser) || !onTerminal(c.Writer) {
		return fmt.Errorf("cxz chat needs a terminal; use cxz session send and cxz session events from a script")
	}
	state, err := stateDirectory(c)
	if err != nil {
		return err
	}
	ctx, name = reopenedSession(cxzupdate.WithClient(ctx, state), name)
	return openSession(ctx, c, name)
}

// openSession opens the conversation of a session named the way a person names
// one: by its alias or ID, with or without the connection it is on.
func openSession(ctx context.Context, c *xli.Command, name string) error {
	state, err := stateDirectory(c)
	if err != nil {
		return err
	}
	cfg, err := settings.Load(state)
	if err != nil {
		return err
	}
	ctx = cxzupdate.WithClient(versionpin.WithClient(ctx, state), state)
	o := remoteOptions{endpoint: inheritedFlag(c, "endpoint"), tokenFile: inheritedFlag(c, "token-file"), session: name, noEnroll: inheritedSwitch(c, "no-enroll")}
	source, _ := multiclient.Split(name)
	if source != "" {
		if _, ok := cfg.Connections.Entry(source); !ok {
			return fmt.Errorf("unknown connection %q; use cxz connection ls", source)
		}
		// The connection in front of a session is the more specific of the two,
		// as it is for the other session commands.
		o.endpoint = ""
	}
	if source == "" && o.endpoint == "" && (hasLocalInstallation(state) || cfg.Connections == nil) {
		err := chatLocal(ctx, state, cfg, name)
		if !errors.As(err, new(unknownSession)) || cfg.Connections == nil {
			return err
		}
	}
	o.locate = source == "" && o.endpoint == ""
	return runRemote(ctx, state, o)
}

func chatLocal(ctx context.Context, state string, cfg settings.Config, name string) error {
	client, closeClient, err := connectLocal(state)
	if err != nil {
		return err
	}
	defer closeClient()
	call, cancel := context.WithTimeout(ctx, chatLookup)
	s, err := client.Get(call, &api.SessionRef{Id: name})
	cancel()
	if status.Code(err) == codes.NotFound {
		return unknownSession{name: name}
	}
	if err != nil {
		return err
	}
	ctx = settings.With(ctx, cfg)
	ctx = tui.WithRecordingDirectory(ctx, filepath.Join(state, "recordings"))
	return openConversation(ctx, client, s.Id)
}

// openConversation takes over the terminal for one session, once it is known to
// be there. A release downloaded during an earlier conversation is applied
// first: nothing is on the screen yet, and the same command runs again on it.
func openConversation(ctx context.Context, client api.SessionsClient, session string) error {
	project, id, err := tui.Locate(ctx, client, session)
	if err != nil {
		return err
	}
	if restart := cxzupdate.Staged(ctx); restart != nil {
		return restart
	}
	return tui.Run(ctx, client, project, id)
}

// unknownSession is a name nothing answers to, and the connections that could
// not be asked about it.
type unknownSession struct {
	name    string
	unasked []string
}

func (e unknownSession) Error() string {
	text := fmt.Sprintf("no session %q; list them with cxz session ls", e.name)
	if len(e.unasked) > 0 {
		text += "\nnot asked:\n  " + strings.Join(e.unasked, "\n  ")
	}
	return text
}

// sessionFinder is the part of [multiclient.Client] that finds a session.
type sessionFinder interface {
	ConnectionError(string) string
	Get(context.Context, *api.SessionRef, ...grpc.CallOption) (*api.Session, error)
}

// locateSession finds a bare name among the connections and returns it with the
// one that has it. The preferred connection decides alone if it has the session,
// which keeps a name meaning what it means to every other command.
func locateSession(ctx context.Context, client sessionFinder, preferred string, names []string, session string) (string, error) {
	type answer struct {
		connection, id string
		err            error
	}
	ask := func(connection string) answer {
		ctx, cancel := context.WithTimeout(ctx, chatLookup)
		defer cancel()
		s, err := client.Get(ctx, &api.SessionRef{Id: multiclient.Scope(connection, session)})
		return answer{connection: connection, id: s.GetId(), err: err}
	}
	first := ask(preferred)
	if first.err == nil {
		return first.id, nil
	}
	answers := make(chan answer)
	others := 0
	for _, name := range names {
		if name != preferred {
			others++
			go func() { answers <- ask(name) }()
		}
	}
	all := []answer{first}
	for range others {
		all = append(all, <-answers)
	}
	slices.SortFunc(all[1:], func(a, b answer) int { return strings.Compare(a.connection, b.connection) })
	// Two connections may lead to one installation, whose session is then one
	// session found twice.
	found := map[string]string{}
	var ids, unasked []string
	for _, a := range all {
		switch {
		case a.err == nil:
			if _, id := multiclient.Split(a.id); found[id] == "" {
				found[id] = a.id
				ids = append(ids, multiclient.Scope(a.connection, session))
			}
		case status.Code(a.err) != codes.NotFound:
			reason := client.ConnectionError(multiclient.Scope(a.connection, session))
			if reason == "" {
				reason = a.connection + ": " + status.Convert(a.err).Message()
			}
			unasked = append(unasked, reason)
		}
	}
	switch len(found) {
	case 0:
		return "", unknownSession{name: session, unasked: unasked}
	case 1:
		for _, id := range found {
			return id, nil
		}
	}
	return "", fmt.Errorf("session %q is ambiguous; name one of %s", session, strings.Join(ids, ", "))
}

func onTerminal(v any) bool {
	f, ok := v.(*os.File)
	return ok && term.IsTerminal(f.Fd())
}

func inheritedSwitch(c *xli.Command, name string) bool {
	for cur := c; ; cur = cur.Parent() {
		if cur.GetFlags().Get(name) != nil {
			return flg.MustGet[bool](cur, name)
		}
		if !cur.HasParent() {
			return false
		}
	}
}
