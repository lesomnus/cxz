package sessionarchive

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/protobuf/encoding/protodelim"
)

// magic is the first line of an archive file. It is what tells somebody who
// gave the wrong file that they did, rather than a protobuf error.
const magic = "cxz session archive\n"

// maxFrame bounds what a file may make its reader allocate. It is above the
// largest frame a connection will carry, so nothing that arrived is refused.
const maxFrame = 32 << 20

// Agent is the provider an archived conversation belongs to, read from the
// header so that it is known before anything else arrives.
func Agent(header *resource.ArchiveHeader) (string, error) {
	session, err := Manifest(header)
	if err != nil {
		return "", err
	}
	if session.Kind != "claude" && session.Kind != "codex" {
		return "", fmt.Errorf("archive is of an unsupported agent %q", session.Kind)
	}
	return session.Kind, nil
}

// Manifest is the archived session as its source described it.
func Manifest(header *resource.ArchiveHeader) (core.Session, error) {
	var session core.Session
	if header == nil {
		return session, fmt.Errorf("archive has no header")
	}
	if err := json.Unmarshal(header.GetManifest(), &session); err != nil {
		return session, fmt.Errorf("archive manifest: %w", err)
	}
	return session, nil
}

// ChildID is the identity an archive's session gets where it arrives. It is
// derived from the conversation it came from and the request that brought it,
// as a fork's child is, so a retry lands on the same one.
func ChildID(source, client string) string {
	sum := sha256.Sum256([]byte("cxz.import:" + source + "\x00" + client))
	return hex.EncodeToString(sum[:12])
}

// RequestID is a client id that asking again for the same thing arrives at
// again: this archive, placed as these words say. It is made of the archive's
// first two frames, which are all that is known when the placement has to be
// sent and all there is to know of an archive read from a pipe. They name the
// session, how far its conversation went, and how much came with it.
func RequestID(header, account *resource.Archive, placement ...string) string {
	h := sha256.New()
	io.WriteString(h, "cxz.import-request\x00")
	mix(h, header)
	mix(h, account)
	for _, word := range placement {
		fmt.Fprintf(h, "\x00%d\x00%s", len(word), word)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// order follows an archive's frames. What they mean is checked by whoever
// restores them; here an archive is checked only for being whole: one header first, one trailer last, and the digest the source
// computed over everything between.
type order struct {
	digest hash.Hash
	begun  bool
	done   bool
}

func (o *order) next(frame *resource.Archive) error {
	if o.done {
		return fmt.Errorf("archive continues past its trailer")
	}
	part := frame.WhichPart()
	if !o.begun {
		if part != resource.Archive_Header_case {
			return fmt.Errorf("archive does not begin with a header")
		}
		if v := frame.GetHeader().GetVersion(); v != Version {
			return fmt.Errorf("archive version %d cannot be read by this build", v)
		}
		o.begun, o.digest = true, sha256.New()
	} else if part == resource.Archive_Header_case {
		return fmt.Errorf("archive has more than one header")
	}
	if part == resource.Archive_Target_case {
		return fmt.Errorf("archive already says where it is placed")
	}
	if part == resource.Archive_Trailer_case {
		if !bytes.Equal(frame.GetTrailer().GetDigest(), o.digest.Sum(nil)) {
			return fmt.Errorf("archive is damaged: its contents do not match its digest")
		}
		o.done = true
		return nil
	}
	mix(o.digest, frame)
	return nil
}

func (o *order) complete() error {
	if !o.done {
		return fmt.Errorf("archive ended before its trailer; it is incomplete")
	}
	return nil
}

// FileWriter puts frames in a file as they arrive, holding one at a time.
type FileWriter struct {
	out   *bufio.Writer
	order order
}

func NewFileWriter(w io.Writer) *FileWriter { return &FileWriter{out: bufio.NewWriter(w)} }

func (w *FileWriter) Write(frame *resource.Archive) error {
	first := !w.order.begun
	if err := w.order.next(frame); err != nil {
		return err
	}
	if first {
		if _, err := w.out.WriteString(magic); err != nil {
			return err
		}
	}
	_, err := protodelim.MarshalTo(w.out, frame)
	return err
}

// Close flushes, and answers an error unless the archive is whole. It does not
// close the writer underneath.
func (w *FileWriter) Close() error {
	if err := w.order.complete(); err != nil {
		return err
	}
	return w.out.Flush()
}

// FileReader answers a file's frames in order. The trailer is what an importer
// takes as leave to restore, so it is answered only once everything before it
// has been proved.
type FileReader struct {
	in    *bufio.Reader
	order order
}

func NewFileReader(r io.Reader) *FileReader { return &FileReader{in: bufio.NewReader(r)} }

// Next answers io.EOF only after a whole archive.
func (r *FileReader) Next() (*resource.Archive, error) {
	if !r.order.begun {
		head := make([]byte, len(magic))
		if _, err := io.ReadFull(r.in, head); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return nil, err
		}
		if string(head) != magic {
			return nil, fmt.Errorf("not a cxz session archive")
		}
	}
	if r.order.done {
		return nil, io.EOF
	}
	frame := &resource.Archive{}
	err := protodelim.UnmarshalOptions{MaxSize: maxFrame}.UnmarshalFrom(r.in, frame)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, fmt.Errorf("archive ended before its trailer; it is incomplete")
	}
	if err != nil {
		return nil, fmt.Errorf("archive cannot be read: %w", err)
	}
	if err = r.order.next(frame); err != nil {
		return nil, err
	}
	if r.order.done {
		if _, err = r.in.ReadByte(); err == nil {
			return nil, fmt.Errorf("archive continues past its trailer")
		} else if !errors.Is(err, io.EOF) {
			return nil, err
		}
	}
	return frame, nil
}
