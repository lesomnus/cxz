package server

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/skillconfig/skilltest"
	"github.com/lesomnus/cxz/internal/workspace"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The library and who sees what are the installation's. A project runtime has
// neither, so it refuses rather than answering with an empty library, which a
// caller would read as "nothing is registered".
func TestTheLibraryNeedsAManager(t *testing.T) {
	s := &Server{}
	if _, err := s.ListSkills(t.Context(), &api.Empty{}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if _, err := s.ResolveSkills(t.Context(), &api.SkillsInput{}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if _, err := s.PutSkill(t.Context(), &api.SkillPutInput{Name: "review"}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if _, err := s.InspectSkill(t.Context(), &api.SkillArchive{Url: "https://example.com/x.zip"}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if _, err := s.SetSkillEnabled(t.Context(), &api.SkillEnabledInput{Name: "review"}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if _, err := s.EraseSkillActivation(t.Context(), &api.SkillActivationEraseInput{Project: "p", Skill: "review"}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if _, err := s.RenderDevcontainer(t.Context(), &api.RenderDevcontainerInput{Handle: "/w"}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
}

func TestAProjectRuntimeAcceptsOnlyAnEntireDelivery(t *testing.T) {
	root := t.TempDir()
	s := &Server{root: root}
	files := []skillconfig.File{{Path: "SKILL.md", Data: []byte("---\nname: review\ndescription: Review a diff.\n---\n")}}
	digest := skillconfig.Digest(files)
	offer := skillconfig.Offer{Skills: []skillconfig.Offered{{Name: "review", Digest: digest}}, Plan: []byte(`{"default":["review"]}`)}
	if missing, err := s.OfferSkills(t.Context(), offer); err != nil || len(missing) != 1 || missing[0] != digest {
		t.Fatal(missing, err)
	}
	if err := s.ReceiveSkill(t.Context(), digest, skilltest.Pieces(files)); err != nil {
		t.Fatal(err)
	}
	if got, err := skillconfig.GivenTo(root, "s1"); err != nil || len(got) != 0 {
		t.Fatal("skill visible before accepting the offer", got, err)
	}
	if missing, err := s.OfferSkills(t.Context(), offer); err != nil || len(missing) != 0 {
		t.Fatal(missing, err)
	}
	got, err := skillconfig.GivenTo(root, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Name != "review" || len(got[0].Files) != 1 || got[0].Files[0].Path != "SKILL.md" {
		t.Fatal("the delivered skill was not stored as given:", got)
	}
}

// The workspace is where the sessions run, so a project's runtime is what reads
// a repository, by what the manager last told it.
func TestAProjectRuntimeReadsItsRepository(t *testing.T) {
	root, work := filepath.Join(t.TempDir(), "state"), t.TempDir()
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := core.WriteJSON(filepath.Join(filepath.Dir(root), "runtime.json"), workspace.Runtime{Workspace: work}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "CLAUDE.md"), []byte("Be brief."), 0600); err != nil {
		t.Fatal(err)
	}
	s := &Server{root: root}
	r, err := s.InspectRepository(t.Context(), &api.SkillsInput{})
	if err != nil || r.State != "on" || len(r.Items) != 1 || !r.Items[0].Delivered || r.Items[0].Path != "CLAUDE.md" {
		t.Fatal(r, err)
	}
	if _, err := s.OfferSkills(t.Context(), skillconfig.Offer{Plan: []byte(`{"default":[],"repository_off":true}`)}); err != nil {
		t.Fatal(err)
	}
	if r, err = s.InspectRepository(t.Context(), &api.SkillsInput{}); err != nil || r.State != "off" || len(r.Items) != 0 {
		t.Fatal(r, err)
	}
	if _, err := s.SetRepositoryInstructions(t.Context(), &api.RepositoryInstructionsInput{}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
}
