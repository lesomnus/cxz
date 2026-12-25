package projectconfig

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/compose-spec/compose-go/v2/loader"
	"github.com/compose-spec/compose-go/v2/types"
	"github.com/goccy/go-yaml"
)

var variable = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)`)

// HostReads are what [SnapshotFile] takes from the host for a Compose file
// besides the file itself: other files, as they are named, and variables of the
// environment. What it takes ends up in the snapshot, where whoever wrote the
// file can read it.
//
// The file is read by the parser that resolves it, so that nothing is a key to
// one and not to the other. A file that a container reads, or a path that it
// mounts, is not among these. path is where the file is, as for [SnapshotFile].
func HostReads(path string, b []byte) (files, variables []string, err error) {
	if len(b) > MaxBytes {
		return nil, nil, fmt.Errorf("Compose file exceeds 256 KiB")
	}
	var original map[string]any
	if err := yaml.Unmarshal(b, &original); err != nil && err != io.EOF {
		return nil, nil, err
	}
	if len(original) == 0 {
		return nil, nil, nil
	}
	model, err := loader.LoadModelWithContext(context.Background(), types.ConfigDetails{
		WorkingDir: filepath.Dir(path), Environment: types.Mapping{},
		ConfigFiles: []types.ConfigFile{{Filename: path, Content: b}},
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
		return nil, nil, fmt.Errorf("Compose override: %w", err)
	}
	named, included := map[string]bool{}, map[string]bool{}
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
	return slices.Sorted(maps.Keys(included)), slices.Sorted(maps.Keys(named)), nil
}

func compact(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%q", fmt.Sprint(v))
	}
	return string(b)
}
