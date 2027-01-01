package hubclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/lesomnus/payday/auth/authoidc"
	"github.com/lesomnus/roster/terminal"
)

// leftover is what cxz of v0.2 and before kept for a hub: an app key in the
// index, or a device sign-in the index names the file of. It is never used to
// sign in. It stays as it was written until it is removed with [Login.Retire].
type leftover struct {
	Key    json.RawMessage `json:"token,omitempty"`
	Device json.RawMessage `json:"device,omitempty"`
}

func (v leftover) none() bool { return len(v.Key) == 0 && len(v.Device) == 0 }

// leftoverDevices is the directory of the files of device sign-ins.
const leftoverDevices = "hub-devices"

// Leftover reports that something an older version kept for the hub is there.
func (l Login) Leftover() bool {
	all, _ := Logins(l.state)
	for _, v := range all {
		if v.Host() == l.Host() && !v.none() {
			return true
		}
	}
	return false
}

// Retire removes what an older version kept for the hub and says so to out. A
// device sign-in is revoked first if the hub still names its issuer. An app key
// is not: it was made elsewhere, and scripts may share it.
func (l Login) Retire(ctx context.Context, out io.Writer) error {
	all, err := Logins(l.state)
	if err != nil {
		return err
	}
	for _, v := range all {
		if v.Host() != l.Host() || v.none() {
			continue
		}
		if len(v.Device) > 0 {
			// The hub is asked as it is reached now.
			if err := l.retireDevice(ctx, v.Device, out); err != nil {
				return fmt.Errorf("the sign-in an older cxz kept for %s could not be removed: %w", l.Host(), err)
			}
		}
		if err := change(ctx, l.state, func(all []Login) []Login {
			for i := range all {
				if all[i].Host() == l.Host() {
					all[i].leftover = leftover{}
				}
			}
			return all
		}); err != nil {
			return fmt.Errorf("what an older cxz kept for %s could not be removed: %w", l.Host(), err)
		}
		if len(v.Key) > 0 {
			fmt.Fprintf(out, "Removed the app key an older cxz kept for %s. It was not revoked: it works until it expires or you revoke it in the hub's settings, under Access tokens.\n", l.Host())
		}
	}
	return nil
}

func (l Login) retireDevice(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var d struct {
		Issuer   string `json:"issuer"`
		ClientID string `json:"client_id"`
		Audience string `json:"audience"`
		ID       string `json:"id"`
	}
	_ = json.Unmarshal(raw, &d)
	directory := filepath.Join(l.state, leftoverDevices)
	id, err := uuid.Parse(d.ID)
	if err != nil {
		fmt.Fprintf(out, "An older cxz kept a sign-in for %s and does not say in which file. Remove %s when no older cxz is in use.\n", l.Host(), directory)
		return nil
	}
	file := filepath.Join(directory, id.String()+".json")
	if _, err := os.Lstat(file); errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, 2*authoidc.IssuerTimeout)
	defer cancel()
	why := "the hub does not name its issuer now"
	if l.names(ctx, d.Issuer) {
		t, err := authoidc.NewTerminal(authoidc.TerminalConfig{Issuer: d.Issuer, ClientId: d.ClientID, Audience: d.Audience, File: file})
		if err == nil {
			_, err = t.State()
		}
		if err != nil {
			why = "it could not be read"
		} else if revoked, _ := t.Logout(ctx); revoked {
			why = ""
		} else {
			why = "its issuer did not confirm that"
		}
	}
	for _, v := range []string{file, file + ".pending", file + ".lock"} {
		if err := os.Remove(v); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	_ = os.Remove(directory) // Only when it is empty.
	if why == "" {
		fmt.Fprintf(out, "Revoked and removed the sign-in an older cxz kept for %s.\n", l.Host())
	} else {
		fmt.Fprintf(out, "Removed the sign-in an older cxz kept for %s. It was not revoked, since %s: it may work until it expires or you end it at its issuer.\n", l.Host(), why)
	}
	return nil
}

// names reports that the hub has people sign in at an issuer.
func (l Login) names(ctx context.Context, issuer string) bool {
	hub, err := l.transport()
	if err != nil {
		return false
	}
	defer hub.CloseIdleConnections()
	way, err := terminal.AskWay(ctx, &http.Client{Transport: hub}, l.Origin)
	return err == nil && way.Issuer != "" && strings.TrimSuffix(way.Issuer, "/") == strings.TrimSuffix(issuer, "/")
}
