//go:build !windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/editor"
	"github.com/lesomnus/cxz/internal/installer"
	"github.com/lesomnus/cxz/internal/mcpruntime"
	"github.com/lesomnus/cxz/internal/memoryview"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/server"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/supervisor"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/tui"
	"github.com/lesomnus/cxz/internal/versionpin"
	"github.com/lesomnus/cxz/internal/wisp"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/payday/pdcmd"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"github.com/lesomnus/xli/mode"
	"github.com/lesomnus/xli/tab"
)

type stateKey struct{}

func stateFrom(ctx context.Context) string { return ctx.Value(stateKey{}).(string) }

func onRun(fn commandFunc) xli.Handler {
	return xli.OnRun(func(ctx context.Context, c *xli.Command, _ xli.Next) error {
		if err := validateInvocation(c); err != nil {
			return handleCommandError(ctx, c, err)
		}
		return handleCommandError(ctx, c, fn(ctx, c))
	})
}

// Connection setup runs only for an executed API command, never help/completion.
func withClient(fn clientFunc) xli.Handler {
	return onRun(func(ctx context.Context, c *xli.Command) error {
		root := stateFrom(ctx)
		ctx = versionpin.WithClient(ctx, root)
		cfg, err := settings.Load(root)
		if err != nil {
			return err
		}
		if err := onlyHere(c, cfg, root); err != nil {
			return err
		}
		ctx = settings.With(ctx, cfg)
		ctx = tui.WithRecordingDirectory(ctx, filepath.Join(root, "recordings"))
		client, closeClient, err := connectLocal(root)
		if err != nil {
			return err
		}
		defer closeClient()
		return fn(ctx, client, c)
	})
}

// connectLocal reaches this machine's installation.
func connectLocal(root string) (*resourceclient.Client, func(), error) {
	if _, err := transport.Load(root); os.IsNotExist(err) {
		if os.Getenv("CXZ_PROJECT_ID") == "" {
			if _, err := os.Stat(server.Socket(root)); os.IsNotExist(err) {
				return nil, nil, fmt.Errorf("cxz is not installed; run cxz install first")
			}
		}
	} else if err != nil {
		return nil, nil, err
	}
	conn, err := server.Dial(root)
	if err != nil {
		return nil, nil, err
	}
	client := resourceclient.New(conn, transport.AttachmentClient(root, transport.Endpoint{}, transport.Credential{}))
	return client, func() { client.Close(); conn.Close() }, nil
}

// hasLocalInstallation says whether there is an installation on this machine for
// a command to be about when nothing names another.
func hasLocalInstallation(root string) bool {
	if _, err := transport.Load(root); !os.IsNotExist(err) || os.Getenv("CXZ_PROJECT_ID") != "" {
		return true
	}
	_, err := os.Stat(server.Socket(root))
	return !os.IsNotExist(err)
}

// withConnection is [withClient] for a command that means the same wherever the
// installation is. It goes where --endpoint or CONNECTION::SESSION (or
// ::PROJECT) says. Without
// either it is about this machine, and where there is no installation, about the
// default connection.
func withConnection(fn clientFunc) xli.Handler {
	local := withClient(fn)
	remote := withRemote(fn)
	return xli.OnRun(func(ctx context.Context, c *xli.Command, next xli.Next) error {
		if goesRemote(ctx, c) {
			return remote.Handle(ctx, c, next)
		}
		return local.Handle(ctx, c, next)
	})
}

func goesRemote(ctx context.Context, c *xli.Command) bool {
	root := stateFrom(ctx)
	cfg, cfgErr := settings.Load(root)
	if endpoint := inheritedFlag(c, "endpoint"); endpoint != "" {
		// Naming this machine is not going anywhere.
		e, err := selectedEndpoint(cfg, root, endpoint)
		return err != nil || e.Scheme != "local"
	}
	project, session := connectionNames(c)
	for _, name := range []string{project, session} {
		if source, _ := multiclient.Split(name); source != "" {
			return true
		}
	}
	return !hasLocalInstallation(root) && cfgErr == nil && cfg.Connections != nil
}

