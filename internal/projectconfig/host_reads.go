package projectconfig

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/goccy/go-yaml"
)

var variable = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)`)

// HostUse is what resolving configuration has whoever resolves it do, as opposed
// to what it gives to a container: that is not among these.
type HostUse struct {
	// Files are other files that are read, and Variables those of the
	// environment. Both end up in the result, where whoever wrote the
	// configuration can read them.
	Files, Variables []string
	// Commands are run outside the containers.
	Commands []string
	// Filled are the values that variables are part of, with where they are. What
	// a variable holds can be told by what becomes of such a value.
	Filled []string
}

// HostUses is the [HostUse] of a Compose file at file. The file is read by the
// parser that resolves it, so that nothing is a key to one and not to the other.
func HostUses(file string, b []byte) (use HostUse, err error) {
	if len(b) > MaxBytes {
		return use, fmt.Errorf("Compose file exceeds 256 KiB")
	}
	var original map[string]any
	if err := yaml.Unmarshal(b, &original); err != nil && err != io.EOF {
		return use, err
	}
	if len(original) == 0 {
		return use, nil
	}
	model, err := loader.LoadModelWithContext(context.Background(), types.ConfigDetails{
		WorkingDir: filepath.Dir(file), Environment: types.Mapping{},
		ConfigFiles: []types.ConfigFile{{Filename: file, Content: b}},
	}, func(o *loader.Options) {
		o.SkipValidation = true
		o.SkipNormalization = true
		o.SkipConsistencyCheck = true
		o.SkipDefaultValues = true
		o.SkipInterpolation = true
		o.SkipInclude = true
		o.SkipExtends = true
		o.SetProjectName("cxz-override", true)
	})
	if err != nil {
		return use, fmt.Errorf("Compose override: %w", err)
	}
	named, included, commands := map[string]bool{}, map[string]bool{}, map[string]bool{}
	pass := func(v any) {
		if name, ok := v.(string); ok && !strings.Contains(name, "=") {
			named[name] = true
		}
	}
	if v, ok := model["include"]; ok {
		items, ok := v.([]any)
		if !ok {
			items = []any{v}
		}
		for _, item := range items {
			included["include "+compact(item)] = true
		}
	}
	section := func(name string, each func(map[string]any)) {
		items, _ := model[name].(map[string]any)
		for _, v := range items {
			if v, ok := v.(map[string]any); ok {
				each(v)
			}
		}
	}
	section("services", func(v map[string]any) {
		if v["provider"] != nil {
			commands["provider "+compact(v["provider"])] = true
		}
		if from, ok := v["extends"].(map[string]any); ok && from["file"] != nil {
			included["extends "+compact(from["file"])] = true
		}
		switch env := v["environment"].(type) {
		case []any:
			for _, name := range env {
				pass(name)
			}
		case map[string]any:
			for name, value := range env {
				if value == nil {
					pass(name)
				}
			}
		}
	})
	for _, name := range []string{"secrets", "configs"} {
		section(name, func(v map[string]any) { pass(v["environment"]) })
	}
	var walk func(any)
	walk = func(v any) {
		switch x := v.(type) {
		case string:
			for _, m := range variable.FindAllStringSubmatch(strings.ReplaceAll(x, "$$", " "), -1) {
				named[m[1]] = true
			}
		case []any:
			for _, item := range x {
				walk(item)
			}
		case map[string]any:
			for _, item := range x {
				walk(item)
			}
		}
	}
	walk(model)
	filled := map[string]bool{}
	var place func(at string, depth int, v any)
	place = func(at string, depth int, v any) {
		// A service's option has items or entries, which are what is one thing.
		if depth < 4 {
			switch x := v.(type) {
			case map[string]any:
				for name, v := range x {
					place(at+"."+name, depth+1, v)
				}
				return
			case []any:
				for _, v := range x {
					place(at+"[]", depth+1, v)
				}
				return
			}
		}
		if text := compact(v); variable.MatchString(strings.ReplaceAll(text, "$$", " ")) {
			filled[at+" "+text] = true
		}
	}
	place("", 0, model)
	return HostUse{slices.Sorted(maps.Keys(included)), slices.Sorted(maps.Keys(named)), slices.Sorted(maps.Keys(commands)), slices.Sorted(maps.Keys(filled))}, nil
}

// HostUses is the [HostUse] of the devcontainer.json of a template and of the
// Compose files it names.
func (t *DefaultTemplate) HostUses() (use HostUse, err error) {
	if t == nil {
		return use, nil
	}
	cfg, err := templateConfig(t.Files["devcontainer.json"].Data)
	if err != nil {
		return use, err
	}
	if v := cfg["initializeCommand"]; v != nil {
		use.Commands = append(use.Commands, "initializeCommand "+compact(v))
	}
	names, ok := cfg["dockerComposeFile"].([]any)
	if !ok && cfg["dockerComposeFile"] != nil {
		names = []any{cfg["dockerComposeFile"]}
	}
	for _, v := range names {
		name, _ := v.(string)
		f, ok := t.Files[path.Clean(name)]
		if !ok {
			use.Files = append(use.Files, "dockerComposeFile "+compact(v))
			continue
		}
		// What cxz fills in is not a variable.
		of, err := HostUses(filepath.Join(string(filepath.Separator), name), templateVariable.ReplaceAll(f.Data, []byte("cxz")))
		if err != nil {
			return use, err
		}
		use.Files, use.Variables, use.Commands = append(use.Files, of.Files...), append(use.Variables, of.Variables...), append(use.Commands, of.Commands...)
		use.Filled = append(use.Filled, of.Filled...)
	}
	return use, nil
}

var templateVariable = regexp.MustCompile(`\$\{cxz:[A-Za-z]+\}`)

func compact(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%q", fmt.Sprint(v))
	}
	return string(b)
}
