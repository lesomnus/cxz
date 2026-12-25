package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/dockerx"
)

// An image says things about its container too: the Dev Container CLI merges
// the `devcontainer.metadata` label of the image, or of the one a Dockerfile
// starts from, into the configuration, with its mounts and privileges. What
// comes of it is the CLI's to say, so the CLI is asked.

// imageSource is a configuration with nothing in it but where the image comes
// from, so that asking about it reads no Compose file and fetches no feature.
type imageSource struct {
	at     string
	config map[string]any
}

// imageSources are the images whose metadata applies to the container. More
// than one is only possible in a configuration that contradicts itself; which
// of them counts is then not for cxz to guess.
func imageSources(t *trust) []imageSource {
	var out []imageSource
	base := filepath.Dir(t.file)
	abs := func(v any, base string) any {
		if s, ok := v.(string); ok && !filepath.IsAbs(s) {
			return filepath.Join(base, s)
		}
		return v
	}
	pick := func(from map[string]any, base string) map[string]any {
		build := map[string]any{}
		for _, key := range []string{"dockerfile", "context"} {
			if v := from[key]; v != nil {
				build[key] = abs(v, base)
			}
		}
		for _, key := range []string{"args", "target"} {
			if v := from[key]; v != nil {
				build[key] = v
			}
		}
		return build
	}
	if v := t.config["image"]; v != nil {
		out = append(out, imageSource{"/image", map[string]any{"image": v}})
	}
	build, _ := t.config["build"].(map[string]any)
	if v := t.config["dockerFile"]; v != nil {
		build = map[string]any{"dockerfile": v, "context": t.config["context"], "args": build["args"], "target": build["target"]}
	}
	if build["dockerfile"] != nil {
		out = append(out, imageSource{"/build", map[string]any{"build": pick(build, base)}})
	}
	if len(t.compose) == 0 {
		return out
	}
	name, _ := t.config["service"].(string)
	v, _ := dig(t.model, "services", name)
	service, ok := v.(map[string]any)
	if !ok {
		return append(out, imageSource{"/service", nil})
	}
	at := pointer("/services", name)
	if v := service["build"]; v != nil {
		build, ok := v.(map[string]any)
		if !ok || build["dockerfile_inline"] != nil {
			return append(out, imageSource{at + "/build", nil})
		}
		context, _ := build["context"].(string)
		build = pick(build, context)
		if build["dockerfile"] == nil {
			build["dockerfile"] = filepath.Join(context, "Dockerfile")
		}
		build["args"] = buildArguments(build["args"])
		return append(out, imageSource{at + "/build", map[string]any{"build": build}})
	}
	if v := service["image"]; v != nil {
		out = append(out, imageSource{at + "/image", map[string]any{"image": v}})
	}
	return out
}

// buildArguments are a Compose build's as the CLI takes them. One without a
// value has it from the environment.
func buildArguments(v any) map[string]any {
	out := map[string]any{}
	add := func(name string, v any) {
		if v == nil {
			value, ok := os.LookupEnv(name)
			if !ok {
				return
			}
			v = value
		}
		out[name] = fmt.Sprint(v)
	}
	switch x := v.(type) {
	case map[string]any:
		for name, v := range x {
			add(name, v)
		}
	case []any:
		for _, v := range x {
			if name, value, ok := strings.Cut(text(v), "="); ok {
				add(name, value)
			} else {
				add(name, nil)
			}
		}
	}
	return out
}

// dockerWithoutPull is the docker that the CLI asks. The CLI looks at the image
// here, then at its registry, and pulls it if neither answers; nothing is to be
// pulled for a project that nobody has said yes to. It notes what is not here.
const dockerWithoutPull = `#!/bin/sh
case "$1" in
pull) exit 1 ;;
inspect)
	docker "$@"
	rc=$?
	[ $rc = 0 ] || printf '%s\n' "$4" >>"$0.missing"
	exit $rc
	;;
esac
exec docker "$@"
`

// How long the registry may take to describe an image. It is asked while a
// person waits for the question.
var imageMetadataLimit = 45 * time.Second

