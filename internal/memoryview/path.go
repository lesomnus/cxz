package memoryview

import (
	"fmt"
	"path"
	"strings"
)

func allowed(agent, name string) bool {
	names := []string{"skills", "rules", "memories", "memory", "history.jsonl"}
	if agent == "claude" {
		names = append(names, "CLAUDE.md", "projects", "plans", "agents", "commands", "todos")
	}
	if agent == "codex" {
		names = append(names, "AGENTS.md", "sessions", "archived_sessions")
	}
	for _, v := range names {
		if v == name {
			return true
		}
	}
	return false
}
func hidden(name string) bool {
	n := strings.ToLower(name)
	return strings.HasPrefix(n, ".cxz-memory-") || n == "auth.json" || n == ".credentials.json" || n == ".claude.json" || n == ".env" || strings.HasPrefix(n, ".env.")
}

// ValidatePath is whether an agent has what may be browsed at rel. The empty path
// is the top of its profile.
func ValidatePath(agent, rel string) error {
	if path.IsAbs(rel) || strings.ContainsAny(rel, "\\\x00") {
		return fmt.Errorf("invalid memory path")
	}
	for _, part := range strings.Split(rel, "/") {
		if part == ".." || part == "." || (part == "" && rel != "") || hidden(part) {
			return fmt.Errorf("path is outside browsable agent data")
		}
	}
	if rel != "" && !allowed(agent, strings.Split(rel, "/")[0]) {
		return fmt.Errorf("path is outside browsable agent data")
	}
	return nil
}
