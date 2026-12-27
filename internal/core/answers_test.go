package core

import "testing"

func TestDecodeCLIAnswers(t *testing.T) {
	text, choices, err := DecodeAnswers(`{"q":"a, b","other":"yes"}`)
	if err != nil || len(text) != 2 || text["q"] != "a, b" || text["other"] != "yes" || len(choices) != 0 {
		t.Fatal(text, choices, err)
	}
}

func TestDecodeStructuredAnswers(t *testing.T) {
	text, choices, err := DecodeAnswers(`{"q":{"selected":["low","a, b"],"other":"hello, world"}}`)
	if err != nil || len(text) != 0 || len(choices["q"].Selected) != 2 || choices["q"].Other != "hello, world" {
		t.Fatalf("%+v %v", choices, err)
	}
	for _, raw := range []string{`null`, `[]`, `{"q":null}`, `{"q":{"selectd":["x"]}}`, `{"q":"x","r":{"selected":["y"]}}`} {
		if _, _, err := DecodeAnswers(raw); err == nil {
			t.Fatal(raw)
		}
	}
}
