package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/lesomnus/cxz/internal/projectconfig"
	"github.com/tailscale/hujson"
)

// SharedAccess is what the devcontainer files of an installation ask of its
// host, in the words a project's configuration is asked about. No project is
// asked about these, as whoever set them on the host decided it for all of them;
// see [Manager.render]. It is for somebody who changes them from elsewhere.
//
// owner and volumes are the installation's. A variable stays unresolved, and so
// is something that cannot be told: neither its value nor the Manager's
// environment is this caller's to show.
func SharedAccess(ctx context.Context, spec projectconfig.Spec, owner string, volumes ...string) ([]string, error) {
	if len(owner) >= 12 {
		volumes = append(volumes, "cxz-"+owner[:12]+"-", "cxz-"+owner+"-")
	}
	t := &trust{}
	if len(spec.Compose) > 0 {
		var model map[string]any
		if err := json.Unmarshal(spec.Compose, &model); err != nil {
			return nil, err
		}
		model, _ = unescaped(model).(map[string]any)
		const label = "the shared Compose override:"
		if err := t.saw(label, model); err != nil {
			return nil, err
		}
		r := &reach{volumes: volumes}
		r.compose(model)
		t.reaches(label, r.found)
	}
	if spec.Template != nil {
		if err := templateAccess(ctx, spec.Template, t, volumes); err != nil {
			return nil, err
		}
	}
	return append(t.findings, t.hostFindings...), nil
}

func templateAccess(ctx context.Context, template *projectconfig.DefaultTemplate, t *trust, volumes []string) error {
	// It is resolved where it is, so it has to be somewhere.
	dir, err := os.MkdirTemp("", "cxz-template-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	workspace, files := filepath.Join(dir, "workspace"), filepath.Join(dir, "template")
	rendered, err := template.Render("project", workspace)
	if err != nil {
		return err
	}
	for name, f := range rendered {
		name = filepath.Join(files, filepath.FromSlash(name))
		if err = os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			return err
		}
		if err = os.WriteFile(name, f.Data, 0600); err != nil {
			return err
		}
	}
	// Files that are not the template's are not read here: what they say, or that
	// they are there, is not to be told.
	cfg, names, environ, foreign, err := templateCompose(rendered, files)
	if err != nil {
		return err
	}
	p := &Project{Workspace: workspace, Config: filepath.Join(files, "devcontainer.json")}
	const label = "the default template:"
	seen := &trust{}
	if len(foreign) == 0 {
		// What preflight finds is what a project of this template would be asked.
		err = preflight(p, seen)
	} else {
		err = seen.saw(label, cfg)
	}
	if err != nil {
		return err
	}
	add := func(lines []string) {
		for _, line := range lines {
			if _, what, ok := strings.Cut(line, "  - "); ok {
				line = label + "  - " + what
			}
			t.findings = append(t.findings, strings.ReplaceAll(strings.ReplaceAll(line, files, "the template"), workspace, "the workspace"))
		}
	}
	r := &reach{workspace: workspace, roots: []string{workspace, files}, volumes: volumes, env: func(name string) (string, bool) {
		return "${localEnv:" + name + "}", true
	}}
	r.devcontainer(cfg, files)
	if len(foreign) > 0 {
		r.unclear("/dockerComposeFile", "Compose files that bring in others: "+strings.Join(foreign, ", "), foreign)
	}
	seen.reaches(label, r.found)
	if len(foreign) == 0 && len(names) > 0 {
		r.found = nil
		if model, err := composeModel(ctx, names, "cxz-template", environ); err != nil {
			r.unclear("", "Compose files that cxz cannot resolve", names)
		} else {
			r.compose(model)
		}
		seen.reaches(label, r.found)
	}
	add(seen.findings)
	add(seen.hostFindings)
	return nil
}

// templateCompose are the template's Compose files in dir, an environment that
// leaves their variables as they are written, and what they or the
// devcontainer.json name that is not of the template or may not be.
func templateCompose(rendered map[string]projectconfig.TemplateFile, dir string) (cfg map[string]any, names, environ, foreign []string, err error) {
	b, err := hujson.Standardize(bytes.Clone(rendered["devcontainer.json"].Data))
	if err != nil {
		return nil, nil, nil, nil, err
	}
	if err = json.Unmarshal(b, &cfg); err != nil {
		return nil, nil, nil, nil, err
	}
	list, err := composeFiles(cfg, dir)
	if err != nil {
		return nil, nil, nil, nil, err
	}
	for _, v := range list {
		name := v.(string)
		rel, _ := filepath.Rel(dir, name)
		f, ok := rendered[filepath.ToSlash(rel)]
		if !ok {
			foreign = append(foreign, name)
			continue
		}
		files, variables, err := projectconfig.HostReads(name, f.Data)
		if err != nil {
			return nil, nil, nil, nil, err
		}
		names, foreign = append(names, name), append(foreign, files...)
		for _, v := range variables {
			environ = append(environ, v+"=${"+v+"}")
		}
	}
	return cfg, names, environ, foreign, nil
}

// unescaped undoes what a snapshot does to a dollar for the merge after it.
func unescaped(v any) any {
	switch x := v.(type) {
	case string:
		return strings.ReplaceAll(x, "$$", "$")
	case []any:
		for i := range x {
			x[i] = unescaped(x[i])
		}
	case map[string]any:
		for k := range x {
			x[k] = unescaped(x[k])
		}
	}
	return v
}
