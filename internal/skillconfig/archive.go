package skillconfig

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// A skill travels as an archive: zip, which is what Claude.ai takes and what
// APM's registry publishes, or a gzipped tar, which is what a release of a
// repository is. Agent Skills names no format of its own -- a skill is a
// directory -- so the archive is only how the directory is carried, and what
// the manager keeps is the directory again.
//
// Nobody vouches for an archive, and what is in it runs in sessions. Nothing
// here writes to a disk: the entries of the one skill that is asked for become
// [File]s in memory, held to the limits, and only those that [Check] takes are
// stored.

// zipEpoch is the time every entry of a packed skill carries, the earliest a
// zip can say: a time that changed with each pack would change its digest.
var zipEpoch = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// Pack writes a skill as a zip with nothing in it but the files: sorted, at one
// fixed time, with only the executable bit kept. Equal skills pack to equal
// bytes, so the archive's digest is as stable as the skill's.
func Pack(files []File) ([]byte, error) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range inOrder(files) {
		h := &zip.FileHeader{Name: f.Path, Method: zip.Deflate, Modified: zipEpoch}
		mode := fs.FileMode(0o644)
		if f.Executable {
			mode = 0o755
		}
		h.SetMode(mode)
		if tooRegular(f.Data) {
			h.Method = zip.Store
		}
		fw, err := w.CreateHeader(h)
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write(f.Data); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// tooRegular reports data that deflates so well that an archive of it would be
// refused as one that is made to expand; see [maxRatio]. A small file does not:
// its headers are a hundredth of it.
func tooRegular(b []byte) bool {
	if len(b) < 8<<10 {
		return false
	}
	var n counter
	w, _ := flate.NewWriter(&n, flate.DefaultCompression)
	_, _ = w.Write(b)
	_ = w.Close()
	return len(b) > maxRatio/2*int(n)
}

type counter int

func (c *counter) Write(b []byte) (int, error) { *c += counter(len(b)); return len(b), nil }

// ArchiveDigest is the digest of an archive's bytes, as sha256sum has it. It is
// not the skill's identity -- that is [Digest], over the files.
func ArchiveDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// ValidDigest reports whether s is a digest as [ArchiveDigest] writes one.
func ValidDigest(s string) bool {
	h, ok := strings.CutPrefix(s, "sha256:")
	b, err := hex.DecodeString(h)
	return ok && err == nil && len(b) == sha256.Size && h == strings.ToLower(h)
}

// Archive is an archive that was looked through once and found to be within the
// limits.
type Archive struct {
	Digest  string
	Size    int64
	data    io.ReaderAt
	packed  bool
	entries []entry
	// prefix is the directory that everything is in, with its slash.
	prefix string
	// matter are the SKILL.md files, by the name of their entry.
	matter map[string][]byte
}

// Found is a directory of an archive with a SKILL.md.
type Found struct {
	// Path is relative to the archive's root, and empty for the root itself.
	Path, Name, Description string
	Files                   []FileInfo
	// Problem is why it cannot be stored, as far as that shows without reading
	// all of it.
	Problem string
}

type FileInfo struct {
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	Executable bool   `json:"executable,omitempty"`
}

type entry struct {
	name       string
	size       int64
	dir        bool
	executable bool
	// refused is why the entry cannot be part of a skill.
	refused string
	// modeless is one whose archive does not say what is executable.
	modeless bool
}

// OpenArchive looks through an archive. It refuses one that names anything
// outside itself, or is over a limit, wherever in it that is.
//
// An archive whose root holds a single directory and nothing else is read as
// if that directory were the root: a skill zipped as its folder, or a release
// tarball's "<repo>-<sha>/", would otherwise need a path that names a wrapper
// nobody chose.
func OpenArchive(data []byte) (*Archive, error) {
	return ReadArchive(bytes.NewReader(data), int64(len(data)))
}

// ReadArchive is [OpenArchive] for one that is not in memory. data is read again
// by [Archive.Files].
func ReadArchive(data io.ReaderAt, size int64) (*Archive, error) {
	return readArchive(data, size, false)
}

// ReadPacked is [ReadArchive] for one that [Pack] made to send a skill in. All
// that is in it is the skill's, also what an archive from elsewhere has only by
// accident.
func ReadPacked(data io.ReaderAt, size int64) (*Archive, error) {
	return readArchive(data, size, true)
}

func readArchive(data io.ReaderAt, size int64, packed bool) (*Archive, error) {
	if size > MaxArchive {
		return nil, over("the archive has %s, and an archive may have at most %s", SizeText(size), SizeText(MaxArchive))
	}
	digest := sha256.New()
	if _, err := io.Copy(digest, io.NewSectionReader(data, 0, size)); err != nil {
		return nil, err
	}
	a := &Archive{Digest: "sha256:" + hex.EncodeToString(digest.Sum(nil)), Size: size, data: data, packed: packed, matter: map[string][]byte{}}
	seen, held := map[string]bool{}, int64(0)
	err := a.walk(func(e entry, r io.Reader) error {
		if seen[strings.TrimSuffix(e.name, "/")] && !e.dir {
			return fmt.Errorf("the archive has %q twice", e.name)
		}
		seen[strings.TrimSuffix(e.name, "/")] = true
		a.entries = append(a.entries, e)
		if path.Base(e.name) != "SKILL.md" || e.dir || e.refused != "" || e.size > maxSkillFile {
			return nil
		}
		if held += e.size; held > maxMatter {
			return over("the archive has more than %d MiB of SKILL.md files; make several archives of it", maxMatter>>20)
		}
		b, err := read(r, e, maxSkillFile)
		a.matter[e.name] = b
		return err
	})
	if err != nil {
		return nil, err
	}
	if !packed {
		a.prefix = wrapper(a.entries)
	}
	return a, nil
}

// Skills lists the skills in an archive. One inside another is a part of that.
func (a *Archive) Skills() []Found {
	var dirs []string
	for _, e := range a.entries {
		if rest, ok := strings.CutPrefix(e.name, a.prefix); ok && !e.dir && path.Base(rest) == "SKILL.md" {
			dirs = append(dirs, strings.TrimSuffix(strings.TrimSuffix(rest, "SKILL.md"), "/"))
		}
	}
	sort.Strings(dirs)
	var out []Found
	taken := map[string]bool{}
next:
	for _, dir := range dirs {
		for up := dir; up != ""; {
			if up = path.Dir(up); up == "." {
				up = ""
			}
			if taken[up] {
				continue next
			}
		}
		taken[dir] = true
		if len(out) < maxFound {
			out = append(out, a.found(dir))
		}
	}
	return out
}

func (a *Archive) found(dir string) Found {
	v := Found{Path: dir}
	total := int64(0)
	problem := func(err error) {
		if v.Problem == "" && err != nil {
			v.Problem = err.Error()
		}
	}
	prefix := a.under(dir)
	if b, ok := a.matter[prefix+"SKILL.md"]; ok {
		f, err := readMatter(b)
		v.Name, v.Description = f.Name, f.Description
		if err == nil {
			if err = ValidateName(f.Name); err == nil {
				_, err = parse(f.Name, b)
			}
		}
		problem(err)
	} else {
		problem(fmt.Errorf("SKILL.md is not a file of at most %d KiB", maxSkillFile/1024))
	}
	for _, e := range a.entries {
		rel, ok := strings.CutPrefix(e.name, prefix)
		if !ok || e.dir {
			continue
		}
		if e.refused != "" {
			problem(fmt.Errorf("%s %s", rel, e.refused))
		}
		v.Files = append(v.Files, FileInfo{rel, e.size, e.executable})
		total += e.size
	}
	sort.Slice(v.Files, func(i, j int) bool { return v.Files[i].Path < v.Files[j].Path })
	what := v.Name
	if what == "" {
		what = "it"
	}
	problem(withinSkill(what, len(v.Files), total))
	return v
}

func (a *Archive) under(dir string) string {
	if dir == "" {
		return a.prefix
	}
	return a.prefix + dir + "/"
}

// ErrChoose is an archive with several skills, of which none was chosen.
var ErrChoose = errors.New("the archive holds several skills; say which directory")

// Choose finds the directory of the skill that is meant: the one named, or
// without a name the archive's root or else the only skill in it.
func (a *Archive) Choose(dir string) (string, error) {
	dir = strings.Trim(strings.TrimPrefix(dir, "./"), "/")
	if dir == "SKILL.md" || dir == "." {
		dir = ""
	}
	dir = strings.TrimSuffix(dir, "/SKILL.md")
	if dir != "" {
		if err := validatePath(dir); err != nil {
			return "", fmt.Errorf("source path: %w", err)
		}
		for _, e := range a.entries {
			if e.name == a.under(dir)+"SKILL.md" {
				return dir, nil
			}
		}
		return "", fmt.Errorf("the archive has no %s/SKILL.md", dir)
	}
	switch found := a.Skills(); {
	case len(found) == 0:
		return "", errors.New("the archive has no SKILL.md")
	case len(found) > 1:
		return "", ErrChoose
	default:
		return found[0].Path, nil
	}
}

// Files reads the skill in the directory dir, as [Archive.Choose] says it.
//
// Only regular files are taken. A link or a device there is refused rather than
// skipped, since the skill would arrive without something it named; outside the
// skill it is nothing to it. Of a file's mode only whether it is executable is
// kept.
func (a *Archive) Files(dir string) ([]File, error) {
	prefix := a.under(dir)
	var out []File
	total := int64(0)
	folded := map[string]string{}
	count, size := 0, int64(0)
	for _, e := range a.entries {
		if strings.HasPrefix(e.name, prefix) && !e.dir {
			count, size = count+1, size+e.size
		}
	}
	if err := withinSkill("the skill", count, size); err != nil {
		return nil, err
	}
	err := a.walk(func(e entry, r io.Reader) error {
		rel, ok := strings.CutPrefix(e.name, prefix)
		if !ok || e.dir {
			return nil
		}
		if e.refused != "" {
			return fmt.Errorf("%s %s", rel, e.refused)
		}
		if err := validatePath(rel); err != nil {
			return err
		}
		// On Windows and macOS a download would have one of them only.
		if other, ok := folded[strings.ToLower(rel)]; ok && !a.packed {
			return fmt.Errorf("%s and %s differ in case only", other, rel)
		}
		folded[strings.ToLower(rel)] = rel
		if len(out) == MaxFiles || total+e.size > MaxBytes {
			return withinSkill("the skill", len(out)+1, total+e.size)
		}
		b, err := read(r, e, MaxBytes)
		if err != nil {
			return err
		}
		total += int64(len(b))
		// A zip made on Windows does not say which files are executable.
		out = append(out, File{Path: rel, Data: b, Executable: e.executable || e.modeless && bytes.HasPrefix(b, []byte("#!"))})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// wrapper is the single directory an archive's root holds and nothing beside
// it, with its slash; empty when there is no such directory.
func wrapper(entries []entry) string {
	top := ""
	for _, e := range entries {
		first, _, nested := strings.Cut(e.name, "/")
		if !nested || top != "" && top != first {
			return ""
		}
		top = first
	}
	if top == "" {
		return ""
	}
	return top + "/"
}

// read reads an entry whole. It is as long as it said it was, or refused.
func read(r io.Reader, e entry, limit int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", e.name, err)
	}
	if int64(len(b)) > limit || int64(len(b)) != e.size {
		return nil, fmt.Errorf("%s is not as long as the archive says", e.name)
	}
	return b, nil
}

// walk visits the entries of an archive in their order, and refuses what would
// lead out of it or is over a limit. A directory's name ends with a slash.
func (a *Archive) walk(visit func(entry, io.Reader) error) error {
	begin := make([]byte, 4)
	n, err := a.data.ReadAt(begin, 0)
	if err != nil && err != io.EOF {
		return err
	}
	switch begin = begin[:n]; {
	case bytes.HasPrefix(begin, []byte("PK\x03\x04")), bytes.HasPrefix(begin, []byte("PK\x05\x06")):
		return a.walkZip(visit)
	case bytes.HasPrefix(begin, []byte{0x1f, 0x8b}):
		return a.walkTarGz(visit)
	}
	return errors.New("neither a zip nor a gzipped tar")
}

// expands refuses n bytes out of an archive of size.
func expands(n, size int64) error {
	if n > maxExpanded {
		return over("the archive expands past %d MiB, the most that one may; make several archives of it", maxExpanded>>20)
	}
	if n > ratioFrom && n > maxRatio*size {
		return fmt.Errorf("the archive expands to more than %d times its size", maxRatio)
	}
	return nil
}

// clutter is what desktops and version control leave in a directory. It is not
// the skill's, and beside a folder it would hide that the folder is the root.
func clutter(name string) bool {
	for part := range strings.SplitSeq(name, "/") {
		if part == "__MACOSX" || part == ".git" || part == ".DS_Store" || part == "Thumbs.db" || strings.HasPrefix(part, "._") {
			return true
		}
	}
	return false
}

// entryName is an entry's name without a leading "./", and empty for the root.
func entryName(name string) (string, error) {
	trimmed := strings.TrimSuffix(strings.TrimPrefix(name, "./"), "/")
	if trimmed == "" || trimmed == "." {
		if strings.HasPrefix(name, "/") {
			return "", errors.New("the archive names the root of the disk")
		}
		return "", nil
	}
	if !utf8.ValidString(trimmed) || strings.ContainsFunc(trimmed, unicode.IsControl) {
		return "", fmt.Errorf("the archive has a name that is not text: %q", trimmed)
	}
	if err := validateEntry(trimmed); err != nil {
		return "", fmt.Errorf("archive entry: %w", err)
	}
	return trimmed, nil
}

// special is a mode that does more than say who may read, write and run.
const special = fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

func entryOf(name string, size int64, mode fs.FileMode) entry {
	e := entry{name: name, size: size, dir: mode.IsDir(), executable: mode.Perm()&0o111 != 0}
	switch {
	case e.dir:
		e.name += "/"
	case mode&fs.ModeSymlink != 0:
		e.refused = "is a link, and a skill holds regular files only"
	case !mode.IsRegular():
		e.refused = "is not a regular file, and a skill holds regular files only"
	case mode&special != 0:
		e.refused = "is setuid, setgid or sticky, which no file of a skill may be"
	}
	return e
}

func (a *Archive) walkZip(visit func(entry, io.Reader) error) error {
	r, err := zip.NewReader(a.data, a.Size)
	if err != nil {
		return err
	}
	if len(r.File) > maxEntries {
		return over("the archive has %d entries, and may have at most %d; make several archives of it", len(r.File), maxEntries)
	}
	// What is said here is held to when an entry is read.
	total := int64(0)
	for _, f := range r.File {
		if f.UncompressedSize64 > maxExpanded {
			return expands(maxExpanded+1, a.Size)
		}
		total += int64(f.UncompressedSize64)
		if err := expands(total, a.Size); err != nil {
			return err
		}
	}
	for _, f := range r.File {
		name, err := entryName(f.Name)
		if err != nil {
			return err
		}
		if name == "" || clutter(name) && !a.packed {
			continue
		}
		mode := f.Mode()
		if strings.HasSuffix(f.Name, "/") {
			mode = fs.ModeDir
		}
		e := entryOf(name, int64(f.UncompressedSize64), mode)
		const unix, macOS = 3, 19
		if from := f.CreatorVersion >> 8; from != unix && from != macOS {
			e.executable, e.modeless = false, true
		}
		if f.Flags&1 != 0 {
			e.refused = "is encrypted"
		}
		// Opened when it is read: one in a compression that is not known here
		// matters only to a skill that has it.
		if err := visit(e, &lazy{f: f}); err != nil {
			return err
		}
	}
	return nil
}

type lazy struct {
	f *zip.File
	r io.Reader
}

func (l *lazy) Read(p []byte) (int, error) {
	if l.r == nil {
		r, err := l.f.Open()
		if err != nil {
			return 0, err
		}
		l.r = r
	}
	return l.r.Read(p)
}

func (a *Archive) walkTarGz(visit func(entry, io.Reader) error) error {
	gz, err := gzip.NewReader(bufio.NewReaderSize(io.NewSectionReader(a.data, 0, a.Size), 64<<10))
	if err != nil {
		return err
	}
	defer gz.Close()
	r := tar.NewReader(&bounded{r: gz, size: a.Size})
	for n := 0; ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeXGlobalHeader {
			continue // about the entries, and not one
		}
		if n++; n > maxEntries {
			return over("the archive has more than %d entries, the most that one may; make several archives of it", maxEntries)
		}
		name, err := entryName(h.Name)
		if err != nil {
			return err
		}
		if name == "" || clutter(name) && !a.packed {
			continue
		}
		e := entryOf(name, h.Size, h.FileInfo().Mode())
		switch h.Typeflag {
		case tar.TypeReg, tar.TypeDir, tar.TypeSymlink:
		case tar.TypeLink:
			e.refused = "is a link, and a skill holds regular files only"
		default:
			e.refused = "is not a regular file, and a skill holds regular files only"
		}
		if err := visit(e, r); err != nil {
			return err
		}
	}
}

// bounded counts everything that comes out of an archive, also what is skipped.
type bounded struct {
	r       io.Reader
	n, size int64
}

func (b *bounded) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	b.n += int64(n)
	if over := expands(b.n, b.size); over != nil {
		return n, over
	}
	return n, err
}

// DeclaredName is the name a skill's SKILL.md gives it, for one that is added
// without: the name has to match that anyway.
func DeclaredName(files []File) (string, error) {
	for _, f := range files {
		if f.Path == "SKILL.md" {
			v, err := readMatter(f.Data)
			if err == nil && v.Name == "" {
				err = errors.New("SKILL.md declares no name")
			}
			return v.Name, err
		}
	}
	return "", errors.New("the skill has no SKILL.md")
}