type agentParser struct{ flg.StringParser }

func (agentParser) Parse(v string) (string, error) {
	if v != "claude" && v != "codex" {
		return "", fmt.Errorf("agent must be claude or codex")
	}
	return v, nil
}

type decisionParser struct{ flg.StringParser }

func (decisionParser) Parse(v string) (string, error) {
	if v != "allow" && v != "deny" {
		return "", fmt.Errorf("decision must be allow or deny")
	}
	return v, nil
}

func agentFlag(value string) *flg.Base[string, agentParser] {
	f := &flg.Base[string, agentParser]{Name: "agent", Brief: "Agent: claude or codex (selected Account / existing session when omitted)", Default: ptr(value)}
	f.Handler = flg.OnTab[string](func(_ context.Context, t tab.Tab) error { t.Value("claude"); t.Value("codex"); return nil })
	return f
}

func agentArg() *arg.Mono[string, agentParser] {
	a := &arg.Mono[string, agentParser]{Name: "AGENT", Brief: "Required agent: claude or codex"}
	a.Handler = arg.OnTab[string](func(_ context.Context, t tab.Tab) error { t.Value("claude"); t.Value("codex"); return nil })
	return a
}

func newRoot(state string) *xli.Command {
	root := &xli.Command{Name: "cxz", Brief: "Persistent coding-agent sessions in owned devcontainers",
		Synop: "Flags precede positional arguments: cxz account add codex work; cxz session new --account work .\nWithout a command, cxz lists the sessions; cxz chat SESSION opens one. Ctrl-D leaves a\nconversation and its agent keeps running; cxz session stop ends the agent.\nUse --format json on data commands for scripts. Foreign containers are never adopted.",
		Flags: append(remoteFlags(), stringFlag("state", "Private client/runtime state directory", state), &flg.Switch{Name: "exit-on-error", Alias: 'x', Brief: "Return errors immediately without interactive error recovery", Default: ptr(false)}),
		Handler: xli.Chain(xli.On(mode.Run, func(ctx context.Context, c *xli.Command, next xli.Next) error {
			if err := validateInvocation(c); err != nil {
				return err
			}
			path, err := filepath.Abs(flg.MustGet[string](c, "state"))
			if err != nil {
				return err
			}
			return next(context.WithValue(ctx, stateKey{}, path))
		}), rootHandler(withConnection)),
	}
	root.Commands = xli.Commands{
		exposeCommand(),
		{Name: "terminal-info", Brief: "Print local terminal environment and color palette", Flags: flg.Flags{switchFlag("plain", "Print environment and palette codes without interactive UI")}, Handler: onRun(func(ctx context.Context, c *xli.Command) error {
			return tui.RunTerminalInfo(ctx, c.ReadCloser, c.Writer, true)
		})},
		{Name: "install", Brief: "Start background Docker manager", Flags: flg.Flags{stringFlag("workspace-root", "Engine-visible workspace root", ""), stringFlag("image", "Manager image (default: build from this binary)", ""), switchFlag("recreate", "Replace owned manager, preserving data")}, Handler: onRun(func(ctx context.Context, c *xli.Command) error {
			return installer.Install(ctx, stateFrom(ctx), flg.MustGet[string](c, "workspace-root"), flg.MustGet[string](c, "image"), flg.MustGet[bool](c, "recreate"), c.ErrWriter)
		})},
		{Name: "uninstall", Brief: "Remove manager; retain projects and volumes", Handler: onRun(func(ctx context.Context, _ *xli.Command) error { return installer.Uninstall(ctx, stateFrom(ctx)) })},
		{Name: "serve", Brief: "Run foreground development server", Flags: flg.Flags{stringFlag("agent", "Claude executable (not Account agent selection)", "claude")}, Handler: onRun(serveCommand)},
	}
	for _, name := range []string{"up", "new", "recreate", "remove"} {
		root.Commands = append(root.Commands, newProjectCommand(name))
	}
	root.Commands = append(root.Commands, projectMetadataCommands(), projectContainerCommands())
	root.Commands = append(root.Commands, devcontainerCommand(), webCommand(), internalWebCommand(), connectionCommand(), authCommand(), hubCommand(), conversationCommand(), chatCommand())
	root.Commands = append(root.Commands, pkiInternalCommands()...)
	root.Commands = append(root.Commands, githubCommands(), gitconfigCommands())
	root.Commands = append(root.Commands, accountCommands())
	root.Commands = append(root.Commands, accountInternalCommands()...)
	root.Commands = append(root.Commands, aiInternalCommands()...)
	for _, name := range []string{"shell", "exec"} {
		c := &xli.Command{Name: name, Brief: map[string]string{"shell": "Open project shell", "exec": "Execute command inside project"}[name], Args: arg.Args{projectArg("PROJECT", false), &arg.Remains{Name: "COMMAND", Optional: name == "shell"}}, Handler: withClient(projectExec)}
		root.Commands = append(root.Commands, c)
	}
	for _, name := range []string{"projects", "get", "send", "cancel", "reply", "interrupt", "resume", "stop", "events", "_new-local"} {
		root.Commands = append(root.Commands, newSessionCommand(name))
	}
	root.Commands = append(root.Commands, internalCommands()...)
	root.Commands = append(root.Commands, aiCommand(), mcpCommand(), skillCommand(), settingsCommand(), editCommand(), dockerCommand(), doctorCommand(), logsCommand(), diagCommand())
	root.Commands = append(root.Commands, purgeCommand(), selfUpdateCommand(), useCommand())
	root.Commands = append(root.Commands, releaseCommands()...)
	root.Commands = append(root.Commands, xli.NewCmdCompletion())
	refuseOnKubernetes(root)
	for _, c := range root.Commands {
		switch c.Name {
		case "install", "uninstall", "purge", "use", "self-update", "expose", "update", "rollback", "logs", "doctor", "serve":
			guardHere(c)
		case "web", "diag":
			// Of themselves they only print what they have.
			for _, sub := range c.Commands {
				guardHere(sub)
			}
		case "config":
			// The rest are this client's own preferences.
			guardHere(c.Commands.Get("files"))
		case "edit":
			guardEdit(c)
		}
	}
	reorganizeCommands(root)
	bindProjectCompletions(root)
	bindSessionCompletions(root)
	bindErrorFlags(root)
	return root
}

