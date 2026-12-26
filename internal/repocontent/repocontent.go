// Package repocontent reads what a project's repository keeps for Claude: its
// CLAUDE.md, and the skills, commands and agents in its .claude directory.
//
// Claude is not left to read them itself, because it reads the repository's
// settings with them, and those can allow tools without asking. So nothing here
// may do that either: front matter is reduced by [claudematter], and only the
// files named here are read at all.
package repocontent

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/lesomnus/cxz/internal/claudematter"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/wsfile"
)

const (
	// MaxInstructions is how much of one instructions file is given, and
	// MaxAllInstructions how much of all of them. All of it is in the context
	// of every turn.
	MaxInstructions    = 64 << 10
	MaxAllInstructions = 128 << 10
	// MaxImports is how many files an instructions file may lead through.
	MaxImports = 4
	// MaxInstructionFiles is how many instructions files there may be.
	MaxInstructionFiles = 32
	// MaxEach is how many skills, how many commands and how many agents. The
	// name and description of each are in the context.
	MaxEach = 64
	// MaxFiles and MaxBytes bound the files of all of them together.
	MaxFiles = 512
	MaxBytes = filemap.Limit

	maxDefinition       = 256 << 10
	maxDescription      = skillconfig.MaxDescription
	maxAgentDescription = 4096
	maxListed           = 1024
	maxDepth            = 8
	// maxOpened is how many files and directories are looked at. Links can
	// make a few directories an endless tree.
	maxOpened = 4096
)

// Why an item is not given, or not whole.
const (
	NoteOutside = "outside"  // it leads outside the workspace
	NoteLarge   = "large"    // it is over a limit
	NoteCut     = "cut"      // only its beginning is given
	NoteName    = "name"     // its name is not one Claude can be given
	NotePartial = "partial"  // some of its files are left out
	NoteBroken  = "unusable" // it cannot be read
)

const (
	KindInstructions = "instructions"
	KindSkill        = "skill"
	KindCommand      = "command"
	KindAgent        = "agent"
)

// ByRepository is what shadows an item when it is another of the repository's.
const ByRepository = "repository"

// Item is one thing the repository has, given to the session or not.
type Item struct {
	Kind, Name, Description string
	// Path is relative to the workspace.
	Path string
	// ShadowedBy is what has the name instead.
	ShadowedBy string
	Note       string
	Delivered  bool
}

// Names is what is taken already, and by what.
type Names map[string]string

// Take records a name. Skills and commands are called the same way, so they
// share theirs.
func (n Names) Take(kind, name, by string) {
	if key := nameKey(kind, name); n[key] == "" {
		n[key] = by
	}
}

// TakeFile records the name that a file of a Claude plugin or configuration
// directory gives something, if it does.
func (n Names) TakeFile(name string, content []byte, by string) {
	top, rest, _ := strings.Cut(name, "/")
	switch top {
	case "skills":
		dir, file, _ := strings.Cut(rest, "/")
		n.Take(KindSkill, dir, by)
		if file != "SKILL.md" {
			return
		}
		matter, _ := claudematter.Split(content)
		if name, ok := matter["name"].(string); ok {
			n.Take(KindSkill, name, by)
		}
	case "commands":
		if base, ok := strings.CutSuffix(rest, ".md"); ok {
			n.Take(KindCommand, strings.ReplaceAll(base, "/", ":"), by)
		}
	case "agents":
		if base, ok := strings.CutSuffix(rest, ".md"); ok {
			n.Take(KindAgent, agentName(content, path.Base(base)), by)
		}
	}
}

func agentName(content []byte, base string) string {
	matter, _ := claudematter.Split(content)
	if name, ok := matter["name"].(string); ok && name != "" {
		return name
	}
	return base
}

func nameKey(kind, name string) string {
	if kind == KindCommand {
		kind = KindSkill
	}
	return kind + "\x00" + strings.ToLower(name)
}

type Content struct {
	// Instructions is for the system prompt.
	Instructions string
	// Files are relative to a Claude plugin's directory.
	Files []filemap.File
	Items []Item
}

type reader struct {
	w     *wsfile.Workspace
	names Names
	out   Content
	bytes int
	// opened counts towards maxOpened.
	opened int
	text   strings.Builder
	left   int
	seen   map[string]bool
}

// Read reads the workspace as it is now. What cannot be used is left out and
// said in the items: no file of a repository keeps a session from starting.
func Read(workspace string, taken Names) Content {
	w, err := wsfile.Open(workspace)
	if err != nil {
		return Content{Items: []Item{{Kind: KindInstructions, Name: "CLAUDE.md", Path: "CLAUDE.md", Note: NoteBroken}}}
	}
	defer w.Close()
	r := &reader{w: w, names: Names{}, left: MaxAllInstructions, seen: map[string]bool{}}
	for k, v := range taken {
		r.names[k] = v
	}
	for _, name := range []string{"CLAUDE.md", ".claude/CLAUDE.md", "CLAUDE.local.md"} {
		r.instructions(name, "", 0)
	}
	r.out.Instructions = r.text.String()
	r.skills()
	r.definitions(KindCommand, ".claude/commands", "commands")
	r.definitions(KindAgent, ".claude/agents", "agents")
	for i := range r.out.Items {
		// A file name can be any bytes; what is said about it is text.
		v := &r.out.Items[i]
		v.Name, v.Path, v.Description = strings.ToValidUTF8(v.Name, "\uFFFD"), strings.ToValidUTF8(v.Path, "\uFFFD"), strings.ToValidUTF8(v.Description, "\uFFFD")
	}
	return r.out
}

