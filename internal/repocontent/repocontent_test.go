package repocontent

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"unicode/utf8"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0700)
		if err := os.WriteFile(p, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func item(t *testing.T, c Content, kind, name string) Item {
	t.Helper()
	i := slices.IndexFunc(c.Items, func(v Item) bool { return v.Kind == kind && v.Name == name })
	if i < 0 {
		t.Fatalf("no %s %s in %+v", kind, name, c.Items)
	}
	return c.Items[i]
}

func TestInstructionsAreBounded(t *testing.T) {
	dir := t.TempDir()
	line := strings.Repeat("가", 50) + "\n"
	files := map[string]string{"CLAUDE.md": "START\n@1.md @2.md @3.md @missing.md\n" + strings.Repeat(line, 1<<20/len(line))}
	for i := range 3 {
		files[fmt.Sprintf("%d.md", i+1)] = strings.Repeat(line, MaxInstructions/len(line))
	}
	write(t, dir, files)
	c := Read(dir, nil)
	if len(c.Instructions) > MaxAllInstructions+2048 || !utf8.ValidString(c.Instructions) || strings.Contains(c.Instructions, "\uFFFD") {
		t.Fatal("not cut as text:", len(c.Instructions))
	}
	if i := item(t, c, KindInstructions, "CLAUDE.md"); !i.Delivered || i.Note != NoteCut {
		t.Fatal(i)
	}
	if !strings.Contains(c.Instructions, "START") || !strings.Contains(c.Instructions, "Read CLAUDE.md for it") {
		t.Fatal("what was left out is not said")
	}
	if i := item(t, c, KindInstructions, "3.md"); i.Delivered || i.Note != NoteLarge {
		t.Fatal(i)
	}
	if len(c.Items) != 4 {
		t.Fatal(c.Items)
	}
}

func TestImports(t *testing.T) {
	got := imports("See @docs/a.md, and (not) me@example.com.\n`@code.md`\n```\n@fenced.md\n```\n@~/own.md\n- @b.md\n@/w/c.md")
	if !slices.Equal(got, []string{"docs/a.md", "b.md", "/w/c.md"}) {
		t.Fatal(got)
	}
	dir := t.TempDir()
	// In a circle, relative to the file, by the full path, and deeper than is followed.
	write(t, dir, map[string]string{
		"CLAUDE.md": "@d/1.md\n@" + filepath.Join(dir, "full.md") + "\n@/etc/hostname @../x",
		"full.md":   "FULL",
		"d/1.md":    "ONE\n@2.md\n@../CLAUDE.md", "d/2.md": "TWO\n@3.md", "d/3.md": "THREE\n@4.md", "d/4.md": "FOUR\n@5.md", "d/5.md": "FIVE",
	})
	c := Read(dir, nil)
	for _, want := range []string{"FULL", "ONE", "TWO", "THREE", "FOUR"} {
		if strings.Count(c.Instructions, want) != 1 {
			t.Errorf("%s: %s", want, c.Instructions)
		}
	}
	if strings.Contains(c.Instructions, "FIVE") || item(t, c, KindInstructions, "/etc/hostname").Note != NoteOutside {
		t.Fatal(c.Instructions, c.Items)
	}
}

func TestLinksStayInTheWorkspace(t *testing.T) {
	dir, out := t.TempDir(), t.TempDir()
	write(t, out, map[string]string{"SKILL.md": "OUTSIDE", "data": "OUTSIDE", "agent.md": "OUTSIDE"})
	write(t, dir, map[string]string{
		"AGENTS.md":                      "SHARED",
		".agents/skills/inside/SKILL.md": "---\nname: other\ndescription: d\n---\nIN",
		".claude/skills/mixed/SKILL.md":  "---\ndescription: d\n---\nMIXED",
		".claude/skills/mixed/.mcp.json": "{}",
		".claude/agents/fine.md":         "Fine.",
	})
	for name, to := range map[string]string{
		"CLAUDE.md":                    "AGENTS.md",
		".claude/skills/inside":        "../../.agents/skills/inside",
		".claude/skills/absolute":      filepath.Join(dir, ".agents/skills/inside"),
		".claude/skills/out":           out,
		".claude/skills/mixed/data":    filepath.Join(out, "data"),
		".claude/skills/mixed/up":      "../../../..",
		".claude/skills/mixed/circle":  "circle",
		".claude/skills/mixed/dangles": "nowhere",
		".claude/agents/out.md":        filepath.Join(out, "agent.md"),
		".claude/commands":             out,
	} {
		if err := os.Symlink(to, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	// Opening it would wait for a writer.
	if err := syscall.Mkfifo(filepath.Join(dir, ".claude/skills/mixed/pipe"), 0600); err != nil {
		t.Fatal(err)
	}
	c := Read(dir, nil)
	var files []string
	for _, f := range c.Files {
		files = append(files, f.Dst)
		if strings.Contains(string(f.Content), "OUTSIDE") {
			t.Fatal("read from outside the workspace:", f.Dst)
		}
	}
	if !slices.Equal(files, []string{"skills/absolute/SKILL.md", "skills/inside/SKILL.md", "skills/mixed/SKILL.md", "agents/fine.md"}) {
		t.Fatal(files)
	}
	if !strings.Contains(c.Instructions, "SHARED") {
		t.Fatal(c.Instructions)
	}
	for kind, name := range map[string]string{KindSkill: "out", KindAgent: "out", KindCommand: "commands"} {
		if i := item(t, c, kind, name); i.Note != NoteOutside || i.Delivered {
			t.Error(i)
		}
	}
	if i := item(t, c, KindSkill, "mixed"); i.Note != NotePartial || !i.Delivered {
		t.Fatal(i)
	}
}

func TestNamesAreTheUsersFirst(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		".claude/skills/ship/SKILL.md":     "Ship it.",
		".claude/skills/Review/SKILL.md":   "Review it.",
		".claude/skills/bad name/SKILL.md": "x",
		".claude/commands/ship.md":         "Ship.",
		".claude/commands/db/migrate.md":   "Migrate.",
		".claude/commands/db/seed.md":      "Seed.",
		".claude/agents/a.md":              "---\nname: helper\n---\n",
	})
	names := Names{}
	names.TakeFile("skills/review/SKILL.md", []byte("---\nname: review\n---\n"), "library")
	names.TakeFile("commands/db/seed.md", nil, "mapped")
	names.TakeFile("agents/mine.md", []byte("---\nname: helper\n---\n"), "mapped")
	c := Read(dir, names)
	for _, v := range []struct{ kind, name, by, note string }{
		{KindSkill, "ship", "", ""},
		{KindSkill, "Review", "library", ""},
		{KindSkill, "bad name", "", NoteName},
		{KindCommand, "ship", ByRepository, ""},
		{KindCommand, "db:migrate", "", ""},
		{KindCommand, "db:seed", "mapped", ""},
		{KindAgent, "helper", "mapped", ""},
	} {
		i := item(t, c, v.kind, v.name)
		if i.ShadowedBy != v.by || i.Note != v.note || i.Delivered != (v.by == "" && v.note == "") {
			t.Errorf("%+v, want %+v", i, v)
		}
	}
	if len(names) != 3 {
		t.Fatal("the names given were changed")
	}
}

func TestSkillsAreBounded(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		".claude/skills/aa-big/SKILL.md": "Big.", ".claude/skills/aa-big/data": strings.Repeat("x", MaxBytes),
		".claude/skills/ab-long/SKILL.md": "---\ndescription: " + strings.Repeat("가", maxDescription) + "\n---\n",
		".claude/skills/ac-huge/SKILL.md": strings.Repeat("x", maxDefinition+1),
	}
	for i := range MaxEach + 5 {
		files[fmt.Sprintf(".claude/skills/s%03d/SKILL.md", i)] = "Small."
	}
	write(t, dir, files)
	c := Read(dir, nil)
	for _, name := range []string{"aa-big", "ac-huge", fmt.Sprintf("s%03d", MaxEach)} {
		if i := item(t, c, KindSkill, name); i.Delivered || i.Note != NoteLarge {
			t.Error(i.Name, i.Delivered, i.Note)
		}
	}
	if i := item(t, c, KindSkill, "ab-long"); !i.Delivered || len(i.Description) > maxDescription || !utf8.ValidString(i.Description) {
		t.Fatal(i)
	}
	if len(c.Files) != MaxEach {
		t.Fatal(len(c.Files))
	}
}

