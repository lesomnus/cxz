//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/lesomnus/cxz/internal/hostadmin"
	"github.com/lesomnus/cxz/internal/versionpin"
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
	Channel string `json:"channel"`
	Mode    string `json:"mode"`
	// Hub is the origin the host agreed to. Attached is the current hub.
	Hub      string `json:"hub,omitempty"`
	Attached string `json:"attached_hub,omitempty"`
	// Pinned is the version that is kept, with which nothing updates.
	Pinned string `json:"pinned,omitempty"`
	// Held is an installation made never to update, regardless of the chosen mode.
	Held bool `json:"held_by_environment,omitempty"`
	// State is what came of the last look at the channel.
	State struct {
		State     string    `json:"state,omitempty"`
		Reason    string    `json:"reason,omitempty"`
		CheckedAt time.Time `json:"checked_at,omitzero"`
	} `json:"update"`
}

type updateInput struct {
	Mode string `json:"mode"`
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
	var hub, said string
	switch v.Mode {
	case versionpin.ModeSelf:
		said = "updates by itself"
	case versionpin.ModeManual:
		said = "updates by hand only"
	case versionpin.ModeHub:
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
	if v.Mode != versionpin.ModeManual {
		have, err := h.run(ctx, "status")
		if err != nil {
			return have, "", err
		}
		if have.Pinned != "" {
			return have, "", hostadmin.Refuse(http.StatusConflict, "this installation is pinned to "+have.Pinned+"; unpin it on the host with cxz use --unpin")
		}
	}
	out, err := h.run(ctx, modeAction(v.Mode, hub))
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
