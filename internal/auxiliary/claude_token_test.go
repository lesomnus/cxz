package auxiliary

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/accounts"
)

// The auxiliary AI of an account with a token is given that token, and needs no
// login of its own.
func TestHelperUsesTheTokenOfAClaudeAccount(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture")
	}
	const token = "sk-ant-oat01-fixture_only-0123456789abcdefghijklmnopqrstuvwxyz"
	manager, root := t.TempDir(), t.TempDir()
	if err := accounts.CentralLogin(t.Context(), "claude", accounts.LoginRequest{Root: manager, Account: "work", Input: strings.NewReader(token + "\n"), Output: &bytes.Buffer{}}); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := l.Addr().String()
	l.Close()
	broker, err := accounts.StartBrokerTCP(manager, address, func(context.Context, string) error { return fmt.Errorf("no refresh") })
	if err != nil {
		t.Fatal(err)
	}
	defer broker.Close()
	previous := accounts.BrokerAddress
	accounts.BrokerAddress = "tcp://" + address
	defer func() { accounts.BrokerAddress = previous }()
	bin := filepath.Join(t.TempDir(), "provider")
	script := "#!/bin/sh\nread -r request\n[ \"$CLAUDE_CODE_OAUTH_TOKEN\" = '" + token + "' ] || exit 9\n" +
		`printf '%s\n' '{"type":"control_response","response":{"request_id":"init","subtype":"success","response":{"models":[{"value":"fixture"}]}}}'` + "\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	grant, err := accounts.IssueAuxiliaryGrant(manager, "claude", "work")
	if err != nil {
		t.Fatal(err)
	}
	probe := func(profile Profile) (Output, error) {
		raw, _ := json.Marshal(HelperInput{Input: Input{Task: "models", Profile: profile}, Binary: bin, Grant: &grant})
		var buf bytes.Buffer
		var out Output
		err := Serve(t.Context(), root, bytes.NewReader(raw), &buf)
		if err == nil {
			err = json.Unmarshal(buf.Bytes(), &out)
		}
		return out, err
	}
	if out, err := probe(Profile{Account: "work", Agent: "claude", Backend: accounts.BrokeredAccessToken}); err != nil || out.NeedsLogin || len(out.Models) != 1 {
		t.Fatal(out, err)
	}
	for _, other := range []Profile{
		{Account: "work", Agent: "codex", Backend: accounts.BrokeredAccessToken},
		{Account: "work", Agent: "claude", Backend: accounts.ProjectLocalOAuth},
		{Account: "other", Agent: "claude", Backend: accounts.BrokeredAccessToken},
	} {
		if _, err := probe(other); err == nil {
			t.Fatal("the grant was taken for", other)
		}
	}
}
