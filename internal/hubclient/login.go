// Package hubclient is how the CLI and the TUI use a hub that several people
// sign in to with a roster key or a device login, over the hub's own origin. A node
// there is one more connection to them. Which node a connection is, is its
// target's to say (hub://host/node, see [transport.ParseEndpoint]); how to get
// in is a login this client keeps for the hub, once for all of its nodes.
package hubclient

import (
	"context"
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

// loginsName is the logins' file in the client state directory. It holds
// tokens, and is readable by its owner only.
const loginsName = "hub-logins.json"

// Login is a hub and either its roster app key or a device login.
type Login struct {
	// Origin is scheme://host[:port], as [ParseOrigin] writes it.
	Origin string       `json:"origin"`
	Token  string       `json:"token,omitempty"`
	Device *deviceLogin `json:"device,omitempty"`
	// CAFile verifies a hub with a private certificate.
	CAFile string `json:"ca_file,omitempty"`
}

// ErrNoLogin is a hub this client has no token for.
var ErrNoLogin = errors.New("not logged in to the hub")

// ParseOrigin reads a hub's origin; see [attach.ParseOrigin].
func ParseOrigin(raw string) (string, error) { return attach.ParseOrigin(raw) }

// Host is what a target names the hub by.
func (l Login) Host() string {
	_, host, _ := strings.Cut(l.Origin, "://")
	return host
}

// Target is the connection target of one of the hub's nodes.
func (l Login) Target(node string) string { return "hub://" + l.Host() + "/" + node }

// Logins answers every login kept in a client state directory, by origin.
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
		// Not the error itself: it may quote the file.
		return nil, fmt.Errorf("%s is not readable as hub logins; remove it and log in again", filepath.Join(state, loginsName))
	}
	for _, l := range v.Hubs {
		if l.Device != nil {
			l.Device.state = state
		}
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
		return Login{}, fmt.Errorf("%w: %s; run cxz hub login with its address", ErrNoLogin, host)
	}
	return all[i], nil
}

// replace updates the index under a short lock. Only the command which
// replaced a login revokes it, after releasing the lock.
func replace(ctx context.Context, state string, l Login, logout bool) (*deviceLogin, error) {
	if err := os.MkdirAll(state, 0700); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(state, loginsName+".lock"), flock.SetPermissions(0600))
	if ok, err := lock.TryLockContext(ctx, 50*time.Millisecond); err != nil || !ok {
		return nil, errors.Join(errors.New("could not lock hub logins"), err)
	}
	defer lock.Unlock()
	all, err := Logins(state)
	if err != nil {
		return nil, err
	}
	var old *deviceLogin
	i := slices.IndexFunc(all, func(v Login) bool { return v.Host() == l.Host() })
	if i >= 0 {
		old = all[i].Device
	}
	if logout {
		if i < 0 || all[i].Origin != l.Origin {
			return nil, ErrNoLogin
		}
		all = slices.Delete(all, i, i+1)
	} else if i >= 0 {
		all[i] = l
	} else {
		all = append(all, l)
		slices.SortFunc(all, func(a, b Login) int { return strings.Compare(a.Origin, b.Origin) })
	}
	return old, write(state, all)
}

func write(state string, all []Login) error {
	path := filepath.Join(state, loginsName)
	if len(all) == 0 {
		return os.Remove(path)
	}
	b, err := json.MarshalIndent(struct {
		Hubs []Login `json:"hubs"`
	}{all}, "", "  ")
	if err != nil {
		return err
	}
	return core.WriteFile(path, append(b, '\n')) // 0600; see [core.WriteFile]
}
