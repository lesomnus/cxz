package skillconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
)

func manyFiles(name string, n, size int) []File {
	out := files(name, "d")
	for i := len(out); i < n; i++ {
		data := []byte(fmt.Sprintf("%s %d\n", name, i))
		if len(data) < size {
			data = append(data, make([]byte, size-len(data))...)
		}
		out = append(out, File{Path: fmt.Sprintf("scripts/%04d.sh", i), Data: data, Executable: i%2 == 0})
	}
	return out
}

func TestTheLimitsOfOneSkill(t *testing.T) {
	head := files("x", "d")
	used := 0
	for _, f := range head {
		used += len(f.Data)
	}
	for _, tc := range []struct {
		name  string
		files []File
		want  []string
	}{
		{"as many files as it may have", manyFiles("x", MaxFiles, 0), nil},
		{"one file more", manyFiles("x", MaxFiles+1, 0), []string{"x has 2001 files", "at most 2000 files", "leave out"}},
		{"as many bytes as it may have", append(slices.Clone(head), File{Path: "big", Data: make([]byte, MaxBytes-used)}), nil},
		{"one byte more", append(slices.Clone(head), File{Path: "big", Data: make([]byte, MaxBytes-used+1)}), []string{"x has 16777217 bytes", "at most 16 MiB", "leave out"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			v, _, err := Put(root, "x", tc.files)
			if tc.want == nil {
				if err != nil || v.Files != len(tc.files) {
					t.Fatal(v, err)
				}
				// And all the way to a session.
				must[Skill](t)(SetEnabled(root, "x", true))
				runtime, config := t.TempDir(), filepath.Join(t.TempDir(), "c")
				deliverTo(t, root, runtime, "p")
				if n, err := ApplyRuntime(runtime, "s", config); err != nil || n != len(tc.files) {
					t.Fatal(n, err)
				}
				b, err := Pack(tc.files)
				if err != nil {
					t.Fatal(err)
				}
				if back, err := unpack(b, ""); err != nil || Digest(back) != v.Digest {
					t.Fatal(len(back), err)
				}
				return
			}
			if !errors.Is(err, ErrLimit) {
				t.Fatal(err)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("%q does not say %q", err, want)
				}
			}
		})
	}
}

// index writes a library without its files, which the room for it is not
// about.
func index(t *testing.T, root string, skills map[string]Skill) {
	t.Helper()
	for name, s := range skills {
		s.ID, s.Digest = name, Digest([]File{{Path: name}})
		skills[name] = s
	}
	if err := save(root, Config{Skills: skills}); err != nil {
		t.Fatal(err)
	}
}

func TestTheLimitsOfAProject(t *testing.T) {
	for what, tc := range map[string]struct {
		full, more Skill
		want       string
	}{
		"bytes": {Skill{Enabled: true, Files: 1, Size: MaxProjectBytes - 10}, Skill{Files: 1, Size: 10}, "268435457 bytes"},
		"files": {Skill{Enabled: true, Files: MaxProjectFiles - 10, Size: 1}, Skill{Files: 10, Size: 1}, "20001 files"},
	} {
		t.Run(what, func(t *testing.T) {
			root := t.TempDir()
			index(t, root, map[string]Skill{"full": tc.full, "more": tc.more, "one": {Files: 1, Size: 1}})
			// To the last of them.
			must[Skill](t)(SetEnabled(root, "more", true))
			refused := func(err error) {
				t.Helper()
				if !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "at most 20000 files and 256 MiB") || !strings.Contains(err.Error(), "turn some off") {
					t.Fatal(err)
				}
			}
			_, err := SetEnabled(root, "one", true)
			refused(err)
			// Nor for one project, or one session of it.
			_, err = Activate(root, "one", Scope{Project: "p"}, true)
			refused(err)
			_, err = Activate(root, "one", Scope{Project: "p", Session: "s"}, true)
			refused(err)
			// A project without another one has room for it. To inherit again is
			// what would take that away.
			off := must[Activation](t)(Activate(root, "more", Scope{Project: "p"}, false))
			on := must[Activation](t)(Activate(root, "one", Scope{Project: "p"}, true))
			_, err = EraseActivation(root, off.ID, "", Scope{})
			refused(err)
			must[Activation](t)(EraseActivation(root, on.ID, "", Scope{}))
			must[Activation](t)(EraseActivation(root, off.ID, "", Scope{}))
			if offer, left, err := OfferFor(root, "p"); err != nil || len(left) > 0 || len(offer.Skills) != 2 {
				t.Fatal(offer, left, err)
			}
		})
	}
}

