package hostadmin

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/settings"
)

// maxShared is how many files of the shared directory are listed. A mapping
// takes fewer.
const maxShared = 1000

// Share is the shared directory, and the mappings that copy its files, and other
// files of the host, to agents.
//
// A browser writes and reads only inside the shared directory. It takes a source
// from nowhere else, since a mapping of any host file would hand that file to an
// agent and to the browser with it.
type Share struct {
	Root string
	// Publish hands the mapped files to the Manager.
	Publish func(context.Context, filemap.Bundle) error
}

type SharedFile struct {
	Path       string `json:"path"`
	Size       int64  `json:"size"`
	Executable bool   `json:"executable,omitempty"`
	// Revision changes when the file does.
	Revision string `json:"revision"`
	// Mapped is whether a mapping copies it.
	Mapped bool `json:"mapped"`
}

type SharedMapping struct {
	Src   string `json:"src"`
	Dst   string `json:"dst"`
	Agent string `json:"agent,omitempty"`
	// Shared is whether the source is in the shared directory.
	Shared bool `json:"shared"`
	// Error is why it cannot be copied as it is.
	Error string `json:"error,omitempty"`
}

type Shared struct {
	Files []SharedFile `json:"files"`
	// Skipped are neither files nor directories, such as symlinks. A mapping
	// that has one is refused.
	Skipped   []string        `json:"skipped,omitempty"`
	Truncated bool            `json:"truncated,omitempty"`
	Mappings  []SharedMapping `json:"mappings"`
	// Revision is of the mappings.
	Revision string `json:"revision"`
	// Limit is how many bytes the mapped files may have together.
	Limit int `json:"limit"`
}

// Saved is the answer to a change. The change was made on the host even if it
// was not published.
type Saved struct {
	// Published is whether the Manager has the files as they are now, or did not
	// need to be told.
	Published bool   `json:"published"`
	Error     string `json:"error,omitempty"`
}

type sharedPath struct {
	Path     string `json:"path"`
	Revision string `json:"revision"`
}

type sharedContent struct {
	sharedPath
	Data       []byte `json:"data"`
	Executable bool   `json:"executable"`
}

func (s Share) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method + " " + strings.TrimPrefix(r.URL.Path, Prefix+"share") {
	case "GET ":
		Read(func(*http.Request) (Shared, error) { return s.list() })(w, r)
	case "POST /open":
		// Asked for as a change is: what a file says needs the same trust as
		// writing it.
		Change(8<<10, s.open)(w, r)
	case "PUT /file":
		Change(2*filemap.Limit, s.save)(w, r)
	case "DELETE /file":
		Change(8<<10, s.remove)(w, r)
	case "PUT /mapping":
		Change(16<<10, s.addMapping)(w, r)
	case "DELETE /mapping":
		Change(16<<10, s.removeMapping)(w, r)
	case "POST /sync":
		Change(64, s.sync)(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s Share) dir() (*os.Root, error) {
	dir := filemap.ShareDir(s.Root)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return os.OpenRoot(dir)
}

func (s Share) config() (settings.Config, error) {
	cfg, err := settings.Load(s.Root)
	if err != nil {
		return cfg, ErrSettings
	}
	return cfg, nil
}

// locked keeps other cxz commands on the host from changing settings meanwhile.
func (s Share) locked(run func(settings.Config) (Saved, string, error)) (Saved, string, error) {
	lock, err := core.Lock(filepath.Join(s.Root, "settings.lock"))
	if err != nil {
		return Saved{}, "", Refuse(http.StatusConflict, "the host's settings are being changed by something else; try again")
	}
	defer lock.Close()
	cfg, err := s.config()
	if err != nil {
		return Saved{}, "", err
	}
	return run(cfg)
}

func (s Share) list() (Shared, error) {
	cfg, err := s.config()
	if err != nil {
		return Shared{}, err
	}
	out := Shared{Files: []SharedFile{}, Mappings: []SharedMapping{}, Revision: revisionOf(cfg.Files), Limit: filemap.Limit}
	share, err := os.OpenRoot(filemap.ShareDir(s.Root))
	if err == nil {
		defer share.Close()
		if err = s.walk(share, cfg.Files, &out); err != nil {
			return out, err
		}
	} else if !os.IsNotExist(err) {
		return out, err
	}
	for _, m := range cfg.Files {
		v := SharedMapping{Src: m.Src, Dst: m.Dst, Agent: m.Agent, Shared: s.shared(m)}
		if _, err := filemap.Snapshot(s.Root, []filemap.Mapping{m}); err != nil {
			v.Error = Plain(err)
		}
		out.Mappings = append(out.Mappings, v)
	}
	return out, nil
}

func (s Share) walk(share *os.Root, mappings []filemap.Mapping, out *Shared) error {
	return fs.WalkDir(share.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if len(out.Files)+len(out.Skipped) >= maxShared {
			out.Truncated = true
			return fs.SkipAll
		}
		if !d.Type().IsRegular() {
			out.Skipped = append(out.Skipped, name)
			return nil
		}
		info, err := d.Info()
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		mapped, _ := s.covers(name, mappings)
		out.Files = append(out.Files, SharedFile{Path: name, Size: info.Size(), Executable: info.Mode()&0111 != 0, Revision: fileRevision(info), Mapped: mapped})
		return nil
	})
}