func serveCommand(ctx context.Context, c *xli.Command) error {
	bin := flg.MustGet[string](c, "agent")
	if os.Getenv("CXZ_OWNER") == "" {
		var err error
		bin, err = exec.LookPath(bin)
		if err != nil {
			return err
		}
		bin, err = filepath.Abs(bin)
		if err != nil {
			return err
		}
	}
	return server.Run(ctx, stateFrom(ctx), bin, "")
}

func internalCommands() xli.Commands {
	makeCmd := func(name string, args arg.Args, fn commandFunc) *xli.Command {
		return &xli.Command{Name: name, Category: "Internal runtime", Brief: "Internal process entrypoint", Args: args, Handler: onRun(fn)}
	}
	return xli.Commands{
		makeCmd("_editor-installed", nil, func(ctx context.Context, c *xli.Command) error {
			if !editor.Installed() {
				return fmt.Errorf("browser editor not installed")
			}
			return nil
		}),
		makeCmd("_editor-install", nil, func(ctx context.Context, c *xli.Command) error { return editor.Install(ctx, c.ReadCloser) }),
		makeCmd("_editor-start", arg.Args{stringArg("PROJECT", false), stringArg("WORKSPACE", false)}, func(ctx context.Context, c *xli.Command) error {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return editor.Start(ctx, arg.MustGet[string](c, "PROJECT"), arg.MustGet[string](c, "WORKSPACE"), c.Writer)
		}),
		makeCmd("_editor-tunnel", nil, func(ctx context.Context, c *xli.Command) error { return editor.Tunnel(ctx, c.ReadCloser, c.Writer) }),
		makeCmd("_connect", nil, func(ctx context.Context, c *xli.Command) error {
			return transport.ConnectBridge(ctx, stateFrom(ctx), c.ReadCloser, c.Writer)
		}),
		makeCmd("_ready", nil, func(ctx context.Context, _ *xli.Command) error {
			conn, err := server.Dial(stateFrom(ctx))
			if err != nil {
				return err
			}
			defer conn.Close()
			q, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			_, err = resourceclient.New(conn).List(q, &api.Empty{})
			return err
		}),
		makeCmd("wisp", nil, func(ctx context.Context, _ *xli.Command) error { return wisp.Serve(os.Stdin, os.Stdout) }),
		makeCmd("_memory-resource", nil, func(ctx context.Context, _ *xli.Command) error {
			return server.ServeMemory(ctx, stateFrom(ctx), os.Stdin, os.Stdout)
		}),
		makeCmd("_memory-copy", nil, func(ctx context.Context, _ *xli.Command) error {
			return memoryview.ServeCopy(ctx, stateFrom(ctx), "/cxz/target/data", os.Stdin, os.Stdout)
		}),
		makeCmd("_memory-read", nil, func(ctx context.Context, _ *xli.Command) error {
			return memoryview.Serve(ctx, stateFrom(ctx), os.Stdin, os.Stdout)
		}),
		makeCmd("_mcp-bridge", arg.Args{stringArg("SESSION", false), stringArg("SERVER", false)}, func(ctx context.Context, c *xli.Command) error {
			return mcpruntime.Bridge(ctx, stateFrom(ctx), arg.MustGet[string](c, "SESSION"), arg.MustGet[string](c, "SERVER"), os.Stdin, os.Stdout)
		}),
		makeCmd("_boot", nil, func(ctx context.Context, _ *xli.Command) error { return workspace.Boot(stateFrom(ctx)) }),
		makeCmd("_bridge", nil, func(ctx context.Context, _ *xli.Command) error { return transport.Bridge(stateFrom(ctx)) }),
		makeCmd("_web-bridge", nil, func(ctx context.Context, _ *xli.Command) error { return transport.WebBridge(stateFrom(ctx)) }),
		makeCmd("_connect-http", nil, func(ctx context.Context, c *xli.Command) error {
			return transport.ConnectHTTPBridge(ctx, stateFrom(ctx), c.ReadCloser, c.Writer)
		}),
		makeCmd("_project", nil, func(ctx context.Context, _ *xli.Command) error {
			r, err := workspace.LoadRuntime(stateFrom(ctx))
			if err != nil {
				return err
			}
			os.Setenv("CXZ_PROJECT_ID", r.ProjectID)
			os.Setenv("CXZ_STATE", stateFrom(ctx))
			return server.Run(ctx, stateFrom(ctx), r.Claude, "")
		}),
		makeCmd("_supervise", arg.Args{stringArg("SESSION", false)}, func(ctx context.Context, c *xli.Command) error {
			return supervisor.Run(ctx, stateFrom(ctx), arg.MustGet[string](c, "SESSION"))
		}),
		makeCmd("_guard", arg.Args{stringArg("PID", false)}, func(_ context.Context, c *xli.Command) error { return supervisor.Guard(arg.MustGet[string](c, "PID")) }),
	}
}

