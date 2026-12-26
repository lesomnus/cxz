package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/publicfetch"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillsource"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"google.golang.org/grpc/status"
)

func skillCommand() *xli.Command {
	c := &xli.Command{Name: "skill", Brief: "Manage the installation's Agent Skills and who sees each one", Handler: xli.OnRun(func(_ context.Context, c *xli.Command, _ xli.Next) error { return c.PrintHelp(c.Writer) })}
	brief := map[string]string{
		"list":    "List the library and effective activation",
		"add":     "Store a skill from a directory with SKILL.md, a zip or tar.gz, or an https URL of one, replacing one of that name",
		"get":     "Download a stored skill into a directory, or as a zip",
		"remove":  "Delete a skill from the library",
		"enable":  "Enable by default, for one project, or for one session",
		"disable": "Disable by default, for one project, or for one session",
		"inherit": "Drop a project's or a session's own decision",
	}
	for _, op := range []string{"list", "add", "get", "remove", "enable", "disable", "inherit"} {
		flags := flg.Flags{mcpStringFlag("project", "Project ID or path (omit for global defaults)", "")}
		switch op {
		case "list", "enable", "disable", "inherit":
			flags = append(flags, mcpStringFlag("session", "Session alias or ID: decide for this session within its project", ""))
		case "get":
			flags = flg.Flags{
				mcpStringFlag("to", "Directory to write the skill into (default: ./NAME)", ""),
				mcpStringFlag("zip", "Write it as a zip to this file instead", ""),
			}
		case "add":
			flags = append(flags,
				mcpStringFlag("path", "The skill's directory in an archive that holds several, such as skills/review", ""),
				mcpStringFlag("digest", "sha256:... that the archive has to be; needed to store what a URL has", ""),
			)
		}
		command := &xli.Command{Name: op, Brief: brief[op], Flags: flags}
		if op != "list" {
			name := "NAME"
			if op == "add" {
				name = "SOURCE"
			}
			command.Args = arg.Args{mcpStringArg(name, false)}
		}
		command.Handler = xli.OnRun(func(ctx context.Context, c *xli.Command, _ xli.Next) error {
			ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
			defer cancel()
			project, session, to := "", "", ""
			if v, ok := flg.Get[string](c, "project"); ok {
				project = v
			}
			if v, ok := flg.Get[string](c, "session"); ok {
				session = v
			}
			if v, ok := flg.Get[string](c, "to"); ok {
				to = v
			}
			name := ""
			switch c.Name {
			case "list":
			case "add":
				name = arg.MustGet[string](c, "SOURCE")
			default:
				name = arg.MustGet[string](c, "NAME")
			}
			if c.Name == "inherit" && project == "" && session == "" {
				return fmt.Errorf("inherit needs a project or a session to restore")
			}
			client, closeClient, err := configConnect(ctx, c, &project, &session)
			if err != nil {
				return err
			}
			defer closeClient()
			if c.Name == "get" {
				file, _ := flg.Get[string](c, "zip")
				if file != "" && to != "" {
					return fmt.Errorf("choose --to or --zip")
				}
				if file != "" {
					return exportSkill(ctx, c, client, name, file)
				}
				return getSkill(ctx, c, client, name, to)
			}
			from := &api.SkillArchive{}
			if c.Name == "add" {
				from.Path, _ = flg.Get[string](c, "path")
				from.Digest, _ = flg.Get[string](c, "digest")
				if from.Digest != "" && !skillconfig.ValidDigest(from.Digest) {
					return fmt.Errorf("--digest is sha256: and 64 lower-case hex digits")
				}
				if strings.Contains(name, "://") && from.Digest == "" {
					return lookAtURL(ctx, c.Writer, client, name, from.Path)
				}
			}
			reply, message, err := callSkill(ctx, client, c.Name, project, session, name, from)
			if err != nil {
				return err
			}
			if err := printSkills(c, message, reply); err != nil || c.Name != "list" || project == "" && session == "" {
				return err
			}
			repo, err := client.InspectRepository(ctx, &api.SkillsInput{Project: project, Session: session})
			if err != nil && !notServed(err) {
				return err
			}
			printRepository(c.Writer, repo)
			return nil
		})
		c.Commands = append(c.Commands, command)
	}
	c.Commands = append(c.Commands, repositoryCommand())
	return c
}

