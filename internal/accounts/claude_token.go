package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/lesomnus/cxz/internal/core"
)

// ClaudeTokenVariable is how Claude Code takes the token `claude setup-token`
// made. [Environment] strips it with the rest of what belongs to an agent, so
// the only process that has it is the one it is added for.
const ClaudeTokenVariable = "CLAUDE_CODE_OAUTH_TOKEN"

// claudeToken is what is kept of an account that logs in once: the token a
// person made with `claude setup-token`, and when it was saved. It cannot be
// refreshed; another one replaces it.
type claudeToken struct {
	Token   string `json:"token"`
	AddedMS int64  `json:"added_ms"`
}

func claudeTokenPath(root, account string) string {
	return filepath.Join(Dir(centralRoot(root), account), "claude-token.json")
}

func readClaudeToken(root, account string) (claudeToken, error) {
	var v claudeToken
	if err := Validate(account, string(Claude)); err != nil {
		return v, err
	}
	path := claudeTokenPath(root, account)
	st, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return v, &LoginRequired{Account: account}
	}
	if err != nil || !st.Mode().IsRegular() || st.Size() > 64*1024 {
		return v, fmt.Errorf("cannot read the saved token of account %s", account)
	}
	b, err := os.ReadFile(path)
	// What a broken file holds is not said: it may be most of a token.
	if err != nil || json.Unmarshal(b, &v) != nil || checkClaudeToken(v.Token) != nil {
		return claudeToken{}, fmt.Errorf("the saved token of account %s is damaged; log in again", account)
	}
	return v, nil
}

// checkClaudeToken refuses what was plainly pasted by mistake. Anthropic does
// not document the token's form, so nothing more is asked of it, and no error
// repeats any of it.
func checkClaudeToken(token string) error {
	switch {
	case strings.HasPrefix(token, "sk-ant-api"):
		return errors.New("that is an API key, which cxz does not use; paste the token claude setup-token prints")
	case strings.Contains(token, ClaudeTokenVariable):
		return errors.New("paste only the token, without the name of the variable")
	case len(token) < 40 || len(token) > 8192:
		return errors.New("that is not a whole token; paste everything claude setup-token prints as the token")
	}
	for _, c := range token {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("-_.~+/=", c) {
			continue
		}
		return errors.New("that is not a token; paste only the token claude setup-token prints")
	}
	return nil
}

// claudeLogin saves the token a person made on a machine of theirs. cxz does
// not run `claude setup-token` itself: it needs a browser and prints the token
// to its terminal, which here would be somebody's screen or a stream.
func claudeLogin(ctx context.Context, r LoginRequest) error {
	if err := Validate(r.Account, string(Claude)); err != nil {
		return err
	}
	fmt.Fprint(r.Output, "On a computer with a browser, run:\n\n    claude setup-token\n\nApprove it with the Claude account to use here, then paste the token it prints and press Enter. It is not shown, and is kept for every session of this account on this installation.\n")
	// Read before the lock, so that a prompt somebody left holds nothing up.
	token, err := readSecret(ctx, r.Input)
	if err != nil {
		return err
	}
	if err := checkClaudeToken(token); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		lock, err := centralLock(r.Root, r.Account)
		if err == nil {
			defer lock.Close()
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("account authentication busy")
		case <-time.After(25 * time.Millisecond):
		}
	}
	if err := core.WriteJSON(claudeTokenPath(r.Root, r.Account), claudeToken{token, time.Now().UnixMilli()}); err != nil {
		return errors.New("cannot save the token")
	}
	fmt.Fprint(r.Output, "\nToken saved. Sessions that are running keep the login they started with; restart them to use this one.\n")
	return nil
}

// pastedLines is how long a line of a secret is waited on for the next one. A
// terminal that wrapped the token when it was copied puts line breaks in it, and
// what is pasted arrives at once.
const pastedLines = 300 * time.Millisecond

// readSecret reads what is pasted until Enter or the end, showing none of it.
func readSecret(ctx context.Context, input io.Reader) (string, error) {
	if input == nil {
		return "", errors.New("nothing to read a token from")
	}
	if f, ok := input.(term.File); ok && term.IsTerminal(f.Fd()) {
		before, err := term.MakeRaw(f.Fd())
		if err != nil {
			return "", errors.New("cannot hide what is typed; nothing was read")
		}
		defer term.Restore(f.Fd(), before)
	}
	bytes := make(chan byte)
	ended := make(chan struct{})
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		defer close(ended)
		b := make([]byte, 4096)
		defer clear(b)
		for {
			n, err := input.Read(b)
			for _, c := range b[:n] {
				select {
				case bytes <- c:
				case <-stop:
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()
	var out []byte
	defer func() { clear(out) }()
	var entered <-chan time.Time
	for {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-ended:
			// A connection that broke ends the input too, maybe halfway.
			if len(out) == 0 || ctx.Err() != nil {
				return "", errors.New("login canceled; nothing was saved")
			}
			return string(out), nil
		case <-entered:
			return string(out), nil
		case c := <-bytes:
			switch c {
			case 3, 4: // Ctrl+C, Ctrl+D
				return "", errors.New("login canceled; nothing was saved")
			case '\r', '\n':
				if len(out) > 0 {
					entered = time.After(pastedLines)
				}
			case ' ', '\t':
				// Around a token, or what a terminal padded a wrapped line with.
			case 8, 127:
				if len(out) > 0 {
					out = out[:len(out)-1]
				}
			default:
				if len(out) == 8193 {
					return "", errors.New("that is too long for a token; nothing was saved")
				}
				out, entered = append(out, c), nil
			}
		}
	}
}

// ClaudeEnvironment is what one Claude process is started with: env, and the
// token when its account has one. The token is added to a copy, so that nothing
// else started from env gets it.
func ClaudeEnvironment(env []string, token Token) []string {
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if key, _, _ := strings.Cut(entry, "="); key != ClaudeTokenVariable {
			out = append(out, entry)
		}
	}
	return append(out, ClaudeTokenVariable+"="+token.AccessToken)
}
