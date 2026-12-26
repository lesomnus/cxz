package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/connectioncatalog"
	"github.com/lesomnus/cxz/internal/hubclient"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/internal/tui"
	"github.com/lesomnus/cxz/internal/versionpin"
	"github.com/lesomnus/xli/flg"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func remoteFlags() flg.Flags {
	return flg.Flags{
		&flg.String{Name: "endpoint", Brief: "Remote connection name or endpoint (or CXZ_ENDPOINT)", Default: remoteDefault(os.Getenv("CXZ_ENDPOINT"))},
		&flg.String{Name: "token-file", Brief: "TCP bearer token file (or CXZ_TOKEN_FILE)", Default: remoteDefault(os.Getenv("CXZ_TOKEN_FILE"))},
		&flg.String{Name: "session", Brief: "Open this session's conversation, as cxz chat does: ID, alias or CONNECTION::SESSION", Default: remoteDefault("")},
		&flg.Switch{Name: "no-enroll", Brief: "Do not obtain or renew a client certificate over an SSH connection", Default: remoteSwitch(false)},
	}
}
func remoteDefault(v string) *string { return &v }
func remoteSwitch(v bool) *bool      { return &v }

type remoteOptions struct {
	endpoint, tokenFile, session string
	// noEnroll keeps this invocation from obtaining or renewing a certificate
	// over ssh. The automatic path writes durable credentials on a host, so
	// there has to be a way to say no without editing configuration.
	noEnroll bool
	// locate looks for a session named without a connection in all of them,
	// where it would otherwise be the default connection's.
	locate bool
}

func runRemote(ctx context.Context, state string, o remoteOptions) error {
	state, err := filepath.Abs(state)
	if err != nil {
		return err
	}
	endpoint, tokenFile, session := o.endpoint, o.tokenFile, o.session
	ctx = versionpin.WithClient(ctx, state)
	cfg, err := settings.Load(state)
	if err != nil {
		return err
	}
	if cfg.Connections != nil {
		if endpoint == "" {
			return runConfigured(ctx, state, cfg, "", session, o)
		}
		// A configured connection can be named or addressed by its catalog id,
		// which is the same rule the browser applies to a /c/ path segment. A
		// name is what a person reads and may be anything settings.jsonc
		// allows; the id is what survives being put in an address.
		items, err := connectioncatalog.Settings{Config: cfg, State: state}.List(ctx)
		if err != nil {
			return err
		}
		if found := connectioncatalog.Resolve(items, endpoint); found != nil {
			return runConfigured(ctx, state, cfg, found.GetName(), session, o)
		}
	}
	if endpoint == "" {
		return fmt.Errorf("remote endpoint required: cxz --endpoint ssh://user@host (or set CXZ_ENDPOINT)")
	}
	e, err := transport.ParseEndpoint(endpoint)
	if err != nil {
		return err
	}
	token := ""
	if e.Scheme == "tcp" {
		token, err = transport.ReadToken(tokenFile)
		if err != nil {
			return err
		}
	}
	conn, err := dialConnection(state, endpoint, token)
	if err != nil {
		return err
	}
	defer conn.Close()
	client := resourceclient.New(conn, transport.AttachmentClient(state, e, transport.Credential{Token: token}))
	defer client.Close()
	check, cancel := context.WithTimeout(ctx, 15*time.Second)
	_, err = client.List(check, &api.Empty{})
	cancel()
	if err != nil {
		return fmt.Errorf("connect to remote cxz: %w", err)
	}
	ctx = settings.With(ctx, cfg)
	ctx = tui.WithRecordingDirectory(ctx, filepath.Join(state, "recordings"))
	ctx = transport.WithScheme(ctx, e.Scheme)
	if e.Scheme == "ssh" || e.Scheme == "tcp" || e.Scheme == "hub" {
		ctx = transport.WithRemote(ctx)
	}
	return openConversation(ctx, client, session)
}

// local:// follows the installation descriptor, since an installed manager's
// socket is inside Docker rather than necessarily exposed on the host.
// hub:// goes by the login this client keeps for the hub.
func dialConnection(state, endpoint, token string) (clientConnection, error) {
	e, err := transport.ParseEndpoint(endpoint)
	if err != nil {
		return nil, err
	}
	if e.Scheme == "local" {
		if e.Address != "" {
			state = e.Address
		}
		return transport.Dial(state)
	}
	if e.Scheme == "hub" {
		login, err := hubclient.Find(state, e.Address)
		if err != nil {
			return nil, err
		}
		return login.Dial(e.Node)
	}
	return transport.DialEndpoint(endpoint, token, nil)
}
func configuredSources(ctx context.Context, state string, cfg settings.Config, o remoteOptions, out io.Writer) []multiclient.Source {
	var sources []multiclient.Source
	for _, name := range cfg.Connections.Names() {
		name, entry := name, cfg.Connections.Entries[name]
		endpoint, _ := transport.ParseEndpoint(entry.Resolve(state).Target)
		open := func() (api.SessionsClient, io.Closer, error) {
			v, err := openConnection(ctx, state, name, entry, !o.noEnroll, out)
			if err != nil {
				return nil, nil, err
			}
			// File bodies go where the calls went, with the credential the calls
			// used. An enrolled SSH entry reaches a relay rather than ssh, and
			// the address it reached is the one openConnection resolved.
			client := resourceclient.New(v.Conn, transport.AttachmentClient(state, v.Data, v.Cred))
			return client, uploadConnection{clientConnection: v.Conn, client: client}, nil
		}
		// The scheme is what this client will use, decided from what it holds
		// rather than from the target alone, so an enrolled ssh connection is
		// reported as the mtls connection it becomes. A connection that falls
		// back to ssh at dial time keeps saying mtls, which changes nothing it
		// is consulted for: both are confidential links.
		scheme, _ := connectionTransport(state, name, entry.Resolve(state).Target)
		if scheme == "" {
			scheme = endpoint.Scheme
		}
		sources = append(sources, multiclient.Source{Name: name, Scheme: scheme, Remote: scheme == "ssh" || scheme == "tcp" || scheme == "mtls" || scheme == "hub", Open: open})
	}
	return sources
}

type uploadConnection struct {
	clientConnection
	client *resourceclient.Client
}

func (c uploadConnection) Close() error { c.client.Close(); return c.clientConnection.Close() }
func runConfigured(ctx context.Context, state string, cfg settings.Config, selected, session string, o remoteOptions) error {
	if selected == "" {
		selected = cfg.Connections.DefaultName()
	}
	sources := configuredSources(ctx, state, cfg, o, os.Stderr)
	if !o.locate {
		if !strings.Contains(session, "::") {
			session = multiclient.Scope(selected, session)
		}
		// The conversation is with one session, so only its connection is opened.
		name, _ := multiclient.Split(session)
		sources = slices.DeleteFunc(sources, func(s multiclient.Source) bool { return s.Name != name })
	}
	client := multiclient.New(ctx, sources, selected)
	defer client.Close()
	ctx = settings.With(ctx, cfg)
	ctx = tui.WithRecordingDirectory(ctx, filepath.Join(state, "recordings"))
	if o.locate {
		var err error
		if session, err = locateSession(ctx, client, selected, cfg.Connections.Names(), session); err != nil {
			return err
		}
	}
	err := openConversation(ctx, client, session)
	if status.Code(err) == codes.Unavailable {
		// Why it could not be reached is known to the connection, not the call.
		if reason := client.ConnectionError(session); reason != "" {
			return errors.New(reason)
		}
	}
	return err
}