// What was switched on before there was such a limit does not stop a project, and
// can be made less.
func TestAProjectWithTooMuchFromBefore(t *testing.T) {
	root := t.TempDir()
	index(t, root, map[string]Skill{
		"a": {Enabled: true, Files: 1, Size: MaxProjectBytes}, "b": {Enabled: true, Files: 1, Size: 5}, "c": {Enabled: true, Files: 1, Size: 5}, "d": {Files: 1, Size: 1},
	})
	offer, left, err := OfferFor(root, "p")
	if err != nil || len(offer.Skills) != 1 || offer.Skills[0].Name != "a" || !slices.Equal(left, []string{"b", "c"}) {
		t.Fatal(offer, left, err)
	}
	must[Skill](t)(SetEnabled(root, "b", false))
	if _, err := SetEnabled(root, "d", true); !errors.Is(err, ErrLimit) {
		t.Fatal(err)
	}
	must[Skill](t)(SetEnabled(root, "a", false))
	must[Skill](t)(SetEnabled(root, "d", true))
}

// Replacing contents is held to the same, before a file is touched.
func TestReplacingASkillWithoutRoomForIt(t *testing.T) {
	root := t.TempDir()
	put(t, root, "x")
	c, _ := Load(root)
	s := c.Skills["x"]
	s.Enabled = true
	c.Skills["x"], c.Skills["full"] = s, Skill{ID: "full", Digest: s.Digest, Enabled: true, Files: 1, Size: MaxProjectBytes - s.Size}
	if err := save(root, c); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Put(root, "x", files("x", "a longer description than it had")); !errors.Is(err, ErrLimit) {
		t.Fatal(err)
	}
	if _, digest, err := Get(root, "x"); err != nil || digest != s.Digest {
		t.Fatal("the refused contents are there:", err)
	}
}

func TestTheLibraryIsFull(t *testing.T) {
	root := t.TempDir()
	all := map[string]Skill{}
	for i := range MaxSkills - 1 {
		all[fmt.Sprint("s", i)] = Skill{Files: 1, Size: 1}
	}
	index(t, root, all)
	put(t, root, "last")
	if _, _, err := Put(root, "x", files("x", "d")); !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "256 skills") {
		t.Fatal(err)
	}
	put(t, root, "last")
}

// An index from before sizes were kept has them after a start.
func TestSizesOfALibraryFromBefore(t *testing.T) {
	root := t.TempDir()
	put(t, root, "x")
	c, _ := Load(root)
	want := c.Skills["x"]
	was := want
	was.Files, was.Size = 0, 0
	c.Skills["x"] = was
	if err := save(root, c); err != nil {
		t.Fatal(err)
	}
	if failed, err := MigrateLegacy(root); err != nil || len(failed) > 0 {
		t.Fatal(failed, err)
	}
	if c, _ = Load(root); c.Skills["x"] != want || want.Size == 0 {
		t.Fatal(c.Skills["x"], want)
	}
}

type stamp struct {
	inode uint64
	at    time.Time
	mode  os.FileMode
}

