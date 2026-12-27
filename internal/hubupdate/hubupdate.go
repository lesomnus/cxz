// Package hubupdate is what a hub and a node say to each other about updating
// the node. The hub names a version and nothing else: no file, no address and no
// checksum of one. Which release that is, where it comes from and whether it may
// be installed is the node's to say; see docs/updates.md.
package hubupdate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/internal/releasechannel"
)

// Path is where a node's gateway answers the hub it is attached to, and nobody
// else: GET is [Status], POST takes an [Ask], and DELETE with the id takes one
// back. It is outside of what an access token may ask of any hub, older ones
// included.
const Path = "/attach/updates"

const (
	// Lifetime is how long a request waits for its node, be that to come back or
	// to be done with its turns. It is long enough for a machine that is off
	// overnight, and short enough for whoever asked to remember it.
	Lifetime = 24 * time.Hour
	// MostLifetime is what a node takes, with room for a clock that is off.
	MostLifetime = Lifetime + time.Hour
	// skew is how far ahead of the node's clock a request may be made.
	skew = 10 * time.Minute
	// Most is the largest message either side reads.
	Most = 64 << 10
	// mostWho bounds the words for a person.
	mostWho = 200
)

// Ask is one request to update one node. ID is made once and is what makes a
// second arrival of it the same request.
type Ask struct {
	ID uuid.UUID `json:"id"`
	// Installation is the one it is for, as that said of itself.
	Installation string `json:"installation"`
	// Target is "latest", a channel as @edge or @stable, a release tag, or
	// source-REVISION of the edge channel.
	Target string `json:"target"`
	// By is who asked, for the node's record.
	By      string    `json:"by"`
	Issued  time.Time `json:"issued"`
	Expires time.Time `json:"expires"`
}

const Latest = "latest"

var source = regexp.MustCompile(`^source-[a-f0-9]{12}$`)

// Channel is the channel a target names, "" for one that names none.
func Channel(target string) string {
	if target == "@edge" || target == "@stable" {
		return target[1:]
	}
	return ""
}

// Tag reports a target that is a published release.
func Tag(target string) bool { return releasechannel.StableTag(target) }

// Source reports a target that is a build of the edge channel.
func Source(target string) bool { return source.MatchString(target) }

// ValidTarget refuses what is no version. It becomes part of an address that is
// asked for the release, so nothing else may be in it.
func ValidTarget(target string) error {
	if len(target) <= 64 && (target == Latest || Channel(target) != "" || Tag(target) || Source(target)) {
		return nil
	}
	return errors.New("name a version: latest, @edge, @stable, a release such as v1.2.3, or source-REVISION")
}

func (a Ask) Validate(now time.Time) error {
	if a.ID == uuid.Nil {
		return errors.New("the request has no id")
	}
	if a.Installation == "" || len(a.Installation) > 128 {
		return errors.New("the request does not say which installation it is for")
	}
	if a.By == "" || len(a.By) > mostWho || strings.ContainsFunc(a.By, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return errors.New("the request does not say who asks")
	}
	if a.Issued.After(now.Add(skew)) || !a.Expires.After(a.Issued) || a.Expires.Sub(a.Issued) > MostLifetime {
		return errors.New("the request's dates are not valid")
	}
	return ValidTarget(a.Target)
}

// States of a request at the node.
const (
	// Waiting is one the node took and has not begun, for its turns.
	Waiting = "waiting"
	// Applying is one whose Manager is being replaced.
	Applying  = "applying"
	Succeeded = "succeeded"
	Failed    = "failed"
	Cancelled = "cancelled"
	Expired   = "expired"
)

// Over reports a state that does not change any more.
func Over(state string) bool { return state != Waiting && state != Applying }

// Codes are why something was refused or ended, for a client to say in its own
// language. The words that go with one are for the record.
const (
	NotConsented  = "not_consented"
	OtherHub      = "other_hub"
	Deployment    = "deployment"
	Unmanaged     = "unmanaged"
	Pinned        = "pinned"
	Held          = "held"
	Busy          = "busy"
	RateLimited   = "rate_limited"
	Invalid       = "invalid"
	OtherNode     = "other_installation"
	WrongChannel  = "channel"
	Unknown       = "unknown_version"
	Unavailable   = "release_unavailable"
	UpToDate      = "up_to_date"
	NotNewer      = "not_newer"
	Superseded    = "superseded"
	TooLate       = "too_late"
	RolledBack    = "rolled_back"
	NotScheduled  = "not_scheduled"
	ConsentTaken  = "consent_withdrawn"
	ExpiredCode   = "expired"
	CancelledCode = "cancelled"
	Turns         = "turns"
	NotIdle       = "not_idle"
	// The rest are the hub's own.
	TooOld    = "too_old"
	Lost      = "lost"
	Stopped   = "stopped"
	Requester = "requester"
	Suspended = "suspended"
)

