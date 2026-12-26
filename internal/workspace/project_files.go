package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/lesomnus/cxz/internal/dockerx"
	"go.yaml.in/yaml/v4"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The Manager reads files that a project names, and it can read more than
// whoever wrote the names: its own state, with every project's conversations
// and the installation's keys. So a file that is the project's to name is one
// that is in its workspace, and that is decided by where the name leads and not
// by the name: an agent writes both the names and the links.

const maxProjectFile = 8 << 20

type outsideWorkspace struct {
	file, workspace string
	// also is what more there is to say of it, if anything.
	also string
}

func (e *outsideWorkspace) Error() string {
	return fmt.Sprintf("%q is outside the project's workspace %s", e.file, e.workspace) + e.also
}

func (e *outsideWorkspace) GRPCStatus() *status.Status {
	return status.New(codes.InvalidArgument, e.Error())
}

func isOutside(err error) bool {
	var outside *outsideWorkspace
	return errors.As(err, &outside)
}

// inWorkspace refuses an absolute path that leads out of the workspace, or
// that would once what is missing of it is made.
func inWorkspace(workspace, name string) error {
	r := &reach{roots: []string{workspace}}
	if _, out := r.outside(name); out {
		return &outsideWorkspace{file: name, workspace: workspace}
	}
	return nil
}

// readProjectFile reads a file of the project. It is opened from the workspace
// down, so that a link put there after the look does not lead out either.
func readProjectFile(workspace, name string) ([]byte, error) {
	if err := inWorkspace(workspace, name); err != nil {
		return nil, err
	}
	base := followed(workspace)
	rel, err := filepath.Rel(base, followed(name))
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	// A pipe would hold the Manager until someone writes to it.
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrPermission) {
			return nil, &outsideWorkspace{file: name, workspace: workspace}
		}
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", name)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxProjectFile+1))
	if err == nil && len(b) > maxProjectFile {
		err = fmt.Errorf("%s is larger than %d bytes", name, maxProjectFile)
	}
	return b, err
}

// configurationLock is the lock file the Dev Container CLI keeps beside a
// configuration. It reads it, and writes it, whenever there are features.
func configurationLock(file string) string {
	name := "devcontainer-lock.json"
	if strings.HasPrefix(filepath.Base(file), ".") {
		name = "." + name
	}
	return filepath.Join(filepath.Dir(file), name)
}

// composeCopy is what Compose reads to resolve a project's files, copied under
// a directory at the paths they have, so that Compose reads what was looked at
// and nothing else.
type composeCopy struct {
	workspace, dir string
	// own reports a file that the Manager or its owner made. It may name what
	// a project may not.
	own  func(string) bool
	seen map[string]bool
	// outside, if set, is told of a file that is there and not in the
	// workspace, which is then left out instead of refused.
	outside func(name string)
}

// leaves reports a file outside the workspace that is to be left out. Compose
// runs where the Manager does, so what is not there for one is not for the
// other.
func (c *composeCopy) leaves(name string, err error) bool {
	if c.outside == nil || !isOutside(err) {
		return false
	}
	if _, stat := os.Stat(name); !errors.Is(stat, fs.ErrNotExist) {
		c.outside(followed(name))
	}
	return true
}

var errComposeUnclear = errors.New("the Compose files name a file by a variable or from elsewhere, so what it is cannot be told")

func (c *composeCopy) read(name string) ([]byte, error) {
	if c.own(name) {
		return os.ReadFile(name)
	}
	return readProjectFile(c.workspace, name)
}

// keep copies a file as b.
func (c *composeCopy) keep(name string, b []byte) error {
	to := filepath.Join(c.dir, name)
	if err := os.MkdirAll(filepath.Dir(to), 0700); err != nil {
		return err
	}
	return os.WriteFile(to, b, 0600)
}

