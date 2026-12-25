package supervisor

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/skillconfig"
)

const agentConfig = "${AGENT_CONFIG_DIR}/"

// deliverClaude returns the flags that give Claude what cxz delivers for a
// session's configuration directory. Claude is told to load no settings source
// (see claudeArgs), and that leaves out the directory's skills and CLAUDE.md
// along with its settings.json.
//
// Skills, agents and commands go in a plugin, and CLAUDE.md with cxz's own
// instructions in the system prompt. Both are made again from what the manager
// pushed on every start, so nothing the agent wrote in its configuration
// directory comes with them.
func deliverClaude(root string, session core.Session, instructions string) ([]string, error) {
	dir := filepath.Join(accounts.Dir(accounts.SessionRoot(root, session.CreateID), session.Account), "delivery")
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	skills, err := skillconfig.Runtime(root, session.ID)
	if err != nil {
		return nil, err
	}
	mapped, _, err := filemap.Load(root)
	if err != nil {
		return nil, err
	}
	var memory []byte
	var plugin filemap.Bundle
	at := map[string]int{}
	// A mapping wins over a skill's file at the same place, as it does in the
	// configuration directory.
	for _, f := range append(skills.Files, mapped.Files...) {
		rest, ok := strings.CutPrefix(filepath.ToSlash(filepath.Clean(f.Dst)), agentConfig)
		if !ok || f.Agent != "" && f.Agent != session.Kind {
			continue
		}
		if rest == "CLAUDE.md" {
			memory = f.Content
			continue
		}
		top, _, nested := strings.Cut(rest, "/")
		if !nested || top != "skills" && top != "agents" && top != "commands" {
			continue
		}
		if i, ok := at[rest]; ok {
			plugin.Files[i] = f
			continue
		}
		at[rest] = len(plugin.Files)
		plugin.Files = append(plugin.Files, f)
	}

	var args []string
	if len(plugin.Files) > 0 {
		plugin.Files = append(plugin.Files, filemap.File{Dst: agentConfig + ".claude-plugin/plugin.json", Content: []byte(`{"name":"cxz"}`)})
		path := filepath.Join(dir, "plugin")
		if err := filemap.ApplyBundle(plugin, session.Kind, path, "", ""); err != nil {
			return nil, err
		}
		args = append(args, "--plugin-dir", path)
	}
	switch text := strings.TrimSpace(string(memory)); {
	case text != "":
		// A file, because one argument is limited to 128 KiB. Claude does not
		// take this flag and --append-system-prompt together.
		if instructions != "" {
			instructions += "\n\n"
		}
		instructions += "# Instructions from the user (CLAUDE.md)\n\n" + text + "\n"
		path := filepath.Join(dir, "instructions.md")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, []byte(instructions), 0600); err != nil {
			return nil, err
		}
		args = append(args, "--append-system-prompt-file", path)
	case instructions != "":
		args = append(args, "--append-system-prompt", instructions)
	}
	return args, nil
}
