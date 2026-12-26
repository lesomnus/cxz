package skillconfig

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io/fs"
	"strings"
	"testing"
)

func skillFiles(name string) []File {
	return []File{
		{Path: "scripts/run.sh", Data: []byte("#!/bin/sh\n"), Executable: true},
		{Path: "SKILL.md", Data: []byte("---\nname: " + name + "\ndescription: Test.\n---\n")},
		{Path: "references/a.bin", Data: []byte{0, 1, 2, 0xff}},
	}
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
	back, err := Unpack(a, MediaZip, "")
	if err != nil || Digest(back) != Digest(files) {
		t.Fatal(back, err)
	}
}

type tarEntry struct {
	name, link string
	kind       byte
	mode       int64
	body       string
}

func tarGz(t *testing.T, entries ...tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		kind := e.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		if err := tw.WriteHeader(&tar.Header{Name: e.name, Linkname: e.link, Typeflag: kind, Mode: e.mode | 0o644, Size: int64(len(e.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(e.body)); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func zipOf(t *testing.T, names ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, n := range names {
		h := &zip.FileHeader{Name: n}
		h.SetMode(0o644)
		if strings.HasSuffix(n, "/") {
			h.SetMode(fs.ModeDir | 0o755)
		}
		fw, err := w.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(n, "/") {
			fw.Write([]byte("x"))
		}
	}
	w.Close()
	return buf.Bytes()
}

func paths(files []File) string {
	var out []string
	for _, f := range files {
		out = append(out, f.Path)
	}
	return strings.Join(out, ",")
}

func TestUnpack(t *testing.T) {
	// A skill zipped as its folder is read from inside the folder.
	got, err := Unpack(zipOf(t, "review/", "review/SKILL.md", "review/scripts/run.sh"), "", "")
	if err != nil || paths(got) != "SKILL.md,scripts/run.sh" {
		t.Fatal(paths(got), err)
	}
	// Not when something sits beside it: then the root is the root.
	got, err = Unpack(zipOf(t, "README.md", "review/SKILL.md"), MediaZip, "review")
	if err != nil || paths(got) != "SKILL.md" {
		t.Fatal(paths(got), err)
	}
	// A tarball's executable bit survives; a sibling skill is not taken along.
	got, err = Unpack(tarGz(t,
		tarEntry{name: "repo-1/skills/a/SKILL.md"},
		tarEntry{name: "repo-1/skills/a/run.sh", mode: 0o755},
		tarEntry{name: "repo-1/skills/ab/SKILL.md"},
	), MediaTarGz, "skills/a/")
	if err != nil || paths(got) != "SKILL.md,run.sh" || !got[1].Executable || got[0].Executable {
		t.Fatal(got, err)
	}

	refused := map[string]func() ([]File, error){
		"a link inside the skill": func() ([]File, error) {
			return Unpack(tarGz(t, tarEntry{name: "s/SKILL.md"}, tarEntry{name: "s/x", kind: tar.TypeSymlink, link: "/etc/passwd"}), "", "s")
		},
		"an entry climbing out": func() ([]File, error) {
			return Unpack(tarGz(t, tarEntry{name: "../SKILL.md"}), "", "")
		},
		"an absolute entry": func() ([]File, error) { return Unpack(zipOf(t, "/SKILL.md"), "", "") },
		"a path climbing out": func() ([]File, error) {
			return Unpack(zipOf(t, "a/SKILL.md", "b/SKILL.md"), "", "../b")
		},
		"nothing under the path": func() ([]File, error) { return Unpack(zipOf(t, "a/SKILL.md", "b/SKILL.md"), "", "c") },
		"not an archive":         func() ([]File, error) { return Unpack([]byte("hello"), "text/plain", "") },
		"too large":              func() ([]File, error) { return Unpack(make([]byte, MaxArchive+1), MediaZip, "") },
	}
	for why, f := range refused {
		if got, err := f(); err == nil {
			t.Errorf("%s was taken: %v", why, paths(got))
		}
	}
	// A link elsewhere in the archive is not the skill's business.
	if _, err := Unpack(tarGz(t, tarEntry{name: "other/x", kind: tar.TypeSymlink, link: "/etc"}, tarEntry{name: "s/SKILL.md"}), "", "s"); err != nil {
		t.Fatal(err)
	}
}

func TestUnpackBoundsExpansion(t *testing.T) {
	var buf bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	tw := tar.NewWriter(gz)
	big := int64(maxExpanded + 1)
	tw.WriteHeader(&tar.Header{Name: "s/big", Typeflag: tar.TypeReg, Mode: 0o644, Size: big})
	zero := make([]byte, 1<<20)
	for n := int64(0); n < big; n += int64(len(zero)) {
		tw.Write(zero[:min(int64(len(zero)), big-n)])
	}
	tw.Close()
	gz.Close()
	if _, err := Unpack(buf.Bytes(), MediaTarGz, "s"); err == nil || !strings.Contains(err.Error(), "expands") {
		t.Fatal("a bomb was read whole:", err)
	}
}

func TestDeclaredName(t *testing.T) {
	if n, err := DeclaredName(skillFiles("review")); err != nil || n != "review" {
		t.Fatal(n, err)
	}
	if _, err := DeclaredName(skillFiles("review")[:1]); err == nil {
		t.Fatal("a skill with no SKILL.md declared a name")
	}
}
