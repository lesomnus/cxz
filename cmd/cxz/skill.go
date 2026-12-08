package main

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
)

func skillCommand() *xli.Command {
	c := &xli.Command{Name: "skill", Brief: "Manage the installation's Agent Skills and who sees each one", Handler: xli.OnRun(func(_ context.Context, c *xli.Command, _ xli.Next) error { return c.PrintHelp(c.Writer) })}
	brief := map[string]string{
		"list":    "List the library and effective activation",
		"add":     "Store a skill from a directory with SKILL.md, a zip or tar.gz, or an https URL to one, replacing one of that name",
		"get":     "Download a stored skill into a directory",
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
			flags = flg.Flags{mcpStringFlag("to", "Directory to write the skill into (default: ./NAME)", "")}
		case "add":
			flags = append(flags,
				mcpStringFlag("name", "Skill name (default: the directory's, or what an archive's SKILL.md declares)", ""),
				mcpStringFlag("path", "The skill's directory inside an archive, e.g. skills/review (default: its root)", ""),
				mcpStringFlag("digest", "sha256:<hex> of the archive a URL answers with; required with a URL", ""),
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
			ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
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
				return getSkill(ctx, c, client, name, to)
			}
			add := skillAdd{}
			if c.Name == "add" {
				add.Name, _ = flg.Get[string](c, "name")
				add.Path, _ = flg.Get[string](c, "path")
				add.Digest, _ = flg.Get[string](c, "digest")
			}
			reply, message, err := callSkill(ctx, client, c.Name, project, session, name, add)
			if err != nil {
				return err
			}
			return printSkills(c, message, reply)
		})
		c.Commands = append(c.Commands, command)
	}
	return c
}

// skillAdd is what `add` is told beyond its source.
type skillAdd struct{ Name, Path, Digest string }

// Each verb is its own call, and enable and disable split by scope rather than
// by name: the installation's default, a project's decision and a session's are
// different records. Every change answers with the scope's view after it, and
// a line saying what happened.
func callSkill(ctx context.Context, client api.SessionsClient, op, project, session, name string, add skillAdd) (*api.SkillsReply, string, error) {
	message := ""
	switch op {
	case "list":
	case "add":
		in, err := skillPutInput(name, add)
		if err != nil {
			return nil, "", err
		}
		out, err := client.PutSkill(ctx, in)
		if err != nil {
			return nil, "", err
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

// skillPutInput reads what `add` was pointed at. A directory is the skill, and
// named after itself; an archive or a URL to one is sent as it is, for the
// manager to read the skill out of, and named by what it declares unless told.
func skillPutInput(source string, add skillAdd) (*api.SkillPutInput, error) {
	if u, err := url.Parse(source); err == nil && u.Scheme != "" && u.Host != "" {
		if add.Digest == "" {
			return nil, fmt.Errorf("a URL needs --digest sha256:<hex> of the archive it answers with")
		}
		return &api.SkillPutInput{Name: add.Name, ArchiveUrl: source, ArchiveDigest: add.Digest, ArchivePath: add.Path}, nil
	}
	if add.Digest != "" {
		return nil, fmt.Errorf("--digest is for a URL; a local source is sent as itself")
	}
	info, err := os.Stat(source)
	if err != nil {
		return nil, fmt.Errorf("%s is not a directory with a SKILL.md, an archive, or a URL", source)
	}
	if !info.IsDir() {
		b, err := os.ReadFile(source)
		if err != nil {
			return nil, err
		}
		return &api.SkillPutInput{Name: add.Name, Archive: b, ArchivePath: add.Path}, nil
	}
	if add.Path != "" {
		return nil, fmt.Errorf("--path is for an archive; point at the skill's directory instead")
	}
	in, err := readSkillDir(source)
	if err != nil {
		return nil, err
	}
	if add.Name != "" {
		in.Name = add.Name
	}
	return in, nil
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
		fmt.Fprintln(c.Writer, "No skills stored. Run cxz skill add <directory with SKILL.md>.")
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
		fmt.Fprintf(c.Writer, "%-24s %-16s %s\n", e.Name, state, e.Description)
	}
	return nil
}