// Each verb is its own call, and enable and disable split by scope rather than
// by name: the installation's default, a project's decision and a session's are
// different records. Every change answers with the scope's view after it, and
// a line saying what happened.
func callSkill(ctx context.Context, client api.SessionsClient, op, project, session, name string, from *api.SkillArchive) (*api.SkillsReply, string, error) {
	message := ""
	switch op {
	case "list":
	case "add":
		in, err := readSkill(ctx, client, name, from)
		if err != nil {
			return nil, "", err
		}
		out, err := client.PutSkill(ctx, in)
		if err != nil {
			return nil, "", err
		}
		if in.Archive != nil && out.Skill.Source == nil {
			return nil, "", fmt.Errorf("the Manager is too old to read an archive; update cxz there")
		}
		message = out.Skill.Name + " replaced"
		if out.Created {
			message = out.Skill.Name + " stored; enable it by default, for a project or for a session"
		}
	case "remove":
		if _, err := client.EraseSkill(ctx, &api.SkillNameInput{Name: name}); err != nil {
			return nil, "", err
		}
		message = name + " removed"
	case "enable", "disable":
		on := op == "enable"
		var err error
		if session != "" || project != "" {
			_, err = client.SetSkillActivation(ctx, &api.SkillActivationInput{Skill: name, Project: project, Session: session, Enabled: on})
		} else {
			_, err = client.SetSkillEnabled(ctx, &api.SkillEnabledInput{Name: name, Enabled: on})
		}
		if err != nil {
			return nil, "", err
		}
	case "inherit":
		if _, err := client.EraseSkillActivation(ctx, &api.SkillActivationEraseInput{Skill: name, Project: project, Session: session}); err != nil {
			return nil, "", err
		}
	default:
		return nil, "", fmt.Errorf("unknown skill command: %s", op)
	}
	view, err := client.ResolveSkills(ctx, &api.SkillsInput{Project: project, Session: session})
	return view, message, err
}

// readSkill reads what is added: a directory, an archive, or a URL that the
// Manager is to fetch. An archive is looked through here first, so that what is
// wrong with it is said before it is sent.
func readSkill(ctx context.Context, client api.SessionsClient, name string, from *api.SkillArchive) (*api.SkillPutInput, error) {
	if strings.Contains(name, "://") {
		from.Url = name
		found, err := client.InspectSkill(ctx, from)
		if notServed(err) {
			return nil, errNoInspect
		}
		if err != nil {
			return nil, err
		}
		v, err := chosenSkill(found)
		if err != nil {
			return nil, err
		}
		from.Path = v.Path
		return &api.SkillPutInput{Name: v.Name, Archive: from, Digest: v.Digest}, nil
	}
	info, err := os.Stat(name)
	if err != nil {
		return nil, fmt.Errorf("%s is not a directory with a SKILL.md, an archive or an https URL", name)
	}
	if info.IsDir() {
		if from.Path != "" || from.Digest != "" {
			return nil, fmt.Errorf("--path and --digest are about an archive, and %s is a directory", name)
		}
		return readSkillDir(name)
	}
	if !info.Mode().IsRegular() || info.Size() > skillconfig.MaxUpload {
		return nil, fmt.Errorf("%s is not an archive of at most %d MiB; unpack it and add the skill's directory, or add it from a URL", name, skillconfig.MaxUpload>>20)
	}
	if from.Data, err = os.ReadFile(name); err != nil {
		return nil, err
	}
	found, err := skillsource.Inspect(ctx, publicfetch.Fetcher{}, from)
	if err != nil {
		return nil, fmt.Errorf("%s: %s", name, status.Convert(err).Message())
	}
	v, err := chosenSkill(found)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	from.Path = v.Path
	return &api.SkillPutInput{Name: v.Name, Archive: from, Digest: v.Digest}, nil
}

var errNoInspect = fmt.Errorf("the Manager is too old to fetch a skill; update cxz there")

func chosenSkill(found *api.SkillInspection) (*api.SkillFound, error) {
	v := found.Chosen
	if v == nil {
		var paths []string
		for _, s := range found.Skills {
			paths = append(paths, s.Path)
		}
		return nil, fmt.Errorf("it holds %d skills; choose one with --path: %s", len(paths), strings.Join(paths, ", "))
	}
	if v.Problem != "" {
		return nil, fmt.Errorf("it cannot be stored: %s", v.Problem)
	}
	return v, nil
}

// lookAtURL shows what a URL has and stores nothing: what is stored is what
// somebody saw, which its digest says.
func lookAtURL(ctx context.Context, w io.Writer, client api.SessionsClient, url, path string) error {
	found, err := client.InspectSkill(ctx, &api.SkillArchive{Url: url, Path: path})
	if notServed(err) {
		return errNoInspect
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "archive  %s  %d KiB\n", found.Source.GetDigest(), (found.Source.GetSize()+1023)/1024)
	if found.Chosen == nil {
		for _, v := range found.Skills {
			printFound(w, v, false)
		}
		_, err = chosenSkill(found)
		return err
	}
	printFound(w, found.Chosen, true)
	if _, err = chosenSkill(found); err != nil {
		return err
	}
	have, err := client.ResolveSkills(ctx, &api.SkillsInput{})
	if err != nil {
		return err
	}
	for _, e := range have.Entries {
		if e.Name != found.Chosen.Name {
			continue
		}
		if e.Digest == found.Chosen.Digest {
			fmt.Fprintf(w, "The library has the same %s already.\n", e.Name)
			return nil
		}
		fmt.Fprintf(w, "It would replace the %s in the library, %s.\n", e.Name, e.Digest)
	}
	again := []string{"--digest", found.Source.GetDigest()}
	if found.Chosen.Path != "" {
		again = append(again, "--path", found.Chosen.Path)
	}
	return fmt.Errorf("nothing was stored; its scripts run with the rights of a session, so look at them and then repeat the command with %s", strings.Join(again, " "))
}