// add copies a Compose file with everything it has Compose read. A relative
// name is taken from bases, which are all the directories Compose may take it
// from: it has to stay in the workspace from each of them.
func (c *composeCopy) add(name string, bases []string) error {
	name = filepath.Clean(name)
	if dir := filepath.Dir(name); !slices.Contains(bases, dir) {
		bases = append(slices.Clone(bases), dir)
	}
	key := strings.Join(append([]string{name}, bases...), "\x00")
	if c.seen[key] {
		return nil
	}
	c.seen[key] = true
	if len(c.seen) > 256 {
		return errors.New("the Compose files name too many others")
	}
	b, err := c.read(name)
	if err != nil {
		return err
	}
	refs, err := composeReferences(b)
	if err != nil {
		return err
	}
	for _, ref := range refs {
		if ref.kind != composeDirectory {
			continue
		}
		found, err := c.find(name, ref, bases)
		if err != nil {
			return err
		}
		bases = append(slices.Clone(bases), found...)
	}
	for _, dir := range bases {
		if err := c.file(filepath.Join(dir, ".env"), c.own(name)); err != nil {
			return err
		}
	}
	for _, ref := range refs {
		if ref.kind == composeDirectory {
			continue
		}
		found, err := c.find(name, ref, bases)
		if err != nil {
			return err
		}
		any := len(found) == 0 // All of it is outside, and said to be.
		for _, file := range found {
			if ref.kind == composeModelFile {
				err = c.add(file, bases)
			} else {
				err = c.file(file, c.own(name))
			}
			if err == nil {
				any = true
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
		}
		if ref.kind == composeModelFile && !any {
			return errComposeUnclear // Compose fetches what is not a file here.
		}
	}
	// An absolute name leads to the copy too. Longest first, as one may begin
	// with another.
	var absolute, pairs []string
	for _, ref := range refs {
		if filepath.IsAbs(ref.name) {
			absolute = append(absolute, ref.name)
		}
	}
	slices.Sort(absolute)
	slices.Reverse(absolute)
	for _, name := range slices.Compact(absolute) {
		pairs = append(pairs, name, c.dir+name)
	}
	b = []byte(strings.NewReplacer(pairs...).Replace(string(b)))
	again, err := composeReferences(b)
	if err != nil {
		return err
	}
	for _, ref := range again {
		if filepath.IsAbs(ref.name) && !within(c.dir, filepath.Clean(ref.name)) {
			return errComposeUnclear
		}
	}
	return c.keep(name, b)
}

// projects reports a name in the workspace, wherever it leads.
func (c *composeCopy) projects(name string) bool {
	name = filepath.Clean(name)
	return within(c.workspace, name) || within(followed(c.workspace), name)
}

// file copies a file that is read as it is, if there is one.
func (c *composeCopy) file(name string, own bool) error {
	var b []byte
	var err error
	if own && !c.projects(name) {
		b, err = os.ReadFile(name)
	} else {
		b, err = c.read(name)
	}
	if errors.Is(err, fs.ErrNotExist) || c.leaves(name, err) {
		return nil
	}
	if err != nil {
		return err
	}
	return c.keep(name, b)
}

// find is where a name in a Compose file may lead.
func (c *composeCopy) find(from string, ref composeReference, bases []string) ([]string, error) {
	if ref.name == "" || strings.Contains(ref.name, "$") {
		return nil, errComposeUnclear
	}
	found := []string{ref.name}
	if !filepath.IsAbs(ref.name) {
		found = nil
		for _, dir := range bases {
			found = append(found, filepath.Join(dir, ref.name))
		}
	}
	var in []string
	for _, name := range found {
		if err := inWorkspace(c.workspace, name); err != nil && (!c.own(from) || c.projects(name)) {
			if c.leaves(name, err) {
				continue
			}
			return nil, err
		}
		in = append(in, name)
	}
	return in, nil
}

type composeKind int

const (
	composeModelFile composeKind = iota // another Compose file
	composeValues                       // variables or labels
	composeDirectory                    // where names are taken from
)

type composeReference struct {
	kind composeKind
	name string
}

// composeReferences are the files whose content becomes part of what Compose
// makes of this one. Files it only names, such as a Dockerfile, are not read.
func composeReferences(b []byte) ([]composeReference, error) {
	var out []composeReference
	names := func(kind composeKind, v any) error {
		list, ok := v.([]any)
		if !ok {
			list = []any{v}
		}
		for _, v := range list {
			if m, ok := v.(map[string]any); ok && kind == composeValues {
				v = m["path"]
			}
			name, ok := v.(string)
			if !ok {
				return errComposeUnclear
			}
			out = append(out, composeReference{kind, name})
		}
		return nil
	}
	decoder := yaml.NewDecoder(bytes.NewReader(b))
	for {
		var doc map[string]any
		if err := decoder.Decode(&doc); err != nil {
			if errors.Is(err, io.EOF) {
				return out, nil
			}
			return nil, err
		}
		if v, ok := doc["include"]; ok && v != nil {
			list, ok := v.([]any)
			if !ok {
				return nil, errComposeUnclear
			}
			for _, v := range list {
				m, ok := v.(map[string]any)
				if !ok {
					m = map[string]any{"path": v}
				}
				for key, kind := range map[string]composeKind{"path": composeModelFile, "env_file": composeValues, "project_directory": composeDirectory} {
					if v := m[key]; v != nil {
						if err := names(kind, v); err != nil {
							return nil, err
						}
					}
				}
			}
		}
		services, _ := doc["services"].(map[string]any)
		for _, v := range services {
			service, _ := v.(map[string]any)
			for _, key := range []string{"env_file", "label_file"} {
				if v := service[key]; v != nil {
					if err := names(composeValues, v); err != nil {
						return nil, err
					}
				}
			}
			if extends, ok := service["extends"].(map[string]any); ok && extends["file"] != nil {
				if err := names(composeModelFile, extends["file"]); err != nil {
					return nil, err
				}
			}
		}
	}
}

// resolvedCompose merges exactly the file list the devcontainer CLI is given,
// under the project name cxz pins, so a volume's prefix in the result is the
// prefix the project really gets. What it says, an error included, quotes no
// file that is not the project's.
func (m *Manager) resolvedCompose(ctx context.Context, p *Project, files []string) ([]byte, error) {
	if len(m.Owner) < 12 {
		return nil, fmt.Errorf("invalid manager owner")
	}
	dir, err := os.MkdirTemp("", "cxz-compose-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	c := &composeCopy{workspace: p.Workspace, dir: dir, own: func(name string) bool { return m.madeFor(p, name) }, seen: map[string]bool{}}
	args := []string{"compose", "--project-name", "cxz-" + m.Owner[:12] + "-" + p.storageID()}
	for _, file := range files {
		if err = c.add(file, []string{filepath.Dir(files[0])}); err != nil {
			return nil, err
		}
		args = append(args, "-f", filepath.Join(dir, file))
	}
	b, err := dockerx.Run(ctx, append(args, "config")...)
	if err != nil {
		return nil, errors.New(strings.ReplaceAll(err.Error(), dir, ""))
	}
	return bytes.ReplaceAll(b, []byte(dir), nil), nil
}

// askPrefix begins the directories that [Manager.ask] renders into.
const askPrefix = ".ask-"

// madeFor reports a file that cxz made for the project from what the
// installation's owner configured. The rest of that directory is the Manager's.
func (m *Manager) madeFor(p *Project, name string) bool {
	dir := m.projectDir(p)
	name = filepath.Clean(name)
	if asking := filepath.Join(m.Root, "projects", askPrefix); strings.HasPrefix(name, asking) && filepath.Base(name) == "compose.user.json" {
		return true
	}
	return name == filepath.Join(dir, "compose.user.json") || name == filepath.Join(dir, "compose.json") || within(filepath.Join(dir, "templates"), name)
}
