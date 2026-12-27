// Package accounts owns private vendor authentication files. No secret is a
// resource field. Session-local OAuth grants are never shared between sessions.
package accounts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/lesomnus/cxz/internal/core"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

var aliasPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,62}$`)

type LoginRequired struct{ Account string }

func (e *LoginRequired) Error() string {
	return fmt.Sprintf("account %s needs login; run cxz account login %s", e.Account, e.Account)
}

// CentralLoginError reports a missing central login the way a missing project
// login is reported, as a precondition naming the account. The reason differs
// because the remedy does: a login made for one session cannot satisfy it.
func CentralLoginError(err error, agent string) error {
	var missing *LoginRequired
	if !errors.As(err, &missing) {
		return err
	}
	return centralLoginRequired(missing.Account, agent)
}

func centralLoginRequired(account, agent string) error {
	st := status.New(codes.FailedPrecondition, fmt.Sprintf("account %s is not logged in; %s, or log in on the account's page in the browser. Then start the session again", account, LoginAdvice(agent, "cxz account login "+account)))
	if detailed, e := st.WithDetails(&errdetails.ErrorInfo{Domain: "cxz.auth", Reason: "CENTRAL_LOGIN_REQUIRED", Metadata: map[string]string{"account": account}}); e == nil {
		st = detailed
	}
	return st.Err()
}

// SessionLoginRequired says that a session cannot start for want of its own
// login, and how it gets one. The account has none to log in to.
func SessionLoginRequired(account, agent string) string {
	how := "log in from the session's page in the browser, or resume it on a terminal, which asks for the login"
	if AgentKind(agent) != Claude {
		how = "on its machine, run cxz account login --session SESSION " + account
	}
	return fmt.Sprintf("this session has no login yet, and account %s logs in with each session; %s", account, how)
}

// LoginAdvice says how the one login of an account is made with a command.
func LoginAdvice(agent, command string) string {
	if AgentKind(agent) == Claude {
		return "make a token with claude setup-token on a computer with a browser, and give it to " + command
	}
	return "run " + command
}

// NamedLogin makes a refusal for want of a login name the account as people do.
// Below the resource layer an account is known by its profile key, which is not
// its alias once it was renamed or when a hub made it.
func NamedLogin(err error, alias, agent string) error {
	st := status.Convert(err)
	for _, detail := range st.Details() {
		info, ok := detail.(*errdetails.ErrorInfo)
		if !ok || info.Domain != "cxz.auth" {
			continue
		}
		switch info.Reason {
		case "CENTRAL_LOGIN_REQUIRED":
			return centralLoginRequired(alias, agent)
		case "PROJECT_LOGIN_REQUIRED":
			info = proto.CloneOf(info)
			if info.Metadata["account"] == "" {
				return err
			}
			info.Metadata["account"] = alias
			named := status.New(st.Code(), SessionLoginRequired(alias, agent))
			if detailed, e := named.WithDetails(info); e == nil {
				return detailed.Err()
			}
		}
	}
	return err
}

// RequiredCentralLogin is the account a start was refused for because the one
// login it has is missing.
func RequiredCentralLogin(err error) (account string, ok bool) {
	for _, detail := range status.Convert(err).Details() {
		if info, matched := detail.(*errdetails.ErrorInfo); matched && info.Domain == "cxz.auth" && info.Reason == "CENTRAL_LOGIN_REQUIRED" && info.Metadata["account"] != "" {
			return info.Metadata["account"], true
		}
	}
	return "", false
}

// IsLoginRequired is whether err is a start refused for want of a login, a
// project's or a central one, as a runtime reports it.
func IsLoginRequired(err error) bool {
	for _, detail := range status.Convert(err).Details() {
		if info, ok := detail.(*errdetails.ErrorInfo); ok && info.Domain == "cxz.auth" && (info.Reason == "PROJECT_LOGIN_REQUIRED" || info.Reason == "CENTRAL_LOGIN_REQUIRED") {
			return true
		}
	}
	return false
}

func Validate(alias, agent string) error {
	if !aliasPattern.MatchString(alias) {
		return fmt.Errorf("account alias must be 1–63 lowercase letters, digits or hyphens, starting with a letter")
	}
	if agent != "codex" && agent != "claude" {
		return fmt.Errorf("account agent must be codex or claude")
	}
	return nil
}

// ValidateProfileKey checks a key a caller chose. It names directories and is
// part of binding IDs, so it is held to what an alias is: a key the server
// chooses is either an alias or made to look like one.
func ValidateProfileKey(key string) error {
	if !aliasPattern.MatchString(key) {
		return fmt.Errorf("account profile key must be 1–63 lowercase letters, digits or hyphens, starting with a letter")
	}
	return nil
}
func Dir(root, alias string) string    { return filepath.Join(root, "accounts", alias) }
func Config(root, alias string) string { return filepath.Join(Dir(root, alias), "config") }
func filename(agent string) string {
	if agent == "codex" {
		return "auth.json"
	}
	return ".credentials.json"
}
func Prepare(root, alias, agent string) error {
	if err := Validate(alias, agent); err != nil {
		return err
	}
	for _, p := range []string{Dir(root, alias), Config(root, alias), filepath.Join(Dir(root, alias), "home"), filepath.Join(Dir(root, alias), "tmp"), filepath.Join(Dir(root, alias), "run")} {
		if err := os.MkdirAll(p, 0700); err != nil {
			return err
		}
		st, err := os.Lstat(p)
		if err != nil || !st.IsDir() {
			return fmt.Errorf("account directory is not a real directory")
		}
		if err := os.Chmod(p, 0700); err != nil {
			return err
		}
	}
	return nil
}
func Credential(root, alias, agent string) ([]byte, error) {
	if err := Validate(alias, agent); err != nil {
		return nil, err
	}
	path := filepath.Join(Config(root, alias), filename(agent))
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, &LoginRequired{Account: alias}
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > 1024*1024 {
		return nil, fmt.Errorf("account %s needs login; run cxz account login %s", alias, alias)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read credentials for account %s", alias)
	}
	if err := validateCredential(alias, agent, b); err != nil {
		return nil, err
	}
	return b, nil
}
func validateCredential(alias, agent string, b []byte) error {
	var v map[string]json.RawMessage
	if json.Unmarshal(b, &v) != nil {
		return fmt.Errorf("invalid credential file for account %s", alias)
	}
	// Subscription OAuth profiles only. API keys and environmental providers are
	// intentionally not an implicit alternative to the selected login.
	var token struct {
		AccessToken string `json:"access_token"`
	}
	if agent == "codex" {
		var key string
		_ = json.Unmarshal(v["OPENAI_API_KEY"], &key)
		if key != "" {
			return fmt.Errorf("account %s must use subscription login, not an API key", alias)
		}
		if json.Unmarshal(v["tokens"], &token) != nil || token.AccessToken == "" {
			return fmt.Errorf("account %s needs Codex subscription login", alias)
		}
	} else {
		var oauth struct {
			AccessToken string `json:"accessToken"`
		}
		if raw := v["claudeAiOauth"]; len(raw) > 0 && json.Unmarshal(raw, &oauth) != nil {
			return fmt.Errorf("invalid credential file for account %s", alias)
		}
		if oauth.AccessToken == "" {
			return &LoginRequired{Account: alias}
		}
	}
	return nil
}

// Install publishes a completed local login. Vendor history/config remains in
// this account's project directory. No production path copies grants to projects.
func Install(root, alias, agent string, credential []byte) error {
	if err := Validate(alias, agent); err != nil {
		return err
	}
	if err := validateCredential(alias, agent, credential); err != nil {
		return err
	}
	if err := Prepare(root, alias, agent); err != nil {
		return err
	}
	sum := sha256.Sum256(credential)
	revision := hex.EncodeToString(sum[:])
	marker := filepath.Join(Dir(root, alias), "source.json")
	var old string
	if b, err := os.ReadFile(marker); err == nil {
		_ = json.Unmarshal(b, &old)
	}
	if old == revision {
		if _, err := Credential(root, alias, agent); err == nil {
			return nil
		}
	}
	var data map[string]json.RawMessage
	if json.Unmarshal(credential, &data) != nil {
		return fmt.Errorf("invalid credential transfer")
	}
	if err := core.WriteJSON(filepath.Join(Config(root, alias), filename(agent)), data); err != nil {
		return err
	}
	if _, err := Credential(root, alias, agent); err != nil {
		return err
	}
	return core.WriteJSON(marker, revision)
}

// Environment prevents accidental host/project credentials or vendor config
// from overriding Account. This is not a sandbox against the same OS user.
func Environment(env []string, root, alias, agent string) []string {
	var out []string
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		blocked := key == "HOME" || key == "TMPDIR" || key == "TMP" || key == "TEMP" || key == "XDG_CONFIG_HOME" || key == "XDG_DATA_HOME" || key == "XDG_CACHE_HOME" || key == "XDG_STATE_HOME" || key == "XDG_RUNTIME_DIR" || key == "DBUS_SESSION_BUS_ADDRESS"
		for _, prefix := range []string{"OPENAI_", "ANTHROPIC_", "CLAUDE_", "CLAUDECODE", "CODEX_", "AZURE_", "AWS_", "GOOGLE_", "GCLOUD_", "GEMINI_"} {
			blocked = blocked || strings.HasPrefix(key, prefix)
		}
		if !blocked {
			out = append(out, entry)
		}
	}
	home := filepath.Join(Dir(root, alias), "home")
	out = append(out, "TMPDIR="+filepath.Join(Dir(root, alias), "tmp"), "TMP="+filepath.Join(Dir(root, alias), "tmp"), "TEMP="+filepath.Join(Dir(root, alias), "tmp"), "XDG_RUNTIME_DIR="+filepath.Join(Dir(root, alias), "run"))
	out = append(out, "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "XDG_DATA_HOME="+filepath.Join(home, ".local/share"), "XDG_CACHE_HOME="+filepath.Join(home, ".cache"), "XDG_STATE_HOME="+filepath.Join(home, ".local/state"))
	if agent == "codex" {
		out = append(out, "CODEX_HOME="+Config(root, alias))
	} else {
		out = append(out, "CLAUDE_CONFIG_DIR="+Config(root, alias))
	}
	return out
}
