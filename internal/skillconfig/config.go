// Package skillconfig holds the installation's Agent Skills library and who
// sees each skill. A skill is a directory with a SKILL.md, read by both
// supported agents from their own config directory, so cxz stores one copy and
// decides which ones are delivered: by the installation's default, a project's
// decision, and a session's, the narrowest winning.
//
// These are the records behind the Skill and SkillActivation entities: the
// library's contents are the manager's own files (store.go), and this index
// beside them says what each skill is and who decided what about it.
package skillconfig

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/lesomnus/cxz/internal/claudematter"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/payday/pdid"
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

	// The entities' domains (proto/cxz/skill.proto), which their ids carry.
	skillDomain      = 19
	activationDomain = 20
)

// The Agent Skills specification: lowercase alphanumerics and single hyphens,
// not leading or trailing, and the name must match its directory.
var validName = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// Skill is one skill's record. Its name is the key it is stored under.
type Skill struct {
	ID          string `json:"id,omitempty"`
	Description string `json:"description,omitempty"`
	// Digest identifies the stored contents (see Digest).
	Digest string `json:"digest,omitempty"`
	// Source is the archive that the contents came in, empty for contents that
	// came as files or were edited since.
	Source Source `json:"source,omitzero"`
	// The default for projects that have not decided for themselves. New
	// skills start off: a name and description are loaded into every session's
	// context whether or not the skill is used.
	Enabled bool `json:"enabled"`
	// A hub brought it and keeps it.
	Hub     bool  `json:"hub,omitempty"`
	Created int64 `json:"created,omitempty"`
	Updated int64 `json:"updated,omitempty"`
}

// Source is the archive a skill was read from.
type Source struct {
	// URL is where it was fetched, without the query, which may hold a secret.
	// Empty for one that was sent.
	URL string `json:"url,omitempty"`
	// Digest and Size are of the archive's bytes.
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
	// Path is the skill's directory in it.
	Path string `json:"path,omitempty"`
}

// Activation is one project's or one session's own decision about one skill.
// A session's carries its project too: a project's delivery has to carry what
// its sessions turned on, and forgetting a project forgets its sessions'
// decisions.
type Activation struct {
	ID      string `json:"id"`
	Skill   string `json:"skill"`
	Project string `json:"project"`
	Session string `json:"session,omitempty"`
	Enabled bool   `json:"enabled"`
	Created int64  `json:"created"`
	Updated int64  `json:"updated"`
}

type Config struct {
	Skills      map[string]Skill `json:"skills"`
	Activations []Activation     `json:"activations,omitempty"`
	Repository  Repository       `json:"repository,omitzero"`
	// The maps decisions were kept in before they were records. Read only to
	// convert them; never written.
	LegacyProjects map[string]map[string]bool `json:"projects,omitempty"`
	LegacySessions map[string]legacySession   `json:"sessions,omitempty"`
}

type legacySession struct {
	Project string          `json:"project"`
	Skills  map[string]bool `json:"skills"`
}