// imageMetadata is what the image adds, as the CLI merges it, and the images it
// looked for that are not here.
func (m *Manager) imageMetadata(ctx context.Context, p *Project, source imageSource) (map[string]any, []string, error) {
	if source.config == nil {
		return nil, nil, errors.New("it is not known where the image comes from")
	}
	dir, err := os.MkdirTemp("", "cxz-image-")
	if err != nil {
		return nil, nil, err
	}
	defer os.RemoveAll(dir)
	config, docker := filepath.Join(dir, "devcontainer.json"), filepath.Join(dir, "docker")
	if err = core.WriteJSON(config, source.config); err != nil {
		return nil, nil, err
	}
	if err = os.WriteFile(docker, []byte(dockerWithoutPull), 0700); err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, imageMetadataLimit)
	defer cancel()
	// The label is no container's, so none that exists answers for the image.
	cmd := exec.CommandContext(ctx, "devcontainer", "read-configuration", "--include-merged-configuration",
		"--workspace-folder", p.Workspace, "--config", config, "--docker-path", docker, "--id-label", "cxz.image-metadata="+core.ID())
	cmd.WaitDelay = 3 * time.Second
	b, err := cmd.Output()
	var missing []string
	if noted, e := os.ReadFile(docker + ".missing"); e == nil {
		missing = strings.Split(strings.TrimSpace(string(noted)), "\n")
	}
	if err != nil {
		return nil, missing, err
	}
	var out struct {
		Merged map[string]any `json:"mergedConfiguration"`
	}
	if err = json.Unmarshal(b, &out); err != nil {
		return nil, missing, err
	}
	if out.Merged == nil {
		return nil, missing, errors.New("the Dev Container CLI did not say what the image adds")
	}
	return out.Merged, missing, nil
}

// readImages judges what the image adds, for a container that is to be made.
// One that exists has it already.
func (m *Manager) readImages(ctx context.Context, p *Project, t *trust) error {
	t.images, t.missing = nil, nil
	if !t.judged {
		return nil
	}
	for _, source := range imageSources(t) {
		r := m.reach(p, p.Workspace)
		merged, missing, err := m.imageMetadata(ctx, p, source)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		for _, name := range missing {
			if name != "" && !slices.Contains(t.missing, name) {
				t.missing = append(t.missing, name)
			}
		}
		if err != nil {
			// The CLI's own words may quote a file it was pointed at.
			r.add(source.at, "cannot tell what the image adds, which may be mounts and privileges", source.config)
		} else {
			r.properties(source.at, merged)
		}
		t.images = append(t.images, r.found...)
	}
	return nil
}

// settleImages gets the images that were judged by what their registry said, or
// not at all, and judges what came. A name may lead to another image by now, and
// from here on the one that is here is the one that is used.
func (m *Manager) settleImages(ctx context.Context, p *Project, t *trust) error {
	if len(t.missing) == 0 {
		return nil
	}
	if err := m.checkpoint(ctx, p, "image"); err != nil {
		return err
	}
	for _, name := range t.missing {
		if _, err := dockerx.Run(ctx, "pull", "--quiet", "--", name); err != nil {
			return err
		}
	}
	agreed, err := accessKeys(t.images)
	if err != nil {
		return err
	}
	if err = m.readImages(ctx, p, t); err != nil {
		return err
	}
	if len(t.missing) > 0 {
		return fmt.Errorf("image %q is not here after it was pulled", t.missing[0])
	}
	found, err := accessKeys(t.images)
	if err != nil {
		return err
	}
	for _, key := range found {
		if !slices.ContainsFunc(agreed, func(v []byte) bool { return bytes.Equal(v, key) }) {
			return t.required(false, true)
		}
	}
	p.TrustedImage, err = consentTo(t.images)
	return err
}

func accessKeys(found []access) ([][]byte, error) {
	var out [][]byte
	for _, a := range found {
		b, err := json.Marshal([]any{a.at, a.what, a.value})
		if err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, nil
}
