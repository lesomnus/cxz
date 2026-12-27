// Package skillsource reads the skill that somebody adds, out of files, an
// archive or what a URL has. It stores nothing.
package skillsource

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"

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

// Sources is where archives are read from: a request itself, a URL, and what was
// sent ahead. The zero value has no stage, and then nothing was.
type Sources struct {
	Fetcher publicfetch.Fetcher
	Stage   *Stage
	// Owner is whose archives of the stage these are, where there are several.
	Owner string
}

// open reads an archive, fetching one that is a URL. With a digest it is that
// archive or none. close is to be called once it is not read any more.
func (s Sources) open(ctx context.Context, r *api.SkillArchive, packed bool) (a *skillconfig.Archive, close func(), err error) {
	var (
		data io.ReaderAt
		size int64
		want = r.GetDigest()
	)
	close = func() {}
	defer func() {
		if err != nil {
			close()
		}
	}()
	switch {
	case want != "" && !skillconfig.ValidDigest(want):
		return nil, close, invalid(`a digest is "sha256:" and 64 lower-case hex digits`)
	case r.GetUrl() != "" && len(r.GetData()) > 0, r.GetUrl() == "" && len(r.GetData()) == 0 && want == "":
		return nil, close, invalid("a source is an archive or the URL of one")
	case len(r.GetData()) > skillconfig.MaxInline:
		return nil, close, invalid("the archive has %s, and one within a call holds at most %s; update what sent it, which then sends up to %s ahead of the call", skillconfig.SizeText(int64(len(r.GetData()))), skillconfig.SizeText(skillconfig.MaxInline), skillconfig.SizeText(skillconfig.MaxUpload))
	case len(r.GetData()) > 0:
		data, size = bytes.NewReader(r.GetData()), int64(len(r.GetData()))
	case r.GetUrl() != "":
		f, done, err := s.Stage.temp()
		if err != nil {
			return nil, close, err
		}
		close, data = done, f
		if size, err = s.Fetcher.Fetch(ctx, r.GetUrl(), f, skillconfig.MaxArchive); err != nil {
			return nil, close, err
		}
	default:
		f, err := s.Stage.open(s.Owner, want)
		if err != nil {
			return nil, close, err
		}
		close, data = func() { f.Close() }, f
		info, err := f.Stat()
		if err != nil {
			return nil, close, err
		}
		size = info.Size()
	}
	if want != "" {
		// Before anything in it is read.
		sum := sha256.New()
		if _, err := io.Copy(sum, io.NewSectionReader(data, 0, size)); err != nil {
			return nil, close, err
		}
		if got := "sha256:" + hex.EncodeToString(sum.Sum(nil)); got != want {
			return nil, close, notAsked(got, want)
		}
	}
	read := skillconfig.ReadArchive
	if packed {
		read = skillconfig.ReadPacked
	}
	if a, err = read(data, size); err != nil {
		return nil, close, invalid("%s", err)
	}
	return a, close, nil
}

// Inspect says what an archive has.
func (s Sources) Inspect(ctx context.Context, r *api.SkillArchive) (*api.SkillInspection, error) {
	a, close, err := s.open(ctx, r, false)
	if err != nil {
		return nil, err
	}
	defer close()
	return inspect(a, r)
}

// InspectData is Inspect for an archive that whoever asks has whole: r.Data, of
// as much as may be sent at all.
func InspectData(r *api.SkillArchive) (*api.SkillInspection, error) {
	if n := int64(len(r.GetData())); n > skillconfig.MaxUpload {
		return nil, invalid("%s", skillconfig.TooLongToSend(n))
	}
	a, err := skillconfig.OpenArchive(r.GetData())
	if err != nil {
		return nil, invalid("%s", err)
	}
	if want := r.GetDigest(); want != "" && want != a.Digest {
		return nil, notAsked(a.Digest, want)
	}
	return inspect(a, r)
}

func notAsked(got, want string) error {
	return status.Errorf(codes.FailedPrecondition, "the archive is not the one that was asked for: it is %s and was to be %s", got, want)
}

func inspect(a *skillconfig.Archive, r *api.SkillArchive) (*api.SkillInspection, error) {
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
func (s Sources) Contents(ctx context.Context, r *api.SkillPutInput) (name string, files []skillconfig.File, from skillconfig.Source, err error) {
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
		a, close, err := s.open(ctx, in, r.GetPacked())
		if err != nil {
			return "", nil, from, err
		}
		defer close()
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
		if !r.GetPacked() {
			from = skillconfig.Source{URL: publicfetch.Shown(in.GetUrl()), Digest: a.Digest, Size: a.Size, Path: dir}
		}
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
