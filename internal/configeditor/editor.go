package configeditor

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/projectconfig"
	"github.com/lesomnus/cxz/internal/settings"
)

const Prefix = "/configuration/"
const SocketEnv = "CXZ_CONFIGURATION_EDITOR_SOCKET"

func SocketDir(root string) string { return filepath.Join(root, "configuration-editor") }

func PrepareSocketDir(root string) (string, error) {
	dir, err := filepath.Abs(SocketDir(root))
	if err != nil {
		return "", err
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return "", fmt.Errorf("configuration editor socket directory must be private: %s", dir)
	}
	return dir, nil
}

type Files = map[string]projectconfig.TemplateFile

type Document struct {
	Revision string `json:"revision"`
	Files    Files  `json:"files"`
	Builtin  bool   `json:"builtin,omitempty"`
}

type Result struct {
	Revision  string `json:"revision"`
	Published bool   `json:"published"`
	Error     string `json:"error,omitempty"`
}

// Editor exposes just two installation configuration sources. The request
// never selects a host path. Each client edits a copy of the returned files.
type Editor struct {
	Root    string
	Publish func(context.Context, projectconfig.Spec) error
	// Access is what a specification asks of the host, a line for each. [Editor.Host]
	// needs it.
	Access func(context.Context, projectconfig.Spec) ([]string, error)
}

// unresolved is what a browser is told of a Compose file that could not be
// resolved: what is wrong with the text alone. Anything else may quote a
// variable, the .env or another file, and so may what is wrong with a text that
// has variables, which is not the same without their values.
func unresolved(b []byte) error {
	if use, err := projectconfig.HostUses(projectconfig.Filename, b); err != nil || len(use.Variables) == 0 {
		if err := projectconfig.CheckFile(b); err != nil {
			return err
		}
	}
	return errUnresolved
}

// errUnresolved is said to a browser. Why is about files and variables of the
// host, and is said there.
var errUnresolved = errors.New("the shared Compose override cannot be resolved with the files and variables of the host; run cxz edit docker-compose there to see why")

type source struct {
	document      Document
	composePath   string
	composeTarget string
	// exists is whether there is a Compose file, or a starter was read.
	exists bool
	// link is the symbolic link that leads to the Compose file, if one does.
	link string
}

// linked is the symbolic link that path is or, below root, goes through. What
// leads to root, or to a file that the settings name elsewhere, is the choice of
// whoever set it there.
func linked(root, path string) (string, error) {
	root, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, path)
	inside := err == nil && filepath.IsLocal(rel)
	for at := path; ; at = filepath.Dir(at) {
		info, err := os.Lstat(at)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return at, nil
		}
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
		if !inside || filepath.Dir(at) == root {
			return "", nil
		}
	}
}

// notLinked refuses a browser what somebody may have pointed elsewhere: it is to
// read and replace the installation's file and no other.
func (s source) notLinked() error {
	if s.link != "" {
		return fmt.Errorf("the Compose file is behind a symbolic link, so it is changed on the host")
	}
	return nil
}

func composeRevision(path, target string, exists bool, data []byte) string {
	if exists && data == nil {
		data = []byte{}
	}
	return digest(struct {
		Path, Target string
		Exists       bool
		Data         []byte
	}{path, target, exists, data})
}

func (e Editor) read(kind string, cfg settings.Config) (source, error) {
	if kind == "template" {
		template, err := projectconfig.ReadTemplate(e.Root)
		if err != nil {
			return source{}, err
		}
		if template == nil {
			builtin, err := projectconfig.Builtin()
			if err != nil {
				return source{}, err
			}
			return source{document: Document{Revision: digest(nil), Files: builtin.Files, Builtin: true}}, nil
		}
		return source{document: Document{Revision: digest(template.Files), Files: template.Files}}, nil
	}
	if len(cfg.Devcontainer.LegacyInline) != 0 {
		return source{}, fmt.Errorf("move the legacy override to its own file with cxz edit docker-compose")
	}
	path, err := cfg.Devcontainer.Path(e.Root)
	if err != nil {
		return source{}, err
	}
	link, err := linked(e.Root, path)
	if err != nil {
		return source{}, err
	}
	target := path
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		target = resolved
	} else if _, statErr := os.Lstat(path); statErr == nil || !os.IsNotExist(statErr) {
		return source{}, err
	}
	data, err := projectconfig.ReadFile(target)
	if err != nil && !os.IsNotExist(err) {
		return source{}, err
	}
	exists := err == nil
	revision := composeRevision(path, target, exists, data)
	if os.IsNotExist(err) {
		data = projectconfig.Template()
	}
	return source{
		document: Document{
			Revision: revision,
			Files:    Files{projectconfig.Filename: {Data: data}},
		},
		composePath:   path,
		composeTarget: target,
		exists:        exists,
		link:          link,
	}, nil
}

