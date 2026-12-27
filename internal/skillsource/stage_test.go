package skillsource

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/skillconfig"
)

// zeros is a reader of n bytes that says how many were taken.
type zeros struct{ left, read int64 }

func (z *zeros) Read(b []byte) (int, error) {
	if z.left == 0 {
		return 0, io.EOF
	}
	n := min(int64(len(b)), z.left)
	clear(b[:n])
	z.left, z.read = z.left-n, z.read+n
	return int(n), nil
}

func newStage(t *testing.T) *Stage {
	t.Helper()
	s, err := NewStage(filepath.Join(t.TempDir(), "stage"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func waiting(t *testing.T, s *Stage) []os.DirEntry {
	t.Helper()
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	return entries
}

func TestAnArchiveIsSentToItsSize(t *testing.T) {
	s := newStage(t)
	if v, err := s.Put("a", skillconfig.MaxUpload, &zeros{left: skillconfig.MaxUpload}); err != nil || v.Size != skillconfig.MaxUpload {
		t.Fatal(v, err)
	}
	over := &zeros{left: skillconfig.MaxUpload + 1}
	_, err := s.Put("a", skillconfig.MaxUpload+1, over)
	if status.Code(err) != codes.InvalidArgument || over.read != 0 {
		t.Fatal(err, over.read)
	}
	for _, want := range []string{"33554433 bytes", "at most 32 MiB", "URL"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q does not say %q", err, want)
		}
	}
	for _, tc := range []struct {
		size, has int64
		want      string
	}{{10, 9, "9 of 10 bytes"}, {10, 11, "longer than the 10 bytes"}, {0, 5, "with its size"}, {-1, 5, "with its size"}} {
		if _, err := s.Put("a", tc.size, &zeros{left: tc.has}); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: %v", tc, err)
		}
	}
	if v := waiting(t, s); len(v) != 1 {
		t.Fatal("left behind:", v)
	}
}

// A person's archive is there for nobody else, not even by its digest.
func TestAStagedArchiveIsItsOwners(t *testing.T) {
	s := newStage(t)
	b, err := skillconfig.Pack([]skillconfig.File{{Path: "SKILL.md", Data: []byte("---\nname: x\ndescription: d\n---\n")}})
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Put("alice", int64(len(b)), bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	in := &api.SkillArchive{Digest: v.Digest}
	if got, err := (Sources{Stage: s, Owner: "alice"}).Inspect(t.Context(), in); err != nil || got.Chosen.GetName() != "x" {
		t.Fatal(got, err)
	}
	for _, from := range []Sources{{Stage: s, Owner: "bob"}, {Stage: s}, {}} {
		if _, err := from.Inspect(t.Context(), in); status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "send it again") {
			t.Error(from.Owner, err)
		}
	}
	if _, err := (Sources{Stage: s, Owner: "alice"}).Inspect(t.Context(), &api.SkillArchive{Digest: "sha256:../../x"}); status.Code(err) != codes.InvalidArgument {
		t.Fatal(err)
	}
	// Nor after a while, nor for another process.
	old := time.Now().Add(-2 * stagedFor)
	if err := os.Chtimes(filepath.Join(s.dir, waiting(t, s)[0].Name()), old, old); err != nil {
		t.Fatal(err)
	}
	s.prune("")
	if len(waiting(t, s)) != 0 {
		t.Fatal("an archive nobody asked for stayed")
	}
	if _, err := s.Put("alice", int64(len(b)), bytes.NewReader(b)); err != nil {
		t.Fatal(err)
	}
	if again, err := NewStage(s.dir); err != nil || len(waiting(t, again)) != 0 {
		t.Fatal(err)
	}
}

func TestOneOwnerHasTheLastFew(t *testing.T) {
	s := newStage(t)
	var digests []string
	for i := range stagedEach + 2 {
		b := fmt.Sprint("archive ", i)
		v, err := s.Put("alice", int64(len(b)), strings.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		digests = append(digests, v.Digest)
		at := time.Now().Add(time.Duration(i-100) * time.Second)
		if err := os.Chtimes(s.path("alice", strings.TrimPrefix(v.Digest, "sha256:")), at, at); err != nil {
			t.Fatal(err)
		}
	}
	for i, digest := range digests {
		f, err := s.open("alice", digest)
		if err == nil {
			f.Close()
		}
		if (err == nil) != (i >= 2) {
			t.Error(i, err)
		}
	}
}

func TestOnlySoManyAreSentAtOnce(t *testing.T) {
	s := newStage(t)
	r, w := io.Pipe()
	done := make(chan error, arriving)
	for range arriving {
		go func() {
			_, err := s.Put("alice", 1, r)
			done <- err
		}()
	}
	for {
		s.mu.Lock()
		n := s.arriving["alice"]
		s.mu.Unlock()
		if n == arriving {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if _, err := s.Put("alice", 1, strings.NewReader("x")); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if _, err := s.Put("bob", 1, strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
	w.Close()
	for range arriving {
		<-done
	}
	if _, err := s.Put("alice", 1, strings.NewReader("x")); err != nil {
		t.Fatal(err)
	}
}

// Files that were only packed to be sent are all kept, and no source is said.
func TestAPackedSkillIsItsFiles(t *testing.T) {
	s := newStage(t)
	files := []skillconfig.File{
		{Path: ".DS_Store", Data: []byte("x")}, {Path: "SKILL.md", Data: []byte("---\nname: x\ndescription: d\n---\n")},
		{Path: "a", Data: []byte("1")}, {Path: "A", Data: []byte("2")}, {Path: "run.sh", Data: []byte("#!/bin/sh\n"), Executable: true},
	}
	b, err := skillconfig.Pack(files)
	if err != nil {
		t.Fatal(err)
	}
	v, err := s.Put("", int64(len(b)), bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	r := &api.SkillPutInput{Name: "x", Archive: v, Packed: true, Digest: skillconfig.Digest(files)}
	_, got, from, err := (Sources{Stage: s}).Contents(t.Context(), r)
	if err != nil || len(got) != len(files) || from != (skillconfig.Source{}) {
		t.Fatal(len(got), from, err)
	}
	r.Digest = skillconfig.Digest(files[1:])
	if _, _, _, err := (Sources{Stage: s}).Contents(t.Context(), r); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
}
