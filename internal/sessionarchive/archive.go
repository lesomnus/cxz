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

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
)

// Version is the archive the current binary writes. An import refuses what it
// does not know how to read rather than guessing at it.
const Version = 1

// chunk is what a file is cut into. Large enough that a 250MB transcript is not
// a hundred thousand messages, small enough to stay well inside the default
// gRPC message limit along with the frame around it.
const chunk = 1 << 20

// EventBatch is how many events travel together. It matches what the store
// commits at once, so neither side has to hold the whole conversation to
// move it in the shape the other will write it.
const EventBatch = 2048

type Sink func(*api.ArchiveFrame) error

// Write streams one session's conversation and the provider files that belong
// to the conversation being archived. The events come first because what an
// import has to decide is decidable from them, and the files are the part worth
// deciding before.
func Write(ctx context.Context, root string, session core.Session, snapshot core.Snapshot, events []core.Event, send Sink) error {
	manifest, err := json.Marshal(session)
	if err != nil {
		return err
	}
	files, total, err := historyFiles(ctx, root, session, snapshot.VendorID)
	if err != nil {
		return err
	}
	digest := sha256.New()
	emit := func(frame *api.ArchiveFrame) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		mix(digest, frame)
		return send(frame)
	}
	if err = emit(&api.ArchiveFrame{Part: &api.ArchiveFrame_Header{Header: &api.ArchiveHeader{
		Version:  Version,
		Manifest: manifest,
		VendorId: snapshot.VendorID,
		LastSeq:  snapshot.LastSeq,
		State:    snapshot.State,
		Events:   uint64(len(events)),
		Files:    uint64(len(files)),
		Bytes:    total,
	}}}); err != nil {
		return err
	}
	for start := 0; start < len(events); start += EventBatch {
		batch := events[start:min(start+EventBatch, len(events))]
		out := &api.ArchiveEvents{Events: make([][]byte, 0, len(batch))}
		for i := range batch {
			// The store's own encoding, so the archive and the store say the
			// same thing about a record.
			record, err := json.Marshal(batch[i])
			if err != nil {
				return err
			}
			out.Events = append(out.Events, record)
		}
		if err = emit(&api.ArchiveFrame{Part: &api.ArchiveFrame_Events{Events: out}}); err != nil {
			return err
		}
	}
	for _, file := range files {
		if err = writeFile(ctx, file, emit); err != nil {
			return err
		}
	}
	return emit(&api.ArchiveFrame{Part: &api.ArchiveFrame_Trailer{Trailer: &api.ArchiveTrailer{
		Events: uint64(len(events)),
		Files:  uint64(len(files)),
		Digest: digest.Sum(nil),
	}}})
}

type sourceFile struct {
	path, relative string
	size           uint64
}

// historyFiles is the same scope a local fork copies: the transcript named
// after the conversation, the directory the provider keeps beside it, and the
// agent's memory. A profile's credentials are not under any of those, so a
// login cannot leave in an archive.
func historyFiles(ctx context.Context, root string, session core.Session, vendor string) ([]sourceFile, uint64, error) {
	if vendor == "" {
		return nil, 0, nil
	}
	folder := "projects"
	if session.Kind == "codex" {
		folder = "sessions"
	}
	dir := filepath.Join(accounts.Config(accounts.SessionRoot(root, session.CreateID), session.Account), folder)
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
		files = append(files, sourceFile{path: path, relative: filepath.ToSlash(relative), size: uint64(info.Size())})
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

func writeFile(ctx context.Context, file sourceFile, emit func(*api.ArchiveFrame) error) error {
	in, err := os.Open(file.path)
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
	if err = emit(&api.ArchiveFrame{Part: &api.ArchiveFrame_File{File: &api.ArchiveFile{
		Path: file.relative, Size: sent, Digest: content.Sum(nil),
	}}}); err != nil {
		return err
	}
	for _, piece := range chunks {
		if err = emit(&api.ArchiveFrame{Part: &api.ArchiveFrame_Chunk{Chunk: piece}}); err != nil {
			return err
		}
	}
	_ = ctx
	return nil
}

// mix folds a frame into the archive's digest. Only what identifies a frame and
// what it carries is mixed, so the digest says the same thing about an archive
// that travelled a link and one that was written to a file.
func mix(h hash.Hash, frame *api.ArchiveFrame) {
	switch part := frame.Part.(type) {
	case *api.ArchiveFrame_Header:
		fmt.Fprintf(h, "header\x00%d\x00%s\x00%d\x00%s\x00%d\x00%d\x00%d\x00", part.Header.Version, part.Header.VendorId, part.Header.LastSeq, part.Header.State, part.Header.Events, part.Header.Files, part.Header.Bytes)
		h.Write(part.Header.Manifest)
	case *api.ArchiveFrame_Events:
		fmt.Fprintf(h, "events\x00%d\x00", len(part.Events.Events))
		for _, record := range part.Events.Events {
			fmt.Fprintf(h, "%d\x00", len(record))
			h.Write(record)
		}
	case *api.ArchiveFrame_File:
		fmt.Fprintf(h, "file\x00%s\x00%d\x00", part.File.Path, part.File.Size)
		h.Write(part.File.Digest)
	case *api.ArchiveFrame_Chunk:
		fmt.Fprintf(h, "chunk\x00%d\x00", len(part.Chunk))
		h.Write(part.Chunk)
	}
}
