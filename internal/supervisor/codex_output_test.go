package supervisor

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/convindex"
)

// A command's output reaches megabytes, and the event's text already is that
// output. The provider's own message still has it, in the raw event.
func TestCodexRecordsACommandsOutputOnce(t *testing.T) {
	s, _ := displaySupervisor(t, "codex")
	message := `{"method":"item/completed","params":{"turnId":"turn","item":{"id":"tool","type":"commandExecution","command":"make","exitCode":2,"durationMs":9007199254740993,"aggregatedOutput":"a <b> line\nerror: \"x\"\n"}}}`
	s.consume([]byte(message))
	events := s.log.All()
	raw, result := events[len(events)-2], events[len(events)-1]
	if result.Kind != "tool_result" || result.Text != "a <b> line\nerror: \"x\"\n" {
		t.Fatal(result.Kind, result.Text)
	}
	var got struct {
		TurnID string `json:"turnId"`
		Item   map[string]json.RawMessage
	}
	if err := json.Unmarshal(result.Payload, &got); err != nil {
		t.Fatal(err)
	}
	if _, twice := got.Item["aggregatedOutput"]; twice {
		t.Fatalf("the output is recorded twice: %s", result.Payload)
	}
	if got.TurnID != "turn" || len(got.Item) != 5 || string(got.Item["exitCode"]) != "2" || string(got.Item["durationMs"]) != "9007199254740993" {
		t.Fatalf("lost more than the output: %s", result.Payload)
	}
	if raw.Kind != "raw" || !bytes.Equal(raw.Raw, []byte(message)) {
		t.Fatal("the provider's message changed", raw.Kind)
	}
	if text, _ := convindex.Text(result); strings.Count(text, "a <b> line") != 1 || !strings.Contains(text, "make") {
		t.Fatal("search", text)
	}
}

func TestCodexKeepsOutputItsTextDoesNotHold(t *testing.T) {
	for _, params := range []string{
		`{"item":{"type":"commandExecution","aggregatedOutput":"other"}}`,
		`{"item":{"type":"commandExecution","aggregatedOutput":null}}`,
		`{"item":{"type":"mcpToolCall","result":{"content":[]}}}`,
		`{"item":null}`,
		`[]`,
	} {
		if got := withoutOutput(json.RawMessage(params), "output"); string(got) != params {
			t.Errorf("%s became %s", params, got)
		}
	}
	empty := `{"item":{"aggregatedOutput":""}}`
	if got := withoutOutput(json.RawMessage(empty), ""); string(got) != empty {
		t.Errorf("%s became %s", empty, got)
	}
}
