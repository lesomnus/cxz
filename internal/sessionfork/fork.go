// Package sessionfork snapshots a settled session into an independent profile.
//
// A fork has two halves. Snapshot fixes what the child will hold, and its
// caller must keep the source still: a live supervisor under its mutex, an
// offline fork under the supervisor lease. Prepare copies what was fixed, and
// the source may go on meanwhile. See cxz#396.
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
	"slices"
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
	// Timing receives how long each phase took. Nil records nothing.
	Timing *Timing `json:"-"`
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

// Snapshot checks that the conversation can be forked and fixes the provider
// history the child will get, answering with the request to give Prepare. It
// only looks at files, so it is short enough to run under a lock that status
// reads need. spoken is whether the conversation has an input in it.
func Snapshot(root string, source core.Session, snapshot core.Snapshot, spoken bool, request Request) (Request, error) {
	if !runtimeID.MatchString(request.ID) || request.ClientID == "" || len(request.ClientID) > 1024 {
		return request, fmt.Errorf("invalid fork identity")
	}
	if request.RunID != snapshot.RunID {
		return request, fmt.Errorf("stale run_id")
	}
	if err := Settled(snapshot); err != nil {
		return request, err
	}
	if source.Kind != "codex" && source.Kind != "claude" {
		return request, fmt.Errorf("fork is unsupported for this agent")
	}
	if snapshot.VendorID == "" {
		if spoken {
			return request, fmt.Errorf("provider conversation identity is unavailable")
		}
		return request, nil
	}
	if request.History == nil {
		config := accounts.Config(accounts.SessionRoot(root, source.CreateID), source.Account)
		files, err := scanHistory(filepath.Join(config, historyFolder(source.Kind)), snapshot.VendorID)
		if err != nil {
			return request, fmt.Errorf("copy provider history: %w", err)
		}
		request.History = localHistory{files: files, timing: request.Timing}
	}
	return request, nil
}

func historyFolder(kind string) string {
	if kind == "codex" {
		return "sessions"
	}
	return "projects"
}

// Prepare makes the child. It takes the snapshot itself when the caller did
// not, which is right for a source nothing is writing to.
func Prepare(ctx context.Context, root string, source core.Session, snapshot core.Snapshot, events []core.Event, request Request) (result core.Session, err error) {
	spoken := slices.ContainsFunc(events, func(e core.Event) bool { return e.Kind == "input" })
	if request, err = Snapshot(root, source, snapshot, spoken, request); err != nil {
		return result, err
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
	profileCreated := true
	if err = os.Mkdir(profile, 0700); os.IsExist(err) {
		profileCreated = false
	} else if err != nil {
		os.RemoveAll(dir)
		return result, fmt.Errorf("fork profile already exists or cannot be created: %w", err)
	}
	defer func() {
		if err != nil {
			// Who ended it and why, when the context says more than "canceled".
			if cause := context.Cause(ctx); cause != ctx.Err() {
				err = fmt.Errorf("%w (%v)", cause, err)
			}
			// Everything here is this attempt's own: clearAbandoned ran before
			// it. session.json goes first, because it is what makes a child a
			// finished one, which clearAbandoned would leave alone.
			os.Remove(filepath.Join(dir, "session.json"))
			if clearErr := clearAbandoned(dir, profile, target.Account, target.Kind); clearErr != nil {
				err = fmt.Errorf("%w (and %v)", err, clearErr)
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
		destination := filepath.Join(accounts.Config(profile, target.Account), historyFolder(source.Kind))
		if _, err = os.Lstat(destination); !os.IsNotExist(err) {
			return result, fmt.Errorf("fork target already contains provider history")
		}
		var native string
		native, err = request.History.Write(ctx, destination, snapshot.VendorID)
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
	defer request.Timing.Phase("store")()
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
	// The last moment a canceled fork leaves nothing behind: past this the
	// child exists.
	if err = ctx.Err(); err != nil {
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
	if err := remove(filepath.Join(accounts.Config(profile, account), historyFolder(kind))); err != nil {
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
// filesystem and its files are copied out of it, as they were when scanned.
type localHistory struct {
	files  []historyFile
	timing *Timing
}

type historyFile struct {
	path, relative string
	// limit is how much of the file belongs to the snapshot. A transcript is
	// appended to, and the source may go on while it is copied, so what is past
	// this was said after the fork. Negative takes the file whole: anything
	// that is not a transcript is replaced rather than appended to, and half of
	// a new version is worse than all of it.
	limit int64
}

func (h localHistory) Write(ctx context.Context, folder, vendor string) (string, error) {
	return copyHistory(ctx, h.files, folder, vendor, h.timing)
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

func isTranscript(name, vendor string) bool {
	return name == vendor+".jsonl" || strings.HasSuffix(name, "-"+vendor+".jsonl")
}

// scanHistory lists what a fork of this conversation carries and how long each
// transcript is now. It reads no content.
func scanHistory(source, vendor string) ([]historyFile, error) {
	var files []historyFile
	err := filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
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
		file := historyFile{path: path, relative: relative, limit: -1}
		if filepath.Ext(path) == ".jsonl" {
			file.limit = info.Size()
		}
		files = append(files, file)
		return nil
	})
	return files, err
}

func copyHistory(ctx context.Context, files []historyFile, target, vendor string, timing *Timing) (string, error) {
	var native string
	var written []string
	copied := timing.Phase("copy")
	for _, file := range files {
		destination := filepath.Join(target, file.relative)
		if err := copyFile(ctx, file, destination); err != nil {
			copied()
			return "", fmt.Errorf("copy provider history: %w", err)
		}
		written = append(written, destination)
		if isTranscript(filepath.Base(destination), vendor) {
			native = destination
		}
	}
	copied()
	defer timing.Phase("fsync")()
	if err := syncAll(ctx, written); err != nil {
		return "", fmt.Errorf("copy provider history: %w", err)
	}
	if native == "" {
		return "", fmt.Errorf("provider transcript for this conversation is unavailable")
	}
	return native, nil
}

func copyFile(ctx context.Context, file historyFile, destination string) (err error) {
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(destination), 0700); err != nil {
		return err
	}
	in, err := os.Open(file.path)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer func() {
		if closeErr := out.Close(); err == nil {
			err = closeErr
		}
	}()
	var size int64
	if clone(out, in) {
		info, err := out.Stat()
		if err != nil {
			return err
		}
		if size = info.Size(); file.limit >= 0 && size > file.limit {
			size = file.limit
			if err = out.Truncate(size); err != nil {
				return err
			}
		}
	} else {
		var from io.Reader = contextReader{ctx, in}
		if file.limit >= 0 {
			from = io.LimitReader(from, file.limit)
		}
		if size, err = io.Copy(out, from); err != nil {
			return err
		}
	}
	// A transcript that lost bytes was rewritten, so what was copied is not the
	// conversation at any one moment.
	if size < file.limit {
		return fmt.Errorf("provider transcript was rewritten during the fork; retry")
	}
	return nil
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
