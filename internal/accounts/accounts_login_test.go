package accounts

import (
	"strings"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func TestASessionLoginNamesTheAccountByItsAlias(t *testing.T) {
	st, err := status.New(codes.FailedPrecondition, "account hub-0123 needs login").WithDetails(&errdetails.ErrorInfo{Domain: "cxz.auth", Reason: "PROJECT_LOGIN_REQUIRED", Metadata: map[string]string{"account": "hub-0123", "session_key": "made-with"}})
	if err != nil {
		t.Fatal(err)
	}
	if alias, key, ok := RequiredProjectLogin(NamedLogin(st.Err(), "work", "claude"), "work", ""); !ok || alias != "work" || key != "made-with" {
		t.Fatal(alias, key, ok)
	}
	// The account has no login to make: only the session has.
	if text := NamedLogin(st.Err(), "work", "claude").Error(); strings.Contains(text, "account login") || strings.Contains(text, "hub-") || !strings.Contains(text, "resume it on a terminal") {
		t.Fatal(text)
	}
	other := status.Error(codes.FailedPrecondition, "stale run_id")
	if NamedLogin(other, "work", "claude") != other || NamedLogin(nil, "work", "claude") != nil {
		t.Fatal("another refusal was changed")
	}
}
