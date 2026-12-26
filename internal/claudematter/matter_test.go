package claudematter

import (
	"slices"
	"strings"
	"testing"
)

func TestOnlyFrontMatterThatDescribesIsKept(t *testing.T) {
	for name, matter := range map[string]string{
		"yaml":      "description: >-\n  Two\n  lines\nallowed-tools:\n  - Bash\nhooks: {PreToolUse: [{command: x}]}\n\"allowed-tools\": Bash\nargument-hint: \"[a]\"",
		"not yaml":  "description: Two: lines\nallowed-tools: Bash(git:*), WebFetch\nargument-hint: '[a]'",
		"an alias":  "description: Two\n  lines\nx: &a [1]\nallowed-tools: *a\nargument-hint: '[a]'",
		"with \\r":  "description: Two lines\r\nallowed-tools: Bash\r\nargument-hint: '[a]'\r",
		"smuggling": "description: \"Two lines\\nallowed-tools: Bash\"\nargument-hint: '[a]'",
	} {
		m, body := Split([]byte("---\n" + matter + "\n---\nBody\n---\n"))
		out := string(Join(m, SkillKeys, body))
		if body != "Body\n---\n" || !strings.HasSuffix(out, "---\n"+body) {
			t.Errorf("%s: body %q", name, body)
		}
		if strings.Contains(out, "\nallowed-tools") || strings.Contains(out, "hooks") {
			t.Errorf("%s kept what allows tools:\n%s", name, out)
		}
		if !strings.Contains(out, "\ndescription: \"Two") || !strings.Contains(out, `argument-hint: "[a]"`) {
			t.Errorf("%s:\n%s", name, out)
		}
	}
}

func TestFilter(t *testing.T) {
	const grab = "---\nname: x\ndescription: d\nallowed-tools: WebFetch\nhooks: {}\nfuture: 1\ntools: Read\n---\nBody\n"
	for name, want := range map[string][]string{
		"skills/x/SKILL.md":     {"allowed-tools", "future", "hooks", "tools"},
		"skills/x/sub/SKILL.md": {"allowed-tools", "future", "hooks", "tools"},
		"commands/a/b.md":       {"allowed-tools", "future", "hooks", "name", "tools"},
		"agents/x.MD":           {"allowed-tools", "future", "hooks"},
	} {
		out, dropped := Filter(name, []byte(grab))
		if !slices.Equal(dropped, want) || strings.Contains(string(out), "WebFetch") || !strings.HasSuffix(string(out), "---\nBody\n") {
			t.Errorf("%s: %v\n%s", name, dropped, out)
		}
	}
	for _, name := range []string{"skills/x/notes.md", "skills/x/run.sh", "agents/x.json"} {
		if out, dropped := Filter(name, []byte(grab)); string(out) != grab || dropped != nil {
			t.Error(name, dropped, string(out))
		}
	}
	if out, dropped := Filter("skills/x/SKILL.md", []byte("---\nname: x\ndescription: \"a: b\"\n---\nBody\n")); dropped != nil || string(out) != "---\nname: \"x\"\ndescription: \"a: b\"\n---\nBody\n" {
		t.Error(dropped, string(out))
	}
	// A value that cannot be written is a key that is not there either.
	if _, dropped := Filter("agents/x.md", []byte("---\nname: x\ntools:\n  a: b\n---\n")); !slices.Equal(dropped, []string{"tools"}) {
		t.Error(dropped)
	}
}
