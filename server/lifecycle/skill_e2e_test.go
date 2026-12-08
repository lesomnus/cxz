package lifecycle

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/transport"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

// What a CLI does, end to end over real connections: a directory goes up as a
// zip through the resource client, comes back down through Download, and the
// archive the skill's source names is served on the manager's Connect socket
// beside its RPCs.
func TestSkillThroughTheClientAndTheSocket(t *testing.T) {
	ctx := context.Background()
	_, layer := skillStack(t)

	g := grpc.NewServer()
	resource.RegisterServer(g, layer)
	lis := bufconn.Listen(1 << 20)
	go g.Serve(lis)
	defer g.Stop()
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return lis.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	client := resourceclient.New(conn)

	var files []*api.SkillFile
	for _, f := range testSkillFiles("review") {
		files = append(files, &api.SkillFile{Path: f.Path, Data: f.Data, Executable: f.Executable})
	}
	put, err := client.PutSkill(ctx, &api.SkillPutInput{Name: "review", Files: files})
	if err != nil || !put.Created || put.Skill.ArchiveDigest == "" {
		t.Fatal(put, err)
	}
	if put, err = client.PutSkill(ctx, &api.SkillPutInput{Name: "review", Files: files[:1]}); err != nil || put.Created {
		t.Fatal("a second put did not replace:", put, err)
	}
	got, err := client.GetSkill(ctx, &api.SkillGetInput{Name: "review"})
	if err != nil || len(got.Files) != 1 || got.Digest != put.Skill.Digest {
		t.Fatal(got, err)
	}

	root, err := os.MkdirTemp("", "cxz-sk")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	if err := os.MkdirAll(filepath.Join(root, "run"), 0o700); err != nil {
		t.Fatal(err)
	}
	raw := http.NewServeMux()
	raw.Handle(SkillArchivePrefix, SkillArchives(layer.Skill()))
	stop, err := transport.StartConnect(ctx, root, g, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	web := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", transport.ConnectSocket(root))
	}}}
	res, err := web.Get("http://manager/" + SkillArchivePath("review"))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK || skillconfig.ArchiveDigest(body) != put.Skill.ArchiveDigest {
		t.Fatal(res.Status, len(body))
	}
}
