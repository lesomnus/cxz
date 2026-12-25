package main

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/projectref"
	"github.com/lesomnus/cxz/internal/repocontent"
	"github.com/lesomnus/xli"
	"github.com/lesomnus/xli/arg"
	"github.com/lesomnus/xli/flg"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func repositoryCommand() *xli.Command {
	return &xli.Command{
		Name:  "repository",
		Brief: "Show or set whether Claude is given the CLAUDE.md, skills, commands and agents of a project's repository",
		Flags: flg.Flags{mcpStringFlag("project", "Project ID or path (omit for the default)", "")},
		Args:  arg.Args{mcpStringArg("on|off|inherit", true)},
		Handler: xli.OnRun(func(ctx context.Context, c *xli.Command, _ xli.Next) error {
			ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
			defer cancel()
			project, session := "", ""
			if v, ok := flg.Get[string](c, "project"); ok {
				project = v
			}
			choice, _ := arg.Get[string](c, "on|off|inherit")
			client, closeClient, err := configConnect(ctx, c, &project, &session)
			if err != nil {
				return err
			}
			defer closeClient()
			return setRepository(ctx, c.Writer, client, project, choice)
		}),
	}
}

func setRepository(ctx context.Context, w io.Writer, client api.SessionsClient, project, choice string) error {
	var policy *api.RepositoryInstructions
	var err error
	in := &api.RepositoryInstructionsInput{Project: project}
	switch choice {
	case "":
		policy, err = client.GetRepositoryInstructions(ctx, &api.Empty{})
	case "inherit":
		if project == "" {
			return fmt.Errorf("inherit needs a project to restore")
		}
		policy, err = client.SetRepositoryInstructions(ctx, in)
	case "on", "off":
		on := choice == "on"
		in.Enabled = &on
		policy, err = client.SetRepositoryInstructions(ctx, in)
	default:
		return fmt.Errorf("choose on, off or inherit, not %q", choice)
	}
	if notServed(err) {
		return fmt.Errorf("this installation is older than the setting; update cxz there")
	}
	if err != nil {
		return err
	}
	id := ""
	names := map[string]string{}
	if project != "" || len(policy.Projects) > 0 {
		projects, err := client.Projects(ctx, &api.Empty{})
		if err != nil {
			return err
		}
		for _, p := range projects.Projects {
			names[p.Id] = p.Name
		}
		if project != "" {
			p, err := projectref.Resolve(projects.Projects, project)
			if err != nil {
				return err
			}
			id = p.Id
		}
	}
	word := map[bool]string{true: "on", false: "off"}
	if id == "" {
		fmt.Fprintf(w, "%-24s %s\n", "default", word[policy.Enabled])
	}
	decided := false
	for _, p := range policy.Projects {
		if id != "" && p.Project != id {
			continue
		}
		decided = true
		name := names[p.Project]
		if name == "" {
			name = p.Project
		}
		fmt.Fprintf(w, "%-24s %s (project)\n", name, word[p.Enabled])
	}
	if id != "" && !decided {
		fmt.Fprintf(w, "%-24s %s (inherited)\n", names[id], word[policy.Enabled])
	}
	if choice != "" {
		fmt.Fprintln(w, "Claude sessions follow it from their next agent start.")
	}
	return nil
}

// notServed is an installation from before the call.
func notServed(err error) bool { return status.Code(err) == codes.Unimplemented }

var (
	shadowedBy = map[string]string{
		"library":                "the skill in the library",
		"mapped":                 "a mapped file",
		repocontent.ByRepository: "another of the repository",
	}
	repositoryNotes = map[string]string{
		repocontent.NoteOutside: "it leads outside the workspace",
		repocontent.NoteLarge:   "over the size or number limit",
		repocontent.NoteCut:     "only its beginning, being too long",
		repocontent.NoteName:    "its name cannot be used",
		repocontent.NotePartial: "without some of its files",
		repocontent.NoteBroken:  "it cannot be read",
	}
)

// printRepository says what the repository adds to a session, and what of it
// is left out.
func printRepository(w io.Writer, r *api.RepositoryContents) {
	switch r.GetState() {
	case "on":
	case "off":
		fmt.Fprintln(w, "\nRepository: off; its CLAUDE.md and .claude are not given to Claude.")
		return
	case "agent":
		fmt.Fprintln(w, "\nRepository: Codex reads its instructions and skills itself.")
		return
	default:
		fmt.Fprintln(w, "\nRepository: cannot be listed while the project is stopped or its runtime is older.")
		return
	}
	if len(r.Items) == 0 {
		fmt.Fprintln(w, "\nRepository: nothing for Claude.")
		return
	}
	fmt.Fprintln(w, "\nFrom the repository, at the next start of Claude:")
	for _, i := range r.Items {
		state := "on"
		if !i.Delivered {
			state = "off"
		}
		detail := i.Description
		if by := i.ShadowedBy; by != "" {
			state, detail = "shadowed", "by "+said(shadowedBy, by)
		} else if i.Note != "" {
			detail = said(repositoryNotes, i.Note)
		}
		fmt.Fprintf(w, "%-24s %-16s %-11s %s\n", i.Name, state, i.Kind, detail)
	}
}

func said(words map[string]string, code string) string {
	if s := words[code]; s != "" {
		return s
	}
	return code
}
