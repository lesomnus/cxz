package skillconfig

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
)

// What a project's runtime has of what it was delivered: the contents once, each
// under its digest, and beside them which skill has which.
const (
	deliveredDir  = "skills-delivered"
	deliveredFile = "skills-delivered.json"
	// runtimeFile is where all of it was, in one file, before that.
	runtimeFile = "skills-runtime.json"
	bundled     = "${AGENT_CONFIG_DIR}/skills/"

	// unusedFor is how long contents that no skill has any more are kept. A
	// session that is starting may still read them.
	unusedFor = 10 * time.Minute
)

type delivered struct {
	Skills []Offered `json:"skills"`
}

// contents is what is said beside delivered contents, so that a start does not
// have to look for the files. It is written last: without it they are not there.
type contents struct {
	Files []FileInfo `json:"files"`
}

func (c contents) total() (t total) {
	for _, f := range c.Files {
		t.files, t.bytes = t.files+1, t.bytes+f.Size
	}
	return t
}

func contentsPath(root, digest string) string {
	return filepath.Join(root, deliveredDir, strings.TrimPrefix(digest, "sha256:"))
}

func readJSON(path string, into any) error {
	b, err := os.ReadFile(path)
	if err == nil {
		err = json.Unmarshal(b, into)
	}
	return err
}

// Accept makes an offer what the project has, unless contents are missing: then
// it answers which, and nothing is changed.
func Accept(root string, offer Offer) (missing []string, err error) {
	seen, t := map[string]bool{}, total{}
	if len(offer.Skills) > MaxSkills {
		return nil, over("%d skills were offered, and a project takes at most %d; turn some off", len(offer.Skills), MaxSkills)
	}
	for _, v := range offer.Skills {
		if err := ValidateName(v.Name); err != nil {
			return nil, err
		}
		if !ValidDigest(v.Digest) || seen[v.Name] {
			return nil, fmt.Errorf("%s was offered twice or without a digest", v.Name)
		}
		seen[v.Name] = true
		var c contents
		if err := readJSON(contentsPath(root, v.Digest)+".json", &c); errors.Is(err, fs.ErrNotExist) {
			if !slices.Contains(missing, v.Digest) {
				missing = append(missing, v.Digest)
			}
			continue
		} else if err != nil {
			return nil, err
		}
		had := c.total()
		t = total{t.files + had.files, t.bytes + had.bytes}
	}
	if !t.within(MaxProjectFiles, MaxProjectBytes) {
		return nil, over("the skills offered have %d files and %s together, and a project takes at most %d files and %s; turn some off", t.files, SizeText(t.bytes), MaxProjectFiles, SizeText(MaxProjectBytes))
	}
	if len(missing) > 0 {
		return missing, nil
	}
	if err := SavePlan(root, offer.Plan); err != nil {
		return nil, err
	}
	return nil, accepted(root, offer.Skills)
}

func accepted(root string, skills []Offered) error {
	before, err := deliveredTo(root)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		return err
	}
	if !slices.Equal(before.Skills, skills) || len(skills) == 0 {
		if err := core.WriteJSON(filepath.Join(root, deliveredFile), delivered{Skills: append([]Offered{}, skills...)}); err != nil {
			return err
		}
	}
	if err := os.Remove(filepath.Join(root, runtimeFile)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return discard(root, before.Skills, skills)
}

// discard removes contents that no skill has had for a while, and what was left
// of ones that never arrived whole.
func discard(root string, before, now []Offered) error {
	used := map[string]bool{}
	for _, v := range now {
		used[filepath.Base(contentsPath(root, v.Digest))] = true
	}
	// They count from when they were last used.
	for _, v := range before {
		if at := contentsPath(root, v.Digest); !used[filepath.Base(at)] {
			_ = os.Chtimes(at, time.Time{}, time.Now())
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, deliveredDir))
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range entries {
		if !e.IsDir() || used[e.Name()] {
			continue
		}
		at := filepath.Join(root, deliveredDir, e.Name())
		if info, err := e.Info(); err != nil || time.Since(info.ModTime()) < unusedFor {
			continue
		}
		if err := removeContents(at); err != nil {
			return err
		}
	}
	return nil
}

func removeContents(at string) error {
	if err := os.Remove(at + ".json"); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.RemoveAll(at)
}

// digester is [Digest] of files that come one by one, in order.
type digester struct{ hash.Hash }

