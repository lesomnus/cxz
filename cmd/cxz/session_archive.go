//go:build !windows

package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/charmbracelet/x/term"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"github.com/lesomnus/xli/tab"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const archiveSuffix = ".cxz-session"

func sessionExportCommand() *xli.Command {
	c := &xli.Command{
		Name: "export", Brief: "Write a session's conversation to a file another installation can import",
		Synop: "The session has to be settled: no turn running, nothing waiting to be answered or sent.\n" +
			"It is copied, not moved; erase it here once the copy is confirmed.\n\n" +
			"The file holds the conversation and the provider's transcript, and no login.\n" +
			"Sessions of Kubernetes projects cannot be exported yet.",
		Flags: flg.Flags{
			&flg.String{Name: "output", Alias: 'o', Brief: "File to write, or - for standard output (default: ./SESSION" + archiveSuffix + ")", Default: ptr("")},
			switchFlag("force", "Replace the file if it exists"),
		},
		Args: arg.Args{stringArg("SESSION", false)},
	}
	c.Handler = onRun(sessionExport)
	return c
}

func sessionImportCommand() *xli.Command {
	file := stringArg("FILE", false)
	file.Handler = arg.OnTab[string](func(_ context.Context, t tab.Tab) error { t.Files(""); return nil })
	c := &xli.Command{
		Name: "import", Brief: "Make a new session in a project from an exported file",
		Synop: "FILE is what cxz session export wrote, or - for standard input. The new session is\n" +
			"stopped; log its account in, then resume it. It continues under this installation's\n" +
			"account, and whether a provider accepts another account resuming a transcript is\n" +
			"untested.\n\n" +
			"The project has to be running. Kubernetes projects cannot take an import yet.",
		Flags: flg.Flags{
			stringFlag("project", "Required: project ID, path, alias or name to import into", ""),
			stringFlag("account", "Registered account to continue under (default: the one it ran on, registered here if missing)", ""),
			stringFlag("name", "Session title (default: the exported one)", ""),
			stringFlag("alias", "Session alias (generated when omitted)", ""),
		},
		Args: arg.Args{file},
	}
	c.Handler = onRun(sessionImport)
	return c
}

func sessionExport(ctx context.Context, c *xli.Command) error {
	output := flg.MustGet[string](c, "output")
	force := flg.MustGet[bool](c, "force")
	if output == "-" {
		if f, ok := c.Writer.(*os.File); ok && term.IsTerminal(f.Fd()) {
			return fmt.Errorf("refusing to write an archive to a terminal; redirect it or name a file with -o")
		}
	} else if output != "" {
		// Before connecting: a large conversation should not be read out of the
		// other side only to find that there is nowhere to put it.
		if err := mayWrite(output, force); err != nil {
			return err
		}
	}
	session, project := arg.MustGet[string](c, "SESSION"), ""
	connected, closeClient, err := configConnect(ctx, c, &project, &session)
	if err != nil {
		return err
	}
	defer closeClient()
	client := connected.(*resourceclient.Client)

	if output == "-" {
		w := sessionarchive.NewFileWriter(c.Writer)
		if err = client.ExportSession(ctx, session, w.Write); err != nil {
			return err
		}
		return w.Close()
	}

	// Nothing is created until the first frame has arrived, which is also when
	// SESSION is known to be a session's handle and so fit to name a file with.
	var file *os.File
	var w *sessionarchive.FileWriter
	defer func() {
		if file != nil {
			file.Close()
			os.Remove(file.Name())
		}
	}()
	err = client.ExportSession(ctx, session, func(frame *resource.Archive) error {
		if file == nil {
			if output == "" {
				output = filepath.Base(session) + archiveSuffix
				if err := mayWrite(output, force); err != nil {
					return err
				}
			}
			// Beside the file it becomes, so that taking its place is a rename.
			f, err := os.CreateTemp(filepath.Dir(output), ".cxz-export-*")
			if err != nil {
				return err
			}
			file, w = f, sessionarchive.NewFileWriter(f)
		}
		return w.Write(frame)
	})
	if err != nil {
		return err
	}
	if file == nil {
		return fmt.Errorf("the server sent no archive")
	}
	if err = w.Close(); err != nil {
		return err
	}
	if err = file.Sync(); err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	if err = place(file.Name(), output, force); err != nil {
		return err
	}
	file = nil
	if format, set := flg.Get[string](c, "format"); set && format == "json" {
		return writeJSON(c.Writer, map[string]any{"session": session, "file": output, "bytes": info.Size()})
	}
	_, err = fmt.Fprintf(c.Writer, "Exported session %s to %s (%d bytes)\n", session, output, info.Size())
	return err
}

// place gives a finished file its name. Linking refuses a name that was taken
// while the archive was being written, which a rename would silently replace.
func place(from, to string, force bool) error {
	if !force {
		err := os.Link(from, to)
		if err == nil {
			return os.Remove(from)
		}
		if os.IsExist(err) {
			return fmt.Errorf("%s already exists; pass --force to replace it", to)
		}
		// Not every filesystem links.
	}
	if err := mayWrite(to, force); err != nil {
		return err
	}
	return os.Rename(from, to)
}

