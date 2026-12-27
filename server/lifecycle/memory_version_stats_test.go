package lifecycle

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/projectid"
	"github.com/lesomnus/cxz/resource"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func TestMemoryByteChanges(t *testing.T) {
	for _, tt := range []struct {
		name, before, after string
		added, removed      uint64
	}{
		{"unchanged", "same\n", "same\n", 0, 0},
		{"empty", "", "", 0, 0},
		{"insert", "keep\n", "keep\n새🙂\n", 8, 0},
		{"delete", "keep\n새🙂\n", "keep\n", 0, 8},
		{"character within paragraph", "unchanged old tail", "unchanged odd tail", 1, 1},
		{"Korean shared UTF8 prefix", "앞 가 뒤", "앞 각 뒤", 3, 3},
		{"emoji shared UTF8 prefix", "before 🙂 after", "before 🙃 after", 4, 4},
		{"separate edits", "old keep 가 tail", "odd keep 각 tail", 4, 4},
		{"blank line", "", "\n", 1, 0},
		{"remove blank", "one\n\n", "one\n", 0, 1},
		{"delete body", "한글\n🙂", "", 0, 11},
		{"EOF newline added", "one", "one\n", 1, 0},
		{"EOF newline removed", "one\n", "one", 0, 1},
		{"CRLF", "one\r\ntwo\r\n", "one\ntwo\n", 0, 2},
		{"literal diff markup", "keep\n", "keep\n+++ literal\n", 12, 0},
		{"large paragraph", strings.Repeat("unchanged ", 10000) + "가" + strings.Repeat(" tail", 10000), strings.Repeat("unchanged ", 10000) + "각" + strings.Repeat(" tail", 10000), 3, 3},
	} {
		t.Run(tt.name, func(t *testing.T) {
			added, removed := memoryByteChanges(tt.before, tt.after)
			if added != tt.added || removed != tt.removed {
				t.Fatalf("got +%dB -%dB, want +%dB -%dB", added, removed, tt.added, tt.removed)
			}
			if int64(added)-int64(removed) != int64(len(tt.after))-int64(len(tt.before)) {
				t.Fatal("byte changes do not account for body size change")
			}
		})
	}
}

func TestMemoryLineChanges(t *testing.T) {
	for _, tt := range []struct {
		name, before, after string
		added, removed      uint32
	}{
		{"unchanged", "same\n", "same\n", 0, 0},
		{"empty", "", "", 0, 0},
		{"insert", "keep\n", "keep\nnew\nmore\n", 2, 0},
		{"delete", "keep\nold\n", "keep\n", 0, 1},
		{"replace", "keep\nold\ntail\n", "keep\nnew\nextra\ntail\n", 2, 1},
		{"empty to blank", "", "\n", 1, 0},
		{"remove blank", "one\n\n", "one\n", 0, 1},
		{"delete body", "one\ntwo", "", 0, 2},
		{"EOF newline added", "one", "one\n", 1, 1},
		{"EOF newline removed", "one\n", "one", 1, 1},
		{"CRLF", "one\r\ntwo\r\n", "one\ntwo\n", 2, 2},
		{"Unicode", "한글\nold\n✓\n", "한글\n새 내용\n✓\n", 1, 1},
		{"literal diff headers", "keep\n", "keep\n+++ literal\n--- literal\n@@ literal\n", 3, 0},
		{"separate edits", "a\nold\nkeep\nother\nz\n", "a\nnew\nkeep\nchanged\nz\n", 2, 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			added, removed := memoryLineChanges(tt.before, tt.after)
			if added != tt.added || removed != tt.removed {
				t.Fatalf("got +%d -%d, want +%d -%d", added, removed, tt.added, tt.removed)
			}
		})
	}
}