func stamps(t *testing.T, dir string) map[string]stamp {
	t.Helper()
	out := map[string]stamp{}
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out[strings.TrimPrefix(p, dir)] = stamp{inodeOf(info), info.ModTime(), info.Mode()}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWhatDidNotChangeIsNeitherSentNorWrittenAgain(t *testing.T) {
	root, runtime, config := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "c")
	for i := range 50 {
		name := fmt.Sprint("skill-", i)
		if _, _, err := Put(root, name, manyFiles(name, 40, 1024)); err != nil {
			t.Fatal(err)
		}
		must[Skill](t)(SetEnabled(root, name, true))
	}
	if n := deliverTo(t, root, runtime, "p"); n != 50 {
		t.Fatal(n)
	}
	if n, err := ApplyRuntime(runtime, "s", config); err != nil || n != 2000 {
		t.Fatal(n, err)
	}
	first := stamps(t, config)
	if len(first) != 2000 || first["/skills/skill-7/scripts/0002.sh"].mode != 0700 || first["/skills/skill-7/scripts/0003.sh"].mode != 0600 {
		t.Fatal(len(first), first["/skills/skill-7/scripts/0002.sh"])
	}
	if n := deliverTo(t, root, runtime, "p"); n != 0 {
		t.Fatal("sent again:", n)
	}
	if n, err := ApplyRuntime(runtime, "s", config); err != nil || n != 0 {
		t.Fatal("written again:", n, err)
	}
	second := stamps(t, config)
	for path, was := range first {
		if second[path] != was {
			t.Fatal(path, was, second[path])
		}
	}

	// One file of one skill is one skill to send and one file to write.
	changed := manyFiles("skill-7", 40, 1024)
	changed[9].Data = []byte("other\n")
	if _, _, err := Put(root, "skill-7", changed); err != nil {
		t.Fatal(err)
	}
	if n := deliverTo(t, root, runtime, "p"); n != 1 {
		t.Fatal(n)
	}
	if n, err := ApplyRuntime(runtime, "s", config); err != nil || n != 1 {
		t.Fatal(n, err)
	}
}

// An agent can write in its own directories. The next start puts right what cxz
// has there.
func TestWhatASessionChangedIsPutRight(t *testing.T) {
	root, runtime, config := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "c")
	if _, _, err := Put(root, "x", manyFiles("x", 8, 100)); err != nil {
		t.Fatal(err)
	}
	must[Skill](t)(SetEnabled(root, "x", true))
	deliverTo(t, root, runtime, "p")
	if _, err := ApplyRuntime(runtime, "s", config); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	at := func(p string) string { return filepath.Join(config, "skills", "x", p) }
	old := stamps(t, config)["/skills/x/scripts/0003.sh"].at
	do := func(errs ...error) {
		t.Helper()
		if err := errors.Join(errs...); err != nil {
			t.Fatal(err)
		}
	}
	same := make([]byte, 100)
	do(
		// As long, and with the times it had.
		os.WriteFile(at("scripts/0003.sh"), same, 0600), os.Chtimes(at("scripts/0003.sh"), old, old),
		os.Chmod(at("scripts/0004.sh"), 0600),
		os.Remove(at("scripts/0005.sh")), os.Symlink(filepath.Join(outside, "f"), at("scripts/0005.sh")),
		os.Remove(at("scripts/0006.sh")), os.MkdirAll(at("scripts/0006.sh/d"), 0700),
		os.WriteFile(filepath.Join(outside, "f"), []byte("theirs"), 0600),
	)
	if n, err := ApplyRuntime(runtime, "s", config); err != nil || n != 4 {
		t.Fatal(n, err)
	}
	// The whole directory led elsewhere.
	do(os.RemoveAll(at("scripts")), os.Symlink(outside, at("scripts")))
	if n, err := ApplyRuntime(runtime, "s", config); err != nil || n == 0 {
		t.Fatal(n, err)
	}
	_, digest, _ := Get(root, "x")
	got, err := readDir(filepath.Join(config, "skills", "x"))
	if err != nil || Digest(got) != digest {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 1 {
		t.Fatal("written through a link:", entries)
	}
	// Above it nobody follows one.
	do(os.RemoveAll(config), os.Symlink(outside, config))
	if _, err := ApplyRuntime(runtime, "s", config); err == nil || !strings.Contains(err.Error(), "link") {
		t.Fatal(err)
	}
}

