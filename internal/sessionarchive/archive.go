// Package sessionarchive turns a conversation into frames it can be restored
// from, and back. The frames are the same whether they travel a link or sit in
// a file, so moving a session between installations and saving one are one
// format rather than two.
package sessionarchive

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/resource"
)

// Version is the archive the current binary writes. An import refuses what it
// does not know how to read rather than guessing at it.
const Version = 1

// chunk is what a file is cut into. Large enough that a 250MB transcript is not
// a hundred thousand messages, small enough to stay well inside the default
// gRPC message limit along with the frame around it.
const chunk = 1 << 20

// EventBatch is the most events that travel together. It matches what the store
// commits at once, so neither side has to hold the whole conversation to
// move it in the shape the other will write it.
const EventBatch = 2048

type Sink func(*resource.Archive) error

// Write streams one session's conversation and the provider files that belong
// to the conversation being archived. The events come first because what an
// import has to decide is decidable from them, and the files are the part worth
// deciding before.
func Write(ctx context.Context, root string, session core.Session, snapshot core.Snapshot, events []core.Event, account *resource.ArchiveAccount, send Sink) error {
	manifest, err := json.Marshal(session)
	if err != nil {
		return err
	}
	files, total, err := historyFiles(ctx, root, session, snapshot.VendorID)
	if err != nil {
		return err
	}
	// The agent owns these files and may put a link where one of them was, so
	// they are opened in a way that cannot lead out of its history, to a login.
	var history *os.Root
	if len(files) > 0 {
		if history, err = os.OpenRoot(historyDir(root, session)); err != nil {
			return err
		}
		defer history.Close()
	}
	digest := sha256.New()
	emit := func(frame *resource.Archive) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		mix(digest, frame)
		return send(frame)
	}
	version, vendor, last, state := uint32(Version), snapshot.VendorID, snapshot.LastSeq, snapshot.State
	count, fileCount := uint64(len(events)), uint64(len(files))
	if err = emit(resource.Archive_builder{Header: resource.ArchiveHeader_builder{
		Version: &version, Manifest: manifest, VendorId: &vendor, LastSeq: &last,
		State: &state, Events: &count, Files: &fileCount, Bytes: &total,
	}.Build()}.Build()); err != nil {
		return err
	}
	if account != nil {
		if err = emit(resource.Archive_builder{Account: account}.Build()); err != nil {
			return err
		}
	}
	var records [][]byte
	size := 0
	flush := func() error {
		if len(records) == 0 {
			return nil
		}
		batch := records
		records, size = nil, 0
		return emit(resource.Archive_builder{Events: resource.ArchiveEvents_builder{Events: batch}.Build()}.Build())
	}
	for i := range events {
		// The store's own encoding, so the archive and the store say the same
		// thing about a record.
		record, err := json.Marshal(events[i])
		if err != nil {
			return err
		}
		// Bounded in bytes too: two thousand tool results are more than one
		// message may carry, and the importing side would refuse them.
		if len(records) == EventBatch || size+len(record) > chunk {
			if err = flush(); err != nil {
				return err
			}
		}
		records = append(records, record)
		size += len(record)
	}
	if err = flush(); err != nil {
		return err
	}
	for _, file := range files {
		if err = writeFile(history, file, emit); err != nil {
			return err
		}
	}
	return emit(resource.Archive_builder{Trailer: resource.ArchiveTrailer_builder{
		Events: &count, Files: &fileCount, Digest: digest.Sum(nil),
	}.Build()}.Build())
}

type sourceFile struct {
	relative string
	size     uint64
}

func historyDir(root string, session core.Session) string {
	folder := "projects"
	if session.Kind == "codex" {
		folder = "sessions"
	}
	return filepath.Join(accounts.Config(accounts.SessionRoot(root, session.CreateID), session.Account), folder)
}