func noteOf(err error) string {
	if errors.Is(err, wsfile.ErrOutside) {
		return NoteOutside
	}
	return NoteBroken
}

func (r *reader) instructions(name, from string, depth int) {
	if r.seen[name] || len(r.seen) >= MaxInstructionFiles {
		return
	}
	b, _, more, err := r.w.Read(name, MaxInstructions)
	if errors.Is(err, fs.ErrNotExist) || from != "" && errors.Is(err, wsfile.ErrNotFile) {
		return // In prose, "@" is not always a file.
	}
	r.seen[name] = true
	item := Item{Kind: KindInstructions, Name: name, Path: name}
	if from != "" {
		item.Description = "imported by " + from
	}
	if err != nil {
		item.Note = noteOf(err)
		r.out.Items = append(r.out.Items, item)
		return
	}
	if len(b) > r.left {
		b, more = b[:r.left], true
	}
	if more {
		// Whole lines only.
		b = b[:strings.LastIndexByte(string(b), '\n')+1]
	}
	if strings.IndexByte(string(b), 0) >= 0 {
		item.Note = NoteBroken
		r.out.Items = append(r.out.Items, item)
		return
	}
	text := strings.TrimSpace(strings.ToValidUTF8(string(b), "\uFFFD"))
	if text == "" && !more {
		return
	}
	r.left -= len(b)
	item.Delivered = text != ""
	title := name
	if from != "" {
		title += " (imported by " + from + ")"
	}
	fmt.Fprintf(&r.text, "## %s\n\n", title)
	if text != "" {
		r.text.WriteString(text + "\n\n")
	}
	if more {
		item.Note = NoteCut
		if text == "" {
			item.Note = NoteLarge
		}
		fmt.Fprintf(&r.text, "[cxz left out the rest of this file, which is too long to always have here. Read %s for it.]\n\n", name)
	}
	r.out.Items = append(r.out.Items, item)
	if depth == MaxImports {
		return
	}
	for _, to := range imports(text) {
		if !path.IsAbs(to) {
			to = path.Join(path.Dir(name), to)
		}
		r.instructions(to, name, depth+1)
	}
}

var (
	codeSpan = regexp.MustCompile("`[^`\n]*`")
	mention  = regexp.MustCompile(`(?m)(?:^|\s)@([^\s@]+)`)
)

// imports are the files that a text names as Claude has them named: "@path",
// other than in code.
func imports(text string) []string {
	var prose strings.Builder
	fence := ""
	for line := range strings.SplitSeq(text, "\n") {
		t := strings.TrimSpace(line)
		switch {
		case fence != "":
			if strings.HasPrefix(t, fence) {
				fence = ""
			}
		case strings.HasPrefix(t, "```"), strings.HasPrefix(t, "~~~"):
			fence = t[:3]
		default:
			prose.WriteString(codeSpan.ReplaceAllString(line, " ") + "\n")
		}
	}
	var out []string
	for _, m := range mention.FindAllStringSubmatch(prose.String(), -1) {
		// The home directory is not the repository's.
		if to := strings.TrimRight(m[1], ".,;:!?)]}\"'"); to != "" && !strings.HasPrefix(to, "~") {
			out = append(out, to)
		}
	}
	return out
}

// list is the names in a directory that are not hidden, in order.
func (r *reader) list(dir string) []string {
	names, err := r.w.List(dir, maxListed)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			r.out.Items = append(r.out.Items, Item{Kind: kindOf(dir), Name: path.Base(dir), Path: dir, Note: noteOf(err)})
		}
		return nil
	}
	names = slices.DeleteFunc(names, func(s string) bool { return strings.HasPrefix(s, ".") })
	sort.Strings(names)
	return names
}

func kindOf(dir string) string {
	switch {
	case strings.HasPrefix(dir, ".claude/commands"):
		return KindCommand
	case strings.HasPrefix(dir, ".claude/agents"):
		return KindAgent
	}
	return KindSkill
}

