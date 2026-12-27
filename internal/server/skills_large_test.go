package server

import (
	"bytes"
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/resourceclient"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/workspace"
	"github.com/lesomnus/cxz/resource"
	"github.com/lesomnus/cxz/server/lifecycle"
	"github.com/lesomnus/payday/config"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

var _ skillconfig.Receiver = (*Server)(nil)
var _ skillconfig.Deliverer = (*resourceclient.Client)(nil)

func noise(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

func largeSkill(t *testing.T, name string, size int) []*api.SkillFile {
	head := []byte("---\nname: " + name + "\ndescription: d\n---\n")
	return []*api.SkillFile{
		{Path: "SKILL.md", Data: head}, {Path: "assets/big", Data: noise(t, size-len(head)-4)}, {Path: "run.sh", Data: []byte("#!/b"), Executable: true},
	}
}

// managerOf is an installation's library over gRPC, as a client reaches it. In
// an older one the services answer only what without lists as missing.
func managerOf(t *testing.T, without ...string) (*resourceclient.Client, string) {
	t.Helper()
	root, err := os.MkdirTemp("", "cxz-lib-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	db, _, err := (config.DbConfig{Driver: "sqlite3", Dsn: "file:" + filepath.Join(root, "manager.db") + "?_pragma=foreign_keys(1)", MaxOpenConns: 1}).Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m, err := workspace.New(db, root)
	if err != nil {
		t.Fatal(err)
	}
	stack, err := lifecycle.Build(t.Context(), db, &Server{root: root, manager: m}, nil, lifecycle.Options{Manager: true})
	if err != nil {
		t.Fatal(err)
	}
	missing := func(method string) error {
		for _, name := range without {
			if method == name {
				return status.Error(codes.Unimplemented, "unknown method")
			}
		}
		return nil
	}
	// The size a Manager takes; see internal/transport.
	g := grpc.NewServer(grpc.MaxRecvMsgSize(8<<20), grpc.MaxSendMsgSize(20<<20),
		grpc.UnaryInterceptor(func(ctx context.Context, r any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			if err := missing(info.FullMethod); err != nil {
				return nil, err
			}
			return next(ctx, r)
		}),
		grpc.StreamInterceptor(func(srv any, s grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
			if err := missing(info.FullMethod); err != nil {
				return err
			}
			return next(srv, s)
		}))
	resource.RegisterServer(g, stack)
	socket := filepath.Join(root, "m.sock")
	listener, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	go g.Serve(listener)
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient("unix://"+socket, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(24<<20)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return resourceclient.New(conn), root
}

// The largest skill there may be goes in as files, comes back, and is replaced.
// No message has it whole on the way in.
func TestALargeSkillIsStored(t *testing.T) {
	c, _ := managerOf(t)
	files := largeSkill(t, "big", skillconfig.MaxBytes)
	out, err := c.PutSkill(t.Context(), &api.SkillPutInput{Name: "big", Files: files})
	if err != nil || !out.Created || out.Skill.Source != nil {
		t.Fatal(out, err)
	}
	back, err := c.GetSkill(t.Context(), &api.SkillGetInput{Name: "big"})
	if err != nil || len(back.Files) != 3 || back.Digest != out.Skill.Digest {
		t.Fatal(len(back.GetFiles()), err)
	}
	for i, f := range back.Files {
		if want := files[i]; f.Path != want.Path || f.Executable != want.Executable || !bytes.Equal(f.Data, want.Data) {
			t.Fatal(f.Path)
		}
	}
	files[1].Data[0]++
	if again, err := c.PutSkill(t.Context(), &api.SkillPutInput{Name: "big", Files: files}); err != nil || again.Created || again.Skill.Digest == out.Skill.Digest {
		t.Fatal(again, err)
	}
	files[1].Data = append(files[1].Data, 0)
	if _, err = c.PutSkill(t.Context(), &api.SkillPutInput{Name: "big", Files: files}); status.Code(err) != codes.InvalidArgument || !strings.Contains(err.Error(), "16777217 bytes, and a skill holds at most 16 MiB") {
		t.Fatal(err)
	}
	many := []*api.SkillFile{files[0]}
	many[0].Data = []byte("---\nname: many\ndescription: d\n---\n")
	for i := range skillconfig.MaxFiles - 1 {
		many = append(many, &api.SkillFile{Path: fmt.Sprint("f/", i)})
	}
	if _, err = c.PutSkill(t.Context(), &api.SkillPutInput{Name: "many", Files: many}); err != nil {
		t.Fatal(err)
	}
	if _, err = c.PutSkill(t.Context(), &api.SkillPutInput{Name: "many", Files: append(many, &api.SkillFile{Path: "x"})}); err == nil || !strings.Contains(err.Error(), "2001 files") {
		t.Fatal(err)
	}
}

func TestALargeArchiveIsStored(t *testing.T) {
	c, root := managerOf(t)
	var files []skillconfig.File
	for _, name := range []string{"one", "two", "three"} {
		for _, f := range largeSkill(t, name, 10<<20) {
			files = append(files, skillconfig.File{Path: name + "/" + f.Path, Data: f.Data, Executable: f.Executable})
		}
	}
	data, err := skillconfig.Pack(files)
	if err != nil {
		t.Fatal(err)
	}
	found, err := c.InspectSkill(t.Context(), &api.SkillArchive{Data: data, Path: "two"})
	if err != nil || len(found.Skills) != 3 || found.Chosen.GetName() != "two" {
		t.Fatal(found, err)
	}
	out, err := c.PutSkill(t.Context(), &api.SkillPutInput{Name: "two", Archive: &api.SkillArchive{Data: data, Path: "two"}, Digest: found.Chosen.Digest})
	if err != nil || out.Skill.Source.GetDigest() != skillconfig.ArchiveDigest(data) || out.Skill.Source.GetSize() != int64(len(data)) || out.Skill.Source.GetPath() != "two" {
		t.Fatal(out, err)
	}
	if waiting, err := os.ReadDir(filepath.Join(root, "skill-uploads")); err != nil || len(waiting) != 1 {
		t.Fatal("the same archive is there more than once:", len(waiting), err)
	}
	if _, err = c.InspectSkill(t.Context(), &api.SkillArchive{Data: make([]byte, skillconfig.MaxUpload+1)}); err == nil || !strings.Contains(err.Error(), "33554433 bytes") {
		t.Fatal(err)
	}
}

// A Manager from before Upload is told to be updated, once a skill is more than
// it took anyway.
func TestAnOlderManagerTakesWhatItTook(t *testing.T) {
	c, _ := managerOf(t, resource.SkillService_Upload_FullMethodName)
	if _, err := c.PutSkill(t.Context(), &api.SkillPutInput{Name: "big", Files: largeSkill(t, "big", skillconfig.InlineBytes)}); err != nil {
		t.Fatal(err)
	}
	for _, r := range []*api.SkillPutInput{
		{Name: "more", Files: largeSkill(t, "more", skillconfig.InlineBytes+1)},
		{Name: "more", Archive: &api.SkillArchive{Data: make([]byte, skillconfig.MaxInline+1)}},
	} {
		if _, err := c.PutSkill(t.Context(), r); status.Code(err) != codes.FailedPrecondition || !strings.Contains(err.Error(), "too old for a skill this large") || !strings.Contains(err.Error(), "update it") {
			t.Fatal(err)
		}
	}
}

// Delivery to a real runtime, over the connection a Manager has to one.
func TestARuntimeIsDeliveredLargeSkills(t *testing.T) {
	t.Setenv("CXZ_PROJECT_ID", "")
	t.Setenv("CXZ_OWNER", "")
	root, err := os.MkdirTemp("", "cxz-rt-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	c := resourceclient.New(runServer(t, root))
	files := []skillconfig.File{{Path: "SKILL.md", Data: []byte("---\nname: big\ndescription: d\n---\n")}, {Path: "a", Data: noise(t, skillconfig.MaxBytes-100)}, {Path: "empty"}, {Path: "run.sh", Data: []byte("x"), Executable: true}}
	digest := skillconfig.Digest(files)
	offer := skillconfig.Offer{Skills: []skillconfig.Offered{{Name: "big", Digest: digest}}, Plan: []byte(`{"default":["big"]}`)}
	missing, err := c.OfferSkills(t.Context(), offer)
	if err != nil || len(missing) != 1 || missing[0] != digest {
		t.Fatal(missing, err)
	}
	if err = c.SendSkill(t.Context(), skillconfig.Digest(files[:1]), files); err == nil || !strings.Contains(err.Error(), "did not arrive as it was sent") {
		t.Fatal(err)
	}
	if err = c.SendSkill(t.Context(), digest, files); err != nil {
		t.Fatal(err)
	}
	if missing, err = c.OfferSkills(t.Context(), offer); err != nil || len(missing) > 0 {
		t.Fatal(missing, err)
	}
	dir := filepath.Join(t.TempDir(), "c")
	if n, err := skillconfig.ApplyRuntime(root, "s", dir); err != nil || n != 4 {
		t.Fatal(n, err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "skills", "big", "a"))
	if err != nil || !bytes.Equal(got, files[1].Data) {
		t.Fatal(len(got), err)
	}
	if err = c.SendSkill(t.Context(), digest, append(files, skillconfig.File{Path: "z", Data: make([]byte, 100)})); err == nil || !strings.Contains(err.Error(), "at most 16 MiB") {
		t.Fatal(err)
	}
}

// A manager is no place to deliver to.
func TestAManagerIsNotDeliveredSkills(t *testing.T) {
	s := &Server{root: t.TempDir(), manager: &workspace.Manager{}}
	if _, err := s.OfferSkills(t.Context(), skillconfig.Offer{}); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if err := s.ReceiveSkill(t.Context(), skillconfig.Digest(nil), nil); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
}