func (s Share) covers(name string, mappings []filemap.Mapping) (bool, error) {
	dir, err := filepath.Abs(filemap.ShareDir(s.Root))
	if err != nil {
		return false, err
	}
	return filemap.Covers(s.Root, filepath.Join(dir, name), mappings)
}

// shared reports whether the source of a mapping is in the shared directory.
func (s Share) shared(m filemap.Mapping) bool {
	src, err := filemap.SourcePath(s.Root, m.Src)
	if err != nil {
		return false
	}
	dir, err := filepath.Abs(filemap.ShareDir(s.Root))
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(dir, src)
	return err == nil && filepath.IsLocal(rel)
}

// at opens the shared directory for a file in it, which must be as the browser
// saw it: a revision of "" is a file that is not there.
func (s Share) at(v sharedPath) (share *os.Root, name string, info fs.FileInfo, err error) {
	if name, err = filemap.SharedName(filepath.FromSlash(v.Path)); err != nil {
		return nil, "", nil, Refuse(http.StatusBadRequest, err.Error())
	}
	if share, err = s.dir(); err != nil {
		return nil, "", nil, err
	}
	if err = filemap.CheckShared(share, name); err != nil {
		share.Close()
		return nil, "", nil, Refuse(http.StatusConflict, err.Error())
	}
	info, err = share.Lstat(name)
	if os.IsNotExist(err) {
		info, err = nil, nil
	}
	if err == nil && fileRevision(info) != v.Revision {
		err = Refuse(http.StatusConflict, "the file has changed on the host; open it again")
	}
	if err != nil {
		share.Close()
		return nil, "", nil, err
	}
	return share, name, info, nil
}

func (s Share) open(_ context.Context, v sharedPath) (sharedContent, string, error) {
	share, name, info, err := s.at(v)
	if err != nil {
		return sharedContent{}, "", err
	}
	defer share.Close()
	if info == nil {
		return sharedContent{}, "", Refuse(http.StatusNotFound, "there is no such file")
	}
	f, err := share.Open(name)
	if err != nil {
		return sharedContent{}, "", err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, filemap.Limit+1))
	if err != nil {
		return sharedContent{}, "", err
	}
	if len(data) > filemap.Limit {
		return sharedContent{}, "", Refuse(http.StatusRequestEntityTooLarge, "files over 2 MiB cannot be copied to agents or edited here")
	}
	return sharedContent{sharedPath: v, Data: data, Executable: info.Mode()&0111 != 0}, fmt.Sprintf("read shared file %q", name), nil
}