type Entry struct {
	Name        string
	Description string
	Digest      string
	Source      Source
	Hub         bool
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

// Listing is the library as one scope sees it.
type Listing struct {
	Entries []Entry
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

// readMatter reads what a SKILL.md says of itself.
func readMatter(b []byte) (frontmatter, error) {
	var f frontmatter
	if len(b) > maxSkillFile {
		return f, fmt.Errorf("SKILL.md exceeds %d KiB", maxSkillFile/1024)
	}
	text := strings.ReplaceAll(string(b), "\r\n", "\n")
	if !strings.HasPrefix(text, "---\n") {
		return f, fmt.Errorf("SKILL.md must begin with YAML frontmatter")
	}
	end := strings.Index(text[4:], "\n---")
	if end < 0 {
		return f, fmt.Errorf("SKILL.md frontmatter is not terminated")
	}
	if claudematter.Aliases(text[4 : 4+end]) {
		// Read as Claude is given it, without expanding any.
		matter, _ := claudematter.Split(b)
		f.Name, _ = matter["name"].(string)
		f.Description, _ = matter["description"].(string)
		return f, nil
	}
	if err := yaml.Unmarshal([]byte(text[4:4+end]), &f); err != nil {
		return f, err
	}
	return f, nil
}

// parse refuses what the specification refuses: the frontmatter's name has to
// match the directory that holds it, so a skill cannot be delivered under a
// name it does not answer to.
func parse(name string, b []byte) (Skill, error) {
	f, err := readMatter(b)
	if err != nil {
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

func now() int64 { return time.Now().UnixMilli() }

func newID(domain uint16) string { return pdid.New(pdid.Domain(domain)).Uuid().String() }

// Load reads the index, giving every record what a record has -- an id and
// its times -- and turning decisions kept as maps into records. The result is
// written the next time anything is saved.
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
	t := now()
	for name, s := range c.Skills {
		if s.ID == "" {
			s.ID = newID(skillDomain)
		}
		if s.Created == 0 {
			s.Created, s.Updated = t, t
		}
		c.Skills[name] = s
	}
	projects := make([]string, 0, len(c.LegacyProjects))
	for project := range c.LegacyProjects {
		projects = append(projects, project)
	}
	sort.Strings(projects)
	for _, project := range projects {
		for name, on := range c.LegacyProjects[project] {
			c.Activations = append(c.Activations, Activation{ID: newID(activationDomain), Skill: name, Project: project, Enabled: on, Created: t, Updated: t})
		}
	}
	for session, s := range c.LegacySessions {
		for name, on := range s.Skills {
			c.Activations = append(c.Activations, Activation{ID: newID(activationDomain), Skill: name, Project: s.Project, Session: session, Enabled: on, Created: t, Updated: t})
		}
	}
	c.LegacyProjects, c.LegacySessions = nil, nil
	return c, nil
}

func save(root string, c Config) error {
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	c.LegacyProjects, c.LegacySessions = nil, nil
	return core.WriteJSON(filepath.Join(root, filename), c)
}

// decision finds the activation a scope's own decision about a skill is: a
// session's when scope names one, else its project's.
func (c Config) decision(name string, scope Scope) (int, bool) {
	for i, a := range c.Activations {
		if a.Skill != name {
			continue
		}
		if scope.Session != "" {
			if a.Session == scope.Session {
				return i, true
			}
			continue
		}
		if a.Session == "" && a.Project == scope.Project && scope.Project != "" {
			return i, true
		}
	}
	return -1, false
}

// effective is one skill's answer in a scope: the session's own decision, else
// its project's, else the installation's default.
func (c Config) effective(name string, scope Scope) (on bool, project, session *bool) {
	on = c.Skills[name].Enabled
	if i, ok := c.decision(name, Scope{Project: scope.Project}); ok {
		v := c.Activations[i].Enabled
		on, project = v, &v
	}
	if scope.Session != "" {
		if i, ok := c.decision(name, Scope{Session: scope.Session}); ok {
			v := c.Activations[i].Enabled
			on, session = v, &v
		}
	}
	return on, project, session
}

// scope fills in a session's project: a session is always seen within its own.
func (c Config) scope(s Scope) Scope {
	if s.Session != "" {
		for _, a := range c.Activations {
			if a.Session == s.Session && a.Project != "" {
				s.Project = a.Project
				break
			}
		}
	}
	return s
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

func (c Config) View(scope Scope) Listing {
	scope = c.scope(scope)
	r := Listing{Entries: []Entry{}}
	for name, s := range c.Skills {
		on, project, session := c.effective(name, scope)
		r.Entries = append(r.Entries, Entry{Name: name, Description: s.Description, Digest: s.Digest, Source: s.Source, Hub: s.Hub, Override: project, SessionOverride: session, Effective: on})
	}
	sort.Slice(r.Entries, func(i, j int) bool { return r.Entries[i].Name < r.Entries[j].Name })
	return r
}

// Plan is what a project runtime is told about who gets which skill: the
// project's own set, and each of its sessions' decisions against it.
type Plan struct {
	Default  []string                   `json:"default"`
	Sessions map[string]map[string]bool `json:"sessions,omitempty"`
	// RepositoryOff is whether what the repository keeps for Claude is left
	// out. It is the exception that is said, so that a manager from before it
	// means the default.
	RepositoryOff bool `json:"repository_off,omitempty"`
}

func (c Config) Plan(project string) Plan {
	p := Plan{Default: c.Resolve(Scope{Project: project}), RepositoryOff: !c.Repository.On(project)}
	for _, a := range c.Activations {
		if a.Session == "" || a.Project != project {
			continue
		}
		if _, ok := c.Skills[a.Skill]; !ok {
			continue
		}
		if p.Sessions == nil {
			p.Sessions = map[string]map[string]bool{}
		}
		if p.Sessions[a.Session] == nil {
			p.Sessions[a.Session] = map[string]bool{}
		}
		p.Sessions[a.Session][a.Skill] = a.Enabled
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

// List reports the library as scope sees it.
func List(root string, scope Scope) (Listing, error) {
	c, err := Load(root)
	if err != nil {
		return Listing{}, err
	}
	return c.View(scope), nil
}

// Records is every skill and every decision, as the entities read them.
func Records(root string) (map[string]Skill, []Activation, error) {
	c, err := Load(root)
	if err != nil {
		return nil, nil, err
	}
	return c.Skills, c.Activations, nil
}

// SetEnabled decides the installation's default for one skill.
func SetEnabled(root, name string, enabled bool) (Skill, error) {
	var out Skill
	err := edit(root, func(c *Config) error {
		s, ok := c.Skills[name]
		if !ok {
			return fmt.Errorf("%s is not in the library", name)
		}
		if s.Enabled != enabled {
			s.Enabled, s.Updated = enabled, now()
		}
		c.Skills[name] = s
		out = s
		return nil
	})
	return out, err
}

// SetHub records whether a hub brought the skill as it is.
func SetHub(root, name string, hub bool) (Skill, error) {
	var out Skill
	err := edit(root, func(c *Config) error {
		s, ok := c.Skills[name]
		if !ok {
			return fmt.Errorf("%s is not in the library", name)
		}
		if s.Hub != hub {
			s.Hub, s.Updated = hub, now()
		}
		c.Skills[name] = s
		out = s
		return nil
	})
	return out, err
}

// Erase deletes a skill: its record, every decision about it, and its files.
func Erase(root, name string) (Skill, error) {
	var out Skill
	err := edit(root, func(c *Config) error {
		s, ok := c.Skills[name]
		if !ok {
			return fmt.Errorf("%s is not in the library", name)
		}
		delete(c.Skills, name)
		kept := c.Activations[:0]
		for _, a := range c.Activations {
			if a.Skill != name {
				kept = append(kept, a)
			}
		}
		c.Activations = kept
		out = s
		return os.RemoveAll(filepath.Join(Library(root), name))
	})
	return out, err
}

// Activate records a project's or a session's own decision about a skill,
// replacing the one it had. A session's decision needs its project, which the
// caller knows and this package does not.
func Activate(root, name string, scope Scope, enabled bool) (Activation, error) {
	if scope.Project == "" {
		return Activation{}, fmt.Errorf("a decision needs a project, and a session's needs its project")
	}
	var out Activation
	err := edit(root, func(c *Config) error {
		if _, ok := c.Skills[name]; !ok {
			return fmt.Errorf("%s is not in the library", name)
		}
		t := now()
		if i, ok := c.decision(name, scope); ok {
			a := c.Activations[i]
			if a.Enabled != enabled {
				a.Enabled, a.Updated = enabled, t
			}
			c.Activations[i] = a
			out = a
			return nil
		}
		out = Activation{ID: newID(activationDomain), Skill: name, Project: scope.Project, Session: scope.Session, Enabled: enabled, Created: t, Updated: t}
		c.Activations = append(c.Activations, out)
		return nil
	})
	return out, err
}

// SetActivation changes a decision found by its id.
func SetActivation(root, id string, enabled bool) (Activation, error) {
	var out Activation
	err := edit(root, func(c *Config) error {
		for i, a := range c.Activations {
			if a.ID != id {
				continue
			}
			if a.Enabled != enabled {
				a.Enabled, a.Updated = enabled, now()
			}
			c.Activations[i] = a
			out = a
			return nil
		}
		return fmt.Errorf("no skill decision %s", id)
	})
	return out, err
}

// EraseActivation drops a decision, so its project or session inherits again.
// It is found by its id, or by its skill and scope when id is empty.
func EraseActivation(root, id, name string, scope Scope) (Activation, error) {
	var out Activation
	err := edit(root, func(c *Config) error {
		at := -1
		if id != "" {
			for i, a := range c.Activations {
				if a.ID == id {
					at = i
					break
				}
			}
		} else if i, ok := c.decision(name, scope); ok {
			at = i
		}
		if at < 0 {
			return fmt.Errorf("no such skill decision")
		}
		out = c.Activations[at]
		c.Activations = append(c.Activations[:at], c.Activations[at+1:]...)
		return nil
	})
	return out, err
}

// edit is the part every change shares: the index is read and written once.
func edit(root string, change func(*Config) error) error {
	c, err := Load(root)
	if err != nil {
		return err
	}
	if err := change(&c); err != nil {
		return err
	}
	return save(root, c)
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
	b, keep, err := forSession(root, session)
	if err != nil {
		return err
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

// Runtime is the files of the skills one session gets.
func Runtime(root, session string) (filemap.Bundle, error) {
	b, _, err := forSession(root, session)
	return b, err
}

func forSession(root, session string) (filemap.Bundle, map[string]bool, error) {
	b, err := LoadRuntime(root)
	if err != nil {
		return b, nil, err
	}
	plan, err := loadPlan(root)
	if err != nil {
		return b, nil, err
	}
	keep := map[string]bool{}
	if plan == nil {
		for _, name := range Delivered(b) {
			keep[name] = true
		}
		return b, keep, nil
	}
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
	return mine, keep, nil
}

// ForgetProject drops a project's decisions and its sessions'; the project is
// gone. Skills and shared files stay.
func ForgetProject(root, project string) error {
	c, err := Load(root)
	if err != nil {
		return err
	}
	if _, ok := c.Repository.Projects[project]; ok {
		delete(c.Repository.Projects, project)
		if err := save(root, c); err != nil {
			return err
		}
	}
	return forget(root, func(a Activation) bool { return a.Project == project })
}

// ForgetSession drops everything a session decided; the session is gone.
func ForgetSession(root, session string) error {
	return forget(root, func(a Activation) bool { return a.Session == session })
}

func forget(root string, gone func(Activation) bool) error {
	c, err := Load(root)
	if err != nil {
		return err
	}
	kept := c.Activations[:0]
	for _, a := range c.Activations {
		if !gone(a) {
			kept = append(kept, a)
		}
	}
	if len(kept) == len(c.Activations) {
		return nil
	}
	c.Activations = kept
	return save(root, c)
}

// MigrateProject moves decisions from a project's retired handle to its new
// one. A decision the new handle already has wins.
func MigrateProject(root, old, next string) error {
	c, err := Load(root)
	if err != nil {
		return err
	}
	changed := false
	kept := c.Activations[:0]
	for _, a := range c.Activations {
		if a.Project != old {
			kept = append(kept, a)
			continue
		}
		changed = true
		if a.Session == "" {
			if _, exists := c.decision(a.Skill, Scope{Project: next}); exists {
				continue
			}
		}
		a.Project = next
		kept = append(kept, a)
	}
	if on, ok := c.Repository.Projects[old]; ok {
		changed = true
		delete(c.Repository.Projects, old)
		if _, exists := c.Repository.Projects[next]; !exists {
			c.Repository.Projects[next] = on
		}
	}
	if !changed {
		return nil
	}
	c.Activations = kept
	return save(root, c)
}
