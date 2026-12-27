package webui

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/resource"
)

func noise(t *testing.T, n int) []byte {
	t.Helper()
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	return b
}

// upload is a body of size bytes made while it is read. It says how much of the
// heap was in use at most, which is how a copy of all of it is found out.
type upload struct {
	size, sent int64
	// framed sends messages as a page does, and not the bytes alone.
	framed bool
	left   []byte
	next   int64
	peak   uint64
}

func (u *upload) Read(b []byte) (int, error) {
	if len(u.left) == 0 {
		if u.sent == u.size {
			return 0, io.EOF
		}
		n := min(u.size-u.sent, 256<<10)
		u.left = make([]byte, n)
		if u.framed {
			m := resource.SkillUpload_builder{Data: u.left}
			if u.sent == 0 {
				m.Size = &u.size
			}
			raw, err := proto.Marshal(m.Build())
			if err != nil {
				return 0, err
			}
			u.left = append(binary.BigEndian.AppendUint32([]byte{0}, uint32(len(raw))), raw...)
		}
		if u.sent += n; u.sent >= u.next {
			u.next += 4 << 20
			var m runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&m)
			u.peak = max(u.peak, m.HeapAlloc)
		}
	}
	n := copy(b, u.left)
	u.left = u.left[n:]
	return n, nil
}

func (f skillsHub) send(path string, body io.Reader, length int64, session, origin, kind string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, identityOrigin+path, body)
	r.ContentLength = length
	r.Header.Set("Content-Type", kind)
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if strings.Contains(kind, "connect") {
		r.Header.Set("Connect-Protocol-Version", "1")
	}
	if session != "" {
		r.AddCookie(&http.Cookie{Name: cookieName, Value: session})
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, r)
	return w
}

