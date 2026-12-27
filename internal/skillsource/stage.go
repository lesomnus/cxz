package skillsource

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/skillconfig"
)

const (
	// stagedFor is how long an archive waits to be asked for, since it was sent
	// or was last read.
	stagedFor = time.Hour
	// Of one owner's archives the oldest goes for the fifth, and so does the
	// oldest of all once they have more than stagedBytes.
	stagedEach  = 4
	stagedBytes = 256 << 20
	// arriving is how many one owner sends at a time.
	arriving = 4

	incoming = ".in-"
)

// Stage is where an archive waits that was sent ahead of the call that says what
// is to be done with it. It is on disk, so that nobody's upload is held in
// memory, and named by its digest and by whose it is: who does not own it is
// told there is none.
type Stage struct {
	dir string

	mu       sync.Mutex
	arriving map[string]int
}

// NewStage empties the directory: what waited there waited for a process that is
// gone.
func NewStage(dir string) (*Stage, error) {
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	return &Stage{dir: dir, arriving: map[string]int{}}, os.MkdirAll(dir, 0700)
}

// temp is a file that is gone once it is closed.
func (s *Stage) temp() (*os.File, func(), error) {
	dir := ""
	if s != nil {
		dir = s.dir
	}
	f, err := os.CreateTemp(dir, incoming)
	if err != nil {
		return nil, nil, err
	}
	return f, func() { f.Close(); os.Remove(f.Name()) }, nil
}

// Put takes an archive of size bytes from r, and no more and no less than that.
// size is what whoever sends it says, and is refused before anything is read.
func (s *Stage) Put(owner string, size int64, r io.Reader) (*api.SkillArchive, error) {
	switch {
	case size <= 0:
		return nil, invalid("an archive is sent with its size")
	case size > skillconfig.MaxUpload:
		return nil, invalid("%s", skillconfig.TooLongToSend(size))
	}
	s.mu.Lock()
	if s.arriving[owner] >= arriving {
		s.mu.Unlock()
		return nil, status.Errorf(codes.FailedPrecondition, "%d archives are being sent already; wait for one of them", arriving)
	}
	s.arriving[owner]++
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.arriving[owner]--; s.arriving[owner] == 0 {
			delete(s.arriving, owner)
		}
	}()

	f, done, err := s.temp()
	if err != nil {
		return nil, err
	}
	defer done()
	sum := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, sum), io.LimitReader(r, size+1))
	switch {
	case err != nil:
		return nil, err
	case n > size:
		return nil, invalid("the archive is longer than the %d bytes that it was said to have", size)
	case n < size:
		return nil, invalid("the archive ended after %d of %d bytes; send it again", n, size)
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	digest := hex.EncodeToString(sum.Sum(nil))
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.path(owner, digest)
	if err = os.Rename(f.Name(), at); err != nil {
		return nil, err
	}
	s.prune(filepath.Base(at))
	time.AfterFunc(stagedFor+time.Minute, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.prune("")
	})
	return &api.SkillArchive{Digest: "sha256:" + digest, Size: size}, nil
}

func (s *Stage) path(owner, digest string) string {
	// An owner is this package's caller's word for one, and no file name.
	sum := sha256.Sum256([]byte(owner))
	return filepath.Join(s.dir, hex.EncodeToString(sum[:8])+"-"+digest)
}

// prune makes room, but not of the one that just came. It is called with the
// lock held.
func (s *Stage) prune(but string) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	var all []os.FileInfo
	for _, e := range entries {
		if info, err := e.Info(); err == nil && !strings.HasPrefix(e.Name(), incoming) {
			all = append(all, info)
		}
	}
	slices.SortFunc(all, func(a, b os.FileInfo) int {
		return cmp.Or(cmp.Compare(btoi(b.Name() == but), btoi(a.Name() == but)), b.ModTime().Compare(a.ModTime()))
	})
	bytes, each := int64(0), map[string]int{}
	for _, info := range all {
		owner, _, _ := strings.Cut(info.Name(), "-")
		bytes += info.Size()
		each[owner]++
		if info.Name() != but && (each[owner] > stagedEach || bytes > stagedBytes || time.Since(info.ModTime()) > stagedFor) {
			os.Remove(filepath.Join(s.dir, info.Name()))
		}
	}
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (s *Stage) open(owner, digest string) (*os.File, error) {
	gone := status.Error(codes.FailedPrecondition, "the archive that was sent is not here any more; send it again")
	if s == nil {
		return nil, gone
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.path(owner, strings.TrimPrefix(digest, "sha256:"))
	f, err := os.Open(at)
	if errors.Is(err, os.ErrNotExist) {
		return nil, gone
	}
	if err == nil {
		_ = os.Chtimes(at, time.Time{}, time.Now())
	}
	return f, err
}

// Pieces is a reader of what arrives in pieces. next answers io.EOF after the
// last.
func Pieces(next func() ([]byte, error)) io.Reader { return &pieces{next: next} }

type pieces struct {
	next func() ([]byte, error)
	left []byte
}

func (p *pieces) Read(b []byte) (int, error) {
	for len(p.left) == 0 {
		var err error
		if p.left, err = p.next(); err != nil {
			return 0, err
		}
	}
	n := copy(b, p.left)
	p.left = p.left[n:]
	return n, nil
}
