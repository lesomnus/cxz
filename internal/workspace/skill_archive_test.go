package workspace

import (
	"net/http"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/publicfetch/fetchtest"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestTheManagerFetchesASkill(t *testing.T) {
	m := skillManager(t, t.TempDir())
	var files []skillconfig.File
	for _, f := range skillFiles("review") {
		files = append(files, skillconfig.File{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	data, err := skillconfig.Pack(files)
	if err != nil {
		t.Fatal(err)
	}
	const url = "https://example.com/review.zip"
	// As a Manager is made, it reaches no address that is not public.
	if _, err := m.InspectSkill(t.Context(), &api.SkillArchive{Url: "https://127.0.0.1/review.zip"}); err == nil {
		t.Fatal("fetched from loopback")
	}
	m.skillFetcher = fetchtest.Serve(t, func(w http.ResponseWriter, _ *http.Request) { w.Write(data) })
	seen, err := m.InspectSkill(t.Context(), &api.SkillArchive{Url: url})
	if err != nil || seen.Chosen.GetName() != "review" {
		t.Fatal(seen, err)
	}
	put := &api.SkillPutInput{Archive: &api.SkillArchive{Url: url, Digest: seen.Source.Digest}, Digest: seen.Chosen.Digest, Add: true}
	out, err := m.PutSkill(t.Context(), put)
	if err != nil || !out.Created || out.Skill.Name != "review" || out.Skill.Source.GetUrl() != url || out.Skill.Enabled {
		t.Fatal(out, err)
	}
	if _, err = m.PutSkill(t.Context(), put); status.Code(err) != codes.AlreadyExists {
		t.Fatal(err)
	}
	put.Add, put.UpdatedMs = false, 1
	if _, err = m.PutSkill(t.Context(), put); status.Code(err) != codes.Aborted {
		t.Fatal(err)
	}
	all, err := m.ListSkills(t.Context(), &api.Empty{})
	if err != nil || len(all.Skills) != 1 || all.Skills[0].Source.GetDigest() != skillconfig.ArchiveDigest(data) {
		t.Fatal(all, err)
	}
}
