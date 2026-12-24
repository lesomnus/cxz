package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"unicode"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/parser"
	"github.com/lesomnus/cxz/internal/projectspec"
	"github.com/tailscale/hujson"
)

// parseKubeProject reads a project's settings: YAML, JSON, or an image
// reference alone. What it does not know is refused rather than dropped,
// because a devcontainer configuration looks enough like these settings that a
// person would otherwise get a project without the half that was ignored.
func parseKubeProject(config string) (*KubeProject, error) {
	raw := []byte(strings.TrimSpace(config))
	if len(raw) == 0 {
		return &KubeProject{}, nil
	}
	if raw[0] == '{' {
		// A devcontainer.json has comments and trailing commas. Reading them
		// lets the refusal be about its settings and not its syntax.
		if b, err := hujson.Standardize(bytes.Clone(raw)); err == nil {
			return decodeKubeProject(b)
		}
	}
	file, err := parser.ParseBytes(raw, 0)
	if err != nil {
		return nil, err
	}
	if len(file.Docs) > 1 {
		return nil, fmt.Errorf("expected a single YAML document")
	}
	if len(file.Docs) == 0 || file.Docs[0].Body == nil {
		return &KubeProject{}, nil
	}
	var value any
	if err := yaml.NodeToValue(file.Docs[0].Body, &value); err != nil {
		return nil, err
	}
	switch value := value.(type) {
	case string:
		if strings.IndexFunc(value, unicode.IsSpace) < 0 {
			return &KubeProject{Image: value}, notAFile(value)
		}
	case map[string]any:
		data, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		return decodeKubeProject(data)
	}
	return nil, fmt.Errorf("expected a settings mapping or an image reference")
}

func decodeKubeProject(data []byte) (*KubeProject, error) {
	var keys map[string]any
	if err := json.Unmarshal(data, &keys); err != nil {
		return nil, err
	}
	if err := unsupportedOnKubernetes(keys); err != nil {
		return nil, err
	}
	k := &KubeProject{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(k); err != nil {
		return nil, err
	}
	return k, notAFile(k.Image)
}

// devcontainerInstead are devcontainer properties a pod can express, under
// another name. Those it cannot are projectspec.UnexpressedIn.
var devcontainerInstead = []struct{ key, why, instead string }{
	{"remoteUser", "the project has one user", `set "user"`},
	{"containerUser", "the project has one user", `set "user"`},
	{"containerEnv", "environment is part of the pod", `set env on the runtime container with "pod_template"`},
	{"remoteEnv", "environment is part of the pod", `set env on the runtime container with "pod_template"`},
	{"workspaceFolder", "the workspace is always " + KubernetesWorkspace, "remove it"},
}

// unsupportedOnKubernetes refuses the devcontainer properties among a
// project's settings, saying for each what to do instead.
func unsupportedOnKubernetes(cfg map[string]any) error {
	var problems []string
	add := func(key, why, instead string) {
		problems = append(problems, fmt.Sprintf("%q (%s; instead: %s)", key, why, instead))
	}
	for _, u := range projectspec.UnexpressedIn(cfg) {
		// `build` is also cxz's own setting: where `cxz project build` finds
		// the Dockerfile. Only what that cannot hold is the devcontainer's.
		if u.Key == "build" && isProjectBuild(cfg["build"]) {
			continue
		}
		add(u.Key, u.Why, u.Instead)
	}
	for _, v := range devcontainerInstead {
		if _, ok := cfg[v.key]; ok {
			add(v.key, v.why, v.instead)
		}
	}
	if len(problems) == 0 {
		return nil
	}
	return errors.New("not supported by a Kubernetes project: " + strings.Join(problems, ", "))
}

func isProjectBuild(v any) bool {
	b, err := json.Marshal(v)
	if err != nil {
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.DisallowUnknownFields()
	return decoder.Decode(&ProjectBuild{}) == nil
}

// notAFile refuses a path where an image is expected. Docker projects are
// configured with one, and as an image it would fail only when pulled.
func notAFile(image string) error {
	base := path.Base(image)
	file := strings.HasPrefix(image, "/") || strings.HasPrefix(image, ".") || strings.HasPrefix(image, "~") ||
		strings.Contains(image, `\`) || base == "Dockerfile"
	if !strings.ContainsAny(base, ":@") {
		switch path.Ext(base) {
		case ".json", ".jsonc", ".yaml", ".yml":
			file = true
		}
	}
	if !file {
		return nil
	}
	return fmt.Errorf("%q is a file path, not an image: a Kubernetes project does not read a devcontainer configuration, Compose file or Dockerfile; name a prebuilt image instead, such as node:24, or give the project's settings as YAML or JSON", image)
}
