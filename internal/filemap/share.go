package filemap

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SharedName is a name for a file in the shared directory, cleaned.
func SharedName(name string) (string, error) {
	if !filepath.IsLocal(name) || filepath.Clean(name) == "." || strings.ContainsAny(name, "\x00\r\n") {
		return "", fmt.Errorf("share path must name a relative file inside %s", ShareVariable)
	}
	return filepath.Clean(name), nil
}

// CheckShared refuses a [SharedName] that is there and is not a regular file, or
// that is reached through anything but directories, such as a symlink.
func CheckShared(share *os.Root, name string) error {
	for part := name; part != "."; part = filepath.Dir(part) {
		info, err := share.Lstat(part)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 || (part == name && !info.Mode().IsRegular()) || (part != name && !info.IsDir()) {
			return fmt.Errorf("share path requires regular files and directories: %s", part)
		}
	}
	return nil
}

// Covers reports whether a mapping copies the host file at path.
func Covers(root, path string, mappings []Mapping) (bool, error) {
	for _, mapping := range mappings {
		src, err := SourcePath(root, mapping.Src)
		if err != nil {
			return false, err
		}
		if rel, err := filepath.Rel(src, path); err == nil && filepath.IsLocal(rel) {
			return true, nil
		}
	}
	return false, nil
}
