package accounts

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// AuthStatus describes local credential readiness; no token or subject leaves it.
type AuthStatus struct {
	State, Scope, Message                  string
	CredentialPresent, CanLogin, CanLogout bool
	// Added is when a token a person made was saved, and zero otherwise.
	Added time.Time
}

func CentralStatus(root, agent, alias string) (AuthStatus, error) {
	if AgentKind(agent) == Claude {
		return claudeStatus(root, alias)
	}
	if err := Validate(alias, "codex"); err != nil {
		return AuthStatus{}, err
	}
	out := AuthStatus{State: "login_required", Scope: "account", CanLogin: true}
	path := filepath.Join(Config(centralRoot(root), alias), filename("codex"))
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		out.Message = "Log in to this account to use it."
		return out, nil
	} else if err != nil {
		return AuthStatus{}, fmt.Errorf("cannot inspect saved account credentials")
	}
	lock, err := centralLock(root, alias)
	if err != nil {
		return AuthStatus{State: "busy", Scope: "account", Message: "Account authentication is busy."}, nil
	}
	defer lock.Close()
	if _, err := os.Lstat(path); err == nil {
		out.CanLogout = true
	} else if !os.IsNotExist(err) {
		return AuthStatus{}, fmt.Errorf("cannot inspect saved account credentials")
	}
	if _, err := codexToken(root, alias); err == nil {
		out.State, out.CredentialPresent, out.CanLogin, out.CanLogout = "ready", true, false, true
		out.Message = "Saved login is present. Provider validity has not been checked."
	} else if out.CanLogout {
		out.Message = "Saved credentials could not be validated. Log in again."
	} else {
		out.Message = "Log in to this account to use it."
	}
	return out, nil
}

// CentralLogout retains the immutable identity pin and non-authentication config.
// Broker refresh/login and logout use the same lock. Existing provider tokens
// remain outside our control, but every later broker request requires credentials.
// A Claude token is removed the same way.
func CentralLogout(ctx context.Context, root, alias string) error {
	if err := Validate(alias, "codex"); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	lock, err := centralLock(root, alias)
	if err != nil {
		return fmt.Errorf("account authentication is busy")
	}
	defer lock.Close()
	for _, path := range []string{
		filepath.Join(Config(centralRoot(root), alias), filename("codex")),
		filepath.Join(Dir(centralRoot(root), alias), "source.json"),
		claudeTokenPath(root, alias),
	} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("cannot remove saved account credentials")
		}
	}
	return revokeAccountGrants(ctx, root, alias)
}

// EraseCentral also removes the subject pin and private profile configuration.
// The empty lock inode stays in place so a concurrent login cannot take a
// different lock while this operation still holds the original one.
func EraseCentral(ctx context.Context, root, alias string) error {
	if err := Validate(alias, "codex"); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	lock, err := centralLock(root, alias)
	if err != nil {
		return fmt.Errorf("account authentication is busy")
	}
	defer lock.Close()
	if err := revokeAccountGrants(ctx, root, alias); err != nil {
		return err
	}
	directory := Dir(centralRoot(root), alias)
	entries, err := os.ReadDir(directory)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == "broker.lock" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := os.RemoveAll(filepath.Join(directory, entry.Name())); err != nil {
			return fmt.Errorf("cannot erase saved account profile")
		}
	}
	return os.RemoveAll(Dir(root, alias))
}

func claudeStatus(root, alias string) (AuthStatus, error) {
	if err := Validate(alias, string(Claude)); err != nil {
		return AuthStatus{}, err
	}
	// A new token may always take the place of the one there is.
	out := AuthStatus{State: "login_required", Scope: "account", CanLogin: true, Message: "Paste a token made with claude setup-token to use this account."}
	v, err := readClaudeToken(root, alias)
	var missing *LoginRequired
	switch {
	case err == nil:
		out.State, out.CredentialPresent, out.CanLogout, out.Added = "ready", true, true, time.UnixMilli(v.AddedMS)
		out.Message = "Token set, added on " + out.Added.UTC().Format(time.DateOnly) + ". Claude has not been asked whether it is still valid; such a token lasts one year."
	case !errors.As(err, &missing):
		out.CanLogout, out.Message = true, "The saved token could not be read. Log in again."
	}
	return out, nil
}