var usable = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(?::[A-Za-z0-9][A-Za-z0-9._-]*)*$`)

// admit decides about an item by its name and by how many there are, and takes
// the name.
func (r *reader) admit(item *Item) bool {
	count := 0
	for _, v := range r.out.Items {
		if v.Kind == item.Kind && v.Delivered {
			count++
		}
	}
	switch by := r.names[nameKey(item.Kind, item.Name)]; {
	case len(item.Name) > 128 || !usable.MatchString(item.Name):
		item.Note = NoteName
	case by != "":
		item.ShadowedBy = by
	case count >= MaxEach:
		item.Note = NoteLarge
	default:
		return true
	}
	return false
}

func (r *reader) add(item *Item, files []filemap.File) {
	size := 0
	for _, f := range files {
		size += len(f.Content)
	}
	if len(r.out.Files)+len(files) > MaxFiles || r.bytes+size > MaxBytes {
		item.Note = NoteLarge
		return
	}
	r.bytes += size
	r.out.Files = append(r.out.Files, files...)
	r.names.Take(item.Kind, item.Name, ByRepository)
	item.Delivered = true
}

func (r *reader) skills() {
	const dir = ".claude/skills"
	for _, name := range r.list(dir) {
		item := Item{Kind: KindSkill, Name: name, Path: path.Join(dir, name)}
		b, _, more, err := r.w.Read(path.Join(item.Path, "SKILL.md"), maxDefinition)
		if err != nil {
			// What has no SKILL.md is not a skill, unless that cannot be told.
			if errors.Is(err, wsfile.ErrOutside) || errors.Is(err, fs.ErrPermission) {
				item.Note = noteOf(err)
				r.out.Items = append(r.out.Items, item)
			}
			continue
		}
		matter, body := claudematter.Split(b)
		item.Description = describe(matter, body, maxDescription)
		if more {
			item.Note = NoteLarge
		} else if r.admit(&item) {
			matter["name"], matter["description"] = name, item.Description
			files := []filemap.File{{Dst: "skills/" + name + "/SKILL.md", Content: claudematter.Join(matter, claudematter.SkillKeys, body)}}
			budget := MaxBytes - r.bytes
			switch whole, fits := r.files(item.Path, "skills/"+name, "", &budget, &files, 0); {
			case !fits:
				item.Note = NoteLarge
			default:
				if !whole {
					item.Note = NotePartial
				}
				r.add(&item, files)
			}
		}
		r.out.Items = append(r.out.Items, item)
	}
}

// files collects a skill's files. whole is whether none had to be left out,
// fits whether they are within the limits.
func (r *reader) files(from, to, at string, budget *int, files *[]filemap.File, depth int) (whole, fits bool) {
	names, err := r.w.List(path.Join(from, at), maxListed)
	if err != nil || depth > maxDepth {
		return false, true
	}
	sort.Strings(names)
	whole = true
	for _, name := range names {
		rel := path.Join(at, name)
		// Hidden files can be a plugin's own configuration.
		if strings.HasPrefix(name, ".") || rel == "SKILL.md" {
			continue
		}
		if strings.ContainsAny(name, "\\\x00\r\n") {
			whole = false
			continue
		}
		if r.opened++; r.opened > maxOpened {
			return false, false
		}
		b, st, more, err := r.w.Read(path.Join(from, rel), int64(*budget))
		switch {
		case err == nil && (more || len(*files) >= MaxFiles):
			return false, false
		case err == nil:
			*budget -= len(b)
			b, _ = claudematter.Filter(to+"/"+rel, b)
			*files = append(*files, filemap.File{Dst: to + "/" + rel, Content: b, Executable: st.Mode().Perm()&0111 != 0})
		case errors.Is(err, wsfile.ErrNotFile) && st.IsDir():
			w, f := r.files(from, to, rel, budget, files, depth+1)
			if !f {
				return false, false
			}
			whole = whole && w
		default:
			whole = false
		}
	}
	return whole, true
}

// definitions reads the commands or the agents, a Markdown file each.
func (r *reader) definitions(kind, dir, to string) {
	r.definitionsIn(kind, dir, to, "", 0)
}

func (r *reader) definitionsIn(kind, dir, to, at string, depth int) {
	for _, name := range r.list(path.Join(dir, at)) {
		rel := path.Join(at, name)
		if r.opened++; r.opened > maxOpened {
			return
		}
		base, md := strings.CutSuffix(name, ".md")
		b, st, more, err := r.w.Read(path.Join(dir, rel), maxDefinition)
		if errors.Is(err, wsfile.ErrNotFile) && st.IsDir() && depth < maxDepth {
			r.definitionsIn(kind, dir, to, rel, depth+1)
			continue
		}
		if !md {
			continue
		}
		item := Item{Kind: kind, Name: strings.ReplaceAll(path.Join(at, base), "/", ":"), Path: path.Join(dir, rel)}
		switch {
		case err != nil:
			item.Note = noteOf(err)
		case more:
			item.Note = NoteLarge
		default:
			matter, body := claudematter.Split(b)
			keys, limit := claudematter.CommandKeys, maxDescription
			if kind == KindAgent {
				keys, limit = claudematter.AgentKeys, maxAgentDescription
				item.Name = agentName(b, base)
				matter["name"] = item.Name
			}
			item.Description = describe(matter, body, limit)
			matter["description"] = item.Description
			if r.admit(&item) {
				r.add(&item, []filemap.File{{Dst: to + "/" + rel, Content: claudematter.Join(matter, keys, body)}})
			}
		}
		r.out.Items = append(r.out.Items, item)
	}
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