func newSessionCommand(name string) *xli.Command {
	c := &xli.Command{Name: name, Brief: map[string]string{"projects": "List owned and foreign projects as JSON", "get": "Get session status", "send": "Send one message", "cancel": "Take back the message waiting to be sent", "reply": "Answer a pending approval/question", "interrupt": "Interrupt active turn", "resume": "Explicitly resume session", "stop": "Terminate session agent", "events": "Stream journal events", "_new-local": "Internal local integration entrypoint"}[name], Handler: withConnection(sessionCommand)}
	if name == "_new-local" {
		c.Category = "Internal runtime"
		c.Args = arg.Args{stringArg("ACCOUNT", false), stringArg("WORKSPACE", false), stringArg("TITLE", true)}
		c.Handler = withClient(sessionCommand)
		return c
	}
	if name != "projects" {
		c.Args = arg.Args{stringArg("SESSION", false)}
	}
	switch name {
	case "send":
		c.Args = append(c.Args, stringArg("TEXT", false))
	case "reply":
		decision := &arg.Mono[string, decisionParser]{Name: "DECISION"}
		decision.Handler = arg.OnTab[string](func(_ context.Context, t tab.Tab) error { t.Value("allow"); t.Value("deny"); return nil })
		c.Args = append(c.Args, stringArg("REQUEST", false), decision, stringArg("ANSWERS_JSON", true))
	case "events":
		c.Args = append(c.Args, &arg.Uint64{Name: "AFTER_SEQ", Optional: true, Default: ptr(uint64(0))})
	}
	return c
}

