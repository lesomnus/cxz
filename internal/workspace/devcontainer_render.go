package workspace

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/devcontainerrender"
)

// Rendering reports the devcontainer a project actually runs under: the
// configuration cxz handed the devcontainer CLI, and the Compose files it was
// told to merge, in the order they are merged. It reads back what provisioning
// wrote instead of rendering a second time, because a second renderer is a
// second answer, and the one that is easy to look at is the one that would
// quietly drift from the one that runs.

// Reading it back is not an engine operation, so it does not take the engine
// lock: waiting behind a rebuild of another project would make the answer
// arrive long after the question stopped being interesting.
func (m *Manager) RenderDevcontainer(ctx context.Context, r *api.RenderDevcontainerInput) (*api.RenderDevcontainerReply, error) {
	p, err := m.resolveNearest(ctx, r.Handle)
	if err != nil {
		return nil, err
	}
	if r.Brief {
		out := &api.RenderDevcontainerReply{Project: p.ID, Name: p.Name, Workspace: p.Workspace}
		m.standing(ctx, p, out)
		return out, nil
	}
	out, err := m.renderProjectDevcontainer(ctx, p)
	if err == nil {
		m.standing(ctx, p, out)
	}
	return out, err
}

// standing adds whose configuration the project has and whether its container
// was made with it, by the comparison that a start refuses on. What cannot be
// told is left out: a start says why.
func (m *Manager) standing(ctx context.Context, p *Project, out *api.RenderDevcontainerReply) {
	if m.kube != nil {
		return
	}
	own, err := configurationPath(p)
	if err != nil {
		return
	}
	template := own == ""
	out.DefaultTemplate = &template
	if p.ContainerID == "" || p.ConfigDigest == "" {
		return
	}
	// Not the project's own directory, as in ask.
	dir, err := os.MkdirTemp(filepath.Join(m.Root, "projects"), askPrefix)
	if err != nil {
		return
	}
	defer os.RemoveAll(dir)
	now, err := m.render(ctx, p, dir)
	if err != nil {
		return
	}
	outdated := now.trust.Digest() != p.ConfigDigest
	out.Outdated = &outdated
}

// resolveNearest accepts the directory the question was asked from, which is
// usually inside a workspace rather than at its root -- a .devcontainer
// directory is exactly where someone wonders which devcontainer is in effect.
// Only a registered workspace matches, so walking up cannot widen the answer,
// and the reply names the project it settled on.
func (m *Manager) resolveNearest(ctx context.Context, handle string) (*Project, error) {
	p, err := m.resolve(ctx, handle)
	if err == nil || !filepath.IsAbs(handle) {
		return p, err
	}
	for dir := filepath.Dir(handle); ; dir = filepath.Dir(dir) {
		if found, e := m.resolve(ctx, dir); e == nil {
			return found, nil
		}
		if parent := filepath.Dir(dir); parent == dir {
			return nil, err // The original error names what was actually asked for.
		}
	}
}

func (m *Manager) renderProjectDevcontainer(ctx context.Context, p *Project) (*api.RenderDevcontainerReply, error) {
	out := &api.RenderDevcontainerReply{Project: p.ID, Name: p.Name, Workspace: p.Workspace}
	dir := filepath.Join(m.Root, "projects", p.storageID())
	config := filepath.Join(dir, "devcontainer.json")
	b, err := os.ReadFile(config)
	if os.IsNotExist(err) {
		return out, fmt.Errorf("project %s has no provisioned devcontainer yet; run cxz up first", p.Workspace)
	}
	if err != nil {
		return out, err
	}
	total := 0
	add := func(name, source, role string, data []byte) error {
		total += len(data)
		if total > devcontainerrender.MaxBytes {
			return fmt.Errorf("devcontainer configuration exceeds %d bytes", devcontainerrender.MaxBytes)
		}
		out.Files = append(out.Files, &api.RenderedFile{Name: name, Source: source, Role: role, Data: data})
		return nil
	}
	if err = add("devcontainer.json", config, "what cxz passed to the devcontainer CLI: the project's own configuration plus cxz's environment, mounts and startup hook", b); err != nil {
		return out, err
	}
	var cfg map[string]any
	if err = json.Unmarshal(b, &cfg); err != nil {
		return out, err
	}
	// The project's own file is read during provisioning and never written, so
	// there is nothing on disk that records which one was read. Discovery is
	// repeated here, and labelled as a repeat rather than as a record.
	var notes []string
	source, err := configurationPath(p)
	if err == nil && source != "" {
		b, err = readProjectFile(p.Workspace, source)
		if err == nil {
			if err = add("source/"+filepath.Base(source), source, "the project's own configuration, as discovery finds it now", b); err != nil {
				return out, err
			}
		}
	}
	if isOutside(err) {
		notes = append(notes, "Not shown: "+err.Error()+".")
	}
	var files []string
	switch v := cfg["dockerComposeFile"].(type) {
	case string:
		files = []string{v}
	case []any:
		for _, f := range v {
			if s, ok := f.(string); ok {
				files = append(files, s)
			}
		}
	}
	if len(files) == 0 {
		out.Note = strings.Join(append(notes, "This devcontainer is image or Dockerfile based, so there are no Compose files to merge. A shared Compose override, if any, was translated into the mounts and environment above."), " ")
		return out, nil
	}
	for i, file := range files {
		role := "a Compose file from the project's devcontainer"
		switch file {
		case filepath.Join(dir, "compose.user.json"):
			role = "the installation's shared Compose override (cxz edit docker-compose)"
		case filepath.Join(dir, "compose.json"):
			role = "cxz's own Compose override: the project's labels, network and state volumes. Merged last, so it wins"
		}
		read := os.ReadFile
		if !m.madeFor(p, file) {
			read = func(name string) ([]byte, error) { return readProjectFile(p.Workspace, name) }
		}
		b, err := read(file)
		if isOutside(err) {
			notes = append(notes, "Not shown: "+err.Error()+".")
			continue
		}
		if err != nil {
			return out, err
		}
		if err = add(fmt.Sprintf("compose/%02d-%s", i+1, filepath.Base(file)), file, role, b); err != nil {
			return out, err
		}
	}
	// The resolved merge is the answer to most questions worth asking -- a
	// volume's final name, an overridden image -- but it needs the Compose CLI.
	// A manager without one should still report the files it has.
	resolved, err := m.resolvedCompose(ctx, p, files)
	if err != nil {
		out.Note = strings.Join(append(notes, "The merged result is unavailable: "+err.Error()), " ")
		return out, nil
	}
	out.Note = strings.Join(notes, " ")
	return out, add(devcontainerrender.ResolvedCompose, "docker compose config", "the merge of the files above, as Compose resolves it: the values that actually take effect", resolved)
}
