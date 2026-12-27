package lifecycle

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/publicfetch/fetchtest"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
)

func archiveOf(t *testing.T, name, script string) []byte {
	t.Helper()
	b, err := skillconfig.Pack([]skillconfig.File{
		{Path: "SKILL.md", Data: []byte("---\nname: " + name + "\ndescription: d\nhooks: {}\n---\nDo it.\n")},
		{Path: "scripts/run.sh", Data: []byte("#!/bin/sh\n" + script + "\n"), Executable: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func sent(b []byte) *resource.SkillSource {
	return resource.SkillSource_builder{Embedded: b}.Build()
}

func at(url, digest string) *resource.SkillSource {
	return resource.SkillSource_builder{Ref: resource.SkillSource_Ref_builder{Url: url, Digest: digest}.Build()}.Build()
}

func TestASkillIsAddedFromAnArchive(t *testing.T) {
	ctx := t.Context()
	_, s := skillStack(t)
	data := archiveOf(t, "review", "one")
	v, err := s.Skill().Add(ctx, resource.SkillAddRequest_builder{Source: sent(data)}.Build())
	if err != nil {
		t.Fatal(err)
	}
	if v.GetName() != "review" || v.GetSource().GetRef().GetDigest() != skillconfig.ArchiveDigest(data) || v.GetSource().GetRef().GetSize() != int64(len(data)) ||
		len(v.GetSource().GetEmbedded()) != 0 || !slices.Equal(v.GetDropped(), []string{"hooks"}) {
		t.Fatal(v)
	}
	ref := resource.SkillRef_builder{Name: proto.String("review")}.Build()
	out, err := s.Skill().Export(ctx, ref)
	if err != nil || skillconfig.ArchiveDigest(out.GetEmbedded()) != skillconfig.ArchiveDigest(data) {
		t.Fatal("what was downloaded is not what was uploaded", err)
	}
	// Every read tells the same as the write did.
	got, err := s.Skill().Get(ctx, resource.SkillGetRequest_builder{Ref: ref}.Build())
	if err != nil || !proto.Equal(got.GetSource(), v.GetSource()) {
		t.Fatal(got, err)
	}

	if _, err = s.Skill().Add(ctx, resource.SkillAddRequest_builder{Source: sent(data)}.Build()); err == nil {
		t.Fatal("added over the one that is there")
	}
	// An edit by hand is no longer what the archive had.
	files := []*resource.SkillFile{resource.SkillFile_builder{Path: proto.String("SKILL.md"), Data: []byte("---\nname: review\ndescription: d\n---\n")}.Build()}
	v, err = s.Skill().Patch(ctx, resource.SkillPatchRequest_builder{Ref: ref, Files: files, DateUpdatedForce: proto.Bool(true)}.Build())
	if err != nil || v.HasSource() {
		t.Fatal(v, err)
	}
}

func TestContentsThatDoNotArriveAsSentAreNotStored(t *testing.T) {
	ctx := t.Context()
	_, s := skillStack(t)
	wrong := "sha256:" + "00000000000000000000000000000000" + "00000000000000000000000000000000"
	file := []*resource.SkillFile{resource.SkillFile_builder{Path: proto.String("SKILL.md"), Data: []byte("---\nname: review\ndescription: d\n---\n")}.Build()}
	for name, r := range map[string]resource.SkillAddRequest_builder{
		"files":        {Name: "review", Files: file, ContentsDigest: &wrong},
		"archive":      {Source: sent(archiveOf(t, "review", "one")), ContentsDigest: &wrong},
		"both":         {Name: "review", Files: file, Source: sent(archiveOf(t, "review", "one"))},
		"another name": {Name: "other", Source: sent(archiveOf(t, "review", "one"))},
		"no archive":   {Source: sent([]byte("hello"))},
		"empty":        {Source: sent(nil)},
		"only a path":  {Name: "review", Files: file, SourcePath: proto.String("x")},
		"nothing":      {Name: "review"},
	} {
		if v, err := s.Skill().Add(ctx, r.Build()); err == nil {
			t.Errorf("%s: stored %v", name, v)
		}
	}
	if l, err := s.Skill().List(ctx, resource.SkillListRequest_builder{}.Build()); err != nil || len(l.GetItems()) != 0 {
		t.Fatal(l, err)
	}
}

// What a URL has is looked at, and what is stored is what was looked at.
func TestASkillIsAddedFromAURL(t *testing.T) {
	ctx := t.Context()
	f, s := skillStack(t)
	served := archiveOf(t, "review", "one")
	asked := 0
	f.fetcher = fetchtest.Serve(t, func(w http.ResponseWriter, _ *http.Request) { asked++; w.Write(served) })
	const url = "https://example.com/review.zip?token=secret"

	if _, err := s.Skill().Add(ctx, resource.SkillAddRequest_builder{Source: at(url, "")}.Build()); status.Code(err) != codes.InvalidArgument || asked != 0 {
		t.Fatal("stored what nobody has seen", asked, err)
	}
	seen, err := s.Skill().Inspect(ctx, resource.SkillInspectRequest_builder{Source: at(url, "")}.Build())
	if err != nil {
		t.Fatal(err)
	}
	digest := seen.GetSource().GetRef().GetDigest()
	files := seen.GetChosen().GetFiles()
	if digest != skillconfig.ArchiveDigest(served) || seen.GetChosen().GetName() != "review" || len(files) != 2 || !files[1].GetExecutable() || !slices.Equal(seen.GetChosen().GetDropped(), []string{"hooks"}) {
		t.Fatal(seen)
	}
	if l, err := s.Skill().List(ctx, resource.SkillListRequest_builder{}.Build()); err != nil || len(l.GetItems()) != 0 {
		t.Fatal("looking at it stored it", l, err)
	}
	v, err := s.Skill().Add(ctx, resource.SkillAddRequest_builder{Source: at(url, digest)}.Build())
	if err != nil || v.GetSource().GetRef().GetUrl() != "https://example.com/review.zip" || v.GetSource().GetRef().GetDigest() != digest {
		t.Fatal(v, err)
	}
	before := asked
	ref := resource.SkillRef_builder{Name: proto.String("review")}.Build()
	if _, err := s.Skill().Export(ctx, ref); err != nil || asked != before {
		t.Fatal("a stored skill is fetched again", asked, err)
	}

	// The URL has something else now. It is not taken for what was seen.
	served = archiveOf(t, "review", "two")
	patch := resource.SkillPatchRequest_builder{Ref: ref, Source: at(url, digest), DateUpdatedForce: proto.Bool(true)}
	if _, err := s.Skill().Patch(ctx, patch.Build()); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if now, err := s.Skill().Get(ctx, resource.SkillGetRequest_builder{Ref: ref}.Build()); err != nil || now.GetDigest() != v.GetDigest() {
		t.Fatal(now, err)
	}
	patch.Source = at(url, skillconfig.ArchiveDigest(served))
	if now, err := s.Skill().Patch(ctx, patch.Build()); err != nil || now.GetDigest() == v.GetDigest() || now.GetSource().GetRef().GetDigest() != skillconfig.ArchiveDigest(served) {
		t.Fatal(now, err)
	}
}

// The runtime of the fixture has the guard that the Manager has, unless a test
// gives it another.
func TestASkillIsNotFetchedFromInside(t *testing.T) {
	_, s := skillStack(t)
	for _, url := range []string{"https://127.0.0.1/x.zip", "https://localhost/x.zip", "https://169.254.169.254/x.zip", "https://[::1]/x.zip", "http://example.com/x.zip", "file:///etc/passwd"} {
		if v, err := s.Skill().Inspect(t.Context(), resource.SkillInspectRequest_builder{Source: at(url, "")}.Build()); err == nil {
			t.Errorf("%s: %v", url, v)
		}
	}
}

// What a CLI does, over a connection.
func TestAnArchiveThroughTheClient(t *testing.T) {
	ctx := t.Context()
	f, s := skillStack(t)
	served := archiveOf(t, "review", "two")
	f.fetcher = fetchtest.Serve(t, func(w http.ResponseWriter, _ *http.Request) { w.Write(served) })
	g := grpc.NewServer()
	resource.RegisterServer(g, s)
	l := bufconn.Listen(1 << 20)
	go g.Serve(l)
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient("passthrough:///skills", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return l.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	client := resourceclient.New(conn)

	data := archiveOf(t, "review", "one")
	put, err := client.PutSkill(ctx, &api.SkillPutInput{Name: "review", Archive: &api.SkillArchive{Data: data}})
	if err != nil || !put.Created || put.Skill.Source.GetDigest() != skillconfig.ArchiveDigest(data) {
		t.Fatal(put, err)
	}
	const url = "https://example.com/review.zip"
	seen, err := client.InspectSkill(ctx, &api.SkillArchive{Url: url})
	if err != nil || seen.Chosen.GetName() != "review" || len(seen.Skills) != 1 || !seen.Chosen.Files[1].Executable {
		t.Fatal(seen, err)
	}
	put, err = client.PutSkill(ctx, &api.SkillPutInput{Name: "review", Digest: seen.Chosen.Digest, Archive: &api.SkillArchive{Url: url, Digest: seen.Source.Digest}})
	if err != nil || put.Created || put.Skill.Source.GetUrl() != url || put.Skill.Digest != seen.Chosen.Digest {
		t.Fatal(put, err)
	}
	got, err := client.GetSkill(ctx, &api.SkillGetInput{Name: "review"})
	if err != nil || got.Digest != put.Skill.Digest || len(got.Files) != 2 || !got.Files[1].Executable {
		t.Fatal(got, err)
	}
}

// A database from before skills had a source gets the columns, with a row that is
// there kept.
func TestADatabaseFromBeforeSkillsHadASource(t *testing.T) {
	ctx := t.Context()
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(t.TempDir(), "resources.db"), MaxOpenConns: 1}).Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	f := &skillFixture{root: t.TempDir()}
	if _, _, err := skillconfig.Put(f.root, "old", []skillconfig.File{{Path: "SKILL.md", Data: []byte("---\nname: old\ndescription: d\n---\n")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(ctx, db, f, nil); err != nil {
		t.Fatal(err)
	}
	var table string
	if err := db.QueryRow(`SELECT m.name FROM sqlite_master m JOIN pragma_table_info(m.name) c WHERE m.type = 'table' AND c.name = 'source_path'`).Scan(&table); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`ALTER TABLE "` + table + `" DROP COLUMN source`, `ALTER TABLE "` + table + `" DROP COLUMN source_path`,
		`INSERT INTO "` + table + `" (id, name, "desc", digest, enabled, date_updated) VALUES (x'01', 'old', '', '', 1, 0)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	s, err := Build(ctx, db, f, nil)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM "` + table + `" WHERE source_path = '' OR source_path IS NULL`).Scan(&n); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	l, err := layerOf(t, s).Skill().List(ctx, resource.SkillListRequest_builder{}.Build())
	if err != nil || len(l.GetItems()) != 1 || l.GetItems()[0].HasSource() {
		t.Fatal(l, err)
	}
}
