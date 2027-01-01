// Package hubclient is how the CLI and the TUI use a hub that several people
// sign in to, over the hub's own origin. A node there is one more connection to
// them. Which node a connection is, is its target's to say (hub://host/node, see
// [transport.ParseEndpoint]); how to get in is a sign-in this client keeps for
// the hub, once for all of its nodes.
package hubclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gofrs/flock"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/core"
)

const (
	// loginsName is the file in the client state directory of the hubs there
	// are sign-ins for.
	loginsName = "hub-logins.json"
	// signInsName is the directory of the sign-ins themselves, one for each hub.
	// They are secrets, and readable by their owner only.
	signInsName = "hub-sign-ins"
)

// Login is a hub and how this client signs in to it.
type Login struct {
	// Origin is scheme://host[:port], as [ParseOrigin] writes it.
	Origin string `json:"origin"`
	// CAFile verifies a hub with a private certificate.
	CAFile string `json:"ca_file,omitempty"`
	leftover
	// state is the client state directory it is kept in.
	state string
}

// ErrNoLogin is a hub this client is not signed in to.
var ErrNoLogin = errors.New("not signed in to the hub")

// ParseOrigin reads a hub's origin; see [attach.ParseOrigin].
func ParseOrigin(raw string) (string, error) { return attach.ParseOrigin(raw) }

// Host is what a target names the hub by.
func (l Login) Host() string {
	_, host, _ := strings.Cut(l.Origin, "://")
	return host
}

// Target is the connection target of one of the hub's nodes.
func (l Login) Target(node string) string { return "hub://" + l.Host() + "/" + node }

// Logins answers every hub kept in a client state directory, by origin.
func Logins(state string) ([]Login, error) {
	b, err := os.ReadFile(filepath.Join(state, loginsName))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v struct {
		Hubs []Login `json:"hubs"`
	}
	if err = json.Unmarshal(b, &v); err != nil {
		return nil, fmt.Errorf("%s is not readable as hub logins; remove it and sign in again", filepath.Join(state, loginsName))
	}
	for i := range v.Hubs {
		v.Hubs[i].state = state
	}
	return v.Hubs, nil
}

// Find answers the login for a hub by its host.
func Find(state, host string) (Login, error) {
	all, err := Logins(state)
	if err != nil {
		return Login{}, err
	}
	host = strings.TrimSuffix(strings.ToLower(host), ":443")
	i := slices.IndexFunc(all, func(l Login) bool { return l.Host() == host })
	if i < 0 {
		return Login{}, fmt.Errorf("%w: %s; run cxz auth login with its address", ErrNoLogin, host)
	}
	return all[i], nil
}

// At is the login for an origin, whether or not there is one yet.
func At(state, origin string) (Login, error) {
	all, err := Logins(state)
	if err != nil {
		return Login{}, err
	}
	if i := slices.IndexFunc(all, func(l Login) bool { return l.Origin == origin }); i >= 0 {
		return all[i], nil
	}
	return Login{Origin: origin, state: state}, nil
}

// directory is where the sign-in is: its name says nothing of the hub's that
// could be read as a path.
func (l Login) directory() string {
	sum := sha256.Sum256([]byte(l.Origin))
	return filepath.Join(l.state, signInsName, hex.EncodeToString(sum[:16]))
}

// Holds reports that something of a sign-in is kept: one that was made, one
// waiting to be approved, or a token.
func (l Login) Holds() bool {
	entries, _ := os.ReadDir(l.directory())
	return slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return !strings.HasSuffix(e.Name(), ".lock") })
}

// Keep has the hub among those there are sign-ins for.
func (l Login) Keep(ctx context.Context) error {
	return change(ctx, l.state, func(all []Login) []Login {
		// Targets name a hub by its host alone.
		l.leftover = leftover{}
		if i := slices.IndexFunc(all, func(v Login) bool { return v.Host() == l.Host() }); i >= 0 {
			l.leftover = all[i].leftover
		}
		all = slices.DeleteFunc(all, func(v Login) bool { return v.Host() == l.Host() })
		all = append(all, l)
		slices.SortFunc(all, func(a, b Login) int { return strings.Compare(a.Origin, b.Origin) })
		return all
	})
}

// Forget removes the hub, and what is left of a sign-in that ended. A hub that
// an older version kept something for stays; see [Login.Retire].
func (l Login) Forget(ctx context.Context) error {
	if err := os.RemoveAll(l.directory()); err != nil {
		return err
	}
	return change(ctx, l.state, func(all []Login) []Login {
		return slices.DeleteFunc(all, func(v Login) bool { return v.Origin == l.Origin && v.none() })
	})
}

// change updates the index under a short lock.
func change(ctx context.Context, state string, to func([]Login) []Login) error {
	if err := os.MkdirAll(state, 0700); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(state, loginsName+".lock"), flock.SetPermissions(0600))
	if ok, err := lock.TryLockContext(ctx, 50*time.Millisecond); err != nil || !ok {
		return errors.Join(errors.New("could not lock hub logins"), err)
	}
	defer lock.Unlock()
	all, err := Logins(state)
	if err != nil {
		return err
	}
	path := filepath.Join(state, loginsName)
	if all = to(all); len(all) == 0 {
		if err = os.Remove(path); errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	b, err := json.MarshalIndent(struct {
		Hubs []Login `json:"hubs"`
	}{all}, "", "  ")
	if err != nil {
		return err
	}
	return core.WriteFile(path, append(b, '\n')) // 0600; see [core.WriteFile]
}
