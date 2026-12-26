package sessionarchive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessiontitle"
	"github.com/lesomnus/cxz/internal/settings"
	"github.com/lesomnus/cxz/resource"
)

// Read assembles an archive as its frames arrive and hands the result to
// restore, which is given the conversation and a way to write the files. The
// files are streamed to disk as they come rather than held, and nothing is
// restored until the header and the events agree with each other.
type Read struct {
	// Target is the first frame of an import and says where the child goes.
	Target *resource.ArchiveTarget
	Header *resource.ArchiveHeader
	// Account is what the conversation was running on, carried so the arriving
	// side can make it exist pinned rather than let a login pin it.
	Account *resource.ArchiveAccount
	// Session is the manifest the archive describes, before any placement.
	Session core.Session
	Events  []core.Event

	files   int
	bytes   uint64 // of events, or of files once they began
	folder  string
	current *openFile
	done    bool
}

type openFile struct {
	path    string
	file    *os.File
	content hash.Hash
	want    []byte
	size    uint64
	written uint64
}

func NewRead() *Read { return &Read{} }

// Stage is where arriving files are written. It is not where they end up:
// Prepare owns the child's history folder, creates it, and removes it if the
// fork fails, so handing it a folder that already exists would be refused --
// and rightly, since that is how a half-finished fork is recognised. The staged
// tree is moved into place by History once Prepare asks for it.
func (r *Read) Stage(dir string) { r.folder = dir }

// History hands Prepare the files that arrived. Moving rather than copying,
// because they are already on this filesystem and a second pass over several
// hundred megabytes buys nothing.
func (r *Read) History() stagedHistory { return stagedHistory{dir: r.folder} }

type stagedHistory struct{ dir string }

func (h stagedHistory) Write(ctx context.Context, folder, vendor string) (string, error) {
	if err := os.MkdirAll(filepath.Dir(folder), 0700); err != nil {
		return "", err
	}
	if err := os.Rename(h.dir, folder); err != nil {
		// Across filesystems a rename cannot work; the staged tree is then
		// copied and the original left for the caller to discard.
		if err = copyTree(ctx, h.dir, folder); err != nil {
			return "", err
		}
	}
	var native string
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name := entry.Name()
		if name == vendor+".jsonl" || strings.HasSuffix(name, "-"+vendor+".jsonl") {
			native = path
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if native == "" {
		return "", fmt.Errorf("archive carried no transcript for this conversation")
	}
	return native, nil
}

func copyTree(ctx context.Context, from, to string) error {
	return filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		relative, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		destination := filepath.Join(to, relative)
		if entry.IsDir() {
			return os.MkdirAll(destination, 0700)
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(destination, body, 0600)
	})
}