func (s Share) save(ctx context.Context, v sharedContent) (Saved, string, error) {
	return s.locked(func(cfg settings.Config) (Saved, string, error) {
		if len(v.Data) > filemap.Limit {
			return Saved{}, "", Refuse(http.StatusRequestEntityTooLarge, "files over 2 MiB cannot be copied to agents")
		}
		share, name, info, err := s.at(v.sharedPath)
		if err != nil {
			return Saved{}, "", err
		}
		defer share.Close()
		mode := fs.FileMode(0600)
		if info != nil {
			mode = info.Mode().Perm()
		}
		mode &^= 0111
		if v.Executable {
			mode |= 0100
		}
		if err := share.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return Saved{}, "", err
		}
		// What is mapped now and would not be with this file is not saved.
		_, before := filemap.Snapshot(s.Root, cfg.Files)
		undo, err := replace(share, name, v.Data, mode, info != nil)
		if err != nil {
			return Saved{}, "", err
		}
		if _, after := filemap.Snapshot(s.Root, cfg.Files); after != nil && before == nil {
			return Saved{}, "", errors.Join(Refuse(http.StatusUnprocessableEntity, Plain(after)), undo())
		}
		return s.publishFor(ctx, cfg, name, fmt.Sprintf("saved shared file %q (%d bytes)", name, len(v.Data)))
	})
}

// replace writes a file whole. undo puts back what was there.
func replace(share *os.Root, name string, data []byte, mode fs.FileMode, exists bool) (undo func() error, err error) {
	undo = func() error { return share.Remove(name) }
	if exists {
		old, err := share.ReadFile(name)
		if err != nil {
			return nil, err
		}
		info, err := share.Lstat(name)
		if err != nil {
			return nil, err
		}
		undo = func() error { return write(share, name, old, info.Mode().Perm()) }
	}
	return undo, write(share, name, data, mode)
}

