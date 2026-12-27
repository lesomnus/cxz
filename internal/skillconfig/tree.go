package skillconfig

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
)

// Tree is files to be in a directory, by their paths in it with slashes.
type Tree map[string]TreeFile

// TreeFile is one of them: Content, or without it what the file From has.
type TreeFile struct {
	Content    []byte
	From       string
	Executable bool
}

// Write makes the files be there. One that is, with its mode, is read and not
// written, so doing it again costs little: an agent may have changed any of
// them, and its times too, so only the bytes say. It answers how many files it
// wrote.
//
// Nothing is written through a link. One at the place of a file or a directory of
// the tree is replaced; one above dir is refused.
func (t Tree) Write(dir string) (written int, err error) {
	if len(t) == 0 {
		return 0, nil
	}
	root, err := openDir(dir)
	if err != nil {
		return 0, err
	}
	defer root.Close()
	w := &treeWriter{root: root, made: map[string]bool{".": true}}
	for _, name := range slices.Sorted(maps.Keys(t)) {
		if err := w.write(name, t[name]); err != nil {
			return w.written, fmt.Errorf("write %s: %w", filepath.Join(dir, name), err)
		}
	}
	return w.written, nil
}

// WriteOnly is [Tree.Write] and removes everything else from the directory.
func (t Tree) WriteOnly(dir string) (written int, err error) {
	keep := map[string]bool{".": true}
	for name := range t {
		for up := path.Dir(name); !keep[up]; up = path.Dir(up) {
			keep[up] = true
		}
	}
	if info, err := os.Lstat(dir); err == nil && !info.IsDir() {
		if err := os.Remove(dir); err != nil {
			return 0, err
		}
	}
	err = filepath.WalkDir(dir, func(at string, d fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		rel, err := filepath.Rel(dir, at)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		_, file := t[name]
		if d.IsDir() && keep[name] {
			return os.Chmod(at, 0700)
		}
		if d.Type().IsRegular() && file {
			return nil
		}
		if err := os.RemoveAll(at); err != nil {
			return err
		}
		if d.IsDir() {
			return fs.SkipDir
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return t.Write(dir)
}

// openDir makes a directory and opens it, without going through a link.
func openDir(dir string) (*os.Root, error) {
	for p := dir; ; p = filepath.Dir(p) {
		info, err := os.Lstat(p)
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if err == nil && info.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("%s is a link, and nothing is written through one", p)
		}
		if p == filepath.Dir(p) {
			break
		}
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return os.OpenRoot(dir)
}

type treeWriter struct {
	root    *os.Root
	made    map[string]bool
	written int
	// from and there are what is compared, each at most a piece.
	from, there []byte
}

// directory makes a directory of the tree, in place of anything else.
func (w *treeWriter) directory(name string) error {
	if w.made[name] {
		return nil
	}
	if err := w.directory(path.Dir(name)); err != nil {
		return err
	}
	info, err := w.root.Lstat(name)
	if err == nil && !info.IsDir() {
		if err := w.root.Remove(name); err != nil {
			return err
		}
		err = fs.ErrNotExist
	}
	if errors.Is(err, fs.ErrNotExist) {
		err = w.root.Mkdir(name, 0700)
	}
	w.made[name] = err == nil
	return err
}

func (w *treeWriter) write(name string, f TreeFile) error {
	if err := w.directory(path.Dir(name)); err != nil {
		return err
	}
	var src io.ReadSeeker = bytes.NewReader(f.Content)
	size := int64(len(f.Content))
	if f.From != "" {
		file, err := os.Open(f.From)
		if err != nil {
			return err
		}
		defer file.Close()
		info, err := file.Stat()
		if err != nil {
			return err
		}
		src, size = file, info.Size()
	}
	info, err := w.root.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	case info.IsDir():
		if err := w.root.RemoveAll(name); err != nil {
			return err
		}
	case info.Mode() == modeOf(f.Executable) && info.Size() == size:
		same, err := w.same(name, src)
		if err != nil {
			return err
		}
		if same {
			return nil
		}
		if _, err := src.Seek(0, io.SeekStart); err != nil {
			return err
		}
	}
	// Renamed over what is there, which for a link is the link itself.
	var suffix [6]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := path.Join(path.Dir(name), ".cxz-map-"+hex.EncodeToString(suffix[:]))
	out, err := w.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, modeOf(f.Executable))
	if err != nil {
		return err
	}
	if err = out.Chmod(modeOf(f.Executable)); err == nil {
		_, err = io.Copy(out, src)
	}
	if closed := out.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = w.root.Rename(tmp, name)
	}
	if err != nil {
		_ = w.root.Remove(tmp)
		return err
	}
	w.written++
	return nil
}

// same compares what is there with src, which is as long.
func (w *treeWriter) same(name string, src io.Reader) (bool, error) {
	there, err := w.root.Open(name)
	if err != nil {
		if errors.Is(err, fs.ErrPermission) {
			return false, nil
		}
		return false, err
	}
	defer there.Close()
	if w.from == nil {
		w.from, w.there = make([]byte, 128<<10), make([]byte, 128<<10)
	}
	for {
		n, err := io.ReadFull(src, w.from)
		m, other := io.ReadFull(there, w.there)
		if n != m || !bytes.Equal(w.from[:n], w.there[:m]) {
			return false, nil
		}
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if other != nil {
			return false, nil
		}
	}
}
