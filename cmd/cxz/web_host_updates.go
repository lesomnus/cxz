//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/hostadmin"
)

// hostUpdates is who starts the installation's updates: itself, the hub it is
// attached to, or nobody but its host. A browser sets that and nothing more:
// which version runs, now or at all, is not decided here. A gateway refuses to
// change it for a hub; see hostRoute.
type hostUpdates struct {
	root string
	// command is `cxz self-update ACTION --server`.
	command func(ctx context.Context, root, action string) ([]byte, error)
	// attached is the hub that may be agreed to, "" for none.
	attached func(root string) (string, error)
}

type updatePolicy struct {
	Enabled bool   `json:"enabled"`
	Channel string `json:"channel"`
	// Mode is self, hub or manual, and absent from a Manager without it. Hub is
	// the one that was agreed to, and Attached the one that could be.
	Mode     string `json:"mode,omitempty"`
	Hub      string `json:"hub,omitempty"`
	Attached string `json:"attached_hub,omitempty"`
	// Pinned is the version that is kept, with which nothing updates.
	Pinned string `json:"pinned,omitempty"`
	// Held is an installation made never to update, whatever Enabled is.
	Held bool `json:"held_by_environment,omitempty"`
	// State is what came of the last look at the channel.
	State struct {
		State     string    `json:"state,omitempty"`
		Reason    string    `json:"reason,omitempty"`
		CheckedAt time.Time `json:"checked_at,omitzero"`
	} `json:"update"`
}

type updateInput struct {
	// Enabled is what a browser older than Mode sends.
	Enabled *bool   `json:"enabled"`
	Mode    *string `json:"mode"`
}

func (h hostUpdates) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path != hostadmin.Prefix+"updates":
		http.NotFound(w, r)
	case !hostadmin.Changes(r):
		hostadmin.Read(func(r *http.Request) (updatePolicy, error) { return h.run(r.Context(), "status") })(w, r)
	case r.Method == http.MethodPut:
		hostadmin.Change(256, h.set)(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h hostUpdates) set(ctx context.Context, v updateInput) (updatePolicy, string, error) {
	if (v.Enabled == nil) == (v.Mode == nil) {
		return updatePolicy{}, "", hostadmin.Refuse(http.StatusBadRequest, "mode is required")
	}
	action, said := "disable", "automatic updates off"
	if v.Enabled != nil && *v.Enabled {
		action, said = "enable", "automatic updates on"
	}
	if v.Mode != nil {
		hub := ""
		switch *v.Mode {
		case cxzupdate.ModeSelf:
			said = "updates by itself"
		case cxzupdate.ModeManual:
			said = "updates by hand only"
		case cxzupdate.ModeHub:
			var err error
			if hub, err = h.hub(); err != nil {
				return updatePolicy{}, "", err
			}
			if hub == "" {
				return updatePolicy{}, "", hostadmin.Refuse(http.StatusConflict, "this installation is attached to no hub; join one first with cxz web join on the host")
			}
			said = "updates started from the hub " + hub
		default:
			return updatePolicy{}, "", hostadmin.Refuse(http.StatusBadRequest, "mode must be self, hub or manual")
		}
		action = modeAction(*v.Mode, hub)
	}
	if action != "disable" && action != modeAction(cxzupdate.ModeManual, "") {
		have, err := h.run(ctx, "status")
		if err != nil {
			return have, "", err
		}
		if have.Pinned != "" {
			return have, "", hostadmin.Refuse(http.StatusConflict, "this installation is pinned to "+have.Pinned+"; unpin it on the host with cxz use --unpin")
		}
		if v.Mode != nil && have.Mode == "" {
			return have, "", hostadmin.Refuse(http.StatusConflict, "the Manager of this installation is too old for this; update it first")
		}
	}
	out, err := h.run(ctx, action)
	return out, said, err
}

func (h hostUpdates) hub() (string, error) {
	if h.attached == nil {
		return "", nil
	}
	return h.attached(h.root)
}

func (h hostUpdates) run(ctx context.Context, action string) (updatePolicy, error) {
	var out updatePolicy
	data, err := h.command(ctx, h.root, action)
	if err != nil {
		return out, err
	}
	if err = json.Unmarshal(data, &out); err != nil {
		return out, err
	}
	// A web configuration that cannot be read offers no hub, and is told of
	// where it is edited.
	out.Attached, _ = h.hub()
	return out, nil
}
