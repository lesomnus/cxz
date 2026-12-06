// Package skillconfig holds the installation's Agent Skills library and who
// sees each skill. A skill is a directory with a SKILL.md, read by both
// supported agents from their own config directory, so cxz stores one copy and
// decides which ones are delivered: by the installation's default, a project's
// decision, and a session's, the narrowest winning.
//
// The library is the manager's own (store.go), written and read through the
// API.
package skillconfig

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
)

// Codex installs its own skills into the same directory. Never take the name.
const Reserved = ".system"

const (
	MaxSkills      = 64
	MaxDescription = 1024
	maxSkillFile   = 256 * 1024
	filename       = "skills.json"
	runtimeFile    = "skills-runtime.json"
	planFile       = "skills-plan.json"
)

// The Agent Skills specification: lowercase alphanumerics and single hyphens,
// not leading or trailing, and the name must match its directory.
var validName = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

type Skill struct {
	Description string `json:"description,omitempty"`
	// Digest identifies the stored contents (see Digest).
	Digest string `json:"digest,omitempty"`
	// The default for projects that have not decided for themselves. New
	// skills start off: a name and description are loaded into every session's
	// context whether or not the skill is used.
	Enabled bool `json:"enabled"`
}

type Config struct {
	Skills   map[string]Skill           `json:"skills"`
	Projects map[string]map[string]bool `json:"projects,omitempty"`
	// Sessions are sessions' own decisions, each with the project the session
	// belongs to: a project's delivery has to carry what its sessions turned
	// on, and forgetting a project forgets its sessions' decisions too.
	Sessions map[string]SessionSkills `json:"sessions,omitempty"`
}

type SessionSkills struct {
	Project string          `json:"project"`
	Skills  map[string]bool `json:"skills"`
}

type Entry struct {
	Name        string
	Description string
	Digest      string
	// Set when this project decided for itself rather than inheriting.
	Override *bool
	// Set when the session in view decided for itself.
	SessionOverride *bool
	Effective       bool
}

// Scope is whose view a listing answers with: the installation's defaults (both
// empty), a project's, or one session's within its project.
type Scope struct {
	Project string
	Session string
}

// Listing is the library as one scope sees it. Every operation returns one,
// because a change to activation is only legible next to what it changed.
type Listing struct {
	Entries []Entry
	Message string
}

func ValidateName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("skill name required")
	case len(name) > 64:
		return fmt.Errorf("skill name exceeds 64 characters")
	case name == Reserved:
		return fmt.Errorf("%s is reserved for the provider's own skills", Reserved)
	case !validName.MatchString(name):
		return fmt.Errorf("skill name must be lowercase letters, digits and single hyphens: %s", name)
	}
	return nil
}

type frontmatter struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

// Read reports what a skill directory declares about itself.
func Read(library, name string) (Skill, error) {
	if err := ValidateName(name); err != nil {
		return Skill{}, err
	}
	b, err := os.ReadFile(filepath.Join(library, name, "SKILL.md"))
	if os.IsNotExist(err) {
		return Skill{}, fmt.Errorf("%s has no SKILL.md", name)
	}
	if err != nil {
		return Skill{}, err
	}
	return parse(name, b)
}

// parse refuses what the specification refuses: the frontmatter's name has to
// match the directory that holds it, so a skill cannot be delivered under a
// name it does not answer to.
func parse(name string, b []byte) (Skill, error) {
	if len(b) > maxSkillFile {
		return Skill{}, fmt.Errorf("SKILL.md exceeds %d KiB", maxSkillFile/1024)
	}
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return Skill{}, fmt.Errorf("%s: SKILL.md must begin with YAML frontmatter", name)
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return Skill{}, fmt.Errorf("%s: SKILL.md frontmatter is not terminated", name)
	}
	var f frontmatter
	if err := yaml.Unmarshal([]byte(text[4:4+end]), &f); err != nil {
		return Skill{}, fmt.Errorf("%s: %w", name, err)
	}
	if f.Name != name {
		return Skill{}, fmt.Errorf("%s: SKILL.md declares name %q, which is not its directory", name, f.Name)
	}
	if f.Description == "" {
		return Skill{}, fmt.Errorf("%s: SKILL.md needs a description", name)
	}
	if len(f.Description) > MaxDescription {
		return Skill{}, fmt.Errorf("%s: description exceeds %d characters", name, MaxDescription)
	}
	return Skill{Description: f.Description}, nil
}

