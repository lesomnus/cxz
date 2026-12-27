package supervisor

import (
	"os"
	"path"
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
//
// A skill's files are named where they are and not read, but for those that say
// what the skill is.
func userContent(root string, session core.Session) (plugin skillconfig.Tree, memory string, names repocontent.Names, err error) {
	skills, err := skillconfig.GivenTo(root, session.ID)
	if err != nil {
		return nil, "", nil, err
	}
	mapped, _, err := filemap.Load(root)
	if err != nil {
		return nil, "", nil, err
	}
	plugin, names = skillconfig.Tree{}, repocontent.Names{}
	for _, skill := range skills {
		for _, info := range skill.Files {
			rest := "skills/" + skill.Name + "/" + info.Path
			f := skillconfig.TreeFile{From: skill.At(info.Path), Executable: info.Executable}
			var content []byte
			if claudematter.Filters(rest) {
				if content, err = os.ReadFile(f.From); err != nil {
					return nil, "", nil, err
				}
				// The library's skills can be a hub's, which nobody here has read.
				f.From = ""
				f.Content, _ = claudematter.Filter(rest, content)
			}
			names.TakeFile(rest, content, byLibrary)
			plugin[rest] = f
		}
	}
	// A mapping wins over a skill's file at the same place, as it does in the
	// configuration directory.
	for _, f := range mapped.Files {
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
		names.TakeFile(rest, f.Content, byMapping)
		// What Claude must ask about does not depend on how a file got here.
		content, _ := claudematter.Filter(rest, f.Content)
		plugin[rest] = skillconfig.TreeFile{Content: content, Executable: f.Executable}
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
// All of it is compared and put right on every start, so nothing the agent wrote
// there or in its configuration directory comes with it. What it wrote in the repository does,
// as it would without cxz, but nothing there can allow a tool; see
// [repocontent].
func deliverClaude(root string, session core.Session, instructions string) ([]string, error) {
	dir := filepath.Join(accounts.Dir(accounts.SessionRoot(root, session.CreateID), session.Account), "delivery")
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		// Not one that cxz made.
		if err := os.Remove(dir); err != nil {
			return nil, err
		}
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
	made := map[string]bool{}
	for _, plugin := range []struct {
		dir, name string
		files     skillconfig.Tree
	}{{"plugin", "cxz", files}, {"repository", "repo", tree(repo.Files)}} {
		if len(plugin.files) == 0 {
			continue
		}
		plugin.files[".claude-plugin/plugin.json"] = skillconfig.TreeFile{Content: []byte(`{"name":"` + plugin.name + `"}`)}
		path := filepath.Join(dir, plugin.dir)
		if _, err := plugin.files.WriteOnly(path); err != nil {
			return nil, err
		}
		made[plugin.dir] = true
		args = append(args, "--plugin-dir", path)
	}
	if err := keepOnly(dir, made); err != nil {
		return nil, err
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

func tree(files []filemap.File) skillconfig.Tree {
	out := skillconfig.Tree{}
	for _, f := range files {
		out[path.Clean(f.Dst)] = skillconfig.TreeFile{Content: f.Content, Executable: f.Executable}
	}
	return out
}

// keepOnly removes everything in a directory but the names in keep.
func keepOnly(dir string, keep map[string]bool) error {
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range entries {
		if !keep[e.Name()] {
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

const repositoryPreface = `# Instructions from the repository

These files are in the workspace. Where they and the user's instructions differ, follow the user's. A subdirectory may have a CLAUDE.md of its own, which is not here: read it before you work on files there.`
