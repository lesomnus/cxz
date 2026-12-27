// Package skillsource reads the skill that somebody adds, out of files, an
// archive or what a URL has. It stores nothing.
package skillsource

import (
	"context"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/claudematter"
	"github.com/lesomnus/cxz/internal/publicfetch"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
)

func invalid(format string, args ...any) error {
	return status.Errorf(codes.InvalidArgument, format, args...)
}

// Open reads an archive, fetching one that is a URL. With a digest it is that
// archive or none.
func Open(ctx context.Context, f publicfetch.Fetcher, r *api.SkillArchive) (*skillconfig.Archive, error) {
	data := r.GetData()
	switch {
	case (r.GetUrl() == "") == (len(data) == 0):
		return nil, invalid("a source is an archive or the URL of one")
	case r.GetDigest() != "" && !skillconfig.ValidDigest(r.GetDigest()):
		return nil, invalid(`a digest is "sha256:" and 64 lower-case hex digits`)
	case len(data) > skillconfig.MaxUpload:
		return nil, invalid("an archive that is sent holds at most %d MiB; add it from a URL, or unpack it and add the skill's directory", skillconfig.MaxUpload>>20)
	case r.GetUrl() != "":
		var err error
		if data, err = f.Get(ctx, r.GetUrl(), skillconfig.MaxArchive); err != nil {
			return nil, err
		}
	}
	// Before anything in it is read.
	if got := skillconfig.ArchiveDigest(data); r.GetDigest() != "" && got != r.GetDigest() {
		return nil, status.Errorf(codes.FailedPrecondition, "the archive is not the one that was asked for: it is %s and was to be %s", got, r.GetDigest())
	}
	a, err := skillconfig.OpenArchive(data)
	if err != nil {
		return nil, invalid("%s", err)
	}
	return a, nil
}

// Inspect says what an archive has.
func Inspect(ctx context.Context, f publicfetch.Fetcher, r *api.SkillArchive) (*api.SkillInspection, error) {
	a, err := Open(ctx, f, r)
	if err != nil {
		return nil, err
	}
	out := &api.SkillInspection{Source: &api.SkillArchive{Url: publicfetch.Shown(r.GetUrl()), Digest: a.Digest, Size: a.Size, Path: r.GetPath()}}
	for _, v := range a.Skills() {
		out.Skills = append(out.Skills, found(v))
	}
	dir, err := a.Choose(r.GetPath())
	if errors.Is(err, skillconfig.ErrChoose) {
		return out, nil
	}
	if err != nil {
		return nil, invalid("%s", err)
	}
	out.Source.Path = dir
	chosen := &api.SkillFound{Path: dir}
	for _, v := range out.Skills {
		if v.Path == dir {
			chosen = v
		}
	}
	out.Chosen = chosen
	files, err := a.Files(dir)
	if err != nil {
		if chosen.Problem == "" {
			chosen.Problem = err.Error()
		}
		return out, nil
	}
	chosen.Files = nil
	for _, v := range files {
		chosen.Files = append(chosen.Files, &api.SkillFileInfo{Path: v.Path, Size: int64(len(v.Data)), Executable: v.Executable})
		if v.Path == "SKILL.md" {
			_, chosen.Dropped = claudematter.Filter("skills/x/SKILL.md", v.Data)
		}
	}
	chosen.Digest = skillconfig.Digest(files)
	if chosen.Name == "" {
		chosen.Name, _ = skillconfig.DeclaredName(files)
	}
	if _, err = skillconfig.Check(chosen.Name, files); err != nil && chosen.Problem == "" {
		chosen.Problem = err.Error()
	}
	return out, nil
}

func found(v skillconfig.Found) *api.SkillFound {
	out := &api.SkillFound{Path: v.Path, Name: v.Name, Description: v.Description, Problem: v.Problem}
	for _, f := range v.Files {
		out.Files = append(out.Files, &api.SkillFileInfo{Path: f.Path, Size: f.Size, Executable: f.Executable})
	}
	return out
}

// Contents reads what a skill is to hold, and checks all that can be checked
// before it is stored.
func Contents(ctx context.Context, f publicfetch.Fetcher, r *api.SkillPutInput) (name string, files []skillconfig.File, from skillconfig.Source, err error) {
	name = r.GetName()
	for _, v := range r.GetFiles() {
		files = append(files, skillconfig.File{Path: v.Path, Data: v.Data, Executable: v.Executable})
	}
	if in := r.GetArchive(); in != nil {
		if len(files) > 0 {
			return "", nil, from, invalid("a skill is stored from files or from an archive, not both")
		}
		if in.GetUrl() != "" && in.GetDigest() == "" {
			return "", nil, from, invalid("a URL needs the digest of the archive that was looked at; inspect it first")
		}
		a, err := Open(ctx, f, in)
		if err != nil {
			return "", nil, from, err
		}
		dir, err := a.Choose(in.GetPath())
		if err == nil {
			files, err = a.Files(dir)
		}
		if err == nil && name == "" {
			name, err = skillconfig.DeclaredName(files)
		}
		if err != nil {
			return "", nil, from, invalid("%s", err)
		}
		from = skillconfig.Source{URL: publicfetch.Shown(in.GetUrl()), Digest: a.Digest, Size: a.Size, Path: dir}
	}
	if _, err = skillconfig.Check(name, files); err != nil {
		return "", nil, from, invalid("%s", err)
	}
	if got := skillconfig.Digest(files); r.GetDigest() != "" && got != r.GetDigest() {
		return "", nil, from, status.Errorf(codes.FailedPrecondition, "%s did not arrive as it was sent: it is %s and was to be %s", name, got, r.GetDigest())
	}
	return name, files, from, nil
}

// Of is a skill's source as it is told, nil for none.
func Of(v skillconfig.Source) *api.SkillArchive {
	if v == (skillconfig.Source{}) {
		return nil
	}
	return &api.SkillArchive{Url: v.URL, Digest: v.Digest, Size: v.Size, Path: v.Path}
}

// Ref is a source as a skill answers with it, nil for none.
func Ref(r *api.SkillArchive) *resource.SkillSource {
	if r == nil {
		return nil
	}
	return resource.SkillSource_builder{Ref: resource.SkillSource_Ref_builder{Url: r.Url, Digest: r.Digest, Size: r.Size}.Build()}.Build()
}

// Message is what was found in an archive as a client is told of it.
func Message(v *api.SkillInspection) *resource.SkillInspection {
	out := resource.SkillInspection_builder{Source: Ref(v.Source)}
	for _, e := range v.Skills {
		out.Skills = append(out.Skills, entry(e))
	}
	if v.Chosen != nil {
		out.Chosen = entry(v.Chosen)
	}
	return out.Build()
}

func entry(v *api.SkillFound) *resource.SkillInspection_Entry {
	out := resource.SkillInspection_Entry_builder{Path: &v.Path, Name: &v.Name, Desc: &v.Description, Problem: &v.Problem, Digest: &v.Digest, Dropped: v.Dropped}
	for _, f := range v.Files {
		out.Files = append(out.Files, resource.SkillInspection_File_builder{Path: &f.Path, Size: &f.Size, Executable: &f.Executable}.Build())
	}
	return out.Build()
}