func newDigester() digester { return digester{sha256.New()} }

func (d digester) file(path string, executable bool, size int64) {
	io.WriteString(d, path+"\x00"+strconv.FormatBool(executable)+"\x00"+strconv.FormatInt(size, 10)+"\x00")
}

func (d digester) digest() string { return "sha256:" + hex.EncodeToString(d.Sum(nil)) }

// Receive stores contents under their digest, all of them or none. next answers
// io.EOF after the last piece.
func Receive(root, digest string, next func() (Part, error)) (err error) {
	if !ValidDigest(digest) {
		return errors.New(`a digest is "sha256:" and 64 lower-case hex digits`)
	}
	at := contentsPath(root, digest)
	if err := os.MkdirAll(filepath.Dir(at), 0700); err != nil {
		return err
	}
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	staging := filepath.Join(filepath.Dir(at), ".put-"+hex.EncodeToString(suffix[:]))
	if err := os.Mkdir(staging, 0700); err != nil {
		return err
	}
	defer os.RemoveAll(staging)

	var (
		c    contents
		t    total
		sum  = newDigester()
		out  *os.File
		left int64
	)
	defer func() {
		if out != nil {
			out.Close()
		}
	}()
	finish := func() error {
		if out == nil {
			return nil
		}
		if left != 0 {
			return fmt.Errorf("%s arrived without its last %d bytes", c.Files[len(c.Files)-1].Path, left)
		}
		err := out.Close()
		out = nil
		return err
	}
	for {
		p, err := next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return err
		}
		last := ""
		if len(c.Files) > 0 {
			last = c.Files[len(c.Files)-1].Path
		}
		if p.Path != last || last == "" {
			if err := finish(); err != nil {
				return err
			}
			if err := validatePath(p.Path); err != nil {
				return err
			}
			if p.Path < last {
				return fmt.Errorf("%s arrived out of order", p.Path)
			}
			if p.Size < 0 {
				return fmt.Errorf("%s has no size", p.Path)
			}
			t.files, t.bytes = t.files+1, t.bytes+p.Size
			if err := withinSkill("the skill", t.files, t.bytes); err != nil {
				return err
			}
			target := filepath.Join(staging, filepath.FromSlash(p.Path))
			if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
				return err
			}
			if out, err = os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, modeOf(p.Executable)); err != nil {
				return err
			}
			c.Files, left = append(c.Files, FileInfo{p.Path, p.Size, p.Executable}), p.Size
			sum.file(p.Path, p.Executable, p.Size)
		}
		if left -= int64(len(p.Data)); left < 0 {
			return fmt.Errorf("%s is longer than it was said to be", p.Path)
		}
		sum.Write(p.Data)
		if _, err := out.Write(p.Data); err != nil {
			return err
		}
	}
	if err := finish(); err != nil {
		return err
	}
	if got := sum.digest(); got != digest {
		return fmt.Errorf("the skill did not arrive as it was sent: it is %s and was to be %s", got, digest)
	}
	if _, err := os.Stat(at + ".json"); err == nil {
		return nil // Somebody else brought it meanwhile.
	}
	if err := os.Rename(staging, at); err != nil {
		// What is there was left without its list, unless it just got one.
		if _, err := os.Stat(at + ".json"); err == nil {
			return nil
		}
		if err := os.RemoveAll(at); err != nil {
			return err
		}
		if err := os.Rename(staging, at); err != nil {
			return err
		}
	}
	return core.WriteJSON(at+".json", c)
}

func modeOf(executable bool) fs.FileMode {
	if executable {
		return 0700
	}
	return 0600
}

func store(root string, files []File) (digest string, err error) {
	digest = Digest(files)
	if _, err := os.Stat(contentsPath(root, digest) + ".json"); err == nil {
		return digest, nil
	}
	var parts []Part
	_ = Parts(files, func(p Part) error {
		parts = append(parts, p)
		return nil
	})
	return digest, Receive(root, digest, Next(parts))
}