func TestADamagedCopyIsDeliveredAnew(t *testing.T) {
	root, runtime, config := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "c")
	put(t, root, "x")
	must[Skill](t)(SetEnabled(root, "x", true))
	deliverTo(t, root, runtime, "p")
	given, err := GivenTo(runtime, "s")
	if err != nil || len(given) != 1 {
		t.Fatal(given, err)
	}
	if err := os.WriteFile(given[0].At("SKILL.md"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyRuntime(runtime, "s", config); err == nil || !strings.Contains(err.Error(), "start the session again") {
		t.Fatal(err)
	}
	if n := deliverTo(t, root, runtime, "p"); n != 1 {
		t.Fatal(n)
	}
	if _, err := ApplyRuntime(runtime, "s", config); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyWhatWasSentIsReceived(t *testing.T) {
	good := files("x", "d", File{Path: "z", Data: []byte("12345")})
	digest := Digest(good)
	var parts []Part
	_ = Parts(good, func(p Part) error { parts = append(parts, p); return nil })
	last := len(parts) - 1
	edit := func(change func([]Part) []Part) []Part { return change(slices.Clone(parts)) }
	many := make([]Part, MaxFiles+1)
	for i := range many {
		many[i].Path = fmt.Sprintf("%05d", i)
	}
	for why, tc := range map[string]struct {
		digest string
		parts  []Part
		want   string
	}{
		"no digest":       {"", parts, "sha256:"},
		"a path":          {"sha256:../../x", parts, "sha256:"},
		"another content": {digest, edit(func(p []Part) []Part { p[last].Data = []byte("54321"); return p }), "did not arrive as it was sent"},
		"another mode":    {digest, edit(func(p []Part) []Part { p[last].Executable = true; return p }), "did not arrive as it was sent"},
		"a file less":     {digest, parts[:last], "did not arrive as it was sent"},
		"cut off":         {digest, edit(func(p []Part) []Part { p[last].Data = []byte("123"); return p }), "last 2 bytes"},
		"longer":          {digest, edit(func(p []Part) []Part { p[last].Data = []byte("123456"); return p }), "longer"},
		"no length":       {digest, edit(func(p []Part) []Part { p[last].Size = -1; return p }), "no size"},
		"out of order":    {digest, edit(func(p []Part) []Part { p[0], p[last] = p[last], p[0]; return p }), "out of order"},
		"outside":         {digest, edit(func(p []Part) []Part { p[last].Path = "../z"; return p }), "../z"},
		"absolute":        {digest, edit(func(p []Part) []Part { p[0].Path = "/z"; return p }), "/z"},
		"too long":        {digest, []Part{{Path: "a", Size: MaxBytes + 1}}, "at most 16 MiB"},
		"too many":        {digest, many, "at most 2000 files"},
	} {
		t.Run(why, func(t *testing.T) {
			root := t.TempDir()
			if err := Receive(root, tc.digest, Next(tc.parts)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatal(err)
			}
			if entries, _ := os.ReadDir(filepath.Join(root, deliveredDir)); len(entries) > 0 {
				t.Fatal("left behind:", entries)
			}
			missing, err := Accept(root, Offer{Skills: []Offered{{"x", digest}}})
			if err != nil || !slices.Equal(missing, []string{digest}) {
				t.Fatal(missing, err)
			}
		})
	}
}

// The runtime holds a manager to the limits, whatever that one thinks they are.
func TestARuntimeHoldsAnOfferToTheLimits(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, deliveredDir), 0700); err != nil {
		t.Fatal(err)
	}
	offer := func(sizes ...int64) Offer {
		var out Offer
		for i, size := range sizes {
			v := Offered{fmt.Sprint("s", i), Digest([]File{{Path: fmt.Sprint(i, size)}})}
			if err := core.WriteJSON(contentsPath(root, v.Digest)+".json", contents{Files: []FileInfo{{Path: "SKILL.md", Size: size}}}); err != nil {
				t.Fatal(err)
			}
			out.Skills = append(out.Skills, v)
		}
		return out
	}
	if missing, err := Accept(root, offer(MaxProjectBytes-1, 1)); err != nil || len(missing) > 0 {
		t.Fatal(missing, err)
	}
	before, _ := os.ReadFile(filepath.Join(root, deliveredFile))
	if _, err := Accept(root, offer(MaxProjectBytes-1, 2)); !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), "268435457 bytes") {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(filepath.Join(root, deliveredFile)); string(after) != string(before) {
		t.Fatal("a refused offer changed what the project has")
	}
	if _, err := Accept(root, Offer{Skills: make([]Offered, MaxSkills+1)}); !errors.Is(err, ErrLimit) {
		t.Fatal(err)
	}
	for _, bad := range []Offered{{"../x", Digest(nil)}, {"x", "../x"}, {"x", ""}} {
		if _, err := Accept(root, Offer{Skills: []Offered{bad}}); err == nil {
			t.Fatal(bad)
		}
	}
}

