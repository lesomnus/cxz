// Package sessionfork snapshots a settled session into an independent profile.
// The caller holds either the live supervisor mutex or its offline lease.
package sessionfork

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionstore"
)

type Request struct {
	ID       string `json:"id"`
	ClientID string `json:"client_id"`
	RunID    string `json:"run_id"`
	// Placement puts the child somewhere the source is not. A fork within one
	// installation inherits the source's project and account, and leaves this
	// empty; a fork onto another connection cannot, because neither the project
	// nor the login exists there. The binding is recomputed either way, so a
	// placement that does not match its project and account is refused here
	// rather than at the child's first start.
	Placement *Placement `json:"placement,omitempty"`
	// History supplies the provider's transcripts when they are not on this
	// filesystem to be copied -- when they arrived over a link, for instance.
	// Empty reads them from the source's own profile, as a local fork does.
	History HistorySource `json:"-"`
}

type Placement struct {
	ProjectID   string `json:"project_id"`
	Workspace   string `json:"workspace"`
	Account     string `json:"account"`
	AuthBackend string `json:"auth_backend"`
	AuthBinding string `json:"auth_binding"`
}

// HistorySource writes the forked conversation's provider files into the
// child's history folder and answers with the transcript the provider will be
// told to resume from. Taking a writer rather than returning bytes keeps a
// transfer of several hundred megabytes out of memory.
type HistorySource interface {
	Write(ctx context.Context, folder string, vendor string) (native string, err error)
}

var runtimeID = regexp.MustCompile(`^[a-f0-9]{24}$`)

// Settled is what a conversation has to be before a copy of it can stand on its
// own. An export asks it too: an archive of anything else is one no import
// would take.
func Settled(snapshot core.Snapshot) error {
	switch snapshot.State {
	case "idle", "stopped", "interrupted", "failed":
	default:
		return fmt.Errorf("fork requires a settled conversation")
	}
	if len(snapshot.Pending) > 0 || snapshot.Queued != "" {
		return fmt.Errorf("resolve pending questions and queued input before forking")
	}
	return nil
}

