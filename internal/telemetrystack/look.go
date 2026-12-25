package telemetrystack

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/lesomnus/cxz/internal/dockerx"
	"github.com/lesomnus/cxz/internal/telemetryconfig"
)

// Look is what the services of an installation have, as opposed to what its
// settings say. Zero is for what is not known.
type Look struct {
	// Manager is what the Manager was installed with and sets the services up by.
	Manager *telemetryconfig.Config
	// Database is the state of its container, and RetentionDays what its tables
	// were last told to keep.
	Database      string
	RetentionDays int
	// Collector is the state of its container, and QueueMiB the queue that this
	// one was started with. It is unknown while the Manager is replacing it.
	Collector string
	QueueMiB  int
}

// lookScript prints a line each: the Manager's preferences, what the tables were
// made with, the collector's queue, and what a collector of the image $1 with
// this configuration is labelled with. The configuration has the database's
// password, and stays there.
const lookScript = `cd /var/lib/cxz/telemetry || exit 1
line() { tr -d '\n' < "$1" 2>/dev/null; echo; }
line preferences.json
line schema.json
sed -n 's/^ *queue_size: *//p' collector.yaml 2>/dev/null | head -n 1 | grep . || echo
{ printf '%s\n' "$1"; cat collector.yaml 2>/dev/null; } | sha256sum`

// LookAt asks the containers of the installation of owner, whose Manager is
// manager. It changes nothing.
func LookAt(ctx context.Context, manager, owner string) (Look, error) {
	var out Look
	if len(owner) < 12 {
		return out, fmt.Errorf("invalid manager owner")
	}
	if _, err := dockerx.Owned(ctx, manager, owner, ""); err != nil {
		return out, err
	}
	s := Stack{Owner: owner}
	state := func(suffix string) (dockerx.Container, string, error) {
		v, err := dockerx.Owned(ctx, s.prefix()+suffix, owner, "telemetry")
		if dockerx.Missing(err) {
			return v, "missing", nil
		}
		return v, v.State.Status, err
	}
	var err error
	if _, out.Database, err = state("-db"); err != nil {
		return out, err
	}
	collector, status, err := state("-collector")
	if err != nil {
		return out, err
	}
	out.Collector = status
	b, err := dockerx.Run(ctx, "exec", manager, "sh", "-c", lookScript, "sh", collector.Config.Image)
	if err != nil {
		return out, err
	}
	lines := append(strings.Split(string(b), "\n"), "", "", "", "")
	var preferences telemetryconfig.Config
	if json.Unmarshal([]byte(lines[0]), &preferences) == nil {
		out.Manager = &preferences
	}
	var tables schemaStamp
	if json.Unmarshal([]byte(lines[1]), &tables) == nil {
		out.RetentionDays = tables.Days
	}
	made, _, _ := strings.Cut(lines[3], " ")
	if queue, err := strconv.Atoi(strings.TrimSpace(lines[2])); err == nil && made != "" && made == collector.Config.Labels["cxz.telemetry.config"] {
		out.QueueMiB = queue >> 20
	}
	return out, nil
}

// configHash is what a container is labelled with, to tell whether another one
// has to take its place.
func configHash(image, config string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(image+"\n"+config)))
}
