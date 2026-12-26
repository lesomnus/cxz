package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// hostCommand adds the files of the workspace that a command on the host names,
// with what is in them: a yes to `./init.sh` is to the script and not to its
// name, which an agent can put another script behind. That there is a command
// is for [Findings] to say.
//
// A word of the command is such a file if there is one by that name, from the
// workspace, where the command runs, from the directory of the configuration,
// or from a directory that the command names. What a script goes on to run is
// not followed.
func (r *reach) hostCommand(at string, v any, base string) {
	switch x := v.(type) {
	case map[string]any:
		names := make([]string, 0, len(x))
		for name := range x {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			r.hostCommand(pointer(at, name), x[name], base)
		}
		return
	case []any, string:
	default:
		return
	}
	var words []string
	each(at, v, func(_ string, v any) {
		words = append(words, text(v))
		words = append(words, strings.FieldsFunc(text(v), func(c rune) bool { return strings.ContainsRune(" \t\r\n;|&<>()'\"`={}", c) })...)
	})
	dirs := []string{r.workspace, base}
	files := map[string]bool{}
	for _, word := range words {
		word = strings.ReplaceAll(word, "\\", "")
		if word == "" || strings.ContainsRune(word, 0) {
			continue
		}
		candidates := []string{word}
		if !filepath.IsAbs(word) {
			candidates = nil
			for _, dir := range dirs {
				candidates = append(candidates, filepath.Join(dir, word))
			}
		}
		for _, name := range candidates {
			name = filepath.Clean(name)
			if !within(r.workspace, name) || name == filepath.Clean(r.workspace) || files[name] {
				continue
			}
			if isDirectory(name) {
				if len(dirs) < 32 {
					dirs = append(dirs, name)
				}
				continue
			}
			where, out := r.outside(name)
			if out {
				files[name] = true
				r.add(at, "runs or reads a file outside the workspace on the host: "+quote(where), where)
				continue
			}
			b, err := readProjectFile(r.workspace, name)
			if err != nil {
				continue
			}
			files[name] = true
			sum := sha256.Sum256(b)
			rel, _ := filepath.Rel(r.workspace, name)
			r.add(at, "runs or reads a file of the workspace on the host: "+quote(rel), []string{rel, hex.EncodeToString(sum[:])})
		}
	}
}

func isDirectory(name string) bool {
	st, err := os.Stat(name)
	return err == nil && st.IsDir()
}
