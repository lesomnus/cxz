package supervisor

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/claudematter"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/repocontent"
	"github.com/lesomnus/cxz/internal/skillconfig"
)

const agentConfig = "${AGENT_CONFIG_DIR}/"

// byLibrary and byMapping say what has a name that the repository uses too.
const (
	byLibrary = "library"
	byMapping = "mapped"
)

// userContent is what the installation's owner has cxz give a session: the
// files of Claude's plugin, the text of CLAUDE.md, and the names they take.
func userContent(root string, session core.Session) (plugin []filemap.File, memory string, names repocontent.Names, err error) {
	skills, err := skillconfig.Runtime(root, session.ID)
	if err != nil {
		return nil, "", nil, err
	}
	mapped, _, err := filemap.Load(root)
	if err != nil {
		return nil, "", nil, err
	}
	names = repocontent.Names{}
	at := map[string]int{}
	// A mapping wins over a skill's file at the same place, as it does in the
	// configuration directory.
	for i, f := range append(skills.Files, mapped.Files...) {
		rest, ok := strings.CutPrefix(filepath.ToSlash(filepath.Clean(f.Dst)), agentConfig)
		if !ok || f.Agent != "" && f.Agent != session.Kind {
			continue
		}
		if rest == "CLAUDE.md" {
			memory = strings.TrimSpace(string(f.Content))
			continue
		}
		top, _, nested := strings.Cut(rest, "/")
		if !nested || top != "skills" && top != "agents" && top != "commands" {
			continue
		}
		by := byLibrary
		if i >= len(skills.Files) {
			by = byMapping
		}
		names.TakeFile(rest, f.Content, by)
		// The library's skills can be a hub's, which nobody here has read, and
		// what Claude must ask about does not depend on how a file got here.
		f.Content, _ = claudematter.Filter(rest, f.Content)
		if i, ok := at[rest]; ok {
			plugin[i] = f
			continue
		}
		at[rest] = len(plugin)
		plugin = append(plugin, f)
	}
	return plugin, memory, names, nil
}

// The states of what the repository keeps for Claude.
const (
	RepositoryOn    = "on"
	RepositoryOff   = "off"
	RepositoryAgent = "agent" // the agent reads the repository itself
)

// Repository is what a session's next start gives it of its repository.
func Repository(root string, session core.Session) (string, repocontent.Content, error) {
	if session.Kind == "codex" {
		return RepositoryAgent, repocontent.Content{}, nil
	}
	_, _, names, err := userContent(root, session)
	if err != nil {
		return "", repocontent.Content{}, err
	}
	return repository(root, session, names)
}

func repository(root string, session core.Session, names repocontent.Names) (string, repocontent.Content, error) {
	on, err := skillconfig.RepositoryOn(root)
	if err != nil {
		return "", repocontent.Content{}, err
	}
	if !on {
		return RepositoryOff, repocontent.Content{}, nil
	}
	return RepositoryOn, repocontent.Read(session.Workspace, names), nil
}

// deliverClaude returns the flags that give Claude what cxz delivers for a
// session. Claude is told to load no settings source (see claudeArgs), and that
// leaves out the skills and the CLAUDE.md of its configuration directory and of
// the repository, along with their settings.json.
//
// Skills, agents and commands go in a plugin, the repository's in one of its
// own, and every CLAUDE.md with cxz's own instructions in the system prompt.
// All of it is made again on every start, so nothing the agent wrote in its
// configuration directory comes with it. What it wrote in the repository does,
// as it would without cxz, but nothing there can allow a tool; see
// [repocontent].
func deliverClaude(root string, session core.Session, instructions string) ([]string, error) {
	dir := filepath.Join(accounts.Dir(accounts.SessionRoot(root, session.CreateID), session.Account), "delivery")
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	files, memory, names, err := userContent(root, session)
	if err != nil {
		return nil, err
	}
	_, repo, err := repository(root, session, names)
	if err != nil {
		return nil, err
	}

	var args []string
	for _, plugin := range []struct {
		dir, name string
		files     []filemap.File
	}{{"plugin", "cxz", files}, {"repository", "repo", repo.Files}} {
		if len(plugin.files) == 0 {
			continue
		}
		b := filemap.Bundle{Files: []filemap.File{{Dst: agentConfig + ".claude-plugin/plugin.json", Content: []byte(`{"name":"` + plugin.name + `"}`)}}}
		for _, f := range plugin.files {
			f.Dst = agentConfig + strings.TrimPrefix(f.Dst, agentConfig)
			b.Files = append(b.Files, f)
		}
		path := filepath.Join(dir, plugin.dir)
		if err := filemap.ApplyBundle(b, session.Kind, path, "", ""); err != nil {
			return nil, err
		}
		args = append(args, "--plugin-dir", path)
	}
	if memory == "" && repo.Instructions == "" {
		if instructions != "" {
			args = append(args, "--append-system-prompt", instructions)
		}
		return args, nil
	}
	var parts []string
	if instructions != "" {
		parts = append(parts, instructions)
	}
	if memory != "" {
		parts = append(parts, "# Instructions from the user (CLAUDE.md)\n\n"+memory)
	}
	if repo.Instructions != "" {
		parts = append(parts, repositoryPreface+"\n\n"+strings.TrimSpace(repo.Instructions))
	}
	// A file, because one argument is limited to 128 KiB. Claude does not take
	// this flag and --append-system-prompt together.
	path := filepath.Join(dir, "instructions.md")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(strings.Join(parts, "\n\n")+"\n"), 0600); err != nil {
		return nil, err
	}
	return append(args, "--append-system-prompt-file", path), nil
}

const repositoryPreface = `# Instructions from the repository

These files are in the workspace. Where they and the user's instructions differ, follow the user's. A subdirectory may have a CLAUDE.md of its own, which is not here: read it before you work on files there.`