// Version is one build in words: a release's tag, or source-REVISION.
type Version struct {
	Version  string `json:"version,omitempty"`
	Revision string `json:"revision,omitempty"`
}

// Named is what a person calls it.
func (v Version) Named() string {
	if v.Version != "" {
		return v.Version
	}
	if len(v.Revision) >= 12 {
		return "source-" + v.Revision[:12]
	}
	return "an unknown build"
}

// Progress is what became of a request at the node.
type Progress struct {
	ID    uuid.UUID `json:"id"`
	State string    `json:"state"`
	By    string    `json:"by,omitempty"`
	From  Version   `json:"from,omitzero"`
	To    Version   `json:"to,omitzero"`
	// Turns is how many turns it waits for, as far as is known.
	Turns   int       `json:"turns,omitempty"`
	Code    string    `json:"code,omitempty"`
	Reason  string    `json:"reason,omitempty"`
	Taken   time.Time `json:"date_taken"`
	Updated time.Time `json:"date_updated"`
	Expires time.Time `json:"date_expires"`
}

// Runtimes is how many of the node's projects run another build than its Manager.
type Runtimes struct {
	Revision string `json:"revision"`
	Projects int    `json:"projects"`
}

// Status is what a node says of itself to its hub. It names no project, no
// directory and no file of the host.
type Status struct {
	Protocol     int     `json:"protocol"`
	Installation string  `json:"installation"`
	Running      Version `json:"running"`
	Channel      string  `json:"channel,omitempty"`
	// Mode is how it updates: "self", "hub" or "manual".
	Mode string `json:"mode"`
	// Hub is whether the hub that asks is the one that may start updates.
	Hub bool `json:"hub"`
	// Refuses is the code of why it would refuse any request now, and Pin the
	// version it is kept at.
	Refuses string `json:"refuses,omitempty"`
	Pin     string `json:"pin,omitempty"`
	// Available is a release that is newer than what runs, as last looked for.
	Available *Version  `json:"available,omitempty"`
	Checked   time.Time `json:"date_checked,omitzero"`
	// Outdated are the projects with another build.
	Outdated []Runtimes `json:"outdated,omitempty"`
	// Request is the one that was asked about, or else the last.
	Request *Progress `json:"request,omitempty"`
}

const Protocol = 1

// Answer is what the Manager answers its gateway to a change.
type Answer struct {
	Progress *Progress `json:"request,omitempty"`
	// Code and Reason are a refusal.
	Code   string `json:"code,omitempty"`
	Reason string `json:"reason,omitempty"`
	// Later is a refusal for now only: the same may be asked again.
	Later bool `json:"later,omitempty"`
	// Again is a request that had arrived before.
	Again bool `json:"again,omitempty"`
	// Running is what the node had when it answered.
	Running Version `json:"running"`
}

// Change is what a gateway asks of its Manager. Hub is the origin of the hub the
// request came over, which the gateway knows and the hub has no say in.
type Change struct {
	Hub    string     `json:"hub"`
	Start  *Ask       `json:"start,omitempty"`
	Cancel *uuid.UUID `json:"cancel,omitempty"`
	By     string     `json:"by,omitempty"`
	// Recorded are the requests whose result is in the host's record.
	Recorded []uuid.UUID `json:"recorded,omitempty"`
}

// Query is what a gateway asks its Manager to say.
type Query struct {
	Hub string    `json:"hub"`
	ID  uuid.UUID `json:"id"`
	// Unrecorded asks for results that are not in the host's record instead.
	Unrecorded bool `json:"unrecorded,omitempty"`
}

// Report is the answer to a [Query].
type Report struct {
	Status
	Unrecorded []Progress `json:"unrecorded,omitempty"`
}

// Decode reads one message, and nothing that is not known: what is refused is
// better said than left out.
func Decode(r io.Reader, v any) error {
	d := json.NewDecoder(io.LimitReader(r, Most))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return fmt.Errorf("the request is not readable")
	}
	if _, err := d.Token(); err != io.EOF {
		return fmt.Errorf("the request is not readable")
	}
	return nil
}

const mostReason = 300

// Plain bounds the words of a reason. What it was made of has no path of the host
// in it by then; see hostadmin.Plain.
func Plain(reason string) string {
	reason = strings.Join(strings.Fields(strings.ToValidUTF8(reason, "?")), " ")
	if r := []rune(reason); len(r) > mostReason {
		reason = string(r[:mostReason]) + "…"
	}
	return reason
}
