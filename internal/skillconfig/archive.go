package skillconfig

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"
	"time"
)

// A skill travels as an archive: zip, which is what Claude.ai takes and what
// APM's registry publishes, or a gzipped tar, which is what a release of a
// repository is. Agent Skills names no format of its own -- a skill is a
// directory -- so the archive is only how the directory is carried, and what
// the manager keeps is the directory again.
const (
	MediaZip   = "application/zip"
	MediaTarGz = "application/gzip"

	// MaxArchive bounds the bytes accepted for one archive, before anything in
	// it is read. One archive may hold many skills, so it is larger than one
	// skill may be.
	MaxArchive = 32 << 20
	// maxExpanded bounds what reading an archive may expand to, across every
	// entry it walks -- including the ones outside the skill asked for, which a
	// tar has to be read through to skip.
	maxExpanded = 256 << 20
	maxEntries  = 8192
)

// zipEpoch is the time every entry of a packed skill carries, the earliest a
// zip can say: a time that changed with each pack would change its digest.
var zipEpoch = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)

// Pack writes a skill as a zip with nothing in it but the files: sorted, at one
// fixed time, with only the executable bit kept. Equal skills pack to equal
// bytes, so the archive's digest is as stable as the skill's.
func Pack(files []File) ([]byte, error) {
	sorted := append([]File(nil), files...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range sorted {
		h := &zip.FileHeader{Name: f.Path, Method: zip.Deflate, Modified: zipEpoch}
		mode := 0o644
		if f.Executable {
			mode = 0o755
		}
		h.SetMode(fs.FileMode(mode))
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

// ArchiveDigest is the digest of an archive's bytes, as payday.Asset carries
// it. It is not the skill's identity -- that is Digest, over the files.
func ArchiveDigest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Unpack reads the skill at dir inside an archive: its files, with paths
// relative to it. dir is slash-separated and empty for the archive's root.
//
// An archive whose root holds a single directory and nothing else is read as
// if that directory were the root: a skill zipped as its folder, or a release
// tarball's "<repo>-<sha>/", would otherwise need a path that names a wrapper
// nobody chose.
//
// Inside the skill only regular files and directories are taken; a link or a
// device there is refused rather than skipped, since the skill would arrive
// without something it named. Entries outside it are not looked at.
func Unpack(data []byte, mediaType, dir string) ([]File, error) {
	dir = strings.Trim(dir, "/")
	if dir != "" {
		if err := validatePath(dir); err != nil {
			return nil, fmt.Errorf("source path: %w", err)
		}
	}
	entries, err := readArchive(data, mediaType)
	if err != nil {
		return nil, err
	}
	prefix := wrapper(entries)
	if dir != "" {
		prefix += dir + "/"
	}
	var out []File
	for _, e := range entries {
		if !strings.HasPrefix(e.name, prefix) || e.name == prefix {
			continue
		}
		rel := strings.TrimSuffix(strings.TrimPrefix(e.name, prefix), "/")
		switch {
		case e.dir:
			continue
		case !e.regular:
			return nil, fmt.Errorf("%s is not a regular file; a skill holds regular files only", e.name)
		}
		if err := validatePath(rel); err != nil {
			return nil, err
		}
		out = append(out, File{Path: rel, Data: e.data, Executable: e.executable})
	}
	if len(out) == 0 {
		if dir == "" {
			return nil, errors.New("the archive holds no files")
		}
		return nil, fmt.Errorf("the archive has nothing under %s", dir)
	}
	return out, nil
}

type entry struct {
	name       string
	dir        bool
	regular    bool
	executable bool
	data       []byte
}

// wrapper is the single directory an archive's root holds and nothing beside
// it, with its slash; empty when there is no such directory.
func wrapper(entries []entry) string {
	top := ""
	for _, e := range entries {
		first, rest, nested := strings.Cut(e.name, "/")
		if !nested || (rest == "" && !e.dir) {
			return "" // a file at the root
		}
		if top != "" && top != first {
			return ""
		}
		top = first
	}
	if top == "" {
		return ""
	}
	return top + "/"
}

// readArchive reads every entry, refusing what would escape the archive or
// expand past the bounds.
func readArchive(data []byte, mediaType string) ([]entry, error) {
	if len(data) > MaxArchive {
		return nil, fmt.Errorf("the archive exceeds %d MiB", MaxArchive>>20)
	}
	kind := mediaType
	switch {
	case bytes.HasPrefix(data, []byte("PK\x03\x04")) || bytes.HasPrefix(data, []byte("PK\x05\x06")):
		kind = MediaZip
	case bytes.HasPrefix(data, []byte{0x1f, 0x8b}):
		kind = MediaTarGz
	}
	switch kind {
	case MediaZip:
		return readZip(data)
	case MediaTarGz, "application/x-gzip", "application/x-tar+gzip":
		return readTarGz(data)
	}
	return nil, fmt.Errorf("not a zip or a gzipped tar (%q)", mediaType)
}

func cleanName(name string) (string, error) {
	name = strings.TrimPrefix(name, "./")
	trimmed := strings.TrimSuffix(name, "/")
	if trimmed == "" {
		return "", nil
	}
	if err := validatePath(trimmed); err != nil {
		return "", fmt.Errorf("archive entry: %w", err)
	}
	return name, nil
}

func readZip(data []byte) ([]entry, error) {
	r, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	if len(r.File) > maxEntries {
		return nil, fmt.Errorf("the archive holds more than %d entries", maxEntries)
	}
	var out []entry
	var total int64
	for _, f := range r.File {
		name, err := cleanName(f.Name)
		if err != nil {
			return nil, err
		}
		if name == "" {
			continue
		}
		mode := f.Mode()
		e := entry{name: name, dir: mode.IsDir() || strings.HasSuffix(name, "/"), regular: mode.IsRegular(), executable: mode.Perm()&0o111 != 0}
		if e.regular && !e.dir {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			e.data, err = io.ReadAll(io.LimitReader(rc, maxExpanded-total+1))
			rc.Close()
			if err != nil {
				return nil, err
			}
			if total += int64(len(e.data)); total > maxExpanded {
				return nil, fmt.Errorf("the archive expands past %d MiB", maxExpanded>>20)
			}
		}
		out = append(out, e)
	}
	return out, nil
}

func readTarGz(data []byte) ([]entry, error) {
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer gz.Close()
	r := tar.NewReader(gz)
	var out []entry
	var total int64
	for {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if len(out) >= maxEntries {
			return nil, fmt.Errorf("the archive holds more than %d entries", maxEntries)
		}
		switch h.Typeflag {
		case tar.TypeXGlobalHeader, tar.TypeXHeader:
			continue // what the next entry is, not an entry
		}
		name, err := cleanName(h.Name)
		if err != nil {
			return nil, err
		}
		if name == "" {
			continue
		}
		e := entry{name: name, dir: h.Typeflag == tar.TypeDir, regular: h.Typeflag == tar.TypeReg, executable: h.Mode&0o111 != 0}
		if e.dir && !strings.HasSuffix(e.name, "/") {
			e.name += "/"
		}
		if e.regular {
			e.data, err = io.ReadAll(io.LimitReader(r, maxExpanded-total+1))
			if err != nil {
				return nil, err
			}
			if total += int64(len(e.data)); total > maxExpanded {
				return nil, fmt.Errorf("the archive expands past %d MiB", maxExpanded>>20)
			}
		}
		out = append(out, e)
	}
}