func TestContentsNobodyHasAreDiscardedAfterAWhile(t *testing.T) {
	root := t.TempDir()
	a, err := store(root, files("a", "d"))
	if err != nil {
		t.Fatal(err)
	}
	has := func() bool {
		_, err := os.Stat(contentsPath(root, a))
		return err == nil
	}
	accept := func(skills ...Offered) {
		t.Helper()
		if missing, err := Accept(root, Offer{Skills: skills}); err != nil || len(missing) > 0 {
			t.Fatal(missing, err)
		}
	}
	age := func() {
		old := time.Now().Add(-2 * unusedFor)
		if err := os.Chtimes(contentsPath(root, a), old, old); err != nil {
			t.Fatal(err)
		}
	}
	age()
	accept(Offered{"a", a})
	if !has() {
		t.Fatal("discarded what is used")
	}
	// A session that is starting has just read that it gets it.
	accept()
	if !has() {
		t.Fatal("discarded at once")
	}
	age()
	accept()
	if has() {
		t.Fatal("kept what nobody has")
	}
	if missing, err := Accept(root, Offer{Skills: []Offered{{"a", a}}}); err != nil || len(missing) != 1 {
		t.Fatal(missing, err)
	}
}

// What a runtime from before digests has on its disk is what its sessions get,
// until a manager says otherwise.
func TestADeliveryFromBeforeIsTakenOver(t *testing.T) {
	root := t.TempDir()
	b, _ := json.Marshal(filemap.Bundle{Files: []filemap.File{
		{Dst: bundled + "x/SKILL.md", Content: files("x", "d")[0].Data},
		{Dst: bundled + "x/run.sh", Content: []byte("#!/bin/sh\n"), Executable: true},
	}})
	if err := os.WriteFile(filepath.Join(root, runtimeFile), b, 0600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "c")
	if n, err := ApplyRuntime(root, "s", config); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if _, err := os.Stat(filepath.Join(root, runtimeFile)); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if n, err := ApplyRuntime(root, "s", config); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	for _, dst := range []string{"${WORKSPACE}/x", bundled + "x", bundled + "../y/z", "${SESSION_HOME}/.bashrc"} {
		if err := SaveRuntime(root, filemap.Bundle{Files: []filemap.File{{Dst: dst, Content: []byte("x")}}}); err == nil {
			t.Error("took", dst)
		}
	}
}

// A runtime that takes 2 MiB in all gets the skills that fit, and what does not
// is named.
func TestTheBundleForAnOlderRuntime(t *testing.T) {
	root := t.TempDir()
	for name, in := range map[string][]File{"a": files("a", "d"), "big": manyFiles("big", 3, 1<<20), "many": manyFiles("many", 505, 0), "z": files("z", "d")} {
		if _, _, err := Put(root, name, in); err != nil {
			t.Fatal(err)
		}
		must[Skill](t)(SetEnabled(root, name, true))
	}
	b, plan, left, err := BundleFor(root, "p")
	if err != nil || !slices.Equal(left, []string{"big"}) || len(plan) == 0 {
		t.Fatal(left, err)
	}
	if err := b.Validate(); err != nil {
		t.Fatal(err)
	}
	c, _ := Load(root)
	if n := c.Skills["a"].Files + c.Skills["many"].Files + c.Skills["z"].Files; len(b.Files) != n {
		t.Fatal(len(b.Files), n)
	}
}

func TestAnOfferOfWhatWasChangedByHand(t *testing.T) {
	root := t.TempDir()
	put(t, root, "x")
	must[Skill](t)(SetEnabled(root, "x", true))
	offer, _, _ := OfferFor(root, "p")
	if err := os.WriteFile(filepath.Join(Library(root), "x", "more"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Offering(root, offer.Skills[0]); !errors.Is(err, ErrChanged) {
		t.Fatal(err)
	}
	again, _, _ := OfferFor(root, "p")
	if v, err := Offering(root, again.Skills[0]); err != nil || Digest(v) != again.Skills[0].Digest {
		t.Fatal(err)
	}
}

func TestSizesAreTold(t *testing.T) {
	for n, want := range map[int64]string{5: "5 bytes", 1536: "1.5 KiB", MaxBytes: "16 MiB", MaxBytes + 1: "16777217 bytes", MaxBytes + 300<<10: "16.3 MiB", MaxBytes - 1: "16777215 bytes"} {
		if got := SizeText(n); got != want {
			t.Error(n, got, want)
		}
	}
}
