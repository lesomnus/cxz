package sessionstore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/core"
)

func TestBackgroundOrderSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, Path(dir), "s", true)
	if err != nil {
		t.Fatal(err)
	}
	raw := []string{
		`{"type":"background","provider":"codex","subtype":"background_tasks_changed","tasks":[{"task_id":"a","description":"first"}]}`,
		`{"type":"background","provider":"codex","subtype":"background_tasks_changed","tasks":[{"task_id":"b","description":"second"}]}`,
		`{"type":"background","provider":"codex","subtype":"background_tasks_changed","tasks":[]}`,
	}
	for index, payload := range raw {
		if err = store.Append(ctx, []core.Event{{SessionID: "s", RunID: "run", Seq: uint64(index + 1), TimeMS: int64((index + 1) * 1000), Kind: "background", Payload: json.RawMessage(payload)}}); err != nil {
			t.Fatal(err)
		}
	}
	data, err := store.Background(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if data["run"].Tasks["a"].UpdatedSeq != 2 || data["run"].Tasks["b"].UpdatedSeq != 3 {
		t.Fatal(data)
	}
	encoded, _ := json.Marshal(data)
	if !strings.Contains(string(encoded), `"updated_seq":"3"`) {
		t.Fatal(string(encoded))
	}
	store.Close()
	log, err := OpenLog(ctx, dir, "s")
	if err != nil {
		t.Fatal(err)
	}
	defer log.Close()
	recovered, err := log.Store().Background(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if task := recovered["run"].Tasks["a"]; task.UpdatedSeq != 2 || task.UpdatedAtMS != 2000 || task.StartedAtMS != 1000 || task.FinishedAtMS != 2000 {
		t.Fatal(task)
	}
	if task := recovered["run"].Tasks["b"]; task.UpdatedSeq != 3 || task.UpdatedAtMS != 3000 || task.StartedAtMS != 2000 || task.FinishedAtMS != 3000 {
		t.Fatal(task)
	}
}