func TestOnlyFrontMatterThatDescribesIsKept(t *testing.T) {
	for name, matter := range map[string]string{
		"yaml":      "description: >-\n  Two\n  lines\nallowed-tools:\n  - Bash\nhooks: {PreToolUse: [{command: x}]}\n\"allowed-tools\": Bash\nargument-hint: \"[a]\"",
		"not yaml":  "description: Two: lines\nallowed-tools: Bash(git:*), WebFetch\nargument-hint: '[a]'",
		"an alias":  "description: Two\n  lines\nx: &a [1]\nallowed-tools: *a\nargument-hint: '[a]'",
		"with \\r":  "description: Two lines\r\nallowed-tools: Bash\r\nargument-hint: '[a]'\r",
		"smuggling": "description: \"Two lines\\nallowed-tools: Bash\"\nargument-hint: '[a]'",
	} {
		m, body := split([]byte("---\n" + matter + "\n---\nBody\n---\n"))
		out := string(join(m, skillKeys, body))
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

func TestLinksInACircleEnd(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{".claude/skills/loop/SKILL.md": "Loop.", ".claude/commands/a.md": "A.", ".claude/skills/bad\xff/SKILL.md": "x"})
	for i := range 30 {
		for _, at := range []string{".claude/skills/loop", ".claude/commands"} {
			if err := os.Symlink(".", filepath.Join(dir, at, fmt.Sprintf("x%02d", i))); err != nil {
				t.Fatal(err)
			}
		}
	}
	c := Read(dir, nil)
	if i := item(t, c, KindSkill, "loop"); i.Delivered || i.Note != NoteLarge {
		t.Fatal(i)
	}
	if len(c.Files) > MaxFiles {
		t.Fatal(len(c.Files))
	}
	// Any other string cannot be sent.
	if i := item(t, c, KindSkill, "bad\uFFFD"); i.Delivered {
		t.Fatal(i)
	}
}

func TestAWorkspaceWithNothingOrNotThere(t *testing.T) {
	if c := Read(t.TempDir(), nil); c.Instructions != "" || len(c.Items)+len(c.Files) != 0 {
		t.Fatal(c)
	}
	if c := Read(filepath.Join(t.TempDir(), "gone"), nil); len(c.Files) != 0 || len(c.Items) != 1 {
		t.Fatal(c)
	}
}
