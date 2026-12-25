package attach

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// JoinPath is where a hub exchanges a join token for an attach credential.
const JoinPath = Path + "/join"

// ErrJoinRefused is a join token the hub does not take. It does not say why.
var ErrJoinRefused = errors.New("the join token is invalid, expired or already used")

// ErrHubUntrusted is a hub whose certificate comes from a CA that what verifies
// it does not have. A proxy on the way that is not trusted is not this.
var ErrHubUntrusted = errors.New("the hub's certificate is from a CA that is not trusted here")

// Joined is what a hub answers a join token with: which node this gateway now
// is there, and the credential it attaches with.
type Joined struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Token string `json:"token"`
}

// Join exchanges a join token for an attach credential. Token of the target is
// the join token. It connects as [Target.Dial] does, through a proxy where
// that would, so in the same environment what can join can attach.
func (t Target) Join(ctx context.Context) (Joined, error) {
	var none Joined
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	target := *t.Origin
	target.Path = JoinPath
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), nil)
	if err != nil {
		return none, err
	}
	req.Header.Set("Authorization", "Bearer "+t.Token)
	conn, err := t.open(ctx)
	if err != nil {
		return none, fmt.Errorf("reach hub: %w", err)
	}
	defer conn.Close()
	// The transport's own proxy support would verify an https proxy with what
	// verifies the hub, and it takes SOCKS, which attaching does not.
	opened := func(context.Context, string, string) (net.Conn, error) { return conn, nil }
	transport := &http.Transport{DialContext: opened, DialTLSContext: opened, DisableKeepAlives: true}
	client := &http.Client{
		Transport: transport,
		// The token is for the hub that was named, and nowhere it points to.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return none, fmt.Errorf("reach hub: %w", err)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4096))
	if err != nil {
		return none, fmt.Errorf("reach hub: %w", err)
	}
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized:
		return none, ErrJoinRefused
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return none, fmt.Errorf("%s is not a hub that takes nodes", t.Origin.Redacted())
	default:
		return none, fmt.Errorf("hub refused join: %s: %.200q", res.Status, strings.TrimSpace(string(body)))
	}
	var v Joined
	if err = json.Unmarshal(body, &v); err != nil || len(v.Token) < 32 || strings.ContainsAny(v.Token, " \t\r\n\x00") {
		return none, fmt.Errorf("%s did not answer as a hub", t.Origin.Redacted())
	}
	return v, nil
}