func (r *Read) Frame(ctx context.Context, frame *resource.Archive) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.done {
		return fmt.Errorf("archive continues past its trailer")
	}
	switch frame.WhichPart() {
	case resource.Archive_Target_case:
		if r.Header != nil || r.Target != nil {
			return fmt.Errorf("archive target must come first and once")
		}
		r.Target = frame.GetTarget()
	case resource.Archive_Header_case:
		if r.Header != nil {
			return fmt.Errorf("archive has more than one header")
		}
		header := frame.GetHeader()
		if header.GetVersion() != Version {
			return fmt.Errorf("archive version %d cannot be read by this build", header.GetVersion())
		}
		if header.GetEvents() > MaxEvents || header.GetFiles() > MaxFiles || header.GetBytes() > MaxFileBytes {
			return errTooLarge
		}
		if vendor := header.GetVendorId(); vendor != "" && !vendorID.MatchString(vendor) {
			return fmt.Errorf("archive names no provider conversation that can be resumed")
		}
		if err := json.Unmarshal(header.GetManifest(), &r.Session); err != nil {
			return fmt.Errorf("archive manifest: %w", err)
		}
		if err := settings.ValidateModel(r.Session.Model); err != nil {
			return fmt.Errorf("archive manifest: %w", err)
		}
		if len(r.Session.Title) > sessiontitle.MaxInputBytes {
			r.Session.Title = sessiontitle.Normalize(r.Session.Title)
		}
		r.Header = header
	case resource.Archive_Account_case:
		if r.Header == nil {
			return fmt.Errorf("archive account arrived before its header")
		}
		if len(r.Events) > 0 {
			return fmt.Errorf("archive account arrived after its events")
		}
		r.Account = frame.GetAccount()
	case resource.Archive_Events_case:
		if r.Header == nil {
			return fmt.Errorf("archive events arrived before its header")
		}
		if r.current != nil || r.files > 0 {
			return fmt.Errorf("archive events arrived after its files")
		}
		if len(r.Events)+len(frame.GetEvents().GetEvents()) > MaxEvents {
			return errTooLarge
		}
		for _, record := range frame.GetEvents().GetEvents() {
			if r.bytes += uint64(len(record)); r.bytes > MaxEventBytes {
				return errTooLarge
			}
			var event core.Event
			if err := json.Unmarshal(record, &event); err != nil {
				return fmt.Errorf("archive event: %w", err)
			}
			if err := launchable(event); err != nil {
				return err
			}
			r.Events = append(r.Events, event)
		}
	case resource.Archive_File_case:
		if err := r.closeCurrent(); err != nil {
			return err
		}
		if r.Header == nil {
			return fmt.Errorf("archive file arrived before its header")
		}
		if r.folder == "" {
			return fmt.Errorf("archive files arrived with nowhere to stage them")
		}
		file := frame.GetFile()
		relative, err := safeRelative(file.GetPath())
		if err != nil {
			return err
		}
		// What an export takes is what an import takes.
		if vendor := r.Header.GetVendorId(); vendor == "" || !Wanted(relative, vendor) {
			return fmt.Errorf("archive file %s is not of this conversation", file.GetPath())
		}
		if r.files == 0 {
			r.bytes = 0
		}
		if r.files == MaxFiles || file.GetSize() > MaxFileBytes-r.bytes {
			return errTooLarge
		}
		r.bytes += file.GetSize()
		path := filepath.Join(r.folder, relative)
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return err
		}
		out, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		r.current = &openFile{path: path, file: out, content: sha256.New(), want: file.GetDigest(), size: file.GetSize()}
		r.files++
	case resource.Archive_Chunk_case:
		chunk := frame.GetChunk()
		if r.current == nil {
			return fmt.Errorf("archive chunk belongs to no file")
		}
		if r.current.written+uint64(len(chunk)) > r.current.size {
			return fmt.Errorf("archive file %s is longer than it declared", r.current.path)
		}
		if _, err := r.current.file.Write(chunk); err != nil {
			return err
		}
		r.current.content.Write(chunk)
		r.current.written += uint64(len(chunk))
	case resource.Archive_Trailer_case:
		if err := r.closeCurrent(); err != nil {
			return err
		}
		if r.Header == nil {
			return fmt.Errorf("archive ended without a header")
		}
		trailer := frame.GetTrailer()
		if trailer.GetEvents() != uint64(len(r.Events)) {
			return fmt.Errorf("archive carried %d events and declared %d", len(r.Events), trailer.GetEvents())
		}
		if trailer.GetFiles() != uint64(r.files) {
			return fmt.Errorf("archive carried %d files and declared %d", r.files, trailer.GetFiles())
		}
		r.done = true
	default:
		return fmt.Errorf("archive frame carries nothing")
	}
	return nil
}

// What an archive may hold. It is written by whoever sends it, and events are
// held in memory until all of them are there. Both are several times the
// largest sessions measured, which had 95MB of events and 238MB in 323 files.
// How much of it the new session goes on keeping is for the installation's
// record policy, which applies once it runs.
const (
	MaxEvents     = 4 << 20
	MaxEventBytes = 512 << 20
	MaxFiles      = 20000
	MaxFileBytes  = 2 << 30
	// MaxSize is more than a whole archive takes on a wire.
	MaxSize = MaxEventBytes + MaxFileBytes + 256<<20
)

var errTooLarge = fmt.Errorf("archive is larger than an import takes: %d MiB of records, %d MiB in %d provider files", MaxEventBytes>>20, MaxFileBytes>>20, MaxFiles)

// vendorID is what may be given to a provider's command line as the
// conversation to resume, where a leading dash would make it a flag.
var vendorID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