func TestMemoryVersionStatsPersistAcrossMetadataAndPagination(t *testing.T) {
	f, stack, db := taskStack(t)
	ctx := t.Context()
	s := stack.Memory()
	m, err := s.Add(ctx, resource.MemoryAddRequest_builder{Project: projectRef(f.p.Id), Name: "stats.md", Content: "keep\nold\n"}.Build())
	if err != nil {
		t.Fatal(err)
	}
	update := func(content string) {
		t.Helper()
		m, err = s.Patch(ctx, resource.MemoryPatchRequest_builder{Ref: m.Ref(), Content: ptr(content), BaseRevision: ptr(m.GetRevision()), DateUpdated: m.GetDateUpdated()}.Build())
		if err != nil {
			t.Fatal(err)
		}
	}
	update("keep\nnew\nadded\n")
	m, err = s.Patch(ctx, resource.MemoryPatchRequest_builder{Ref: m.Ref(), Name: ptr("renamed.md"), Labels: map[string]string{"topic": "test"}, DateUpdated: m.GetDateUpdated()}.Build())
	if err != nil {
		t.Fatal(err)
	}
	update(m.GetContent()) // A body no-op must keep revision 2 and its original stats.
	if m.GetRevision() != 2 {
		t.Fatal(m)
	}
	if _, err = s.Erase(ctx, m.Ref()); err != nil {
		t.Fatal(err)
	}
	trash, err := s.Get(ctx, resource.MemoryGetRequest_builder{Ref: m.Ref(), Select: memoryAll()}.Build())
	if err != nil {
		t.Fatal(err)
	}
	m, err = s.Restore(ctx, resource.MemoryRestoreRequest_builder{Ref: m.Ref(), DateUpdated: trash.GetDateUpdated()}.Build())
	if err != nil {
		t.Fatal(err)
	}
	update("")
	update("keep\nold\n")
	page, err := s.Versions(ctx, resource.MemoryVersionsRequest_builder{Ref: m.Ref(), Size: 2}.Build())
	if err != nil || len(page.GetVersions()) != 2 || page.GetNextRevision() != 3 {
		t.Fatal(page, err)
	}
	check := func(v *resource.MemoryVersion, revision uint64, added, removed uint32, bytesAdded, bytesRemoved uint64) {
		t.Helper()
		if v.GetRevision() != revision || !v.HasLinesAdded() || !v.HasLinesRemoved() || v.GetLinesAdded() != added || v.GetLinesRemoved() != removed {
			t.Fatal(v)
		}
		if !v.HasBytesAdded() || !v.HasBytesRemoved() || v.GetBytesAdded() != bytesAdded || v.GetBytesRemoved() != bytesRemoved {
			t.Fatal(v)
		}
		data, e := proto.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		var decoded resource.MemoryVersion
		if e = proto.Unmarshal(data, &decoded); e != nil || !proto.Equal(v, &decoded) {
			t.Fatal(&decoded, e)
		}
	}
	check(page.GetVersions()[0], 4, 2, 0, 9, 0)
	check(page.GetVersions()[1], 3, 0, 3, 0, 15)
	encoded, err := protojson.Marshal(page.GetVersions()[1])
	if err != nil || !strings.Contains(string(encoded), `"linesAdded":0`) || !strings.Contains(string(encoded), `"bytesAdded":"0"`) {
		t.Fatal(string(encoded), err)
	}
	page, err = s.Versions(ctx, resource.MemoryVersionsRequest_builder{Ref: m.Ref(), Size: 2, BeforeRevision: page.GetNextRevision()}.Build())
	if err != nil || len(page.GetVersions()) != 2 || page.GetNextRevision() != 0 {
		t.Fatal(page, err)
	}
	check(page.GetVersions()[0], 2, 2, 1, 8, 2)
	first := page.GetVersions()[1]
	if first.GetRevision() != 1 || first.HasLinesAdded() || first.HasLinesRemoved() || first.HasBytesAdded() || first.HasBytesRemoved() {
		t.Fatal(first)
	}
	encoded, err = protojson.Marshal(first)
	if err != nil || strings.Contains(string(encoded), "linesAdded") || strings.Contains(string(encoded), "linesRemoved") || strings.Contains(string(encoded), "bytesAdded") || strings.Contains(string(encoded), "bytesRemoved") {
		t.Fatal(string(encoded), err)
	}
	var hash string
	var added, removed sql.NullInt64
	if err = db.QueryRowContext(ctx, `SELECT content_hash,lines_added,lines_removed FROM memory_version WHERE memory_id=? AND revision=2`, projectid.String(m.GetId())).Scan(&hash, &added, &removed); err != nil || !added.Valid || added.Int64 != 2 || !removed.Valid || removed.Int64 != 1 {
		t.Fatal(hash, added, removed, err)
	}
	if hash != fmt.Sprintf("%x", sha256.Sum256([]byte("keep\nnew\nadded\n"))) {
		t.Fatal(hash)
	}
}

func TestMemoryByteStatsFailureRollsBackBodyAuditAndChanges(t *testing.T) {
	f, stack, db := taskStack(t)
	ctx := t.Context()
	m, err := stack.Memory().Add(ctx, resource.MemoryAddRequest_builder{Project: projectRef(f.p.Id), Name: "rollback.md", Content: "old\n"}.Build())
	if err != nil {
		t.Fatal(err)
	}
	var audits, changes int
	if err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRowContext(ctx, `SELECT COUNT(*) FROM memory_change`).Scan(&changes); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ExecContext(ctx, `CREATE TRIGGER reject_memory_stats BEFORE INSERT ON memory_version WHEN NEW.revision=2 AND NEW.bytes_added>0 BEGIN SELECT RAISE(ABORT,'stats rejected'); END`); err != nil {
		t.Fatal(err)
	}
	_, err = stack.Memory().Patch(ctx, resource.MemoryPatchRequest_builder{Ref: m.Ref(), Content: ptr("new\n"), BaseRevision: ptr(uint64(1)), DateUpdated: m.GetDateUpdated()}.Build())
	if err == nil {
		t.Fatal("version stats failure committed")
	}
	var revision int
	var content string
	if err = db.QueryRowContext(ctx, `SELECT revision,content FROM memory WHERE id=?`, projectid.String(m.GetId())).Scan(&revision, &content); err != nil || revision != 1 || content != "old\n" {
		t.Fatal(revision, content, err)
	}
	for query, want := range map[string]int{`SELECT COUNT(*) FROM memory_version`: 1, `SELECT COUNT(*) FROM memory_change`: changes, `SELECT COUNT(*) FROM audit`: audits} {
		var got int
		if err = db.QueryRowContext(ctx, query).Scan(&got); err != nil || got != want {
			t.Fatal(query, got, want, err)
		}
	}
}
