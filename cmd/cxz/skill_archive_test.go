package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/publicfetch"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillsource"
	"github.com/lesomnus/xli"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// archiveSink is a Manager for which every URL has one archive.
type archiveSink struct {
	skillSink
	has   []byte
	put   *api.SkillPutInput
	files *api.SkillFiles
	older bool
}

func (s *archiveSink) InspectSkill(ctx context.Context, r *api.SkillArchive, _ ...grpc.CallOption) (*api.SkillInspection, error) {
	if s.older {
		return nil, status.Error(codes.Unimplemented, "unknown method Inspect")
	}
	v, err := skillsource.Inspect(ctx, publicfetch.Fetcher{}, &api.SkillArchive{Data: s.has, Digest: r.Digest, Path: r.Path})
	if v != nil {
		v.Source.Url = r.Url
	}
	return v, err
}

func (s *archiveSink) PutSkill(ctx context.Context, r *api.SkillPutInput, opts ...grpc.CallOption) (*api.SkillPutReply, error) {
	s.put = r
	out, err := s.skillSink.PutSkill(ctx, r, opts...)
	if !s.older {
		out.Skill.Source = r.Archive
	}
	return out, err
}

func (s *archiveSink) GetSkill(context.Context, *api.SkillGetInput, ...grpc.CallOption) (*api.SkillFiles, error) {
	return s.files, nil
}

func skillZip(t *testing.T, name string) []byte {
	t.Helper()
	b, err := skillconfig.Pack([]skillconfig.File{
		{Path: "SKILL.md", Data: []byte("---\nname: " + name + "\ndescription: \"a \\e[31mred one\"\n---\n")},
		{Path: "scripts/run.sh", Data: []byte("#!/bin/sh\n"), Executable: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestAddSendsAnArchive(t *testing.T) {
	data := skillZip(t, "review")
	file := filepath.Join(t.TempDir(), "any-name.zip")
	if err := os.WriteFile(file, data, 0600); err != nil {
		t.Fatal(err)
	}
	s := &archiveSink{}
	if _, _, err := callSkill(t.Context(), s, "add", "", "", file, &api.SkillArchive{}); err != nil {
		t.Fatal(err)
	}
	if s.put.Name != "review" || !bytes.Equal(s.put.Archive.Data, data) || s.put.Digest == "" || len(s.put.Files) != 0 {
		t.Fatal(s.put)
	}
	// One that does not know archives ignores it, and that is not a success.
	if _, _, err := callSkill(t.Context(), &archiveSink{older: true}, "add", "", "", file, &api.SkillArchive{}); err == nil || !strings.Contains(err.Error(), "too old") {
		t.Fatal(err)
	}
	for name, from := range map[string]*api.SkillArchive{
		"another digest": {Digest: "sha256:" + strings.Repeat("0", 64)},
		"another path":   {Path: "skills/x"},
	} {
		s := &archiveSink{}
		if _, _, err := callSkill(t.Context(), s, "add", "", "", file, from); err == nil || s.put != nil {
			t.Error(name, s.put, err)
		}
	}
	if err := os.WriteFile(file, []byte("no archive"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := callSkill(t.Context(), &archiveSink{}, "add", "", "", file, &api.SkillArchive{}); err == nil {
		t.Fatal("sent what is no archive")
	}
	if _, _, err := callSkill(t.Context(), &archiveSink{}, "add", "", "", t.TempDir(), &api.SkillArchive{Path: "x"}); err == nil {
		t.Fatal("--path of a directory was ignored")
	}
}

// Nothing a URL has is stored before its digest was shown and given back.
func TestAddShowsWhatAURLHasFirst(t *testing.T) {
	const url = "https://example.com/review.zip"
	s := &archiveSink{has: skillZip(t, "review")}
	var out bytes.Buffer
	err := lookAtURL(t.Context(), &out, s, url, "")
	digest := skillconfig.ArchiveDigest(s.has)
	if err == nil || !strings.Contains(err.Error(), "--digest "+digest) || s.put != nil {
		t.Fatal(err, s.put)
	}
	for _, want := range []string{digest, "review", "scripts/run.sh", "executable"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %q in %s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "\x1b") {
		t.Fatalf("%q", out.String())
	}
	if _, _, err := callSkill(t.Context(), s, "add", "", "", url, &api.SkillArchive{Digest: digest}); err != nil {
		t.Fatal(err)
	}
	if s.put.Name != "review" || s.put.Archive.Url != url || s.put.Archive.Digest != digest || s.put.Digest == "" {
		t.Fatal(s.put)
	}
	// It has something else by now.
	s.put, s.has = nil, skillZip(t, "other")
	if _, _, err := callSkill(t.Context(), s, "add", "", "", url, &api.SkillArchive{Digest: digest}); err == nil || s.put != nil {
		t.Fatal(s.put, err)
	}
	if err := lookAtURL(t.Context(), &out, &archiveSink{older: true}, url, ""); err != errNoInspect {
		t.Fatal(err)
	}
}

func TestASkillIsWrittenAsAZip(t *testing.T) {
	data := skillZip(t, "review")
	a, err := skillconfig.OpenArchive(data)
	if err != nil {
		t.Fatal(err)
	}
	files, err := a.Files("")
	if err != nil {
		t.Fatal(err)
	}
	s := &archiveSink{files: &api.SkillFiles{Name: "review"}}
	for _, f := range files {
		s.files.Files = append(s.files.Files, &api.SkillFile{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	to := filepath.Join(t.TempDir(), "review.zip")
	c := &xli.Command{Name: "get", Writer: &bytes.Buffer{}}
	if err := exportSkill(t.Context(), c, s, "review", to); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(to); err != nil || !bytes.Equal(got, data) {
		t.Fatal("it is not what was uploaded", err)
	}
	if err := exportSkill(t.Context(), c, s, "review", to); err == nil {
		t.Fatal("wrote over a file")
	}
}
