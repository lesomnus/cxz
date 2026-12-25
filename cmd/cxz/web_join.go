//go:build !windows

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/webconfig"
	"github.com/lesomnus/cxz/internal/webui"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"golang.org/x/term"
)

// hubTokenName is the attach credential's file in the client state directory.
const hubTokenName = "web-hub-token"

func webJoinCommand() *xli.Command {
	return &xli.Command{Name: "join", Brief: "Attach this installation's gateway to a hub, with a join token from it", Args: arg.Args{stringArg("HUB_ORIGIN", false)}, Flags: flg.Flags{
		stringFlag("config", "Web JSON settings (default: STATE/web.json)", ""),
		stringFlag("token", "Join token. It works once and for minutes, so a command line may carry it; read from stdin when neither this nor --token-file is given", ""),
		stringFlag("token-file", "File holding the join token", ""),
		stringFlag("hub-ca-file", "CA certificate PEM verifying a hub with a private certificate", ""),
		switchFlag("print", "Write only the attach credential to stdout and change nothing here, such as for a Kubernetes Secret"),
	}, Handler: onRun(webJoin)}
}

func webJoin(ctx context.Context, c *xli.Command) error {
	origin, err := url.Parse(arg.MustGet[string](c, "HUB_ORIGIN"))
	if err != nil {
		return fmt.Errorf("hub must be https://host[:port]")
	}
	if err = webui.ValidateHub(origin); err != nil {
		return err
	}
	origin.Path = ""
	caFile := flg.MustGet[string](c, "hub-ca-file")
	if caFile != "" {
		if caFile, err = filepath.Abs(caFile); err != nil {
			return err
		}
	}
	verify, err := webconfig.HubTLS(caFile)
	if err != nil {
		return err
	}
	only := flg.MustGet[bool](c, "print")
	root := stateFrom(ctx)
	// Everything that can be found wrong here is found before the exchange: the
	// token works once.
	var path string
	if !only {
		if _, path, err = loadWebConfig(ctx, c); err != nil {
			return err
		}
		if err = os.MkdirAll(root, 0700); err != nil {
			return err
		}
	}
	token, err := joinToken(c)
	if err != nil {
		return err
	}
	joined, err := attach.Target{Origin: origin, Token: token, TLS: verify}.Join(ctx)
	if errors.Is(err, attach.ErrJoinRefused) {
		return fmt.Errorf("%w; ask %s for another", err, origin)
	}
	if errors.Is(err, attach.ErrHubUntrusted) {
		if caFile != "" {
			return fmt.Errorf("%w; it is not the one in --hub-ca-file %s", err, caFile)
		}
		return fmt.Errorf("%w; for a private CA, give its certificate with --hub-ca-file FILE. The join token was not used", err)
	}
	if err != nil {
		return err
	}
	if only {
		_, err = fmt.Fprintln(c.Writer, joined.Token)
		return err
	}

	tokenFile := filepath.Join(root, hubTokenName)
	if err = core.WriteFile(tokenFile, []byte(joined.Token+"\n")); err != nil {
		return fmt.Errorf("joined, but the credential could not be saved; take a new join token and try again: %w", err)
	}
	if path == "" {
		_, created, err := webconfig.Generate(root)
		if err != nil {
			return err
		}
		for _, file := range created {
			fmt.Fprintf(c.ErrWriter, "Generated %s\n", file)
		}
		path = webconfig.DefaultPath(root)
	}
	// Named relatively beside a configuration in the state directory, as the
	// access token is, so that the two move together.
	named := tokenFile
	if dir, err := filepath.Abs(filepath.Dir(path)); err == nil {
		if state, err := filepath.Abs(root); err == nil {
			if named = filepath.Join(state, hubTokenName); dir == state {
				named = hubTokenName
			}
		}
	}
	if err = webconfig.SetHub(path, webconfig.Hub{Origin: origin.String(), TokenFile: named, CAFile: caFile}); err != nil {
		return fmt.Errorf("joined, with the credential in %s, but %s could not be changed: %w", tokenFile, path, err)
	}
	fmt.Fprintf(c.Writer, "Joined %s as %s (%s); %s names it\nRun cxz web up to attach\n", origin, joined.Name, joined.ID, path)
	return nil
}

func joinToken(c *xli.Command) (string, error) {
	token, file := flg.MustGet[string](c, "token"), flg.MustGet[string](c, "token-file")
	var err error
	switch {
	case token != "" && file != "":
		return "", fmt.Errorf("give --token or --token-file, not both")
	case token != "":
	case file != "":
		var f *os.File
		if f, err = os.Open(file); err != nil {
			return "", err
		}
		defer f.Close()
		token, err = readJoinToken(f)
	default:
		if term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Fprint(c.ErrWriter, "Join token: ")
		}
		token, err = readJoinToken(c.ReadCloser)
	}
	if err != nil {
		return "", err
	}
	if token = strings.TrimSpace(token); token == "" || strings.ContainsAny(token, " \t\r\n\x00") {
		return "", fmt.Errorf("a join token is one word, as the hub showed it")
	}
	return token, nil
}

// readJoinToken takes one line, so that a terminal needs no end of file.
func readJoinToken(r io.Reader) (string, error) {
	line, err := bufio.NewReader(io.LimitReader(r, 4096)).ReadString('\n')
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return line, err
}