// historyFiles is the same scope a local fork copies: the transcript named
// after the conversation, the directory the provider keeps beside it, and the
// agent's memory. A profile's credentials are not under any of those, so a
// login cannot leave in an archive.
func historyFiles(ctx context.Context, root string, session core.Session, vendor string) ([]sourceFile, uint64, error) {
	if vendor == "" {
		return nil, 0, nil
	}
	dir := historyDir(root, session)
	var files []sourceFile
	var total uint64
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		relative, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if entry.IsDir() || relative == "." || !Wanted(relative, vendor) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("provider history contains a special file")
		}
		files = append(files, sourceFile{relative: filepath.ToSlash(relative), size: uint64(info.Size())})
		total += uint64(info.Size())
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		return nil, 0, err
	}
	return files, total, nil
}

// Wanted is the archive's scope, shared with the local fork so that the two
// never drift into carrying different things.
func Wanted(relative, vendor string) bool {
	parts := strings.Split(filepath.ToSlash(relative), "/")
	for _, part := range parts[:len(parts)-1] {
		if part == vendor || part == "memory" {
			return true
		}
	}
	name := parts[len(parts)-1]
	return name == vendor+".jsonl" || strings.HasSuffix(name, "-"+vendor+".jsonl")
}

func writeFile(history *os.Root, file sourceFile, emit func(*resource.Archive) error) error {
	in, err := history.Open(filepath.FromSlash(file.relative))
	if err != nil {
		return err
	}
	defer in.Close()
	// The digest is computed from what is sent, so a file that changed while it
	// was being read is reported as what arrived rather than as what it was.
	content := sha256.New()
	buffer := make([]byte, chunk)
	var sent uint64
	var chunks [][]byte
	for {
		n, readErr := in.Read(buffer)
		if n > 0 {
			piece := make([]byte, n)
			copy(piece, buffer[:n])
			content.Write(piece)
			chunks = append(chunks, piece)
			sent += uint64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return readErr
		}
	}
	if err = emit(resource.Archive_builder{File: resource.ArchiveFile_builder{
		Path: &file.relative, Size: &sent, Digest: content.Sum(nil),
	}.Build()}.Build()); err != nil {
		return err
	}
	for _, piece := range chunks {
		if err = emit(resource.Archive_builder{Chunk: piece}.Build()); err != nil {
			return err
		}
	}
	return nil
}

// mix folds a frame into the archive's digest. Only what identifies a frame and
// what it carries is mixed, so the digest says the same thing about an archive
// that travelled a link and one that was written to a file.
func mix(h hash.Hash, frame *resource.Archive) {
	switch frame.WhichPart() {
	case resource.Archive_Header_case:
		header := frame.GetHeader()
		fmt.Fprintf(h, "header\x00%d\x00%s\x00%d\x00%s\x00%d\x00%d\x00%d\x00", header.GetVersion(), header.GetVendorId(), header.GetLastSeq(), header.GetState(), header.GetEvents(), header.GetFiles(), header.GetBytes())
		h.Write(header.GetManifest())
	case resource.Archive_Events_case:
		records := frame.GetEvents().GetEvents()
		fmt.Fprintf(h, "events\x00%d\x00", len(records))
		for _, record := range records {
			fmt.Fprintf(h, "%d\x00", len(record))
			h.Write(record)
		}
	case resource.Archive_Account_case:
		a := frame.GetAccount()
		fmt.Fprintf(h, "account\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00", a.GetAlias(), a.GetName(), a.GetDesc(), a.GetAgent(), a.GetAuthBackend(), a.GetLoginIdentity())
	case resource.Archive_File_case:
		file := frame.GetFile()
		fmt.Fprintf(h, "file\x00%s\x00%d\x00", file.GetPath(), file.GetSize())
		h.Write(file.GetDigest())
	case resource.Archive_Chunk_case:
		chunk := frame.GetChunk()
		fmt.Fprintf(h, "chunk\x00%d\x00", len(chunk))
		h.Write(chunk)
	}
}
