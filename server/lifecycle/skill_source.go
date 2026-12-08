package lifecycle

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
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

// skillFetch is what fetches a source's URL. Swapped by tests, whose servers
// present certificates nothing else trusts.
var skillFetch = &http.Client{Timeout: 2 * time.Minute}

// skillFiles resolves a source to the skill's files, and the name its SKILL.md
// gives it when the request did not.
func skillFiles(ctx context.Context, source *pdpb.Asset, dir string) ([]*api.SkillFile, string, error) {
	var data []byte
	mediaType := ""
	switch source.WhichBody() {
	case pdpb.Asset_Embedded_case:
		data = source.GetEmbedded()
	case pdpb.Asset_Ref_case:
		var err error
		if data, mediaType, err = fetchSkill(ctx, source.GetRef()); err != nil {
			return nil, "", err
		}
	default:
		return nil, "", status.Error(codes.InvalidArgument, "a skill's source is its archive: give the bytes or a URL")
	}
	files, err := skillconfig.Unpack(data, mediaType, dir)
	if err != nil {
		return nil, "", status.Error(codes.InvalidArgument, err.Error())
	}
	name, err := skillconfig.DeclaredName(files)
	if err != nil {
		return nil, "", status.Error(codes.InvalidArgument, err.Error())
	}
	out := make([]*api.SkillFile, 0, len(files))
	for _, f := range files {
		out = append(out, &api.SkillFile{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	return out, name, nil
}

// fetchSkill reads a source's URL. Only https, and only with a digest: the
// manager follows a URL a client gave it, so it follows one that says what it
// has to answer with, and over a connection nothing between can change. A
// relative URL is some other server's, and refused.
func fetchSkill(ctx context.Context, ref *pdpb.Asset_Ref) ([]byte, string, error) {
	u, err := url.Parse(ref.GetUrl())
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, "", status.Errorf(codes.InvalidArgument, "a skill's source URL must be an absolute https URL, not %q", ref.GetUrl())
	}
	if !strings.HasPrefix(ref.GetDigest(), "sha256:") {
		return nil, "", status.Error(codes.InvalidArgument, "a skill's source URL needs its sha256 digest, as \"sha256:<hex>\"")
	}
	if ref.GetSize() > skillconfig.MaxArchive {
		return nil, "", status.Errorf(codes.InvalidArgument, "the archive is %d bytes; at most %d are taken", ref.GetSize(), skillconfig.MaxArchive)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", status.Error(codes.InvalidArgument, err.Error())
	}
	res, err := skillFetch.Do(req)
	if err != nil {
		return nil, "", status.Errorf(codes.Unavailable, "fetching the skill: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, "", status.Errorf(codes.FailedPrecondition, "fetching the skill: %s answered %s", u.Host, res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, skillconfig.MaxArchive+1))
	if err != nil {
		return nil, "", status.Errorf(codes.Unavailable, "fetching the skill: %v", err)
	}
	switch {
	case len(data) > skillconfig.MaxArchive:
		return nil, "", status.Errorf(codes.InvalidArgument, "the archive exceeds %d MiB", skillconfig.MaxArchive>>20)
	case ref.GetSize() != 0 && int64(len(data)) != ref.GetSize():
		return nil, "", status.Errorf(codes.FailedPrecondition, "the archive is %d bytes, not the %d its source says", len(data), ref.GetSize())
	case skillconfig.ArchiveDigest(data) != ref.GetDigest():
		return nil, "", status.Error(codes.FailedPrecondition, fmt.Sprintf("the archive's digest is %s, not the %s its source says", skillconfig.ArchiveDigest(data), ref.GetDigest()))
	}
	mediaType := ref.GetMediaType()
	if mediaType == "" {
		mediaType = res.Header.Get("Content-Type")
	}
	return data, mediaType, nil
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
