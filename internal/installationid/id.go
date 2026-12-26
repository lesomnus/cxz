// Package installationid tells installations apart. An installation can be
// reached by several addresses and listed under several names, so something that
// adds up what installations report needs to know which of them are one.
//
// The ID is random and is kept in the manager's state: an upgrade, another
// container and another gateway leave it, and it says nothing about the host.
// It goes wherever the state goes, so a copied state is the same installation
// until the copy's file is removed.
package installationid

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/core"
)

const Filename = "installation-id"

// Load reads the ID, which is fs.ErrNotExist before the first Ensure.
func Load(root string) (string, error) {
	path := filepath.Join(root, Filename)
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	id, err := uuid.Parse(strings.TrimSpace(string(b)))
	if err != nil || id == uuid.Nil {
		return "", fmt.Errorf("%s does not hold an installation ID; remove it to be given another", path)
	}
	return id.String(), nil
}

// Ensure makes the ID unless there is one. A file it cannot read is left as it
// is: another ID would be another installation. The caller holds the state's
// lock.
func Ensure(root string) error {
	_, err := Load(root)
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return err
	}
	return core.WriteFile(filepath.Join(root, Filename), []byte(id.String()+"\n"))
}
