package skillconfig

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/lesomnus/cxz/internal/claudematter"
	"github.com/lesomnus/cxz/internal/filemap"
)

// The library's contents are the manager's own, under its state, written and
// read through the API. It used to be the share directory, edited in place on
// the manager's host; that only ever worked where the editor and the manager
// shared a filesystem, which a Docker installation's volume and a Kubernetes
// manager's volume do not.

// File is one file of a skill, its path relative to the skill's directory.
type File struct {
	Path       string
	Data       []byte
	Executable bool
}

// Library is where the manager keeps skill directories.
func Library(root string) string { return filepath.Join(root, "skills") }

// LegacyLibrary is where skills were kept before the manager owned them: the
// share directory `cxz share` edits. Read only to bring them in.
func LegacyLibrary(root string) string { return filepath.Join(filemap.ShareDir(root), "skills") }

func validatePath(p string) error {
	if len(p) > maxPath {
		return fmt.Errorf("skill file path must be 1-%d characters", maxPath)
	}
	return validateEntry(p)
}

// validateEntry is validatePath for a name in an archive, where a skill's own
// may be below others.
func validateEntry(p string) error {
	switch {
	case p == "" || len(p) > 4*maxPath:
		return fmt.Errorf("skill file path must be 1-%d characters", maxPath)
	case strings.ContainsAny(p, "\\\x00"):
		return fmt.Errorf("skill file path %q must use / and no NUL", p)
	case path.IsAbs(p) || path.Clean(p) != p:
		return fmt.Errorf("skill file path %q must be relative and clean", p)
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." || part == "." {
			return fmt.Errorf("skill file path %q must stay inside the skill", p)
		}
	}
	return nil
}

// Digest is the identity of a skill's contents: paths, executability and bytes,
// independent of order. Equal digests are equal skills.
func Digest(files []File) string {
	h := newDigester()
	for _, f := range inOrder(files) {
		h.file(f.Path, f.Executable, int64(len(f.Data)))
		h.Write(f.Data)
	}
	return h.digest()
}