func heap() uint64 {
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// answered are the messages of a Connect answer, and what its end says.
func answered(t *testing.T, b []byte) (messages [][]byte, end string) {
	t.Helper()
	for len(b) >= 5 {
		n := int(binary.BigEndian.Uint32(b[1:]))
		if b[0]&2 != 0 {
			end = string(b[5 : 5+n])
		} else {
			messages = append(messages, b[5:5+n])
		}
		b = b[5+n:]
	}
	if len(b) > 0 {
		t.Fatalf("%q", b)
	}
	return messages, end
}

const (
	octets = "application/octet-stream"
	pieces = "application/connect+proto"
)

// To the hub, and through it to a node, an archive goes to disk as it comes.
func TestALargeUploadIsNotHeldInMemory(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	f.attach(t, box)
	f.put(t, f.alice, "review", "one", true)
	f.waitSkill(t, f.alice, "review", box, "synced")
	const room = 12 << 20
	node := "/c/" + box.id + resource.SkillService_Upload_FullMethodName

	before := heap()
	u := &upload{size: skillconfig.MaxUpload}
	w := f.send(skillArchivesPath, u, u.size, f.alice, identityOrigin, octets)
	var got struct {
		Digest string `json:"digest"`
		Size   int64  `json:"size"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || got.Size != u.size || !skillconfig.ValidDigest(got.Digest) {
		t.Fatal(w.Code, w.Body, err)
	}
	if u.peak > before+room {
		t.Fatalf("the hub had %d MiB more in memory", (u.peak-before)>>20)
	}

	before = heap()
	u = &upload{size: skillconfig.MaxUpload, framed: true}
	w = f.send(node, u, -1, f.alice, identityOrigin, pieces)
	messages, end := answered(t, w.Body.Bytes())
	source := &resource.SkillSource{}
	if w.Code != 200 || len(messages) != 1 || proto.Unmarshal(messages[0], source) != nil || source.GetRef().GetDigest() != got.Digest || strings.Contains(end, "error") {
		t.Fatal(w.Code, len(messages), end)
	}
	// Four connections have windows of their own on the way, all of them in this
	// process: together less than the archive, and as much for a longer one.
	if u.peak > before+26<<20 {
		t.Fatalf("on the way to the node there were %d MiB more in memory", (u.peak-before)>>20)
	}

	// A byte more is refused by what it says it is, not after it was all taken.
	u = &upload{size: skillconfig.MaxUpload + 1}
	if w = f.send(skillArchivesPath, u, u.size, f.alice, identityOrigin, octets); w.Code != http.StatusRequestEntityTooLarge || !strings.Contains(w.Body.String(), "33554433 bytes, and one that is sent holds at most 32 MiB") || u.sent > 0 {
		t.Fatal(w.Code, w.Body, u.sent)
	}
	u = &upload{size: skillconfig.MaxUpload + 1, framed: true}
	w = f.send(node, u, -1, f.alice, identityOrigin, pieces)
	if _, end = answered(t, w.Body.Bytes()); !strings.Contains(end, "invalid_argument") || !strings.Contains(end, "33554433 bytes, and one that is sent holds at most 32 MiB") {
		t.Fatal(w.Code, end)
	}
	// One that lies about it is cut off by the bytes there are.
	u = &upload{size: 2 * skillconfig.MaxUpload}
	if w = f.send(skillArchivesPath, u, skillconfig.MaxUpload, f.alice, identityOrigin, octets); w.Code != 400 {
		t.Fatal(w.Code, w.Body)
	}
}

func TestWhoMayUploadASkill(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	f.attach(t, box)
	data, err := skillconfig.Pack(skillOf("x", "d"))
	if err != nil {
		t.Fatal(err)
	}
	node := "/c/" + box.id + resource.SkillService_Upload_FullMethodName
	size := int64(len(data))
	for _, tc := range []struct {
		name, path, session, origin, kind string
		length                            int64
		code                              int
	}{
		{"signed out", skillArchivesPath, "", identityOrigin, octets, size, 401},
		{"another origin", skillArchivesPath, f.alice, "https://elsewhere.test", octets, size, 403},
		{"no origin", skillArchivesPath, f.alice, "", octets, size, 403},
		{"no length", skillArchivesPath, f.alice, identityOrigin, octets, -1, 411},
		{"to a node, signed out", node, "", identityOrigin, pieces, size, 401},
		{"to a node, another origin", node, f.alice, "https://elsewhere.test", pieces, size, 403},
		{"to a node, no origin", node, f.alice, "", pieces, size, 403},
		{"to a node of another", node, f.bob, identityOrigin, pieces, size, 403},
	} {
		if w := f.send(tc.path, bytes.NewReader(data), tc.length, tc.session, tc.origin, tc.kind); w.Code != tc.code {
			t.Errorf("%s: %d %s, want %d", tc.name, w.Code, w.Body, tc.code)
		}
	}
	if w := f.send(skillArchivesPath, bytes.NewReader(data), size, f.alice, identityOrigin, octets); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	body := fmt.Sprintf(`{"digest":%q}`, skillconfig.ArchiveDigest(data))
	for session, code := range map[string]int{f.bob: 409, f.root: 409, f.alice: 200} {
		if w := f.ask("POST", skillArchivesPath, body, session); w.Code != code {
			t.Errorf("looked at by another: %d %s, want %d", w.Code, w.Body, code)
		}
	}
	if w := f.ask("PUT", "/hub/skills/x", body, f.bob); w.Code != 409 || !strings.Contains(w.Body.String(), "send it again") {
		t.Fatal(w.Code, w.Body)
	}
}

func largeSkill(t *testing.T, name string, size int) []skillconfig.File {
	return append(skillOf(name, "d"), skillconfig.File{Path: "A", Data: []byte("1")}, skillconfig.File{Path: "a", Data: noise(t, size)})
}

// keep has the hub keep files as a page sends them when they are many.
func (f skillsHub) keep(t *testing.T, name string, files []skillconfig.File) {
	t.Helper()
	data, err := skillconfig.Pack(files)
	if err != nil {
		t.Fatal(err)
	}
	if w := f.send(skillArchivesPath, bytes.NewReader(data), int64(len(data)), f.alice, identityOrigin, octets); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := f.ask("PUT", "/hub/skills/"+name, fmt.Sprintf(`{"digest":%q,"packed":true,"enabled":true}`, skillconfig.ArchiveDigest(data)), f.alice); w.Code != 204 {
		t.Fatal(w.Code, w.Body)
	}
}

func TestALargeSkillIsBroughtToANode(t *testing.T) {
	f := newSkillsHub(t)
	box, old := f.machine(t, f.alice, "box"), f.machine(t, f.alice, "old")
	old.skills.set(func(s *nodeSkills) { s.stage = nil })
	files := largeSkill(t, "big", 15<<20)
	f.keep(t, "big", files)
	f.put(t, f.alice, "small", "one", true)
	f.attach(t, box)
	f.attach(t, old)
	f.waitSkill(t, f.alice, "big", box, "synced")
	got, digest, err := skillconfig.Get(box.skills.root, "big")
	if err != nil || digest != skillconfig.Digest(files) || len(got) != len(files) {
		t.Fatal(len(got), err)
	}
	if i := slices.IndexFunc(got, func(f skillconfig.File) bool { return f.Path == "scripts/run.sh" }); i < 0 || !got[i].Executable {
		t.Fatal("the script is not one at the node")
	}
	if all, _, _ := skillconfig.Records(box.skills.root); all["big"].Source != (skillconfig.Source{}) {
		t.Fatal("how it was carried is taken for where it is from", all["big"].Source)
	}

	// The node that is too old for it says so for that one, and has the others.
	if v := f.waitSkill(t, f.alice, "big", old, "failed"); !strings.Contains(v.Error, "too old for a skill this large") || !strings.Contains(v.Error, "Update it") {
		t.Fatal(v)
	}
	f.waitSkill(t, f.alice, "small", old, "synced")

	// Changed, it is replaced the same way.
	files[3].Data[0]++
	f.keep(t, "big", files)
	f.waitSkill(t, f.alice, "big", box, "synced")
	if _, digest, _ = skillconfig.Get(box.skills.root, "big"); digest != skillconfig.Digest(files) {
		t.Fatal("the node has the skill as it was")
	}
}

// The node looks for itself, whatever the hub says that it sends.
func TestANodeChecksALargeSkill(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	files := largeSkill(t, "big", 3<<20)
	f.keep(t, "big", files)
	other, err := skillconfig.Pack(largeSkill(t, "big", 3<<20))
	if err != nil {
		t.Fatal(err)
	}
	box.skills.set(func(s *nodeSkills) {
		if _, err := s.stage.Put("", int64(len(other)), bytes.NewReader(other)); err != nil {
			t.Fatal(err)
		}
	})
	box.skills.garble = func(r *api.SkillPutInput) { r.Archive.Digest = skillconfig.ArchiveDigest(other) }
	f.attach(t, box)
	if got := f.waitSkill(t, f.alice, "big", box, "failed"); !strings.Contains(got.Error, "did not arrive as it was sent") {
		t.Fatal(got)
	}
	box.holds(t, map[string]string{})
}

func TestALargeSkillOfANodeIsAdopted(t *testing.T) {
	f := newSkillsHub(t)
	box := f.machine(t, f.alice, "box")
	files := append(skillOf("big", "d"), skillconfig.File{Path: "a", Data: noise(t, skillconfig.MaxBytes-1024)})
	box.skills.set(func(s *nodeSkills) {
		if _, _, err := skillconfig.Put(s.root, "big", files); err != nil {
			t.Fatal(err)
		}
	})
	f.put(t, f.alice, "small", "one", true)
	f.attach(t, box)
	f.waitSkill(t, f.alice, "small", box, "synced")
	if w := f.ask("POST", "/hub/skills/big/adopt", `{"node":"`+box.id+`"}`, f.alice); w.Code != 204 {
		t.Fatal(w.Code, w.Body)
	}
	w := f.get("/hub/skills/big/archive", f.alice)
	want, _ := skillconfig.Pack(files)
	if w.Code != 200 || skillconfig.ArchiveDigest(w.Body.Bytes()) != skillconfig.ArchiveDigest(want) {
		t.Fatal(w.Code)
	}
}

func TestTheHubHoldsASkillToTheLimits(t *testing.T) {
	f := newSkillsHub(t)
	over := func(name string, files []skillconfig.File, want string) {
		t.Helper()
		data, err := skillconfig.Pack(files)
		if err != nil {
			t.Fatal(err)
		}
		if w := f.send(skillArchivesPath, bytes.NewReader(data), int64(len(data)), f.alice, identityOrigin, octets); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		if w := f.ask("PUT", "/hub/skills/"+name, fmt.Sprintf(`{"digest":%q,"packed":true}`, skillconfig.ArchiveDigest(data)), f.alice); w.Code != 400 || !strings.Contains(w.Body.String(), want) {
			t.Fatal(w.Code, w.Body)
		}
	}
	files := skillOf("x", "d")
	used := len(files[0].Data) + len(files[1].Data)
	over("x", append(files, skillconfig.File{Path: "a", Data: noise(t, skillconfig.MaxBytes-used+1)}), "16777217 bytes, and a skill holds at most 16 MiB")
	for i := len(files); i <= skillconfig.MaxFiles; i++ {
		files = append(files, skillconfig.File{Path: fmt.Sprint("f/", i)})
	}
	over("x", files, "2001 files, and a skill holds at most 2000 files")
}