func mayWrite(path string, force bool) error {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", path)
	}
	if !force {
		return fmt.Errorf("%s already exists; pass --force to replace it", path)
	}
	return nil
}

func sessionImport(ctx context.Context, c *xli.Command) error {
	project := flg.MustGet[string](c, "project")
	if project == "" {
		return fmt.Errorf("--project is required: the session is created in it")
	}
	path := arg.MustGet[string](c, "FILE")
	var in io.Reader = c.ReadCloser
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer f.Close()
		in = f
	} else if terminal(c) {
		return fmt.Errorf("refusing to read an archive from a terminal; pipe it or name a file")
	}
	// Up to the account, which comes before the conversation: everything that
	// decides where this goes is known before a connection is made.
	archive := sessionarchive.NewFileReader(in)
	header, err := archive.Next()
	if err != nil {
		return err
	}
	agent, err := sessionarchive.Agent(header.GetHeader())
	if err != nil {
		return err
	}
	second, err := archive.Next()
	if err != nil {
		return err
	}

	none := ""
	connected, closeClient, err := configConnect(ctx, c, &project, &none)
	if err != nil {
		return err
	}
	defer closeClient()
	client := connected.(*resourceclient.Client)
	destination, err := client.ResolveProject(ctx, project)
	if status.Code(err) == codes.NotFound {
		if info, e := os.Stat(project); e == nil && info.IsDir() {
			if project, err = dockerx.EnginePath(project); err != nil {
				return err
			}
			destination, err = client.ResolveProject(ctx, project)
		}
	}
	if err != nil {
		return err
	}
	account := second.GetAccount()
	ref := resource.AccountRef_builder{Alias: ptr(account.GetAlias())}.Build()
	if alias := flg.MustGet[string](c, "account"); alias != "" {
		// By id, which says that this installation's own account is meant even
		// where the one the session ran on has the same alias.
		a, err := client.Account(ctx, alias)
		if err != nil {
			return err
		}
		if a.GetAgent() != agent {
			return fmt.Errorf("account %s is for %s and this is a %s conversation", alias, a.GetAgent(), agent)
		}
		ref = resource.AccountRef_builder{Id: a.GetId()}.Build()
	} else if account.GetAlias() == "" {
		return fmt.Errorf("the archive does not say which account it ran on; choose one with --account")
	}
	name, alias := flg.MustGet[string](c, "name"), flg.MustGet[string](c, "alias")
	// The same command says the same id, so that one run again after its answer
	// was lost is answered with the session it already made.
	id := sessionarchive.RequestID(header, second, destination.Id, hex.EncodeToString(ref.GetId()), ref.GetAlias(), name, alias)
	target := resource.Archive_builder{Target: resource.ArchiveTarget_builder{
		Project: projectid.Ref(destination.Id), Account: ref, ClientId: &id, Name: &name, Alias: &alias,
	}.Build()}.Build()

	fmt.Fprintf(c.ErrWriter, "cxz: importing %d events and %d provider files into %s\n", header.GetHeader().GetEvents(), header.GetHeader().GetFiles(), destination.Name)
	held := []*resource.Archive{target, header, second}
	sent := false
	session, err := client.ImportSession(ctx, func() (*resource.Archive, error) {
		if len(held) > 0 {
			next := held[0]
			held = held[1:]
			return next, nil
		}
		frame, err := archive.Next()
		sent = errors.Is(err, io.EOF)
		return frame, err
	})
	if err != nil {
		if sent {
			// The whole archive was handed over, so a lost answer is not proof
			// that nothing was made of it.
			return fmt.Errorf("%w (if the connection was lost, run the same command again: a session that was already made is answered, not made twice)", err)
		}
		return err
	}
	handle := session.Alias
	if handle == "" {
		handle = session.Id
	}
	if format, set := flg.Get[string](c, "format"); set && format == "json" {
		if err = writeJSON(c.Writer, session); err != nil {
			return err
		}
	} else if _, err = fmt.Fprintf(c.Writer, "Imported session %s (%s)\n", handle, session.Id); err != nil {
		return err
	}
	if session.AuthBackend == accounts.ProjectLocalOAuth && session.Agent == "claude" {
		fmt.Fprintf(c.ErrWriter, "No login came with it, and account %s logs in with each session. Log in from the browser, or start it on a terminal, which asks for the login:\n  cxz session resume %s\n", session.Account, handle)
		return nil
	}
	login := "cxz account login " + session.Account
	if session.AuthBackend == accounts.ProjectLocalOAuth {
		login = "cxz account login --session " + handle + " " + session.Account
	}
	fmt.Fprintf(c.ErrWriter, "No login came with it. Log in from the browser, or on that installation's host with:\n  %s\nthen: cxz session resume %s\n", login, handle)
	return nil
}