// SaveRuntime takes a delivery that came as one bundle, from a manager that is
// older than offers.
func SaveRuntime(root string, b filemap.Bundle) error {
	if err := b.Validate(); err != nil {
		return err
	}
	skills := map[string][]File{}
	for _, f := range b.Files {
		rest, ok := strings.CutPrefix(filepath.ToSlash(f.Dst), bundled)
		name, file, nested := strings.Cut(rest, "/")
		if !ok || !nested {
			return fmt.Errorf("%s is not a file of a skill", f.Dst)
		}
		if err := ValidateName(name); err != nil {
			return err
		}
		skills[name] = append(skills[name], File{Path: file, Data: f.Content, Executable: f.Executable})
	}
	var offered []Offered
	for _, name := range slices.Sorted(maps.Keys(skills)) {
		digest, err := store(root, skills[name])
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		offered = append(offered, Offered{Name: name, Digest: digest})
	}
	return accepted(root, offered)
}

// deliveredTo reads what a project has. A project that was never told anything
// has no skills, which is no error.
func deliveredTo(root string) (delivered, error) {
	var d delivered
	err := readJSON(filepath.Join(root, deliveredFile), &d)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	return d, err
}

// Delivered is what a project has. What a runtime from before digests left is
// taken over first.
func Delivered(root string) ([]Offered, error) {
	b, err := os.ReadFile(filepath.Join(root, runtimeFile))
	if err == nil {
		var bundle filemap.Bundle
		if bundle, err = filemap.Decode(b); err == nil {
			err = SaveRuntime(root, bundle)
		}
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	d, err := deliveredTo(root)
	return d.Skills, err
}

// Given is a skill that a session gets, as its project's runtime has it.
type Given struct {
	Name, Digest string
	Files        []FileInfo
	dir          string
}

// At is where one of its files is.
func (g Given) At(path string) string { return filepath.Join(g.dir, filepath.FromSlash(path)) }

// verify reads the contents and refuses ones that are not what arrived, as when
// the machine went down before they were on its disk. Those are forgotten, so
// that the next offer brings them again.
func (g Given) verify() error {
	sum := newDigester()
	buf := make([]byte, 256<<10)
	err := func() error {
		for _, info := range g.Files {
			f, err := os.Open(g.At(info.Path))
			if err != nil {
				return err
			}
			sum.file(info.Path, info.Executable, info.Size)
			_, err = io.CopyBuffer(onlyWriter{sum}, onlyReader{f}, buf)
			f.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}()
	if err == nil && sum.digest() == g.Digest {
		return nil
	}
	_ = removeContents(g.dir)
	return fmt.Errorf("the project's copy of the skill %s is damaged; start the session again to have it delivered anew", g.Name)
}

type (
	onlyReader struct{ io.Reader }
	onlyWriter struct{ io.Writer }
)

// GivenTo are the skills one session gets.
func GivenTo(root, session string) ([]Given, error) {
	skills, err := Delivered(root)
	if err != nil {
		return nil, err
	}
	plan, err := loadPlan(root)
	if err != nil {
		return nil, err
	}
	var mine []string
	if plan != nil {
		mine = plan.For(session)
	}
	var out []Given
	for _, v := range skills {
		if plan != nil && !slices.Contains(mine, v.Name) {
			continue
		}
		g := Given{Name: v.Name, Digest: v.Digest, dir: contentsPath(root, v.Digest)}
		var c contents
		if err := readJSON(g.dir+".json", &c); err != nil {
			return nil, fmt.Errorf("the project does not have the skill %s any more; start the session again to have it delivered anew: %w", v.Name, err)
		}
		g.Files = c.Files
		out = append(out, g)
	}
	return out, nil
}

// ApplyRuntime brings a session's skills directory to what that session was
// last told to have. cxz owns that directory: the library is how a skill gets
// there, so a name it does not deliver to this session is one it delivered
// before and no longer does, and it goes. Dot-prefixed entries are left alone
// -- that is where the provider keeps its own skills -- and so is what a skill's
// scripts wrote beside its files. It answers how many files it wrote: one that
// is there as it should be is not written again.
func ApplyRuntime(root, session, config string) (written int, err error) {
	skills, err := GivenTo(root, session)
	if err != nil {
		return 0, err
	}
	tree, keep := Tree{}, map[string]bool{}
	for _, g := range skills {
		if err := g.verify(); err != nil {
			return 0, err
		}
		keep[g.Name] = true
		for _, f := range g.Files {
			tree[path.Join(g.Name, f.Path)] = TreeFile{From: g.At(f.Path), Executable: f.Executable}
		}
	}
	dir := filepath.Join(config, "skills")
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return 0, err
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") || keep[e.Name()] {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return 0, err
		}
	}
	return tree.Write(dir)
}