func inOrder(files []File) []File {
	sorted := append([]File(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	return sorted
}

// Check refuses what cannot be stored or delivered, and reads what the skill
// says about itself from its SKILL.md.
func Check(name string, files []File) (Skill, error) {
	if err := ValidateName(name); err != nil {
		return Skill{}, err
	}
	if len(files) == 0 {
		return Skill{}, fmt.Errorf("%s has no files", name)
	}
	total := int64(0)
	for _, f := range files {
		total += int64(len(f.Data))
	}
	if err := withinSkill(name, len(files), total); err != nil {
		return Skill{}, err
	}
	seen := map[string]bool{}
	var skill []byte
	for _, f := range files {
		if err := validatePath(f.Path); err != nil {
			return Skill{}, err
		}
		if seen[f.Path] {
			return Skill{}, fmt.Errorf("%s lists %s twice", name, f.Path)
		}
		seen[f.Path] = true
		if f.Path == "SKILL.md" {
			skill = f.Data
		}
	}
	// A file and a directory of the same name cannot both be written.
	for p := range seen {
		for dir := path.Dir(p); dir != "."; dir = path.Dir(dir) {
			if seen[dir] {
				return Skill{}, fmt.Errorf("%s has %s as both a file and a directory", name, dir)
			}
		}
	}
	if skill == nil {
		return Skill{}, fmt.Errorf("%s has no SKILL.md", name)
	}
	s, err := parse(name, skill)
	s.Files, s.Size = len(files), total
	return s, err
}

// writeSkill replaces a skill's directory with files, all or nothing: the new
// directory is complete before it takes the name.
func writeSkill(root, name string, files []File) error {
	library := Library(root)
	if err := os.MkdirAll(library, 0700); err != nil {
		return err
	}
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tag := hex.EncodeToString(suffix[:])
	staging := filepath.Join(library, ".put-"+name+"-"+tag)
	if err := os.MkdirAll(staging, 0700); err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	for _, f := range files {
		target := filepath.Join(staging, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		mode := os.FileMode(0600)
		if f.Executable {
			mode = 0700
		}
		if err := os.WriteFile(target, f.Data, mode); err != nil {
			return err
		}
	}
	final := filepath.Join(library, name)
	old := filepath.Join(library, ".old-"+name+"-"+tag)
	if err := os.Rename(final, old); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(staging, final); err != nil {
		_ = os.Rename(old, final)
		return err
	}
	return os.RemoveAll(old)
}

// readDir reads a skill directory back as files.
func readDir(dir string) ([]File, error) {
	var out []File
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return fmt.Errorf("skill must contain regular files only: %s", p)
		}
		if len(out) >= MaxFiles {
			return over("%s has more than %d files, the most that a skill holds", filepath.Base(dir), MaxFiles)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		out = append(out, File{Path: filepath.ToSlash(rel), Data: b, Executable: info.Mode().Perm()&0111 != 0})
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// Put stores a skill whole, replacing what was under its name. A new skill
// starts off; replacing one keeps where it is switched on. It reports the
// skill's record and whether it was new. The contents are the installation's own
// until [SetHub] says otherwise.
func Put(root, name string, files []File) (Skill, bool, error) {
	return PutFrom(root, name, files, Source{}, Expect{})
}

var (
	// ErrExists is a new skill whose name is taken.
	ErrExists = errors.New("already in the library")
	// ErrChanged is a skill that is not as it was when it was read.
	ErrChanged = errors.New("changed since it was read")
)

// Expect is what has to be so for a skill to be stored. It is looked at when it
// is, since reading an archive takes a while.
type Expect struct {
	// New is that there is none of that name, or [ErrExists].
	New bool
	// Updated is when the one there was changed last, or [ErrChanged]. Zero is
	// any time.
	Updated int64
}

// PutFrom is [Put] for a skill out of an archive.
func PutFrom(root, name string, files []File, source Source, expect Expect) (Skill, bool, error) {
	s, err := Check(name, files)
	if err != nil {
		return Skill{}, false, err
	}
	var out Skill
	created := false
	err = edit(root, func(c *Config) error {
		prev, existed := c.Skills[name]
		if existed && expect.New {
			return fmt.Errorf("%s is %w", name, ErrExists)
		}
		if expect.Updated != 0 && prev.Updated != expect.Updated {
			return fmt.Errorf("%s was %w", name, ErrChanged)
		}
		if !existed && len(c.Skills) >= MaxSkills {
			return over("the library has %d skills, the most that it holds; remove one first", len(c.Skills))
		}
		t := now()
		out = prev
		if !existed {
			out = Skill{ID: newID(skillDomain), Created: t}
			created = true
		}
		out.Description, out.Digest, out.Source, out.Updated, out.Hub = s.Description, Digest(files), source, t, false
		out.Files, out.Size = s.Files, s.Size
		before := Config{Skills: map[string]Skill{}, Activations: c.Activations}
		for k, v := range c.Skills {
			before.Skills[k] = v
		}
		c.Skills[name] = out
		if err := c.room(before); err != nil {
			return err
		}
		return writeSkill(root, name, files)
	})
	return out, created, err
}

// Get reads a stored skill back.
func Get(root, name string) ([]File, string, error) {
	if err := ValidateName(name); err != nil {
		return nil, "", err
	}
	c, err := Load(root)
	if err != nil {
		return nil, "", err
	}
	if _, ok := c.Skills[name]; !ok {
		return nil, "", fmt.Errorf("%s is not in the library", name)
	}
	files, err := readDir(filepath.Join(Library(root), name))
	if err != nil {
		return nil, "", err
	}
	return files, Digest(files), nil
}

// Dropped is the front matter keys of a stored skill that Claude is not given.
// It is read from the file rather than kept beside it, since it follows from
// what this version of cxz lets through.
func Dropped(root, name string) []string {
	b, err := os.ReadFile(filepath.Join(Library(root), name, "SKILL.md"))
	if err != nil {
		return nil
	}
	_, dropped := claudematter.Filter("skills/"+name+"/SKILL.md", b)
	return dropped
}

// MigrateLegacy copies registered skills that are only in the share directory
// into the library, once, so delivery reads one place. It reports the names it
// could not bring in; they stay registered and are not delivered until they are
// stored again.
func MigrateLegacy(root string) ([]string, error) {
	c, err := Load(root)
	if err != nil {
		return nil, err
	}
	var failed []string
	changed := false
	for name, s := range c.Skills {
		if _, err := os.Stat(filepath.Join(Library(root), name)); err == nil {
			// One from before sizes were kept is measured here, once.
			if s.Digest == "" || s.Files == 0 {
				if files, err := readDir(filepath.Join(Library(root), name)); err == nil {
					s.contain(files)
					c.Skills[name] = s
					changed = true
				}
			}
			continue
		}
		files, err := readDir(filepath.Join(LegacyLibrary(root), name))
		if err == nil {
			if _, err = Check(name, files); err == nil {
				err = writeSkill(root, name, files)
			}
		}
		if err != nil {
			failed = append(failed, name)
			continue
		}
		s.contain(files)
		c.Skills[name] = s
		changed = true
	}
	if changed {
		if err := save(root, c); err != nil {
			return failed, err
		}
	}
	sort.Strings(failed)
	return failed, nil
}

// contain records what the contents are.
func (s *Skill) contain(files []File) {
	s.Digest, s.Files, s.Size = Digest(files), len(files), 0
	for _, f := range files {
		s.Size += int64(len(f.Data))
	}
}