// launchable refuses a setting that would reach the provider's command line as
// something else than a value. A person's own are checked when they are made.
func launchable(event core.Event) error {
	if event.Kind == core.HistoryCheckpointKind {
		var checkpoint core.HistoryCheckpoint
		if err := json.Unmarshal(event.Payload, &checkpoint); err != nil {
			return fmt.Errorf("archive event: %w", err)
		}
		for _, saved := range checkpoint.Resume {
			if saved.Kind == core.HistoryCheckpointKind {
				return fmt.Errorf("archive event: a checkpoint inside another")
			}
			if err := launchable(saved); err != nil {
				return err
			}
		}
		return nil
	}
	if event.Kind != "setting" || (event.Text != "model" && event.Text != "effort") {
		return nil
	}
	var setting struct{ Value string }
	if json.Unmarshal(event.Payload, &setting) == nil && settings.ValidateModel(setting.Value) != nil {
		return fmt.Errorf("archive event: invalid %s", event.Text)
	}
	return nil
}

// Complete is how a truncated archive is told from a whole one: a stream that
// ends without its trailer never says so.
func (r *Read) Complete() error {
	if !r.done {
		return fmt.Errorf("archive ended before its trailer")
	}
	return nil
}

// Close lets go of the file an archive stopped in the middle of.
func (r *Read) Close() {
	if r.current != nil {
		r.current.file.Close()
		r.current = nil
	}
}

func (r *Read) closeCurrent() error {
	current := r.current
	if current == nil {
		return nil
	}
	r.current = nil
	if err := current.file.Close(); err != nil {
		return err
	}
	if current.written != current.size {
		return fmt.Errorf("archive file %s carried %d of %d bytes", current.path, current.written, current.size)
	}
	if len(current.want) > 0 && !bytes.Equal(current.content.Sum(nil), current.want) {
		// Named, because a transcript that arrived wrong is otherwise refused by
		// the provider later and without saying which file.
		return fmt.Errorf("archive file %s did not arrive as it was sent", current.path)
	}
	return nil
}

// Accept checks the header against the events it declared, which is the whole
// of the trust here: the header exists so that an import can refuse before the
// files move, and is believed only once what follows has proved it.
func (r *Read) Accept() (core.Snapshot, error) {
	var zero core.Snapshot
	if r.Header == nil {
		return zero, fmt.Errorf("archive has no header")
	}
	if uint64(len(r.Events)) != r.Header.GetEvents() {
		return zero, fmt.Errorf("archive declared %d events and carried %d", r.Header.GetEvents(), len(r.Events))
	}
	snapshot := Replay(r.Events)
	if from := r.Session.Fork; snapshot.VendorID == "" && from != nil && from.VendorID == r.Header.GetVendorId() {
		// It has not run where it comes from, and would go on from this one.
		snapshot.VendorID = from.VendorID
	}
	if snapshot.VendorID != r.Header.GetVendorId() {
		return zero, fmt.Errorf("archive declared a provider conversation its events do not have")
	}
	if snapshot.LastSeq != r.Header.GetLastSeq() {
		return zero, fmt.Errorf("archive declared sequence %d and carried %d", r.Header.GetLastSeq(), snapshot.LastSeq)
	}
	if snapshot.State != r.Header.GetState() {
		return zero, fmt.Errorf("archive declared state %q and carried %q", r.Header.GetState(), snapshot.State)
	}
	return snapshot, nil
}

// Replay is set by the supervisor package, which owns how a conversation
// reduces to its state. Keeping it out of here is what stops this package from
// needing the supervisor and everything the supervisor needs.
var Replay func([]core.Event) core.Snapshot

// safeRelative refuses a path that would write outside the folder it was given,
// or that names something a provider history never contains.
func safeRelative(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("archive file has no path")
	}
	if filepath.IsAbs(path) || strings.HasPrefix(path, "/") || strings.Contains(path, `\`) {
		return "", fmt.Errorf("archive file path is not relative: %s", path)
	}
	clean := filepath.Clean(filepath.FromSlash(path))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("archive file path leaves its folder: %s", path)
	}
	for _, part := range strings.Split(filepath.ToSlash(clean), "/") {
		if part == ".." {
			return "", fmt.Errorf("archive file path leaves its folder: %s", path)
		}
	}
	return clean, nil
}
