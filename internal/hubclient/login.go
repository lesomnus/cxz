// Package hubclient is how the CLI and the TUI use a hub that several people
// sign in to: with a personal access token, over the hub's own origin. A node
// there is one more connection to them. Which node a connection is, is its
// target's to say (hub://host/node, see [transport.ParseEndpoint]); how to get
// in is a login this client keeps for the hub, once for all of its nodes.
package hubclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lesomnus/cxz/internal/attach"
	"github.com/lesomnus/cxz/internal/core"
)

// loginsName is the logins' file in the client state directory. It holds
// tokens, and is readable by its owner only.
const loginsName = "hub-logins.json"

// Login is a hub and this client's access token for it.
type Login struct {
	// Origin is scheme://host[:port], as [ParseOrigin] writes it.
	Origin string `json:"origin"`
	Token  string `json:"token"`
	// CAFile verifies a hub with a private certificate.
	CAFile string `json:"ca_file,omitempty"`
}

// ErrNoLogin is a hub this client has no token for.
var ErrNoLogin = errors.New("not logged in to the hub")

// ParseOrigin reads a hub's origin, and writes it one way whichever way it was
// given, so that one hub is one login.
func ParseOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("hub must be https://host[:port]")
	}
	if err = attach.ValidateOrigin(u); err != nil {
		return "", err
	}
	host := strings.ToLower(u.Host)
	// A browser leaves these out, so the hub's own origin does as well.
	host = strings.TrimSuffix(host, map[string]string{"https": ":443", "http": ":80"}[u.Scheme])
	return u.Scheme + "://" + host, nil
}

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

// Save keeps a login in place of what there was for its hub.
func Save(state string, l Login) error {
	all, err := Logins(state)
	if err != nil {
		return err
	}
	all = append(slices.DeleteFunc(all, func(v Login) bool { return v.Host() == l.Host() }), l)
	slices.SortFunc(all, func(a, b Login) int { return strings.Compare(a.Origin, b.Origin) })
	return write(state, all)
}

// Forget removes the login for an origin, and reports whether there was one.
func Forget(state, origin string) (bool, error) {
	all, err := Logins(state)
	if err != nil {
		return false, err
	}
	left := slices.DeleteFunc(slices.Clone(all), func(v Login) bool { return v.Origin == origin })
	if len(left) == len(all) {
		return false, nil
	}
	return true, write(state, left)
}

func write(state string, all []Login) error {
	path := filepath.Join(state, loginsName)
	if len(all) == 0 {
		return os.Remove(path)
	}
	if err := os.MkdirAll(state, 0700); err != nil {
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