func digest(v any) string {
	data, _ := json.Marshal(v)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (e Editor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	kind := r.URL.Path
	if kind != Prefix+"compose" && kind != Prefix+"template" {
		http.NotFound(w, r)
		return
	}
	kind = kind[len(Prefix):]
	switch r.Method {
	case http.MethodGet:
		current, status, err := e.open(kind, false)
		if err != nil {
			http.Error(w, hostadmin.Plain(err), status)
			return
		}
		writeJSON(w, current)
	case http.MethodPut:
		var next Document
		d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*projectconfig.MaxTemplateBytes))
		d.DisallowUnknownFields()
		if err := d.Decode(&next); err != nil {
			http.Error(w, "Invalid or oversized configuration draft", http.StatusBadRequest)
			return
		}
		if next.Revision == "" || next.Files == nil || d.Decode(new(any)) != io.EOF {
			http.Error(w, "Expected a revision and one configuration file set", http.StatusBadRequest)
			return
		}
		result, status, err := e.apply(r.Context(), kind, next, nil)
		if err != nil {
			http.Error(w, hostadmin.Plain(err), status)
			return
		}
		writeJSON(w, result)
	default:
		w.Header().Set("Allow", "GET, PUT")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// open reads a document. direct is that no symbolic link may lead to it.
func (e Editor) open(kind string, direct bool) (Document, int, error) {
	lock, err := core.Lock(filepath.Join(e.Root, "settings.lock"))
	if err != nil {
		return Document{}, http.StatusConflict, fmt.Errorf("Installation settings are being edited. Try again.")
	}
	defer lock.Close()
	cfg, err := settings.Load(e.Root)
	if err != nil {
		return Document{}, http.StatusUnprocessableEntity, hostadmin.ErrSettings
	}
	current, err := e.read(kind, cfg)
	if err != nil {
		return Document{}, http.StatusUnprocessableEntity, err
	}
	if direct {
		if err := current.notLinked(); err != nil {
			return Document{}, http.StatusForbidden, err
		}
	}
	return current.document, 0, nil
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(v)
}

// change is a valid document and the one it replaces, with what they come to.
type change struct {
	path          string
	before, after Files
	spec          projectconfig.Spec
}

// apply saves a document and publishes it. allow, if any, is asked before
// anything is written, which is then never through a symbolic link, and only
// about what does not make the host itself do something; see [hostOnly].
func (e Editor) apply(ctx context.Context, kind string, next Document, allow func(change) error) (Result, int, error) {
	if e.Publish == nil {
		return Result{}, http.StatusServiceUnavailable, fmt.Errorf("Manager publication is unavailable")
	}
	lock, err := core.Lock(filepath.Join(e.Root, "settings.lock"))
	if err != nil {
		return Result{}, http.StatusConflict, fmt.Errorf("Installation settings are being edited. Try again.")
	}
	defer lock.Close()
	cfg, err := settings.Load(e.Root)
	if err != nil {
		return Result{}, http.StatusUnprocessableEntity, hostadmin.ErrSettings
	}
	current, err := e.read(kind, cfg)
	if err != nil {
		return Result{}, http.StatusUnprocessableEntity, err
	}
	if kind == "compose" {
		if allow != nil {
			if err := current.notLinked(); err != nil {
				return Result{}, http.StatusForbidden, err
			}
		}
		if err = os.MkdirAll(filepath.Dir(current.composeTarget), 0700); err != nil {
			return Result{}, http.StatusInternalServerError, err
		}
		target := current.composeTarget
		file, err := core.Lock(target + ".cxz.lock")
		if err != nil {
			return Result{}, http.StatusConflict, fmt.Errorf("The Compose file is being edited. Try again.")
		}
		defer file.Close()
		current, err = e.read(kind, cfg)
		if err != nil {
			return Result{}, http.StatusUnprocessableEntity, err
		}
		if target != current.composeTarget || allow != nil && current.link != "" {
			return Result{}, http.StatusConflict, fmt.Errorf("The Compose path changed while saving. Reopen the editor.")
		}
	}
	if current.document.Revision != next.Revision {
		return Result{}, http.StatusConflict, fmt.Errorf("The host files changed since this editor opened. Close and reopen to see the new version.")
	}

	var spec projectconfig.Spec
	var revision string
	var writeErr error
	if kind == "compose" {
		f, ok := next.Files[projectconfig.Filename]
		if !ok || len(next.Files) != 1 || f.Executable {
			return Result{}, http.StatusUnprocessableEntity, fmt.Errorf("Expected one Compose YAML file")
		}
		if allow != nil {
			// Before Compose resolves it: what it reads of the host for that can
			// be in what it says is wrong with the file.
			if err = hostOnly(change{path: current.composePath, before: current.document.Files, after: next.Files}); err != nil {
				return Result{}, http.StatusForbidden, err
			}
		}
		spec, err = projectconfig.SnapshotFile(current.composePath, f.Data)
		if err == nil {
			spec.Template, err = projectconfig.SnapshotTemplate(e.Root)
		}
		if err != nil && allow != nil {
			err = unresolved(f.Data)
		}
		if err != nil {
			return Result{}, http.StatusUnprocessableEntity, err
		}
		if allow != nil {
			if err = allow(change{current.composePath, current.document.Files, next.Files, projectconfig.Spec{Compose: spec.Compose}}); err != nil {
				return Result{}, http.StatusForbidden, err
			}
		}
		// Write even an unchanged starter document when its source is absent.
		before, err := projectconfig.ReadFile(current.composeTarget)
		if err != nil && !os.IsNotExist(err) {
			return Result{}, http.StatusInternalServerError, err
		}
		if err != nil || !bytes.Equal(before, f.Data) {
			writeErr = core.WriteFile(current.composeTarget, f.Data)
		}
		revision = composeRevision(current.composePath, current.composeTarget, true, f.Data)
	} else {
		if len(next.Files) != 0 {
			for name, file := range next.Files {
				if file.Data == nil {
					file.Data = []byte{}
					next.Files[name] = file
				}
			}
			spec.Template = &projectconfig.DefaultTemplate{Files: next.Files}
			if err = spec.Template.Validate(); err != nil {
				return Result{}, http.StatusUnprocessableEntity, err
			}
		}
		if allow != nil {
			if err = hostOnly(change{before: current.document.Files, after: next.Files}); err != nil {
				return Result{}, http.StatusForbidden, err
			}
			if err = allow(change{"", current.document.Files, next.Files, projectconfig.Spec{Template: spec.Template}}); err != nil {
				return Result{}, http.StatusForbidden, err
			}
		}
		// Resolve Compose with the same host directory and environment as the CLI.
		spec, err = cfg.Devcontainer.WithTemplate(e.Root, spec.Template)
		if err != nil && allow != nil {
			err = errUnresolved
		}
		if err != nil {
			return Result{}, http.StatusUnprocessableEntity, err
		}
		revision = digest(nil)
		if spec.Template != nil {
			revision = digest(spec.Template.Files)
		}
		if revision != current.document.Revision {
			writeErr = replaceTemplate(e.Root, spec.Template)
		}
	}

	saved, err := e.read(kind, cfg)
	if err != nil {
		return Result{}, http.StatusInternalServerError, err
	}
	if saved.document.Revision != revision {
		if writeErr != nil {
			return Result{}, http.StatusInternalServerError, writeErr
		}
		return Result{}, http.StatusConflict, fmt.Errorf("The source changed during save. Close and reopen to see the new version.")
	}
	result := Result{Revision: revision}
	if writeErr != nil {
		result.Error = writeErr.Error()
		return result, 0, nil
	}
	if err := e.Publish(ctx, spec); err != nil {
		result.Error = err.Error()
		return result, 0, nil
	}
	result.Published = true
	return result, 0, nil
}

// The prepared directory is a sibling of the live template, allowing one
// filesystem operation to replace every file, including removals.
func replaceTemplate(root string, template *projectconfig.DefaultTemplate) error {
	live := filepath.Join(root, projectconfig.TemplateDirectory)
	pending, err := os.MkdirTemp(root, ".cxz-template-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(pending)
	if template == nil {
		if err := os.Rename(live, filepath.Join(pending, "removed")); err != nil && !os.IsNotExist(err) {
			return err
		}
		return core.SyncDir(root)
	}
	dirs := map[string]bool{pending: true}
	for name, file := range template.Files {
		path := filepath.Join(pending, filepath.FromSlash(name))
		dir := filepath.Dir(path)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		for p := dir; !dirs[p]; p = filepath.Dir(p) {
			dirs[p] = true
		}
		mode := os.FileMode(0600)
		if file.Executable {
			mode = 0700
		}
		if err := writeStaged(path, file.Data, mode); err != nil {
			return err
		}
	}
	names := make([]string, 0, len(dirs))
	for dir := range dirs {
		names = append(names, dir)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(names)))
	for _, dir := range names {
		if err := core.SyncDir(dir); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(live); os.IsNotExist(err) {
		if err := os.Rename(pending, live); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if err := exchangeTemplate(pending, live); err != nil {
		return fmt.Errorf("atomically replace devcontainer template: %w", err)
	}
	return core.SyncDir(root)
}

func writeStaged(path string, data []byte, mode os.FileMode) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}
