package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"path"
	"regexp"
	"slices"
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
	// A project is saved without its empty maps, so an empty one has always
	// meant the installation's. Say so from the start.
	if len(k.Requests) == 0 {
		k.Requests = nil
	}
	if len(k.Limits) == 0 {
		k.Limits = nil
	}
	if err := notAFile(k.Image); err != nil {
		return nil, err
	}
	if _, err := parseIdleStop(k.IdleStop); err != nil {
		return nil, err
	}
	return k, validResources(k.Requests, k.Limits)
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

// quantity is the syntax of a Kubernetes resource.Quantity.
var quantity = regexp.MustCompile(`^([+-]?(?:[0-9]+\.?[0-9]*|\.[0-9]+))(Ki|Mi|Gi|Ti|Pi|Ei|n|u|m|k|M|G|T|P|E|[eE][+-]?[0-9]{1,3})?$`)

var quantityScale = map[string]*big.Rat{
	"":  big.NewRat(1, 1),
	"n": big.NewRat(1, 1e9), "u": big.NewRat(1, 1e6), "m": big.NewRat(1, 1e3),
	"k": big.NewRat(1e3, 1), "M": big.NewRat(1e6, 1), "G": big.NewRat(1e9, 1),
	"T": big.NewRat(1e12, 1), "P": big.NewRat(1e15, 1), "E": big.NewRat(1e18, 1),
	"Ki": big.NewRat(1<<10, 1), "Mi": big.NewRat(1<<20, 1), "Gi": big.NewRat(1<<30, 1),
	"Ti": big.NewRat(1<<40, 1), "Pi": big.NewRat(1<<50, 1), "Ei": big.NewRat(1<<60, 1),
}

// parseQuantity reads what the API server would, without carrying
// k8s.io/apimachinery for it. It is stricter about what nobody means: a suffix
// without a number and an exponent of four digits.
func parseQuantity(s string) (*big.Rat, bool) {
	m := quantity.FindStringSubmatch(s)
	if m == nil {
		return nil, false
	}
	number, suffix := m[1], m[2]
	scale, named := quantityScale[suffix]
	if !named {
		number, scale = number+suffix, quantityScale[""]
	}
	v, ok := new(big.Rat).SetString(number)
	if !ok {
		return nil, false
	}
	return v.Mul(v, scale), true
}

// validResources is what the API server checks of a container's resources, so
// that it is refused where it is written and not when a pod is made.
func validResources(requests, limits map[string]string) error {
	parsed := map[string]*big.Rat{}
	for _, list := range []struct {
		name   string
		values map[string]string
	}{{"requests", requests}, {"limits", limits}} {
		for _, k := range slices.Sorted(maps.Keys(list.values)) {
			name, s := list.name+"."+k, list.values[k]
			v, ok := parseQuantity(s)
			if !ok {
				return fmt.Errorf("%s: %q is not a Kubernetes quantity, such as 500m or 2Gi; leave %s out to set none", name, s, k)
			}
			if v.Sign() < 0 {
				return fmt.Errorf("%s: %q is negative", name, s)
			}
			parsed[name] = v
		}
	}
	for _, k := range slices.Sorted(maps.Keys(requests)) {
		if limit := parsed["limits."+k]; limit != nil && parsed["requests."+k].Cmp(limit) > 0 {
			return fmt.Errorf("requests.%s %s is more than limits.%s %s", k, requests[k], k, limits[k])
		}
	}
	return nil
}

// kubeResourcesFit checks a new project's resources with what it inherits: a
// limit of its own can be below the installation's request.
func (m *Manager) kubeResourcesFit(k *KubeProject) error {
	_, _, _, requests, limits := m.kubeProject(&Project{Kube: k})
	err := validResources(requests, limits)
	switch {
	case err == nil:
		return nil
	case k.Requests == nil && k.Limits != nil:
		return fmt.Errorf("%w; the requests are the installation's, so raise the limit or set the project's own requests", err)
	case k.Limits == nil && k.Requests != nil:
		return fmt.Errorf("%w; the limits are the installation's, so lower the request or set the project's own limits", err)
	}
	return err
}

// validPodResources checks the pod about to be made, its templates merged. The
// installation's settings may have changed since the project was added.
func validPodResources(pod map[string]any) error {
	v, err := normalized(pod)
	if err != nil {
		return err
	}
	runtime := named(obj(v.(map[string]any), "spec")["containers"], "name", runtimeContainer)
	resources := obj(runtime, "resources")
	list := func(name string) map[string]string {
		out := map[string]string{}
		for k, v := range obj(resources, name) {
			if v != nil { // a template may also write a number
				out[k] = fmt.Sprint(v)
			}
		}
		return out
	}
	if err = validResources(list("requests"), list("limits")); err != nil {
		return fmt.Errorf("project resources: %w; they come from the project's settings, the installation's and pod templates", err)
	}
	return nil
}