func Prepare(ctx context.Context, root string, source core.Session, snapshot core.Snapshot, events []core.Event, request Request) (result core.Session, err error) {
	if !runtimeID.MatchString(request.ID) || request.ClientID == "" || len(request.ClientID) > 1024 {
		return result, fmt.Errorf("invalid fork identity")
	}
	if request.RunID != snapshot.RunID {
		return result, fmt.Errorf("stale run_id")
	}
	if err = Settled(snapshot); err != nil {
		return result, err
	}
	if source.Kind != "codex" && source.Kind != "claude" {
		return result, fmt.Errorf("fork is unsupported for this agent")
	}
	if snapshot.VendorID == "" {
		for _, event := range events {
			if event.Kind == "input" {
				return result, fmt.Errorf("provider conversation identity is unavailable")
			}
		}
	}
	target := source
	target.ID, target.CreateID, target.CreatedAt, target.Supervisor = request.ID, request.ClientID, time.Now().UnixMilli(), ""
	if p := request.Placement; p != nil {
		target.ProjectID, target.Workspace = p.ProjectID, p.Workspace
		target.Account, target.AuthBackend, target.AuthBinding = p.Account, p.AuthBackend, p.AuthBinding
		target.LegacyProjectID = ""
	}
	target.Fork = &core.ForkOrigin{SessionID: source.ID, RunID: snapshot.RunID, VendorID: snapshot.VendorID, ThroughSeq: snapshot.LastSeq, Installation: source.Installation}
	if source.ProjectID != target.ProjectID {
		target.Fork.ProjectID = source.ProjectID
	}
	target.Installation = ""
	_, err = accounts.ResolveBinding(target.Kind, target.AuthBackend, target.AuthProjectID(), target.Account, target.AuthBinding)
	if err != nil {
		return result, err
	}
	dir := core.Dir(root, target.ID)
	profile := accounts.SessionRoot(root, target.CreateID)
	// An attempt that died before writing session.json leaves this directory
	// and whatever it had copied into the child's profile. Both are this fork's
	// own debris rather than another's: the child's identity is derived from the
	// source and the client id, and the caller answers from session.json when
	// there is one, so a directory without it belongs to an attempt that did not
	// finish. Left alone it makes every retry fail on a name already taken,
	// which a person then has to go and delete by hand.
	if err = clearAbandoned(dir, profile, target.Account, target.Kind); err != nil {
		return result, err
	}
	if err = os.Mkdir(dir, 0700); err != nil {
		return result, err
	}
	// A place that has never held a session has no profiles yet, which is what an
	// archive most often arrives at.
	if err = os.MkdirAll(filepath.Dir(profile), 0700); err != nil {
		os.RemoveAll(dir)
		return result, err
	}
	copiedHistory := ""
	profileCreated := true
	if err = os.Mkdir(profile, 0700); os.IsExist(err) {
		profileCreated = false
	} else if err != nil {
		os.RemoveAll(dir)
		return result, fmt.Errorf("fork profile already exists or cannot be created: %w", err)
	}
	defer func() {
		if err != nil {
			os.RemoveAll(dir)
			if copiedHistory != "" {
				os.RemoveAll(copiedHistory)
			}
			if profileCreated {
				os.RemoveAll(profile)
			}
		}
	}()
	if err = accounts.Prepare(profile, target.Account, target.Kind); err != nil {
		return result, err
	}
	if snapshot.VendorID != "" {
		folder := "projects"
		if source.Kind == "codex" {
			folder = "sessions"
		}
		targetConfig := accounts.Config(profile, target.Account)
		destination := filepath.Join(targetConfig, folder)
		if _, err = os.Lstat(destination); !os.IsNotExist(err) {
			return result, fmt.Errorf("fork target already contains provider history")
		}
		copiedHistory = destination
		history := request.History
		if history == nil {
			sourceConfig := accounts.Config(accounts.SessionRoot(root, source.CreateID), source.Account)
			history = localHistory{filepath.Join(sourceConfig, folder)}
		}
		var native string
		native, err = history.Write(ctx, destination, snapshot.VendorID)
		if err != nil {
			return result, err
		}
		target.Fork.NativePath = native
	}
	// Preserve sequence numbers, timestamps and response references. The boundary
	// clears inherited control receipts/vendor IDs without rewriting the display
	// history or replaying any tool. Settings are restored separately below it.
	//
	// Into the child's store, which is where a conversation lives: the journal
	// is no longer written, so a fork that wrote one would produce a child whose
	// record nothing reads. The events are collected first and committed in one
	// transaction, so an interrupted fork leaves a child with no conversation
	// rather than half of one. See cxz#278.
	var child []core.Event
	encode := func(event core.Event) error {
		child = append(child, event)
		return nil
	}
	for _, event := range events {
		if err = ctx.Err(); err != nil {
			return result, err
		}
		event.SessionID = target.ID
		// Vendor identity belongs to the child. Clear old control identities even
		// for readers that predate the fork boundary, so they cannot resume parent.
		if event.Kind == "vendor" {
			event.Text = ""
		}
		if event.Kind == core.HistoryCheckpointKind {
			var checkpoint core.HistoryCheckpoint
			if err = json.Unmarshal(event.Payload, &checkpoint); err != nil {
				return result, err
			}
			checkpoint.Snapshot.VendorID = ""
			event.Payload, err = json.Marshal(checkpoint)
			if err != nil {
				return result, err
			}
		}
		if err = encode(event); err != nil {
			return result, err
		}
	}
	last := snapshot.LastSeq
	appendEvent := func(kind, text string, payload json.RawMessage) error {
		last++
		return encode(core.Event{SessionID: target.ID, Seq: last, TimeMS: target.CreatedAt, Kind: kind, Text: text, Payload: payload})
	}
	origin, _ := json.Marshal(target.Fork)
	if err = appendEvent(core.ForkBoundaryKind, "", origin); err != nil {
		return result, err
	}
	// Checkpoints can retain the most recent settings even after old display
	// history has been trimmed. Only preferences cross the control boundary.
	settings := map[string]core.Event{}
	var remember func(core.Event)
	remember = func(event core.Event) {
		if event.Kind == core.HistoryCheckpointKind {
			var checkpoint core.HistoryCheckpoint
			if json.Unmarshal(event.Payload, &checkpoint) == nil {
				for _, saved := range checkpoint.Resume {
					remember(saved)
				}
			}
		}
		if event.Kind == "setting" {
			settings[event.Text] = event
		}
	}
	for _, event := range events {
		remember(event)
	}
	for _, name := range []string{"model", "effort"} {
		if setting, ok := settings[name]; ok {
			if err = appendEvent("setting", name, setting.Payload); err != nil {
				return result, err
			}
			if name == "model" {
				var value struct{ Value string }
				if json.Unmarshal(setting.Payload, &value) == nil {
					target.Model = value.Value
				}
			}
		}
	}
	if err = appendEvent("permission", snapshot.PermissionMode, nil); err != nil {
		return result, err
	}
	store, err := sessionstore.Open(ctx, sessionstore.Path(dir), target.ID, true)
	if err != nil {
		return result, err
	}
	if _, err = store.BulkFill(ctx, child, 0); err != nil {
		store.Close()
		return result, err
	}
	if err = store.SetState(ctx, core.Snapshot{
		State: "stopped", LastSeq: last,
		PermissionMode: snapshot.PermissionMode,
	}); err != nil {
		store.Close()
		return result, err
	}
	if err = store.Close(); err != nil {
		return result, err
	}
	if err = core.WriteJSON(filepath.Join(dir, "session.json"), target); err != nil {
		return result, err
	}
	return target, core.SyncDir(filepath.Join(root, "sessions"))
}

