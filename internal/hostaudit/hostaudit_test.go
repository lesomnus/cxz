package hostaudit

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func entry(i, status int, what string) Entry {
	return Entry{Time: time.Unix(int64(i), 0).UTC(), At: "this installation", Who: "its owner", From: "192.0.2.1:1", Method: "PUT", Path: "/host/share/file", Status: status, What: what}
}

func TestAChangeIsKeptWhoeverWritesIt(t *testing.T) {
	root := t.TempDir()
	dir, err := Prepare(root)
	if err != nil {
		t.Fatal(err)
	}
	// Two gateways, as while one replaces the other.
	logs := []*Log{Open(dir), Open(dir)}
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			if err := logs[i%2].Append(entry(i+1, 200, fmt.Sprintf("change %d", i+1))); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if _, err = Prepare(root); err != nil { // Again, with the next gateway.
		t.Fatal(err)
	}
	got, err := Read(root, 5)
	if err != nil || len(got) != 5 || got[4] != entry(40, 200, "change 40") || got[0].What != "change 36" {
		t.Fatal(got, err)
	}
	for _, name := range []string{"changes.jsonl", "changes.jsonl.1", "refusals.jsonl", "refusals.jsonl.1"} {
		if info, err := os.Stat(filepath.Join(dir, name)); err != nil || info.Mode().Perm() != 0600 {
			t.Error(name, info, err)
		}
	}
	// A line that was cut short loses only itself.
	f, err := os.OpenFile(filepath.Join(dir, "changes.jsonl"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(f, `{"time":"2026`)
	f.Close()
	if err = logs[0].Append(entry(41, 500, "applied, and failed")); err != nil {
		t.Fatal(err)
	}
	if got, err = Read(root, 100); err != nil || len(got) != 41 || got[40].Status != 500 {
		t.Fatal(len(got), err)
	}
}

func TestTheAuditIsBoundedAndRefusalsPushOutNoChange(t *testing.T) {
	root := t.TempDir()
	dir, err := Prepare(root)
	if err != nil {
		t.Fatal(err)
	}
	log := Open(dir)
	if err = log.Append(entry(1, 200, "the change")); err != nil {
		t.Fatal(err)
	}
	was, err := os.Stat(filepath.Join(dir, "refusals.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	refused := entry(2, 403, "")
	refused.Path = strings.Repeat("\x01", 100<<10)
	for range 500 {
		if err = log.Append(refused); err != nil {
			t.Fatal(err)
		}
	}
	total := int64(0)
	names, _ := os.ReadDir(dir)
	for _, name := range names {
		info, err := name.Info()
		if err != nil || info.Size() > maxSize {
			t.Error(name, info.Size(), err)
		}
		total += info.Size()
	}
	if is, err := os.Stat(filepath.Join(dir, "refusals.jsonl")); err != nil || !os.SameFile(was, is) || total < maxSize || len(names) != 4 {
		t.Error("it was not rotated in place", total, names, err)
	}
	got, err := Read(root, 10000)
	if err != nil || len(got) < 100 || got[0].What != "the change" || len(got[1].Path) > 1010 {
		t.Fatal(len(got), err)
	}
}

func TestTheAuditFollowsNoLink(t *testing.T) {
	root := t.TempDir()
	dir, err := Prepare(root)
	if err != nil {
		t.Fatal(err)
	}
	theirs := filepath.Join(root, "theirs")
	if err = os.WriteFile(theirs, nil, 0600); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "changes.jsonl")
	if err = os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(theirs, name); err != nil {
		t.Skip(err)
	}
	if err = Open(dir).Append(entry(1, 200, "x")); err == nil {
		t.Fatal("it wrote through a link")
	}
	if got, err := Read(t.TempDir(), 5); err != nil || len(got) != 0 {
		t.Fatal("no audit yet", got, err)
	}
}
