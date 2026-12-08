package lifecycle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/asset"
	"github.com/lesomnus/payday/pdpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

// releaseTarball is a repository's release as a forge serves it: everything
// under one "<repo>-<sha>/" directory, with several skills in it.
func releaseTarball(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	put := func(name string, mode int64, body string) {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.WriteHeader(&tar.Header{Name: "skills-abc123/", Mode: 0o755, Typeflag: tar.TypeDir}); err != nil {
		t.Fatal(err)
	}
	put("skills-abc123/README.md", 0o644, "# skills\n")
	for _, n := range []string{"alpha", "beta"} {
		put("skills-abc123/skills/"+n+"/SKILL.md", 0o644, "---\nname: "+n+"\ndescription: Test "+n+".\n---\n")
		put("skills-abc123/skills/"+n+"/scripts/run.sh", 0o755, "#!/bin/sh\n")
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func urlSource(url, digest string) *pdpb.Asset {
	return pdpb.Asset_builder{Ref: pdpb.Asset_Ref_builder{Url: url, Digest: digest}.Build()}.Build()
}

// A skill can come from a URL: the manager fetches it, holds it to the digest
// it was given, and reads the skill named by its path out of it -- one archive,
// many skills. What it answers with is its own copy, which it serves.
func TestSkillFromURL(t *testing.T) {
	ctx := context.Background()
	tarball := releaseTarball(t)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/gzip")
		_, _ = w.Write(tarball)
	}))
	defer srv.Close()
	prev := skillFetch
	skillFetch = asset.HTTPS{Client: srv.Client()}
	defer func() { skillFetch = prev }()

	f, layer := skillStack(t)
	skills := layer.Skill()
	digest := skillconfig.ArchiveDigest(tarball)

	refusals := []struct {
		why    string
		source *pdpb.Asset
		code   codes.Code
	}{
		{"no digest", urlSource(srv.URL+"/r.tar.gz", ""), codes.InvalidArgument},
		{"not https", urlSource("http://example.com/r.tar.gz", digest), codes.InvalidArgument},
		{"relative, and not this manager's", urlSource("files/alpha.zip", digest), codes.InvalidArgument},
		{"this manager's, of a skill it does not have", urlSource("skill-archives/alpha.zip", digest), codes.FailedPrecondition},
		{"another archive's digest", urlSource(srv.URL+"/r.tar.gz", skillconfig.ArchiveDigest([]byte("x"))), codes.FailedPrecondition},
		{"no source", nil, codes.InvalidArgument},
	}
	for _, tc := range refusals {
		if _, err := skills.Add(ctx, resource.SkillAddRequest_builder{Source: tc.source, SourcePath: "skills/alpha"}.Build()); status.Code(err) != tc.code {
			t.Fatalf("%s: %v", tc.why, err)
		}
	}
	if _, err := skills.Add(ctx, resource.SkillAddRequest_builder{Source: urlSource(srv.URL+"/r.tar.gz", digest), SourcePath: "skills/gamma"}.Build()); status.Code(err) != codes.InvalidArgument {
		t.Fatal("a path the archive does not have was taken:", err)
	}

	// No name: it is what the SKILL.md under the path declares.
	alpha, err := skills.Add(ctx, resource.SkillAddRequest_builder{Source: urlSource(srv.URL+"/r.tar.gz", digest), SourcePath: "skills/alpha"}.Build())
	if err != nil || alpha.GetName() != "alpha" {
		t.Fatal(alpha, err)
	}
	files, _, err := skillconfig.Get(f.root, "alpha")
	if err != nil || len(files) != 2 || files[0].Path != "SKILL.md" || files[1].Path != "scripts/run.sh" || !files[1].Executable {
		t.Fatal("the skill is not the directory under its path:", files, err)
	}
	ref := alpha.GetSource().GetRef()
	if ref.GetUrl() != "skill-archives/alpha.zip" || ref.GetDigest() == digest {
		t.Fatal("answered with the URL it was given, not its own copy:", ref)
	}

	// The manager's own ref, handed back, is opened here and not fetched.
	if _, err := skills.Patch(ctx, resource.SkillPatchRequest_builder{Ref: byName("alpha"), Source: alpha.GetSource(), DateUpdatedForce: proto.Bool(true)}.Build()); err != nil {
		t.Fatal("the skill's own source was not taken back:", err)
	}
	stale := urlSource(ref.GetUrl(), skillconfig.ArchiveDigest([]byte("an older alpha")))
	if _, err := skills.Patch(ctx, resource.SkillPatchRequest_builder{Ref: byName("alpha"), Source: stale, DateUpdatedForce: proto.Bool(true)}.Build()); status.Code(err) != codes.FailedPrecondition {
		t.Fatal("a ref to another version of the skill was taken:", err)
	}

	// A patch's source replaces the contents; its path means nothing alone,
	// and a source cannot be taken away.
	for _, r := range []*resource.SkillPatchRequest{
		resource.SkillPatchRequest_builder{Ref: byName("alpha"), SourcePath: proto.String("skills/beta"), DateUpdatedForce: proto.Bool(true)}.Build(),
		resource.SkillPatchRequest_builder{Ref: byName("alpha"), SourceNull: proto.Bool(true), DateUpdatedForce: proto.Bool(true)}.Build(),
		// beta's directory declares beta: it is not alpha's contents.
		resource.SkillPatchRequest_builder{Ref: byName("alpha"), Source: urlSource(srv.URL+"/r.tar.gz", digest), SourcePath: proto.String("skills/beta"), DateUpdatedForce: proto.Bool(true)}.Build(),
	} {
		if _, err := skills.Patch(ctx, r); status.Code(err) != codes.InvalidArgument {
			t.Fatal(r, err)
		}
	}

	// The manager serves its copy where the source says.
	h := SkillArchives(skills)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/"+ref.GetUrl(), nil))
	if rec.Code != http.StatusOK || skillconfig.ArchiveDigest(rec.Body.Bytes()) != ref.GetDigest() || int64(rec.Body.Len()) != ref.GetSize() {
		t.Fatal(rec.Code, rec.Body.Len(), ref)
	}
	for _, path := range []string{"/skill-archives/gamma.zip", "/skill-archives/alpha", "/skill-archives/../x.zip"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusNotFound {
			t.Fatal(path, rec.Code)
		}
	}
}