// followEvents hands on a session's journal as it grows. A hub ends a stream
// with the token it was opened with, and one that was renewed since goes on from
// the last event.
func followEvents(ctx context.Context, client api.SessionsClient, id string, after uint64, each func(*api.Event) error) error {
	var again pdcmd.Reopening
	for {
		opened, received := time.Now(), 0
		stream, err := client.Watch(ctx, &api.WatchRequest{SessionId: id, AfterSeq: after})
		for err == nil {
			var v *api.Event
			if v, err = stream.Recv(); err != nil {
				break
			}
			received++
			// A heartbeat is the stream saying it is alive, not a record. It is
			// not printed: this command's output is the journal.
			if v.GetHeartbeat() {
				continue
			}
			if e := each(v); e != nil {
				return e
			}
			after = v.GetSeq()
		}
		if ctx.Err() != nil {
			return nil
		}
		if pderr.ReasonOf(err) != pderr.CredentialExpired {
			return err
		}
		wait, ok := again.After(pdcmd.Opening{Err: err, Received: received, Lasted: time.Since(opened)})
		if !ok {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}

func sessionCommand(ctx context.Context, client api.SessionsClient, c *xli.Command) error {
	call, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var result any
	var err error
	switch c.Name {
	case "ls": // cxz project ls
		result, err = client.Projects(call, &api.Empty{})
	case "_new-local":
		path, e := filepath.Abs(arg.MustGet[string](c, "WORKSPACE"))
		if e != nil {
			return e
		}
		result, err = client.Create(call, &api.CreateRequest{Workspace: path, Title: arg.MustGet[string](c, "TITLE"), ClientId: core.ID(), Account: arg.MustGet[string](c, "ACCOUNT")})
	case "events":
		_, id := multiclient.Split(arg.MustGet[string](c, "SESSION"))
		return followEvents(ctx, client, id, arg.MustGet[uint64](c, "AFTER_SEQ"), func(v *api.Event) error { return writeOutput(c, v) })
	default:
		_, id := multiclient.Split(arg.MustGet[string](c, "SESSION"))
		s, e := client.Get(call, &api.SessionRef{Id: id})
		if e != nil {
			return e
		}
		control := &api.Control{SessionId: id, RunId: s.RunId, ClientId: core.ID()}
		switch c.Name {
		case "get":
			result = s
		case "send":
			result, err = client.Send(call, &api.Input{SessionId: id, RunId: s.RunId, ClientId: control.ClientId, Text: arg.MustGet[string](c, "TEXT")})
		case "cancel":
			result, err = client.Send(call, &api.Input{SessionId: id, RunId: s.RunId, ClientId: control.ClientId, Cancel: true})
		case "reply":
			result, err = client.Reply(call, &api.Answer{SessionId: id, RunId: s.RunId, ClientId: control.ClientId, RequestId: arg.MustGet[string](c, "REQUEST"), Allow: arg.MustGet[string](c, "DECISION") == "allow", AnswersJson: arg.MustGet[string](c, "ANSWERS_JSON")})
		case "interrupt":
			result, err = client.Interrupt(call, control)
		case "resume":
			result, err = resumeSession(ctx, client, c, s, control)
		case "stop":
			result, err = client.Stop(call, control)
		}
	}
	if err != nil {
		return err
	}
	if c.Name == "_new-local" {
		return writeJSON(c.Writer, result)
	}
	return writeOutput(c, result)
}
