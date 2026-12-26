// Package wsfile reads the files a project names, and only from its workspace.
//
// Whoever wrote the names wrote the links too. So files are opened from the
// workspace down, where a link cannot lead out, not even one that is put there
// after somebody looked.
package wsfile

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

var (
	ErrOutside = errors.New("leads outside the workspace")
	ErrNotFile = errors.New("is not a file")
)

type Workspace struct {
	root *os.Root
	base string
}

func Open(dir string) (*Workspace, error) {
	base, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	return &Workspace{root, base}, nil
}

func (w *Workspace) Close() error { return w.root.Close() }

// Read reads a file, at most limit bytes of it; more is whether there are
// others. An error is fs.ErrNotExist, fs.ErrPermission, [ErrNotFile] or
// [ErrOutside] when it is one of those.
func (w *Workspace) Read(name string, limit int64) (b []byte, st fs.FileInfo, more bool, err error) {
	f, err := w.open(name)
	if err != nil {
		return nil, nil, false, err
	}
	defer f.Close()
	if st, err = f.Stat(); err != nil {
		return nil, nil, false, err
	}
	if !st.Mode().IsRegular() {
		return nil, st, false, ErrNotFile
	}
	b, err = io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		b, more = b[:limit], true
	}
	return b, st, more, err
}

// List names what a directory has, at most limit entries, in no order.
func (w *Workspace) List(name string, limit int) ([]string, error) {
	f, err := w.open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(limit)
	if errors.Is(err, io.EOF) {
		err = nil
	}
	return names, err
}

func (w *Workspace) open(name string) (*os.File, error) {
	// A pipe would hold the caller until someone writes to it.
	const flags = os.O_RDONLY | syscall.O_NONBLOCK
	f, err := w.root.OpenFile(name, flags, 0)
	if err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return f, err
	}
	// An absolute link is refused wherever it leads. One that leads back in is
	// followed here and opened the same way.
	full := name
	if !filepath.IsAbs(name) {
		full = filepath.Join(w.base, name)
	}
	to, linkErr := filepath.EvalSymlinks(full)
	if linkErr != nil {
		if errors.Is(linkErr, fs.ErrNotExist) {
			return nil, linkErr
		}
		return nil, err
	}
	rel, linkErr := filepath.Rel(w.base, to)
	if linkErr != nil || !filepath.IsLocal(rel) {
		return nil, ErrOutside
	}
	return w.root.OpenFile(rel, flags, 0)
}
