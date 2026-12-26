package telemetrystore

import (
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccountStatsAddsUpEachAccount(t *testing.T) {
	work, home := strings.Repeat("0a", 16), strings.Repeat("0b", 16)
	session := strings.Repeat("01", 16)
	var asked string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		asked = string(b)
		// A session that was switched to another account on the first day.
		io.WriteString(w, `{"date":"2026-10-01","session":"`+session+`","account":"`+work+`","input_tokens":5,"turns":1,"cost":0.5,"cost_turns":1}
{"date":"2026-10-01","session":"`+session+`","account":"`+home+`","input_tokens":7,"turns":1}
{"date":"2026-10-02","session":"`+session+`","account":"`+home+`","input_tokens":11,"turns":2}
{"date":"2026-10-02","session":"`+session+`","account":"","input_tokens":1}
`)
	}))
	defer server.Close()
	c := New(server.URL, "")
	got, err := c.AccountStats(t.Context(), 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(asked, "resource['cxz.account.id'] AS account") {
		t.Fatal("the accounts were not asked for")
	}
	if got.GetTotal().GetInputTokens() != 24 || len(got.GetDays()) != 2 || got.GetDays()[0].GetValues().GetInputTokens() != 12 || len(got.GetSessions()) != 1 {
		t.Fatal(got)
	}
	type want struct {
		id     string
		tokens uint64
		days   []string
	}
	for i, w := range []want{{work, 5, []string{"2026-10-01"}}, {home, 18, []string{"2026-10-01", "2026-10-02"}}, {"", 1, []string{"2026-10-02"}}} {
		v := got.GetAccounts()[i]
		if hex.EncodeToString(v.GetAccount().GetId()) != w.id || v.GetTotal().GetInputTokens() != w.tokens || len(v.GetDays()) != len(w.days) {
			t.Fatal(i, v)
		}
		for j, day := range v.GetDays() {
			if day.GetDate() != w.days[j] {
				t.Fatal(i, v)
			}
		}
	}

	if got, err = c.Stats(t.Context(), "account", work, 1, 2); err != nil || len(got.GetAccounts()) != 0 || !strings.Contains(asked, "'' AS account") {
		t.Fatal("asking for one lists accounts", got, err)
	}
}
