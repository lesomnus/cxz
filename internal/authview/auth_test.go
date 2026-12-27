package authview

import (
	"github.com/lesomnus/cxz/api"
	"testing"
)

func TestAuthenticationFailed(t *testing.T) {
	for _, tc := range []struct {
		kind, text, payload string
		want                bool
	}{
		{"turn_end", "failed", `{"type":"result","subtype":"success","is_error":true,"result":"Failed to authenticate: OAuth session expired and could not be refreshed"}`, true},
		{"turn_end", "failed", `{"type":"result","is_error":true,"result":"Failed to authenticate: OAuth token revoked. Set CLAUDE_CODE_OAUTH_TOKEN to a new token from ` + "`claude setup-token`" + `, or unset it and run ` + "`claude auth login`" + `."}`, true},
		{"turn_end", "failed", `{"type":"result","is_error":true,"result":"Failed to authenticate. API Error: 401 OAuth access token has expired"}`, true},
		{"turn_end", "failed", `{"type":"result","is_error":true,"result":"OAuth token revoked · Please run /login"}`, true},
		{"turn_end", "failed", `{"type":"result","is_error":true,"result":"Please run /login · API Error: 401 invalid"}`, true},
		{"turn_end", "failed", `{"type":"result","is_error":true,"result":"Your account does not have access to Claude. Please login again or contact your administrator."}`, true},
		{"diagnostic", "Central authentication unavailable; check account login", ``, true},
		{"assistant", "OAuth token revoked", ``, false},
		{"turn_end", "completed", `{"type":"result","is_error":false,"result":"Failed to authenticate: OAuth session expired and could not be refreshed"}`, false},
		{"diagnostic", "Claude error", `{"error":"authentication_failed"}`, false},
		{"diagnostic", "Claude error", `{"error":{"code":"authentication_failed"}}`, true},
		{"diagnostic", "Authentication failed", `{"willRetry":true}`, false},
		{"assistant", "Authentication failed", `{"error":{"code":401}}`, false},
		{"tool_result", "Not logged in", `{"status":401}`, false},
		{"turn_end", "failed", `{"usage":{"tokens":401},"result":"authentication failed"}`, false},
	} {
		if got := AuthenticationFailed(&api.Event{Kind: tc.kind, Text: tc.text, Payload: []byte(tc.payload)}); got != tc.want {
			t.Fatalf("%+v: got %v", tc, got)
		}
	}
}
