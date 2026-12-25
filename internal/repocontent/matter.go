package repocontent

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
)

// The front matter that is kept. What is missing from these is missing on
// purpose: "allowed-tools" has Claude use tools without asking, and "hooks",
// "mcpServers", "permissionMode" and "memory" reach further still. A new key of
// Claude's is left out until somebody looks at what it does.
var (
	skillKeys   = []string{"name", "description", "when_to_use", "argument-hint", "arguments", "disable-model-invocation", "user-invocable", "model", "effort", "context", "agent", "paths", "license", "version"}
	commandKeys = []string{"description", "when_to_use", "argument-hint", "arguments", "disable-model-invocation", "model", "effort"}
	agentKeys   = []string{"name", "description", "tools", "disallowedTools", "model", "effort", "maxTurns", "color", "skills"}
)

const maxMatter = 32 << 10

// An alias can make a few lines mean gigabytes.
var alias = regexp.MustCompile(`(?m)(?:^|[:\-\[,{?])\s*[&*]\S`)

// split takes the front matter off a file.
func split(b []byte) (map[string]any, string) {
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
		if alias.MatchString(matter) || yaml.Unmarshal([]byte(matter), &out) != nil {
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

// join writes the file again with only keys in its front matter. The values
// are written as JSON, which is YAML that means one thing only.
func join(matter map[string]any, keys []string, body string) []byte {
	var b bytes.Buffer
	b.WriteString("---\n")
	for _, key := range keys {
		v, ok := matter[key]
		if list, isList := v.([]any); isList {
			for _, item := range list {
				ok = ok && scalar(item)
			}
		} else {
			ok = ok && scalar(v)
		}
		if !ok || v == "" {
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

// describe is the description, or without one what the text begins with.
func describe(matter map[string]any, body string, limit int) string {
	s, _ := matter["description"].(string)
	if s = strings.TrimSpace(s); s == "" {
		for line := range strings.SplitSeq(body, "\n") {
			if s = strings.TrimSpace(strings.TrimLeft(line, "# ")); s != "" {
				break
			}
		}
	}
	if len(s) <= limit {
		return s
	}
	n := limit - len("…")
	for !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