func Load(root string) (Config, error) {
	c := Config{Skills: map[string]Skill{}}
	b, err := os.ReadFile(filepath.Join(root, filename))
	if os.IsNotExist(err) {
		return c, nil
	}
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(b, &c); err != nil {
		return c, err
	}
	if c.Skills == nil {
		c.Skills = map[string]Skill{}
	}
	return c, nil
}

func save(root string, c Config) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	return core.WriteJSON(filepath.Join(root, filename), c)
}

// effective is one skill's answer in a scope: the session's own decision, else
// its project's, else the installation's default.
func (c Config) effective(name string, scope Scope) (on bool, project, session *bool) {
	on = c.Skills[name].Enabled
	if v, ok := c.Projects[scope.Project][name]; ok {
		on, project = v, &v
	}
	if scope.Session != "" {
		if v, ok := c.Sessions[scope.Session].Skills[name]; ok {
			on, session = v, &v
		}
	}
	return on, project, session
}

// Resolve names the skills a scope receives.
func (c Config) Resolve(scope Scope) []string {
	var out []string
	for name := range c.Skills {
		if on, _, _ := c.effective(name, scope); on {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// scope fills in a session's project: a session is always seen within its own.
func (c Config) scope(s Scope) Scope {
	if s.Session != "" {
		if v, ok := c.Sessions[s.Session]; ok && v.Project != "" {
			s.Project = v.Project
		}
	}
	return s
}

func (c Config) View(scope Scope) Listing {
	scope = c.scope(scope)
	r := Listing{Entries: []Entry{}}
	for name, s := range c.Skills {
		on, project, session := c.effective(name, scope)
		r.Entries = append(r.Entries, Entry{Name: name, Description: s.Description, Digest: s.Digest, Override: project, SessionOverride: session, Effective: on})
	}
	sort.Slice(r.Entries, func(i, j int) bool { return r.Entries[i].Name < r.Entries[j].Name })
	return r
}

// Plan is what a project runtime is told about who gets which skill: the
// project's own set, and each of its sessions' decisions against it.
type Plan struct {
	Default  []string                   `json:"default"`
	Sessions map[string]map[string]bool `json:"sessions,omitempty"`
}

func (c Config) Plan(project string) Plan {
	p := Plan{Default: c.Resolve(Scope{Project: project})}
	for id, s := range c.Sessions {
		if s.Project != project || len(s.Skills) == 0 {
			continue
		}
		if p.Sessions == nil {
			p.Sessions = map[string]map[string]bool{}
		}
		decided := map[string]bool{}
		for name, on := range s.Skills {
			if _, ok := c.Skills[name]; ok {
				decided[name] = on
			}
		}
		p.Sessions[id] = decided
	}
	return p
}

// For names the skills one session gets.
func (p Plan) For(session string) []string {
	on := map[string]bool{}
	for _, name := range p.Default {
		on[name] = true
	}
	for name, v := range p.Sessions[session] {
		on[name] = v
	}
	var out []string
	for name, v := range on {
		if v {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out
}

// Mappings describes what a project's delivery carries: every skill any of its
// sessions may see. Both agents read their skills from their own configuration
// directory, so one destination serves either of them and no mapping needs an
// agent.
func (c Config) Mappings(root, project string) []filemap.Mapping {
	carried := map[string]bool{}
	plan := c.Plan(project)
	for _, name := range plan.Default {
		carried[name] = true
	}
	for _, decided := range plan.Sessions {
		for name, on := range decided {
			if on {
				carried[name] = true
			}
		}
	}
	names := make([]string, 0, len(carried))
	for name := range carried {
		names = append(names, name)
	}
	sort.Strings(names)
	library, _ := filepath.Abs(Library(root))
	var out []filemap.Mapping
	for _, name := range names {
		out = append(out, filemap.Mapping{
			Src: filepath.Join(library, name),
			// Slash-joined on purpose: the destination is a container path.
			Dst: "${AGENT_CONFIG_DIR}/skills/" + name,
		})
	}
	return out
}

// List reports the library without changing it, as scope sees it.
func List(root string, scope Scope) (Listing, error) {
	c, err := Load(root)
	if err != nil {
		return Listing{}, err
	}
	return c.View(scope), nil
}

// Add brings a skill in from the share directory (Import). Kept for clients
// that registered skills by name before the library was the manager's.
func Add(root, project, name string) (Listing, error) {
	return Import(root, project, name)
}

// Remove deletes a skill: its registration, every decision about it, and its
// stored files.
func Remove(root, project, name string) (Listing, error) {
	return edit(root, Scope{Project: project}, name, func(c *Config) (string, error) {
		if err := c.registered(name); err != nil {
			return "", err
		}
		delete(c.Skills, name)
		for _, p := range c.Projects {
			delete(p, name)
		}
		for _, s := range c.Sessions {
			delete(s.Skills, name)
		}
		if err := os.RemoveAll(filepath.Join(Library(root), name)); err != nil {
			return "", err
		}
		return name + " removed", nil
	})
}

// SetDefault decides what a project sees when it has not decided for itself.
func SetDefault(root, name string, enabled bool) (Listing, error) {
	return edit(root, Scope{}, name, func(c *Config) (string, error) {
		if err := c.registered(name); err != nil {
			return "", err
		}
		s := c.Skills[name]
		s.Enabled = enabled
		c.Skills[name] = s
		return "", nil
	})
}

// SetProject decides for one project, overriding the default.
func SetProject(root, project, name string, enabled bool) (Listing, error) {
	if project == "" {
		return Listing{}, fmt.Errorf("a project skill needs a project")
	}
	return edit(root, Scope{Project: project}, name, func(c *Config) (string, error) {
		if err := c.registered(name); err != nil {
			return "", err
		}
		if c.Projects == nil {
			c.Projects = map[string]map[string]bool{}
		}
		if c.Projects[project] == nil {
			c.Projects[project] = map[string]bool{}
		}
		c.Projects[project][name] = enabled
		return "", nil
	})
}

// ClearProject drops a project's own decision so it inherits again. There is
// nowhere here to put an on or an off, which is the point of it being its own
// call: restoring a default is not a third value of one.
func ClearProject(root, project, name string) (Listing, error) {
	if project == "" {
		return Listing{}, fmt.Errorf("inherit needs a project to restore")
	}
	return edit(root, Scope{Project: project}, name, func(c *Config) (string, error) {
		delete(c.Projects[project], name)
		if len(c.Projects[project]) == 0 {
			delete(c.Projects, project)
		}
		return "", nil
	})
}

// SetSession decides for one session, overriding its project's view. project
// is the session's own, which the caller knows and this package does not.
func SetSession(root, project, session, name string, enabled bool) (Listing, error) {
	if project == "" || session == "" {
		return Listing{}, fmt.Errorf("a session skill needs a session and its project")
	}
	return edit(root, Scope{Project: project, Session: session}, name, func(c *Config) (string, error) {
		if err := c.registered(name); err != nil {
			return "", err
		}
		if c.Sessions == nil {
			c.Sessions = map[string]SessionSkills{}
		}
		s := c.Sessions[session]
		s.Project = project
		if s.Skills == nil {
			s.Skills = map[string]bool{}
		}
		s.Skills[name] = enabled
		c.Sessions[session] = s
		return "", nil
	})
}

// ClearSession drops a session's own decision so it follows its project again.
func ClearSession(root, session, name string) (Listing, error) {
	if session == "" {
		return Listing{}, fmt.Errorf("inherit needs a session to restore")
	}
	return edit(root, Scope{Session: session}, name, func(c *Config) (string, error) {
		s, ok := c.Sessions[session]
		if !ok {
			return "", nil
		}
		delete(s.Skills, name)
		if len(s.Skills) == 0 {
			delete(c.Sessions, session)
		} else {
			c.Sessions[session] = s
		}
		return "", nil
	})
}

// ForgetSession drops everything a session decided; the session is gone.
func ForgetSession(root, session string) error {
	c, err := Load(root)
	if err != nil {
		return err
	}
	if _, ok := c.Sessions[session]; !ok {
		return nil
	}
	delete(c.Sessions, session)
	return save(root, c)
}

func (c Config) registered(name string) error {
	if _, ok := c.Skills[name]; !ok {
		return fmt.Errorf("%s is not registered", name)
	}
	return nil
}

// edit is the part every change shares: the name is valid, the config is read
// and written once, and the view that comes back is the one the caller asked
// for rather than the one the change happened to touch.
func edit(root string, scope Scope, name string, change func(*Config) (string, error)) (Listing, error) {
	if err := ValidateName(name); err != nil {
		return Listing{}, err
	}
	c, err := Load(root)
	if err != nil {
		return Listing{}, err
	}
	message, err := change(&c)
	if err != nil {
		return Listing{}, err
	}
	if err := save(root, c); err != nil {
		return Listing{}, err
	}
	out := c.View(scope)
	out.Message = message
	return out, nil
}

func RuntimePath(root string) string { return filepath.Join(root, runtimeFile) }

// LoadRuntime reads what the manager last delivered to this project. A project
// that has never been told anything has no skills, not an error.
func LoadRuntime(root string) (filemap.Bundle, error) {
	b, err := os.ReadFile(RuntimePath(root))
	if os.IsNotExist(err) {
		return filemap.Bundle{}, nil
	}
	if err != nil {
		return filemap.Bundle{}, err
	}
	return filemap.Decode(b)
}

func SaveRuntime(root string, b filemap.Bundle) error {
	if err := b.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	return core.WriteJSON(RuntimePath(root), b)
}

// Delivered names the skills a bundle carries, read back from the destinations
// the manager wrote.
func Delivered(b filemap.Bundle) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range b.Files {
		rest, ok := strings.CutPrefix(filepath.ToSlash(f.Dst), "${AGENT_CONFIG_DIR}/skills/")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(rest, "/")
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// SavePlan keeps who gets which of the delivered skills. An empty plan is a
// manager that sends none, and leaves every delivered skill to every session.
func SavePlan(root string, raw []byte) error {
	path := filepath.Join(root, planFile)
	if len(raw) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	var p Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("invalid skills plan: %w", err)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	return core.WriteJSON(path, p)
}

func loadPlan(root string) (*Plan, error) {
	b, err := os.ReadFile(filepath.Join(root, planFile))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var p Plan
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// ApplyRuntime brings a session's skills directory to what that session was
// last told to have. cxz owns that directory: the library is how a skill gets
// there, so a name it does not deliver to this session is one it delivered
// before and no longer does, and it goes. Dot-prefixed entries are left alone
// -- that is where the provider keeps its own skills.
func ApplyRuntime(root, session, agent, config, home, workspace string) error {
	b, err := LoadRuntime(root)
	if err != nil {
		return err
	}
	plan, err := loadPlan(root)
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	if plan == nil {
		for _, name := range Delivered(b) {
			keep[name] = true
		}
	} else {
		for _, name := range plan.For(session) {
			keep[name] = true
		}
		mine := filemap.Bundle{}
		for _, f := range b.Files {
			rest, ok := strings.CutPrefix(filepath.ToSlash(f.Dst), "${AGENT_CONFIG_DIR}/skills/")
			name, _, _ := strings.Cut(rest, "/")
			if ok && !keep[name] {
				continue
			}
			mine.Files = append(mine.Files, f)
		}
		b = mine
	}
	dir := filepath.Join(config, "skills")
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || keep[e.Name()] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return err
		}
	}
	return filemap.ApplyBundle(b, agent, config, home, workspace)
}

// ForgetProject leaves global skill definitions and shared files intact.
// The manager serializes this with other skill configuration changes.
func ForgetProject(root, project string) error {
	c, err := Load(root)
	if err != nil {
		return err
	}
	changed := false
	if _, ok := c.Projects[project]; ok {
		delete(c.Projects, project)
		changed = true
	}
	for id, s := range c.Sessions {
		if s.Project == project {
			delete(c.Sessions, id)
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return save(root, c)
}

// MigrateProject preserves project overrides when its legacy handle is retired.
func MigrateProject(root, old, next string) error {
	c, err := Load(root)
	if err != nil {
		return err
	}
	for id, s := range c.Sessions {
		if s.Project == old {
			s.Project = next
			c.Sessions[id] = s
		}
	}
	values, ok := c.Projects[old]
	if !ok {
		return save(root, c)
	}
	if c.Projects[next] == nil {
		c.Projects[next] = map[string]bool{}
	}
	for key, value := range values {
		if _, exists := c.Projects[next][key]; !exists {
			c.Projects[next][key] = value
		}
	}
	delete(c.Projects, old)
	return save(root, c)
}
