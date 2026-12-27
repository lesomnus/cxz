package skillconfig

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func skillFiles(name string) []File {
	return []File{
		{Path: "scripts/run.sh", Data: []byte("#!/bin/sh\n"), Executable: true},
		{Path: "SKILL.md", Data: []byte(matterFor(name))},
		{Path: "references/a.bin", Data: []byte{0, 1, 2, 0xff}},
	}
}

func matterFor(name string) string { return "---\nname: " + name + "\ndescription: Test.\n---\n" }

// unpack is how a source is read: looked through, chosen from, taken out.
func unpack(data []byte, dir string) ([]File, error) {
	a, err := OpenArchive(data)
	if err != nil {
		return nil, err
	}
	if dir, err = a.Choose(dir); err != nil {
		return nil, err
	}
	return a.Files(dir)
}

// The same skill packs to the same bytes whatever order its files come in,
// and back to the same files.
func TestPackIsStableAndRoundTrips(t *testing.T) {
	files := skillFiles("review")
	a, err := Pack(files)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Pack([]File{files[2], files[0], files[1]})
	if err != nil || !bytes.Equal(a, b) {
		t.Fatal("packing depends on order", err)
	}
	back, err := unpack(a, "")
	if err != nil || Digest(back) != Digest(files) {
		t.Fatal(back, err)
	}
	r, err := zip.NewReader(bytes.NewReader(a), int64(len(a)))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range r.File {
		want := fs.FileMode(0644)
		if f.Name == "scripts/run.sh" {
			want = 0755
		}
		if f.Mode() != want {
			t.Errorf("%s is packed as %v", f.Name, f.Mode())
		}
	}
}

// packed is one entry of an archive that somebody made with care.
type packed struct {
	name, body, link string
	kind             byte
	mode             fs.FileMode
}

