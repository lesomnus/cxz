// Package skilltest delivers skills in tests as a Manager does.
package skilltest

import (
	"context"
	"testing"

	"github.com/lesomnus/cxz/internal/skillconfig"
)

// Runtime is a project's runtime at Root. Sent has the digests that it was sent.
type Runtime struct {
	Root string
	Sent []string
}

func (r *Runtime) OfferSkills(_ context.Context, offer skillconfig.Offer) ([]string, error) {
	return skillconfig.Accept(r.Root, offer)
}

func (r *Runtime) SendSkill(_ context.Context, digest string, files []skillconfig.File) error {
	r.Sent = append(r.Sent, digest)
	return skillconfig.Receive(r.Root, digest, Pieces(files))
}

// Pieces is what a runtime reads files from.
func Pieces(files []skillconfig.File) func() (skillconfig.Part, error) {
	var parts []skillconfig.Part
	_ = skillconfig.Parts(files, func(p skillconfig.Part) error {
		parts = append(parts, p)
		return nil
	})
	return skillconfig.Next(parts)
}

// Deliver brings a runtime what a library has for a project.
func Deliver(t testing.TB, library, runtime, project string) *Runtime {
	t.Helper()
	r := &Runtime{Root: runtime}
	offer, _, err := skillconfig.OfferFor(library, project)
	if err != nil {
		t.Fatal(err)
	}
	missing, err := r.OfferSkills(t.Context(), offer)
	if err != nil {
		t.Fatal(err)
	}
	need := map[string]bool{}
	for _, digest := range missing {
		need[digest] = true
	}
	for _, v := range offer.Skills {
		if !need[v.Digest] {
			continue
		}
		delete(need, v.Digest)
		files, err := skillconfig.Offering(library, v)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.SendSkill(t.Context(), v.Digest, files); err != nil {
			t.Fatal(err)
		}
	}
	if missing, err = r.OfferSkills(t.Context(), offer); err != nil || len(missing) > 0 {
		t.Fatal("still missing after a delivery:", missing, err)
	}
	return r
}
