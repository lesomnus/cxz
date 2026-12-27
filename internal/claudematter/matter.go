// Package claudematter reads and rewrites the front matter of the files that
// define a skill, a command or an agent for Claude.
//
// Front matter can do more than describe: it can have Claude use tools without
// asking, run hooks and start MCP servers. cxz hands over files that nobody at
// this installation wrote, from a repository or a hub, so whatever Claude is
// given has only the keys that describe.
package claudematter

import (
	"bytes"
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
)

// The front matter that is kept. What is missing from these is missing on
// purpose: "allowed-tools" has Claude use tools without asking, and "hooks",
// "mcpServers", "permissionMode" and "memory" reach further still. A new key of
// Claude's is left out until somebody looks at what it does.
var (
	SkillKeys   = []string{"name", "description", "when_to_use", "argument-hint", "arguments", "disable-model-invocation", "user-invocable", "model", "effort", "context", "agent", "paths", "license", "version"}
	CommandKeys = []string{"description", "when_to_use", "argument-hint", "arguments", "disable-model-invocation", "model", "effort"}
	AgentKeys   = []string{"name", "description", "tools", "disallowedTools", "model", "effort", "maxTurns", "color", "skills"}
)

const maxMatter = 32 << 10

// An alias can make a few lines mean gigabytes.
var alias = regexp.MustCompile(`(?m)(?:^|[:\-\[,{?])\s*[&*]\S`)

// Aliases reports front matter that may have YAML aliases, which nothing is to
// expand that somebody else wrote.
func Aliases(matter string) bool { return alias.MatchString(matter) }

// Split takes the front matter off a file.
func Split(b []byte) (map[string]any, string) {
	text := strings.TrimPrefix(strings.ReplaceAll(strings.ToValidUTF8(string(b), "\uFFFD"), "\r\n", "\n"), "\uFEFF")
	first, rest, ok := strings.Cut(text, "\n")
	if !ok || strings.TrimRight(first, " \t") != "---" {
		return map[string]any{}, text
	}
	lines := strings.SplitAfter(rest, "\n")
	for i, line := range lines {
		if strings.TrimRight(line, " \t\n") != "---" {
			continue
		}
		matter := strings.Join(lines[:i], "")
		out := map[string]any{}
		if len(matter) > maxMatter {
			matter = matter[:maxMatter]
		}
		if Aliases(matter) || yaml.Unmarshal([]byte(matter), &out) != nil {
			out = plain(matter)
		}
		if out == nil {
			out = map[string]any{}
		}
		return out, strings.Join(lines[i+1:], "")
	}
	return map[string]any{}, text
}

var plainKey = regexp.MustCompile(`^([A-Za-z_][A-Za-z0-9_-]*):(?:\s+(.*))?$`)

// plain reads front matter that is not quite YAML, such as a description with a
// colon in it, which Claude takes too: a key with the rest of its lines.
func plain(matter string) map[string]any {
	parts, key := map[string][]string{}, ""
	for line := range strings.SplitSeq(matter, "\n") {
		if m := plainKey.FindStringSubmatch(line); m != nil {
			key = m[1]
			line = m[2]
			if s := strings.TrimSpace(line); strings.HasPrefix(s, "|") && len(s) < 4 || strings.HasPrefix(s, ">") && len(s) < 4 {
				line = ""
			}
		}
		if line = strings.TrimSpace(line); key != "" && line != "" {
			parts[key] = append(parts[key], line)
		}
	}
	out := map[string]any{}
	for key, lines := range parts {
		switch s := strings.Join(lines, " "); {
		case s == "true" || s == "false":
			out[key] = s == "true"
		case len(s) > 1 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0]:
			out[key] = s[1 : len(s)-1]
		default:
			out[key] = s
		}
	}
	return out
}

func scalar(v any) bool {
	switch v.(type) {
	case string, bool, int, int64, uint64, float64:
		return true
	}
	return false
}

func writable(v any) bool {
	if list, ok := v.([]any); ok {
		return !slices.ContainsFunc(list, func(v any) bool { return !scalar(v) })
	}
	return scalar(v)
}

// Join writes the file again with only keys in its front matter. The values
// are written as JSON, which is YAML that means one thing only.
func Join(matter map[string]any, keys []string, body string) []byte {
	var b bytes.Buffer
	b.WriteString("---\n")
	for _, key := range keys {
		v, ok := matter[key]
		if !ok || v == "" || !writable(v) {
			continue
		}
		b.WriteString(key + ": ")
		e := json.NewEncoder(&b)
		e.SetEscapeHTML(false)
		if e.Encode(v) != nil {
			b.WriteString("\"\"\n")
		}
	}
	b.WriteString("---\n")
	b.WriteString(body)
	return b.Bytes()
}

// keysOf is the keys that a file of a Claude plugin may have, nil when it is
// not one that defines something. A SKILL.md counts wherever it is in a skill,
// whether or not Claude looks there.
func keysOf(name string) []string {
	switch top, rest, _ := strings.Cut(name, "/"); {
	case strings.EqualFold(path.Base(rest), "SKILL.md"):
		return SkillKeys
	case !strings.EqualFold(path.Ext(rest), ".md"):
	case top == "commands":
		return CommandKeys
	case top == "agents":
		return AgentKeys
	}
	return nil
}

// Filters reports whether [Filter] does anything to a file of that name.
func Filters(name string) bool { return keysOf(name) != nil }

// Filter is a file of a Claude plugin as Claude may be given it, and the keys of
// its front matter that are not in it any more. The file is written again even
// when there are none: Claude might read a key where this does not see one, and
// what is written here can be read in one way only.
func Filter(name string, b []byte) (out []byte, dropped []string) {
	keys := keysOf(name)
	if keys == nil {
		return b, nil
	}
	matter, body := Split(b)
	for key, v := range matter {
		if !slices.Contains(keys, key) || v != nil && !writable(v) {
			dropped = append(dropped, key)
		}
	}
	slices.Sort(dropped)
	return Join(matter, keys, body), dropped
}