// clearAbandoned removes what an unfinished attempt at this same child left
// behind. It is deliberately narrow: a child directory that already names
// itself in session.json is a finished fork and is never touched here -- the
// caller returns that one instead of forking again.
func clearAbandoned(dir, profile, account, kind string) error {
	if _, err := os.Stat(filepath.Join(dir, "session.json")); err == nil {
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := remove(dir); err != nil {
		return fmt.Errorf("clear unfinished fork: %w", err)
	}
	// And the provider history it may have half-copied, which copyHistory
	// refuses to write over. The profile is keyed by the child's creation id,
	// so this is the child's own copy and no one else's.
	folder := "projects"
	if kind == "codex" {
		folder = "sessions"
	}
	if err := remove(filepath.Join(accounts.Config(profile, account), folder)); err != nil {
		return fmt.Errorf("clear unfinished fork history: %w", err)
	}
	return nil
}

func remove(path string) error {
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	return os.RemoveAll(path)
}

// localHistory is the same-installation case: the source's profile is on this
// filesystem and its files are copied out of it.
type localHistory struct{ dir string }

func (h localHistory) Write(ctx context.Context, folder, vendor string) (string, error) {
	return copyHistory(ctx, h.dir, folder, vendor)
}

// Only the conversation being forked is carried over. A session profile
// accumulates every thread it has ever held, and copying the folder whole meant
// each fork handed its ancestors' unrelated transcripts to the next generation,
// so the pile only ever grew. Measured on the installation: one forked codex
// profile held ten threads' rollouts, 122.9MB, and the child needed one of them.
//
// Kept is the transcript named after the vendor id, the directory the provider
// keeps beside it for that conversation's subagents and tool results, and the
// agent's memory. A file the provider turns out to need and we did not bring is
// not silently wrong: it is missing, and the provider says so.
func wantedHistory(relative, vendor string) bool {
	parts := strings.Split(relative, string(os.PathSeparator))
	for _, part := range parts[:len(parts)-1] {
		if part == vendor || part == "memory" {
			return true
		}
	}
	name := parts[len(parts)-1]
	return name == vendor+".jsonl" || strings.HasSuffix(name, "-"+vendor+".jsonl")
}

func copyHistory(ctx context.Context, source, target, vendor string) (string, error) {
	var native string
	var written []string
	err := filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if entry.IsDir() || relative == "." || !wantedHistory(relative, vendor) {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("provider history contains a symbolic link")
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("provider history contains a special file")
		}
		destination := filepath.Join(target, relative)
		if err = os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, contextReader{ctx, in})
		closeErr := out.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		written = append(written, destination)
		if entry.Name() == vendor+".jsonl" || strings.HasSuffix(entry.Name(), "-"+vendor+".jsonl") {
			native = destination
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("copy provider history: %w", err)
	}
	if err = syncAll(ctx, written); err != nil {
		return "", fmt.Errorf("copy provider history: %w", err)
	}
	if native == "" {
		return "", fmt.Errorf("provider transcript for this conversation is unavailable")
	}
	return native, nil
}

// The child's history has to be on disk before the session.json that says the
// fork finished: a crash between the two would otherwise leave a child that
// claims to be complete and a transcript the provider refuses, which
// clearAbandoned will not clear because that file is there.
//
// Paying for it one file at a time is what made this slow. Measured on a
// profile from the installation -- 323 files, 238MB -- writing the bytes takes
// 0.19s and fsyncing each file as it is written takes 15.71s; the same flushes
// issued together take 6.03s, which is this disk writing 238MB and is the floor
// for having them durable at all.
const historySyncWorkers = 128

func syncAll(ctx context.Context, paths []string) error {
	queue := make(chan string, len(paths))
	for _, path := range paths {
		queue <- path
	}
	close(queue)
	workers := min(historySyncWorkers, len(paths))
	results := make(chan error, workers)
	for range workers {
		go func() {
			var first error
			for path := range queue {
				if err := ctx.Err(); err != nil {
					if first == nil {
						first = err
					}
					continue
				}
				f, err := os.Open(path)
				if err == nil {
					err = f.Sync()
					if closeErr := f.Close(); err == nil {
						err = closeErr
					}
				}
				if err != nil && first == nil {
					first = err
				}
			}
			results <- first
		}()
	}
	var failure error
	for range workers {
		if err := <-results; err != nil && failure == nil {
			failure = err
		}
	}
	return failure
}

type contextReader struct {
	context.Context
	io.Reader
}

func (r contextReader) Read(buffer []byte) (int, error) {
	if err := r.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(buffer)
}