func write(share *os.Root, name string, data []byte, mode fs.FileMode) error {
	draft := filepath.Join(filepath.Dir(name), ".cxz-write-"+core.ID())
	defer share.Remove(draft)
	f, err := share.OpenFile(draft, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return share.Rename(draft, name)
}

func (s Share) remove(ctx context.Context, v sharedPath) (Saved, string, error) {
	return s.locked(func(cfg settings.Config) (Saved, string, error) {
		share, name, info, err := s.at(v)
		if err != nil {
			return Saved{}, "", err
		}
		defer share.Close()
		if info == nil {
			return Saved{}, "", Refuse(http.StatusNotFound, "there is no such file")
		}
		dir, err := filepath.Abs(filemap.ShareDir(s.Root))
		if err != nil {
			return Saved{}, "", err
		}
		for _, m := range cfg.Files {
			if src, err := filemap.SourcePath(s.Root, m.Src); err == nil && src == filepath.Join(dir, name) {
				return Saved{}, "", Refuse(http.StatusConflict, "a mapping copies this file to "+m.Dst+"; remove the mapping first")
			}
		}
		if err := share.Remove(name); err != nil {
			return Saved{}, "", err
		}
		// Nor are the directories left that it was the last file of, which this
		// page made with it and does not list. One that a mapping copies stays:
		// without it nothing would be copied anymore.
		for at := filepath.Dir(name); at != "."; at = filepath.Dir(at) {
			if slices.ContainsFunc(cfg.Files, func(m filemap.Mapping) bool {
				src, err := filemap.SourcePath(s.Root, m.Src)
				return err != nil || src == filepath.Join(dir, at)
			}) || share.Remove(at) != nil {
				break // It has something in it.
			}
		}
		return s.publishFor(ctx, cfg, name, fmt.Sprintf("deleted shared file %q", name))
	})
}

type mappingInput struct {
	// Src is a path in the shared directory, "." for all of it.
	Src      string `json:"src"`
	Dst      string `json:"dst"`
	Agent    string `json:"agent"`
	Revision string `json:"revision"`
}

func (s Share) addMapping(ctx context.Context, v mappingInput) (Saved, string, error) {
	return s.changeMappings(ctx, v, func(files []filemap.Mapping, m filemap.Mapping, _ bool) ([]filemap.Mapping, string, error) {
		src := filemap.ShareVariable
		if name := path.Clean(v.Src); v.Src != "" && name != "." {
			if _, err := filemap.SharedName(filepath.FromSlash(name)); err != nil {
				return nil, "", Refuse(http.StatusBadRequest, err.Error())
			}
			share, err := s.dir()
			if err != nil {
				return nil, "", err
			}
			defer share.Close()
			// A directory may be a source; what is above it may not be a link.
			info, err := share.Lstat(filepath.FromSlash(name))
			if err != nil || !info.IsDir() && !info.Mode().IsRegular() {
				return nil, "", Refuse(http.StatusUnprocessableEntity, "there is no such file or directory in the shared directory")
			}
			if parent := filepath.Dir(filepath.FromSlash(name)); parent != "." {
				if err := filemap.CheckShared(share, filepath.Join(parent, ".cxz-absent")); err != nil {
					return nil, "", Refuse(http.StatusConflict, err.Error())
				}
			}
			src += "/" + name
		}
		m.Src = src
		return append(files, m), fmt.Sprintf("mapped %q to %q", src, m.Dst), nil
	})
}

func (s Share) removeMapping(ctx context.Context, v mappingInput) (Saved, string, error) {
	return s.changeMappings(ctx, v, func(files []filemap.Mapping, m filemap.Mapping, found bool) ([]filemap.Mapping, string, error) {
		if !found {
			return nil, "", Refuse(http.StatusNotFound, "there is no such mapping")
		}
		return files, fmt.Sprintf("removed the mapping to %q", m.Dst), nil
	})
}

// changeMappings gives change the mappings without the one that v names.
func (s Share) changeMappings(ctx context.Context, v mappingInput, change func(files []filemap.Mapping, m filemap.Mapping, found bool) ([]filemap.Mapping, string, error)) (Saved, string, error) {
	return s.locked(func(cfg settings.Config) (Saved, string, error) {
		if v.Revision != revisionOf(cfg.Files) {
			return Saved{}, "", Refuse(http.StatusConflict, "the mappings have changed on the host; look at them again")
		}
		if err := filemap.ValidateMappingDestination(v.Dst, v.Agent); err != nil {
			return Saved{}, "", Refuse(http.StatusBadRequest, err.Error())
		}
		m := filemap.Mapping{Dst: path.Clean(v.Dst), Agent: v.Agent}
		kept := slices.DeleteFunc(slices.Clone(cfg.Files), func(have filemap.Mapping) bool {
			return have.Agent == m.Agent && path.Clean(have.Dst) == m.Dst
		})
		files, said, err := change(kept, m, len(kept) < len(cfg.Files))
		if err != nil {
			return Saved{}, "", err
		}
		// One that is broken already may still be removed, others in its place
		// or not.
		if _, err := filemap.Snapshot(s.Root, files); err != nil && len(files) >= len(cfg.Files) {
			return Saved{}, "", Refuse(http.StatusUnprocessableEntity, Plain(err))
		}
		cfg.Files = files
		if err := settings.Save(s.Root, cfg); err != nil {
			return Saved{}, "", err
		}
		return s.publish(ctx, cfg, said)
	})
}

func (s Share) sync(ctx context.Context, _ struct{}) (Saved, string, error) {
	return s.locked(func(cfg settings.Config) (Saved, string, error) {
		return s.publish(ctx, cfg, "published the mapped files")
	})
}

// publishFor publishes a change of one shared file, if a mapping copies it.
func (s Share) publishFor(ctx context.Context, cfg settings.Config, name, said string) (Saved, string, error) {
	if mapped, err := s.covers(name, cfg.Files); err == nil && !mapped {
		return Saved{Published: true}, said, nil
	}
	return s.publish(ctx, cfg, said)
}

func (s Share) publish(ctx context.Context, cfg settings.Config, said string) (Saved, string, error) {
	bundle, err := filemap.Snapshot(s.Root, cfg.Files)
	if err == nil {
		err = s.Publish(ctx, bundle)
	}
	if err != nil {
		return Saved{Error: Plain(err)}, said + "; not published", nil
	}
	return Saved{Published: true}, said, nil
}

func fileRevision(info fs.FileInfo) string {
	if info == nil {
		return ""
	}
	return revisionOf([]any{info.Size(), info.ModTime().UnixNano(), info.Mode()})
}

func revisionOf(v any) string {
	data, _ := json.Marshal(v)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16])
}
