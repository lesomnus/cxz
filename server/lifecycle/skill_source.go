package lifecycle

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/payday/asset"
	"github.com/lesomnus/payday/pderr"
	"github.com/lesomnus/payday/pdpb"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// A skill's source is a payday.Asset: given as the archive's bytes or a URL to
// add or replace a skill, and answered as a ref to the manager's own copy. The
// manager keeps the skill as a directory, not the archive it came in, so what
// it answers with is the skill packed again (skillconfig.Pack) -- the same
// bytes for the same skill, whatever archive it arrived in.

// SkillArchivePath is where the manager serves a skill's archive, relative to
// the root it is reached at: a browser behind the gateway's connection prefix
// resolves it against that prefix.
func SkillArchivePath(name string) string { return "skill-archives/" + name + ".zip" }

// SkillArchivePrefix is the absolute path SkillArchivePath is under.
const SkillArchivePrefix = "/skill-archives/"

// skillFetch is what follows a source's absolute URL: https, to public
// addresses only (payday's asset.HTTPS). Swapped by tests, whose servers are
// on loopback and present certificates nothing else trusts.
var skillFetch asset.Opener = asset.HTTPS{}

// skillResolver reads a source. A relative ref is one this manager answered
// with -- a skill's own archive, handed back to add it again or under another
// name -- and is opened here rather than fetched; an absolute one is fetched.
// Either is held to its digest by the resolver.
func (s Layer) skillResolver() asset.Resolver {
	return asset.Resolver{Limit: skillconfig.MaxArchive, Own: asset.OpenerFunc(s.ownSkillArchive), Fetch: skillFetch}
}

func (s Layer) ownSkillArchive(ctx context.Context, ref *pdpb.Asset_Ref) (io.ReadCloser, error) {
	name, ok := strings.CutSuffix(strings.TrimPrefix(ref.GetUrl(), strings.TrimPrefix(SkillArchivePrefix, "/")), ".zip")
	if !ok || name == ref.GetUrl() || skillconfig.ValidateName(name) != nil {
		return nil, pderr.Invalidf("url", "%q is not one of this manager's skill archives", ref.GetUrl())
	}
	b, err := skillArchive(ctx, s.shared.runtime, name)
	if err != nil {
		return nil, status.Errorf(codes.FailedPrecondition, "this manager has no skill %s", name)
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

// skillFiles resolves a source to the skill's files, and the name its SKILL.md
// gives it when the request did not.
func (s Layer) skillFiles(ctx context.Context, source *pdpb.Asset, dir string) ([]*api.SkillFile, string, error) {
	data, err := s.skillResolver().Bytes(ctx, source)
	if err != nil {
		return nil, "", pderr.At("source", err)
	}
	files, err := skillconfig.Unpack(data, source.GetRef().GetMediaType(), dir)
	if err != nil {
		return nil, "", pderr.Invalidf("source", "%s", err)
	}
	name, err := skillconfig.DeclaredName(files)
	if err != nil {
		return nil, "", pderr.Invalidf("source", "%s", err)
	}
	out := make([]*api.SkillFile, 0, len(files))
	for _, f := range files {
		out = append(out, &api.SkillFile{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	return out, name, nil
}

// skillSource is what a skill answers as its source: a ref to the archive this
// manager serves. A record from before archives were kept has none until the
// manager next starts and stamps it.
func skillSource(r *api.SkillRecord) *pdpb.Asset {
	if r.ArchiveDigest == "" {
		return nil
	}
	return pdpb.Asset_builder{Ref: pdpb.Asset_Ref_builder{
		Url: SkillArchivePath(r.Name), Digest: r.ArchiveDigest, Size: r.ArchiveSize, MediaType: skillconfig.MediaZip,
	}.Build()}.Build()
}

// skillArchive is a stored skill packed, as its source refers to it.
func skillArchive(ctx context.Context, runtime Runtime, name string) ([]byte, error) {
	v, err := runtime.GetSkill(ctx, &api.SkillGetInput{Name: name})
	if err != nil {
		return nil, err
	}
	files := make([]skillconfig.File, 0, len(v.Files))
	for _, f := range v.Files {
		files = append(files, skillconfig.File{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	return skillconfig.Pack(files)
}

// SkillArchives serves what a skill's source refers to: GET skill-archives/NAME.zip,
// relative to whatever root the manager is reached at, answered by Download.
func SkillArchives(skills resource.SkillServiceServer) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		name, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, SkillArchivePrefix), ".zip")
		if !ok || skillconfig.ValidateName(name) != nil {
			http.NotFound(w, r)
			return
		}
		v, err := skills.Download(r.Context(), resource.SkillRef_builder{Name: &name}.Build())
		if err != nil {
			code := http.StatusInternalServerError
			if status.Code(err) == codes.NotFound {
				code = http.StatusNotFound
			}
			http.Error(w, status.Convert(err).Message(), code)
			return
		}
		b := v.GetEmbedded()
		w.Header().Set("Content-Type", skillconfig.MediaZip)
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		w.Header().Set("ETag", `"`+skillconfig.ArchiveDigest(b)+`"`)
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.zip"`)
		if r.Method == http.MethodGet {
			_, _ = w.Write(b)
		}
	})
}
