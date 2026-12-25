package main

import (
	"context"
	"fmt"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/flg"
	"io"
	"path/filepath"
	"runtime"
)

// inheritedFlag reads a flag from whichever ancestor declares it. The connection
// flags live on the root command, and reading them off the subcommand instead
// panics rather than falling back, so the walk has to stop where the flag is
// actually defined rather than where the value happens to be set.
func inheritedFlag(c *xli.Command, name string) string {
	for cur := c; cur != nil; {
		if cur.GetFlags().Get(name) != nil {
			return flg.MustGet[string](cur, name)
		}
		if !cur.HasParent() {
			return ""
		}
		cur = cur.Parent()
	}
	return ""
}

// stateDirectory is the root command's --state. It is read there rather than by
// [inheritedFlag] because a subcommand may filter by a --state of its own.
func stateDirectory(c *xli.Command) (string, error) {
	for c.HasParent() {
		c = c.Parent()
	}
	return filepath.Abs(flg.MustGet[string](c, "state"))
}

// configConnect picks the connection a project belongs to, so a command that
// names a project reaches the installation holding it rather than the default.
// project and session are rewritten to the names that connection knows.
func configConnect(ctx context.Context, c *xli.Command, project, session *string) (api.SessionsClient, func(), error) {
	root, e := stateDirectory(c)
	if e != nil {
		return nil, nil, e
	}
	cfg, e := settings.Load(root)
	if e != nil {
		return nil, nil, e
	}
	selected := inheritedFlag(c, "endpoint")
	tokenFile := inheritedFlag(c, "token-file")
	projectSource, projectName := multiclient.Split(*project)
	sessionSource, sessionName := multiclient.Split(*session)
	switch {
	case projectSource != "":
		selected = projectSource
	case sessionSource != "" && *project == "":
		selected = sessionSource
	}
	if selected == "" && cfg.Connections != nil {
		selected = cfg.Connections.DefaultName()
	}
	if sessionSource != "" && sessionSource != selected {
		return nil, nil, fmt.Errorf("project and session belong to different connections")
	}
	if source := projectSource + sessionSource; source != "" {
		if cfg.Connections == nil || cfg.Connections.Entries[selected].Target == "" {
			return nil, nil, fmt.Errorf("unknown connection %q; use cxz connection ls", selected)
		}
	}
	*project, *session = projectName, sessionName
	endpoint := selected
	if cfg.Connections != nil {
		if entry, ok := cfg.Connections.Entries[selected]; ok {
			v := entry.Resolve(root)
			endpoint = v.Target
			tokenFile = v.TokenFile
			// Its certificate is kept under the connection's name.
			if e, _ := transport.ParseEndpoint(endpoint); e.Scheme == "mtls" {
				reached, err := openConnection(ctx, root, selected, entry, false, io.Discard)
				if err != nil {
					return nil, nil, err
				}
				return resourceclient.New(reached.Conn), func() { reached.Conn.Close() }, nil
			}
		}
	}
	if endpoint == "" {
		if runtime.GOOS == "windows" {
			return nil, nil, fmt.Errorf("remote endpoint required")
		}
		endpoint = "local://"
	}
	parsed, e := transport.ParseEndpoint(endpoint)
	if e != nil {
		return nil, nil, e
	}
	token := ""
	if parsed.Scheme == "tcp" {
		token, e = transport.ReadToken(tokenFile)
		if e != nil {
			return nil, nil, e
		}
	}
	conn, e := dialConnection(root, endpoint, token)
	if e != nil {
		return nil, nil, e
	}
	return resourceclient.New(conn), func() { conn.Close() }, nil
}

// selectedEndpoint is where the endpoint somebody gave leads: a configured
// connection by name, or an address.
func selectedEndpoint(cfg settings.Config, state, selected string) (transport.Endpoint, error) {
	if cfg.Connections != nil {
		if entry, ok := cfg.Connections.Entries[selected]; ok {
			selected = entry.Resolve(state).Target
		}
	}
	return transport.ParseEndpoint(selected)
}