func tarGz(t *testing.T, entries ...packed) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		kind := e.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		mode := int64(e.mode.Perm() | 0o644)
		if e.mode&fs.ModeSetuid != 0 {
			mode |= 0o4000
		}
		if kind == tar.TypeXGlobalHeader {
			if err := tw.WriteHeader(&tar.Header{Typeflag: kind, PAXRecords: map[string]string{"comment": "commit"}}); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Linkname: e.link, Typeflag: kind, Mode: mode, Size: int64(len(e.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close()); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func zipOf(t *testing.T, entries ...packed) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, e := range entries {
		h := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		h.SetMode(e.mode | 0o644)
		fw, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = fw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func paths(files []File) string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	return strings.Join(out, ",")
}

func TestASkillIsFoundInAnArchive(t *testing.T) {
	md := func(dir, name string) packed { return packed{name: dir + "SKILL.md", body: matterFor(name)} }
	for name, tc := range map[string]struct {
		data             []byte
		dir, from, files string
	}{
		"zipped as its folder":      {zipOf(t, packed{name: "review/", mode: fs.ModeDir}, md("review/", "review"), packed{name: "review/scripts/run.sh"}), "", "", "SKILL.md,scripts/run.sh"},
		"by macOS":                  {zipOf(t, md("review/", "review"), packed{name: "__MACOSX/review/._SKILL.md"}, packed{name: "review/.DS_Store"}), "", "", "SKILL.md"},
		"as it is":                  {zipOf(t, md("", "review"), packed{name: "a/b"}), "", "", "SKILL.md,a/b"},
		"the only one of several":   {zipOf(t, packed{name: "README.md"}, md("skills/review/", "review")), "", "skills/review", "SKILL.md"},
		"named":                     {zipOf(t, md("a/", "a"), md("b/", "b")), "b", "b", "SKILL.md"},
		"named by its file":         {zipOf(t, md("a/", "a"), md("b/", "b")), "./b/SKILL.md", "b", "SKILL.md"},
		"in a release":              {tarGz(t, packed{name: "pax_global_header", kind: tar.TypeXGlobalHeader}, md("repo-1/skills/a/", "a"), packed{name: "repo-1/skills/a/run.sh", mode: 0o755}, md("repo-1/skills/ab/", "ab")), "skills/a/", "skills/a", "SKILL.md,run.sh"},
		"with a link to elsewhere":  {tarGz(t, packed{name: "other/x", kind: tar.TypeSymlink, link: "/etc"}, md("s/", "s")), "", "s", "SKILL.md"},
		"with an example inside it": {zipOf(t, md("", "s"), md("examples/one/", "one")), "", "", "SKILL.md,examples/one/SKILL.md"},
	} {
		t.Run(name, func(t *testing.T) {
			a, err := OpenArchive(tc.data)
			if err != nil {
				t.Fatal(err)
			}
			dir, err := a.Choose(tc.dir)
			if err != nil || dir != tc.from {
				t.Fatalf("%q, %v", dir, err)
			}
			files, err := a.Files(dir)
			if err != nil || paths(files) != tc.files {
				t.Fatal(paths(files), err)
			}
			for _, f := range files {
				if f.Executable != (f.Path == "run.sh") {
					t.Error(f.Path, f.Executable)
				}
			}
		})
	}

	a, err := OpenArchive(zipOf(t, md("a/", "a"), packed{name: "a/x", body: "12"}, md("b/", "Not A Name"), packed{name: "c/SKILL.md", body: "# None\n"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Choose(""); !errors.Is(err, ErrChoose) {
		t.Fatal(err)
	}
	var got []string
	for _, v := range a.Skills() {
		got = append(got, fmt.Sprint(v.Path, " ", v.Name, " ", len(v.Files), " ", v.Problem != ""))
	}
	if strings.Join(got, "; ") != "a a 2 false; b Not A Name 1 true; c  1 true" {
		t.Fatal(got)
	}
}

func TestAnArchiveIsRefused(t *testing.T) {
	ok := packed{name: "SKILL.md", body: matterFor("s")}
	many := []packed{ok}
	for i := range MaxFiles {
		many = append(many, packed{name: fmt.Sprint("f", i)})
	}
	crowd := []packed{ok}
	for i := range maxEntries {
		crowd = append(crowd, packed{name: fmt.Sprint("other/", i)})
	}
	noise := make([]byte, MaxBytes+1)
	for i, x := 0, uint32(1); i < len(noise); i++ {
		x = x*1664525 + 1013904223
		noise[i] = byte(x >> 24)
	}
	encrypted := zipOf(t, ok, packed{name: "x", body: "y"})
	for at := 0; ; {
		// Both headers of each file have the flag, at 6 and at 8.
		i := bytes.Index(encrypted[at:], []byte("PK"))
		if i < 0 {
			break
		}
		at += i
		switch string(encrypted[at+2 : at+4]) {
		case "\x03\x04":
			encrypted[at+6] |= 1
		case "\x01\x02":
			encrypted[at+8] |= 1
		}
		at += 2
	}
	lying := zipOf(t, ok, packed{name: "x", body: strings.Repeat("y", 100)})
	if i := bytes.LastIndex(lying, []byte("PK\x01\x02")); true {
		lying[i+24] = 10 // the length it says it has
	}
	for why, tc := range map[string]struct {
		data []byte
		dir  string
		want string
	}{
		"a link":                      {tarGz(t, ok, packed{name: "x", kind: tar.TypeSymlink, link: "/etc/passwd"}), "", "x is a link"},
		"a link to its own":           {tarGz(t, ok, packed{name: "x", kind: tar.TypeSymlink, link: "SKILL.md"}), "", "x is a link"},
		"a hard link":                 {tarGz(t, ok, packed{name: "x", kind: tar.TypeLink, link: "SKILL.md"}), "", "x is a link"},
		"a link in a zip":             {zipOf(t, ok, packed{name: "x", mode: fs.ModeSymlink, body: "/etc/passwd"}), "", "x is a link"},
		"a SKILL.md that is a link":   {tarGz(t, packed{name: "SKILL.md", kind: tar.TypeSymlink, link: "/etc/passwd"}), "", "SKILL.md is a link"},
		"a device":                    {tarGz(t, ok, packed{name: "x", kind: tar.TypeChar}), "", "not a regular file"},
		"a block device":              {tarGz(t, ok, packed{name: "x", kind: tar.TypeBlock}), "", "not a regular file"},
		"a pipe":                      {tarGz(t, ok, packed{name: "x", kind: tar.TypeFifo}), "", "not a regular file"},
		"a pipe in a zip":             {zipOf(t, ok, packed{name: "x", mode: fs.ModeNamedPipe}), "", "not a regular file"},
		"setuid":                      {tarGz(t, ok, packed{name: "x", mode: fs.ModeSetuid | 0o755}), "", "setuid"},
		"setgid in a zip":             {zipOf(t, ok, packed{name: "x", mode: fs.ModeSetgid | 0o755}), "", "setgid"},
		"a way out":                   {tarGz(t, ok, packed{name: "../x"}), "", "must"},
		"a way out in a zip":          {zipOf(t, ok, packed{name: "a/../../x"}), "", "must"},
		"a way out of a wrapper":      {zipOf(t, packed{name: "s/SKILL.md", body: matterFor("s")}, packed{name: "s/../x"}), "", "must"},
		"a way out beside the skill":  {tarGz(t, packed{name: "s/SKILL.md", body: matterFor("s")}, packed{name: "../x"}), "s", "must"},
		"an absolute name":            {tarGz(t, ok, packed{name: "/etc/x"}), "", "must"},
		"an absolute name in a zip":   {zipOf(t, ok, packed{name: "/etc/x"}), "", "must"},
		"a name of Windows":           {zipOf(t, ok, packed{name: `..\x`}), "", "must use /"},
		"a name with a line break":    {zipOf(t, ok, packed{name: "a\nb"}), "", "not text"},
		"a name that is not UTF-8":    {zipOf(t, ok, packed{name: "a\xff"}), "", "not text"},
		"a name too long":             {zipOf(t, ok, packed{name: strings.Repeat("a", maxPath+1)}), "", "characters"},
		"a file twice":                {zipOf(t, ok, packed{name: "x"}, packed{name: "x"}), "", "twice"},
		"names that differ in case":   {zipOf(t, ok, packed{name: "x"}, packed{name: "X"}), "", "case only"},
		"too many files":              {zipOf(t, many...), "", "has 2001 files, and a skill holds at most 2000 files"},
		"too many entries":            {zipOf(t, crowd...), "", "has 20001 entries, and may have at most 20000"},
		"too many entries in a tar":   {tarGz(t, crowd...), "", "more than 20000 entries"},
		"a file too large":            {zipOf(t, ok, packed{name: "x", body: string(noise)}), "", "at most 16 MiB"},
		"a file too large in a tar":   {tarGz(t, ok, packed{name: "x", body: string(noise)}), "", "at most 16 MiB"},
		"files too large together":    {tarGz(t, ok, packed{name: "x", body: string(noise[:MaxBytes/2])}, packed{name: "y", body: string(noise[:MaxBytes/2])}), "", "at most 16 MiB"},
		"a bomb":                      {tarGz(t, ok, packed{name: "x", body: strings.Repeat("\x00", ratioFrom*2)}), "", "100 times its size"},
		"a bomb in a zip":             {zipOf(t, ok, packed{name: "x", body: strings.Repeat("\x00", ratioFrom*2)}), "", "100 times its size"},
		"a bomb beside the skill":     {tarGz(t, packed{name: "s/SKILL.md", body: matterFor("s")}, packed{name: "o/x", body: strings.Repeat("\x00", ratioFrom*2)}), "s", "100 times its size"},
		"a length that is not so":     {lying, "", "x"},
		"encrypted":                   {encrypted, "", "encrypted"},
		"a path out of it":            {zipOf(t, ok), "../b", "source path"},
		"a path without a skill":      {zipOf(t, ok), "c", "no c/SKILL.md"},
		"no skill":                    {zipOf(t, packed{name: "README.md"}), "", "no SKILL.md"},
		"nothing in it":               {zipOf(t), "", "no SKILL.md"},
		"something else":              {[]byte("hello"), "", "neither a zip"},
		"a gzip of something else":    {regz(t, "hello"), "", ""},
		"cut off":                     {tarGz(t, ok)[:40], "", ""},
		"a zip cut off":               {zipOf(t, ok)[:40], "", ""},
		"too large before it is read": {make([]byte, MaxArchive+1), "", "at most 64 MiB"},
	} {
		t.Run(why, func(t *testing.T) {
			files, err := unpack(tc.data, tc.dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%v, %v", paths(files), err)
			}
		})
	}
}

func regz(t *testing.T, body string) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	fmt.Fprint(gz, body)
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// More than any archive may expand to, at a ratio that is taken.
func TestAnArchiveIsRefusedByWhatItExpandsTo(t *testing.T) {
	b := &bounded{r: strings.NewReader(strings.Repeat("x", 1<<20)), size: MaxArchive, n: maxExpanded - 100}
	if _, err := b.Read(make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Read(make([]byte, 1)); err == nil || !strings.Contains(err.Error(), "past 256 MiB") {
		t.Fatal(err)
	}
}

func TestAnArchiveOfManySkillsIsHeldInBounds(t *testing.T) {
	// Less regular than what is refused for its ratio.
	var body strings.Builder
	for i := 0; body.Len() < maxSkillFile-64; i++ {
		fmt.Fprintf(&body, "%x\n", i*7919)
	}
	var entries []packed
	for i := range maxMatter/maxSkillFile + 2 {
		entries = append(entries, packed{name: fmt.Sprintf("s%d/SKILL.md", i), body: body.String()})
	}
	if _, err := OpenArchive(tarGz(t, entries...)); err == nil || !strings.Contains(err.Error(), "of SKILL.md files") {
		t.Fatal(err)
	}
}

// A zip of Windows does not say what is executable, so that is told as in a
// browser that is given files.
func TestScriptsInAnArchiveWithoutModes(t *testing.T) {
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, f := range skillFiles("s") {
		fw, err := w.CreateHeader(&zip.FileHeader{Name: f.Path})
		if err != nil {
			t.Fatal(err)
		}
		fw.Write(f.Data)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	files, err := unpack(buf.Bytes(), "")
	if err != nil || Digest(files) != Digest(skillFiles("s")) {
		t.Fatal(files, err)
	}
}

// A few lines of YAML can mean gigabytes.
func TestAnArchiveWhoseFrontMatterIsABomb(t *testing.T) {
	bomb := "---\na: &a [x,x,x,x,x,x,x,x,x]\n"
	for c := 'b'; c <= 'k'; c++ {
		bomb += fmt.Sprintf("%c: &%c [%s]\n", c, c, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*%c,", c-1), 9), ","))
	}
	bomb += "name: s\ndescription: *k\n---\n"
	done := make(chan error, 1)
	go func() { _, err := unpackAndCheck(zipOf(t, packed{name: "SKILL.md", body: bomb})); done <- err }()
	select {
	case err := <-done:
		// The alias is text then, as it is for Claude.
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("still reading")
	}
}

func unpackAndCheck(data []byte) (Skill, error) {
	a, err := OpenArchive(data)
	if err != nil {
		return Skill{}, err
	}
	if v := a.Skills()[0]; v.Problem != "" {
		return Skill{}, errors.New(v.Problem)
	}
	files, err := a.Files("")
	if err != nil {
		return Skill{}, err
	}
	return Check("s", files)
}

// A library from before archives, as it is on a disk.
func TestALibraryFromBeforeArchives(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(Library(root), "notes")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	files := []File{{Path: "SKILL.md", Data: []byte(matterFor("notes"))}}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), files[0].Data, 0600); err != nil {
		t.Fatal(err)
	}
	index := `{"skills":{"notes":{"id":"01a2188b-f6f9-8fb3-8007-a874daa89723","description":"Test.","digest":"` + Digest(files) + `","enabled":true,"hub":true,"created":1,"updated":2}},"activations":[{"id":"01a2188b-f6f9-8fb3-8007-a874daa89724","skill":"notes","project":"p","enabled":false,"created":1,"updated":1}]}`
	if err := os.WriteFile(filepath.Join(root, filename), []byte(index), 0600); err != nil {
		t.Fatal(err)
	}
	if failed, err := MigrateLegacy(root); err != nil || len(failed) != 0 {
		t.Fatal(failed, err)
	}
	skills, decided, err := Records(root)
	if v := skills["notes"]; err != nil || !v.Enabled || !v.Hub || v.Source != (Source{}) || v.Updated != 2 || len(decided) != 1 {
		t.Fatalf("%+v %+v %v", v, decided, err)
	}
	got, digest, err := Get(root, "notes")
	if err != nil || digest != Digest(files) {
		t.Fatal(digest, err)
	}
	// It goes out as an archive like any other, and comes back the same.
	data, err := Pack(got)
	if err != nil {
		t.Fatal(err)
	}
	if got, err = unpack(data, ""); err != nil || Digest(got) != digest {
		t.Fatal(got, err)
	}
	// Written by this version, it still says nothing of an archive.
	if _, err = SetEnabled(root, "notes", false); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(root, filename)); err != nil || strings.Contains(string(b), "source") {
		t.Fatal(string(b), err)
	}
}

func TestASkillKeepsWhereItCameFrom(t *testing.T) {
	root := t.TempDir()
	from := Source{URL: "https://example.com/s.zip", Digest: ArchiveDigest(nil), Size: 1, Path: "skills/s"}
	if _, _, err := PutFrom(root, "s", skillFiles("s"), from, Expect{New: true}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := PutFrom(root, "s", skillFiles("s"), from, Expect{New: true}); !errors.Is(err, ErrExists) {
		t.Fatal(err)
	}
	if _, _, err := PutFrom(root, "s", skillFiles("s"), from, Expect{Updated: 1}); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	if v, _, _ := Records(root); v["s"].Source != from {
		t.Fatalf("%+v", v)
	}
	// What was edited is not the archive's any more.
	if _, _, err := Put(root, "s", skillFiles("s")[:2]); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := Records(root); v["s"].Source != (Source{}) {
		t.Fatalf("%+v", v)
	}
	if ValidDigest("sha256:"+strings.Repeat("A", 64)) || ValidDigest("md5:00") || !ValidDigest(from.Digest) {
		t.Fatal("digests")
	}
}