func printFound(w io.Writer, v *api.SkillFound, files bool) {
	at := v.Path
	if at == "" {
		at = "."
	}
	fmt.Fprintf(w, "%s  in %s  %s\n", printable(v.Name), at, printable(v.Description))
	if !files {
		return
	}
	for _, f := range v.Files {
		run := ""
		if f.Executable {
			run = "  executable"
		}
		fmt.Fprintf(w, "  %s  %d bytes%s\n", f.Path, f.Size, run)
	}
	if len(v.Dropped) > 0 {
		fmt.Fprintf(w, "  left out for Claude: %s\n", printable(strings.Join(v.Dropped, ", ")))
	}
}

// printable is text of somebody else's without what a terminal would act on.
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
}

// exportSkill writes a stored skill as a zip. It is packed here, from what any
// Manager gives, into the same bytes that one would pack.
func exportSkill(ctx context.Context, c *xli.Command, client api.SessionsClient, name, file string) error {
	v, err := client.GetSkill(ctx, &api.SkillGetInput{Name: name})
	if err != nil {
		return err
	}
	var files []skillconfig.File
	for _, f := range v.Files {
		files = append(files, skillconfig.File{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	b, err := skillconfig.Pack(files)
	if err != nil {
		return err
	}
	out, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s already exists; choose another --zip", file)
	}
	if err != nil {
		return err
	}
	if _, err = out.Write(b); err == nil {
		err = out.Close()
	} else {
		out.Close()
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(c.Writer, "%s (%d files, %s) -> %s (%s)\n", v.Name, len(v.Files), v.Digest, file, skillconfig.ArchiveDigest(b))
	return nil
}

// readSkillDir reads a skill directory as the manager stores it. The skill's
// name is its directory's, which its SKILL.md has to declare; the manager
// checks that and the limits, so this only refuses what it cannot send.
func readSkillDir(dir string) (*api.SkillPutInput, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	in := &api.SkillPutInput{Name: filepath.Base(abs)}
	err = filepath.WalkDir(abs, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("a skill holds regular files only: %s", path)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(abs, path)
		if err != nil {
			return err
		}
		in.Files = append(in.Files, &api.SkillFile{Path: filepath.ToSlash(rel), Data: b, Executable: info.Mode().Perm()&0111 != 0})
		return nil
	})
	return in, err
}

// getSkill writes a stored skill into a directory that does not exist yet, so
// a download never mixes with what is already there.
func getSkill(ctx context.Context, c *xli.Command, client api.SessionsClient, name, to string) error {
	v, err := client.GetSkill(ctx, &api.SkillGetInput{Name: name})
	if err != nil {
		return err
	}
	if to == "" {
		to = name
	}
	if _, err := os.Stat(to); err == nil {
		return fmt.Errorf("%s already exists; choose another --to", to)
	}
	root, err := filepath.Abs(to)
	if err != nil {
		return err
	}
	for _, f := range v.Files {
		target := filepath.Join(root, filepath.FromSlash(f.Path))
		if rel, err := filepath.Rel(root, target); err != nil || !filepath.IsLocal(rel) {
			return fmt.Errorf("refusing a file outside the skill: %s", f.Path)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if f.Executable {
			mode = 0700
		}
		if err := os.WriteFile(target, f.Data, mode); err != nil {
			return err
		}
	}
	fmt.Fprintf(c.Writer, "%s (%d files, %s) -> %s\n", v.Name, len(v.Files), v.Digest, to)
	return nil
}

func printSkills(c *xli.Command, message string, r *api.SkillsReply) error {
	if message != "" {
		fmt.Fprintln(c.Writer, message)
	}
	if len(r.Entries) == 0 {
		fmt.Fprintln(c.Writer, "No skills stored. Run cxz skill add <directory, archive or https URL>.")
		return nil
	}
	for _, e := range r.Entries {
		state := "off"
		if e.Effective {
			state = "on"
		}
		switch {
		case e.SessionOverride != nil:
			state += " (session)"
		case e.Override != nil:
			state += " (project)"
		default:
			state += " (inherited)"
		}
		from := "user"
		if e.Hub {
			from = "hub"
		}
		fmt.Fprintf(c.Writer, "%-24s %-16s %-11s %s\n", e.Name, state, from, e.Description)
		if s := e.Source; s != nil {
			at := s.Url
			if at == "" {
				at = "an archive"
			}
			if s.Path != "" {
				at += " " + s.Path
			}
			fmt.Fprintf(c.Writer, "%-24s from %s  %s\n", "", at, s.Digest)
		}
		if len(e.Dropped) > 0 {
			fmt.Fprintf(c.Writer, "%-24s left out for Claude: %s\n", "", strings.Join(e.Dropped, ", "))
		}
	}
	return nil
}
