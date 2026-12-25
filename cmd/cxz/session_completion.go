package main

import (
	"context"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/enroll"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"github.com/lesomnus/xli/tab"
)

// bindSessionCompletions offers the sessions a command would find by a bare
// name, wherever that is.
func bindSessionCompletions(root *xli.Command) {
	handler := arg.OnTab[string](func(ctx context.Context, t tab.Tab) error {
		ctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		client, closeClient := completionClient(ctx, root)
		if client == nil {
			return nil
		}
		defer closeClient()
		list, err := client.List(ctx, &api.Empty{})
		if err != nil {
			return nil
		}
		for _, s := range list.Sessions {
			var parts []string
			for _, v := range []string{s.Title, s.ProjectName, s.State} {
				if v != "" {
					parts = append(parts, tsvCell(v))
				}
			}
			desc := strings.Join(parts, " · ")
			if s.Alias != "" {
				t.ValueD(s.Alias, desc)
			}
			t.ValueD(s.Id, desc)
		}
		return nil
	})
	var walk func(*xli.Command)
	walk = func(c *xli.Command) {
		if strings.HasPrefix(c.Name, "_") {
			return
		}
		for _, a := range c.Args {
			if v, ok := a.(*arg.String); ok && v.Name == "SESSION" {
				v.Handler = handler
			}
		}
		for _, child := range c.Commands {
			walk(child)
		}
	}
	walk(root)
}

// completionClient connects where a command naming no connection would, or not
// at all: completion may not start ssh, which could stop to ask for a password
// in the middle of a line, and has nowhere to say what went wrong.
func completionClient(ctx context.Context, root *xli.Command) (*resourceclient.Client, func()) {
	state := flg.MustGet[string](root, "state")
	if state == "" {
		return nil, nil
	}
	state, err := filepath.Abs(state)
	if err != nil {
		return nil, nil
	}
	endpoint := flg.MustGet[string](root, "endpoint")
	if endpoint == "" && hasLocalInstallation(state) {
		client, closeClient, err := connectLocal(state)
		if err != nil {
			return nil, nil
		}
		return client, closeClient
	}
	cfg, err := settings.Load(state)
	if err != nil {
		return nil, nil
	}
	if endpoint == "" && cfg.Connections != nil {
		endpoint = cfg.Connections.DefaultName()
	}
	entry, named := cfg.Connections.Entry(endpoint)
	if !named {
		token := flg.MustGet[string](root, "token-file")
		if token != "" {
			// A connection's is relative to the state directory; a flag's is not.
			if token, err = filepath.Abs(token); err != nil {
				return nil, nil
			}
		}
		entry = settings.Connection{Target: endpoint, TokenFile: token}
	}
	target, err := transport.ParseEndpoint(entry.Resolve(state).Target)
	if err != nil {
		return nil, nil
	}
	var conn clientConnection
	if target.Scheme == "ssh" {
		// An enrolled connection carries its calls over mutual TLS instead.
		stored, ok, err := enroll.Load(state, endpoint)
		if !named || err != nil || !ok || !stored.Usable() {
			return nil, nil
		}
		if conn, err = transport.DialMutual(address(stored, target), stored.Identity); err != nil {
			return nil, nil
		}
	} else {
		v, err := openConnection(ctx, state, endpoint, entry, false, io.Discard)
		if err != nil {
			return nil, nil
		}
		conn = v.Conn
	}
	return resourceclient.New(conn), func() { conn.Close() }
}
