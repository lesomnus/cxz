package accounts

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/lesomnus/cxz/internal/projectid"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/lesomnus/cxz/internal/core"
)

// BrokerSocket is a variable only so that a test can link a Manager that runs
// outside of a container with another.
var BrokerSocket = "/cxz/tools/auth-broker.sock"

// BrokerAddress, when set, is where projects reach the broker instead of
// BrokerSocket: tcp://host:port. A project pod on Kubernetes shares no volume
// with the manager, so the socket is not there for it to open. The manager sets
// it from CXZ_BROKER_ADDRESS.
var BrokerAddress = ""

func brokerEndpoint() string {
	if BrokerAddress != "" {
		return BrokerAddress
	}
	return BrokerSocket
}

// validBrokerEndpoint is BrokerSocket or a tcp://host:port address.
func validBrokerEndpoint(endpoint string) bool {
	if endpoint == BrokerSocket {
		return true
	}
	address, ok := strings.CutPrefix(endpoint, "tcp://")
	if !ok {
		return false
	}
	host, port, err := net.SplitHostPort(address)
	return err == nil && host != "" && port != ""
}

// Token is an internal, memory-only protocol value, never a resource or event.
type Token struct {
	AccessToken string  `json:"accessToken"`
	AccountID   string  `json:"chatgptAccountId"`
	PlanType    *string `json:"chatgptPlanType"`
}
type Grant struct {
	Socket, Capability, Project, Account, Binding, AccountID string
	Scope                                                    string `json:"scope,omitempty"`
	// Agent is empty for Codex, which is all there was before.
	Agent string `json:"agent,omitempty"`
}

// Kind is the agent the grant supplies a token of.
func (g Grant) Kind() AgentKind {
	if g.Agent == "" {
		return Codex
	}
	return AgentKind(g.Agent)
}

type tokenRequest struct {
	PreviousAccountID string `json:"previousAccountId"`
	Refresh           bool   `json:"refresh"`
}
type brokered struct{ agent AgentKind }

func (b brokered) Info() BackendInfo {
	if b.agent == Claude {
		return BackendInfo{BrokeredAccessToken, "project", "account-login", "none"}
	}
	return BackendInfo{BrokeredAccessToken, "project", "account-login", "central-codex"}
}
func (b brokered) Binding(project, account string) (BindingSpec, error) {
	if err := Validate(account, string(b.agent)); err != nil {
		return BindingSpec{}, err
	}
	if project == "" {
		return BindingSpec{}, fmt.Errorf("project required for token supply authorization")
	}
	return BindingSpec{BindingID(project, account, BrokeredAccessToken), "project", "central/accounts/" + account}, nil
}
func (b brokered) Login(ctx context.Context, r LoginRequest) error {
	return CentralLogin(ctx, string(b.agent), r)
}
func (b brokered) Check(root, account string) error {
	g, err := ReadGrant(root, account)
	if err == nil && g.Kind() != b.agent {
		return fmt.Errorf("invalid token supply grant")
	}
	return err
}
func (b brokered) Launch(root, account string, env []string) (LaunchAuth, error) {
	if err := b.Check(root, account); err != nil {
		return LaunchAuth{}, err
	}
	if b.agent == Claude {
		// The token is not here: whoever starts the process fetches it, and
		// gives it to that process alone. A login the session made for itself
		// before stays where it is, and Claude prefers the variable to it.
		return LaunchAuth{Env: Environment(env, root, account, string(Claude)), ConfigDir: Config(root, account)}, nil
	}
	// External mode must never pick up a persisted managed grant or API key.
	if _, err := os.Lstat(filepath.Join(Config(root, account), "auth.json")); !os.IsNotExist(err) {
		return LaunchAuth{}, fmt.Errorf("brokered profile must not contain auth.json")
	}
	return LaunchAuth{Env: Environment(env, root, account, "codex"), Args: []string{"-c", `cli_auth_credentials_store="ephemeral"`, "-c", `model_provider="openai"`}, ConfigDir: Config(root, account)}, nil
}
func centralRoot(root string) string { return filepath.Join(root, "central") }
func centralLock(root, account string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Join(centralRoot(root), "run"), 0700); err != nil {
		return nil, err
	}
	if err := Prepare(centralRoot(root), account, "codex"); err != nil {
		return nil, err
	}
	return core.Lock(filepath.Join(Dir(centralRoot(root), account), "broker.lock"))
}

// loginHolder names the process running a central login, beside broker.lock.
const loginHolder = "login.pid"

// centralLoginLock takes the account's lock for a login. A login already in
// progress is one whose client may be gone -- `docker exec` leaves its process
// running when the client disconnects -- and a device code nobody can see
// holds the lock until it expires. Starting a login again is asking for a new
// one, so it ends that one and takes its place. Anything else holding the lock
// (a token refresh, a status check) is waited for briefly, never stopped.
func centralLoginLock(ctx context.Context, root, account string) (*os.File, error) {
	lock, err := centralLock(root, account)
	if err == nil {
		return lock, nil
	}
	if pid := loginInProgress(filepath.Join(Dir(centralRoot(root), account), loginHolder)); pid > 0 {
		if p, e := os.FindProcess(pid); e == nil {
			_ = p.Signal(syscall.SIGTERM)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		if lock, err = centralLock(root, account); err == nil {
			return lock, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("account authentication busy: another login or token refresh for %s did not finish", account)
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// loginInProgress is the pid in the holder file when that process is still a
// central login: a pid reused by something else is left alone.
func loginInProgress(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 || pid == os.Getpid() {
		return 0
	}
	cmdline, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil || !bytes.Contains(cmdline, []byte("_central-account-login")) {
		return 0
	}
	return pid
}

func decodeToken(raw []byte) (Token, error) {
	var v struct {
		Tokens struct {
			Access  string `json:"access_token"`
			Account string `json:"account_id"`
			Refresh string `json:"refresh_token"`
		} `json:"tokens"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Tokens.Access == "" || v.Tokens.Account == "" || v.Tokens.Refresh == "" {
		return Token{}, fmt.Errorf("central account requires managed Codex subscription login")
	}
	return Token{AccessToken: v.Tokens.Access, AccountID: v.Tokens.Account}, nil
}

// Workspace/account ID alone may be shared by multiple organization members.
// Pin the user subject as well, without treating decoded claims as verification.
// The official Codex login is responsible for authenticating the credential.
func credentialSubject(raw []byte) (string, error) {
	var v struct {
		Tokens struct {
			ID string `json:"id_token"`
		} `json:"tokens"`
	}
	if json.Unmarshal(raw, &v) != nil {
		return "", fmt.Errorf("invalid central credential")
	}
	parts := strings.Split(v.Tokens.ID, ".")
	if len(parts) != 3 {
		return "", fmt.Errorf("central login requires an identity token")
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", fmt.Errorf("invalid central identity token")
	}
	var claims struct {
		Sub string `json:"sub"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Sub == "" {
		return "", fmt.Errorf("central identity token has no subject")
	}
	token, err := decodeToken(raw)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(token.AccountID+"\x00"+claims.Sub))), nil
}

// CentralToken is what the projects of an account are supplied with.
func CentralToken(root, agent, account string) (Token, error) {
	if AgentKind(agent) == Claude {
		v, err := readClaudeToken(root, account)
		if err != nil {
			return Token{}, err
		}
		// The token does not say whose it is. The account's own name stands in,
		// so that a grant outlives the token being replaced by another.
		return Token{AccessToken: v.Token, AccountID: "claude:" + account}, nil
	}
	return codexToken(root, account)
}
func codexToken(root, account string) (Token, error) {
	raw, err := Credential(centralRoot(root), account, "codex")
	if err != nil {
		return Token{}, err
	}
	subject, err := credentialSubject(raw)
	if err != nil {
		return Token{}, err
	}
	var pinned string
	pin, err := os.ReadFile(filepath.Join(Dir(centralRoot(root), account), "subject.json"))
	if err != nil || json.Unmarshal(pin, &pinned) != nil || pinned != subject {
		return Token{}, fmt.Errorf("central account identity does not match its login pin")
	}
	return decodeToken(raw)
}

// CentralLogin makes the one login an account has.
func CentralLogin(ctx context.Context, agent string, r LoginRequest) error {
	if AgentKind(agent) == Claude {
		return claudeLogin(ctx, r)
	}
	return codexLogin(ctx, r)
}
func codexLogin(ctx context.Context, r LoginRequest) error {
	lock, err := centralLoginLock(ctx, r.Root, r.Account)
	if err != nil {
		return err
	}
	defer lock.Close()
	holder := filepath.Join(Dir(centralRoot(r.Root), r.Account), loginHolder)
	if err = os.WriteFile(holder, []byte(strconv.Itoa(os.Getpid())), 0600); err != nil {
		return err
	}
	defer os.Remove(holder)
	originalRoot := r.Root
	// Keep an immutable subject pin separate from rotating vendor credentials.
	pinPath := filepath.Join(Dir(centralRoot(originalRoot), r.Account), "subject.json")
	var pinned string
	if raw, e := os.ReadFile(pinPath); e == nil {
		if json.Unmarshal(raw, &pinned) != nil || pinned == "" {
			return fmt.Errorf("invalid account subject pin")
		}
	} else if !os.IsNotExist(e) {
		return e
	}
	if pinned == "" {
		if existing, e := Credential(centralRoot(originalRoot), r.Account, "codex"); e == nil {
			pinned, err = credentialSubject(existing)
			if err != nil {
				return err
			}
		}
	}
	r.Root = centralRoot(r.Root)
	r.Workspace = Dir(r.Root, r.Account)
	r.ValidateCredential = func(raw []byte) error {
		subject, e := credentialSubject(raw)
		if e != nil {
			return e
		}
		if pinned != "" && subject != pinned {
			return fmt.Errorf("login belongs to a different ChatGPT account; register a separate cxz account")
		}
		return nil
	}
	if err = (projectLocalOAuth{Codex}).Login(ctx, r); err != nil {
		return err
	}
	raw, err := Credential(centralRoot(originalRoot), r.Account, "codex")
	if err != nil {
		return err
	}
	subject, err := credentialSubject(raw)
	if err != nil {
		return err
	}
	return core.WriteJSON(pinPath, subject)
}
func grantPath(root, account string) string { return filepath.Join(Dir(root, account), "broker.json") }
func ReadGrant(root, account string) (Grant, error) {
	if err := Validate(account, "codex"); err != nil {
		return Grant{}, err
	}
	var g Grant
	raw, err := os.ReadFile(grantPath(root, account))
	if os.IsNotExist(err) {
		// A start through the Manager connects a project to an account, unless
		// the account has no login.
		return g, &LoginRequired{Account: account}
	}
	if err != nil {
		return g, fmt.Errorf("central account cannot be read in this project")
	}
	if json.Unmarshal(raw, &g) != nil || g.Account != account || g.Capability == "" || g.AccountID == "" || g.Socket == "" {
		return g, fmt.Errorf("invalid token supply grant")
	}
	err = validateGrantBinding(g)
	return g, err
}
func InstallGrant(root string, g Grant) error {
	if err := validateGrantBinding(g); err != nil {
		return err
	}
	if !validBrokerEndpoint(g.Socket) || len(g.Capability) != 64 || g.AccountID == "" {
		return fmt.Errorf("invalid token supply grant")
	}
	if err := Prepare(root, g.Account, string(g.Kind())); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(Config(root, g.Account), "auth.json")); !os.IsNotExist(err) {
		return fmt.Errorf("managed credentials must not be installed in a brokered project profile")
	}
	return core.WriteJSON(grantPath(root, g.Account), g)
}
func capabilityPath(root, capability string) string {
	return filepath.Join(root, "central", "grants", fmt.Sprintf("%x.json", sha256.Sum256([]byte(capability))))
}
func IssueGrant(root, agent, project, account string) (Grant, error) {
	return issueGrant(root, agent, project, account, "")
}
func IssueAuxiliaryGrant(root, agent, account string) (Grant, error) {
	return issueGrant(root, agent, "", account, "auxiliary")
}
func issueGrant(root, agent, project, account, scope string) (Grant, error) {
	if AgentKind(agent) == Codex {
		agent = ""
	}
	kind := Grant{Agent: agent}.Kind()
	token, err := CentralToken(root, string(kind), account)
	if err != nil {
		return Grant{}, err
	}
	spec, err := (brokered{kind}).Binding(project, account)
	if scope == "auxiliary" {
		spec = BindingSpec{ID: AuxiliaryBindingID(account)}
		err = Validate(account, string(kind))
	}
	if err != nil {
		return Grant{}, err
	}
	// Reuse a project/account capability on retries and manager restart.
	path := filepath.Join(root, "central", "bindings", spec.ID+".json")
	var g Grant
	if raw, e := os.ReadFile(path); e == nil {
		if json.Unmarshal(raw, &g) != nil || g.Scope != scope || g.Agent != agent || g.AccountID != token.AccountID || g.Project != project || g.Account != account || g.Binding != spec.ID || len(g.Capability) != 64 {
			return g, fmt.Errorf("central binding identity mismatch")
		}
	} else if !os.IsNotExist(e) {
		return g, e
	} else {
		var secret [32]byte
		if _, err = rand.Read(secret[:]); err != nil {
			return g, err
		}
		g = Grant{brokerEndpoint(), fmt.Sprintf("%x", secret), project, account, spec.ID, token.AccountID, scope, agent}
	}
	// A capability outlives where the broker is: the manager may have moved
	// from a Docker host to a cluster. The secret stays, the address follows.
	g.Socket = brokerEndpoint()
	for _, dir := range []string{filepath.Dir(path), filepath.Dir(capabilityPath(root, g.Capability))} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return g, err
		}
	}
	if err = core.WriteJSON(capabilityPath(root, g.Capability), g); err != nil {
		return g, err
	}
	return g, core.WriteJSON(path, g)
}

// StartBroker exposes only bearer-capability-scoped access tokens over a Unix
// socket. The shared tools mount is read-only; no credential files live there.
func StartBroker(root, socket string, refresh func(context.Context, string) error) (io.Closer, error) {
	if st, err := os.Lstat(socket); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("broker path is not a socket")
		}
		if err = os.Remove(socket); err != nil {
			return nil, err
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	ln, err := net.Listen("unix", socket)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(socket, 0666); err != nil {
		ln.Close()
		return nil, err
	}
	return serveBroker(ln, root, refresh), nil
}

// StartBrokerTCP serves the same broker on a TCP address, for projects that
// cannot reach the manager's socket. Every request still carries a
// capability; the address only decides who can ask.
func StartBrokerTCP(root, address string, refresh func(context.Context, string) error) (io.Closer, error) {
	ln, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	return serveBroker(ln, root, refresh), nil
}

func serveBroker(ln net.Listener, root string, refresh func(context.Context, string) error) io.Closer {
	srv := &http.Server{ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 9 * time.Second, IdleTimeout: 5 * time.Second}
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		fail := func() { http.Error(w, "central authentication unavailable or unauthorized", http.StatusForbidden) }
		if r.Method != "POST" || r.URL.Path != "/token" {
			fail()
			return
		}
		capability := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if len(capability) != 64 {
			fail()
			return
		}
		var g Grant
		raw, err := os.ReadFile(capabilityPath(root, capability))
		if err != nil || json.Unmarshal(raw, &g) != nil || g.Capability != capability || validateGrantBinding(g) != nil {
			fail()
			return
		}
		var req tokenRequest
		if json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req) != nil || (req.PreviousAccountID != "" && req.PreviousAccountID != g.AccountID) {
			fail()
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
		defer cancel()
		var lock *os.File
		for {
			lock, err = centralLock(root, g.Account)
			if err == nil {
				break
			}
			select {
			case <-ctx.Done():
				fail()
				return
			case <-time.After(25 * time.Millisecond):
			}
		}
		defer lock.Close()
		if req.Refresh && g.Kind() == Codex {
			if err = refresh(ctx, g.Account); err != nil {
				fail()
				return
			}
		}
		token, err := CentralToken(root, string(g.Kind()), g.Account)
		if err != nil || token.AccountID != g.AccountID {
			fail()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(token)
	})
	go srv.Serve(ln)
	return srv
}
func FetchToken(ctx context.Context, root, account, project, binding, previous string, refresh bool) (Token, error) {
	g, err := ReadGrant(root, account)
	if err != nil {
		return Token{}, err
	}
	if g.Scope != "" || g.Account != account || !projectid.Same(g.Project, project) || (g.Binding != binding && BindingID(project, account, BrokeredAccessToken) != binding) || (previous != "" && previous != g.AccountID) {
		return Token{}, fmt.Errorf("token request account/binding mismatch")
	}
	return fetchGrantToken(ctx, g, previous, refresh)
}
func fetchGrantToken(ctx context.Context, g Grant, previous string, refresh bool) (Token, error) {
	network, address := "unix", g.Socket
	if tcp, ok := strings.CutPrefix(g.Socket, "tcp://"); ok {
		network, address = "tcp", tcp
	}
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, address)
	}}
	defer transport.CloseIdleConnections()
	body, _ := json.Marshal(tokenRequest{previous, refresh})
	req, err := http.NewRequestWithContext(ctx, "POST", "http://broker/token", bytes.NewReader(body))
	if err != nil {
		return Token{}, err
	}
	req.Header.Set("Authorization", "Bearer "+g.Capability)
	res, err := (&http.Client{Transport: transport, Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return Token{}, fmt.Errorf("central authentication unavailable")
	}
	defer res.Body.Close()
	var token Token
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1024*1024)).Decode(&token) != nil || token.AccountID != g.AccountID || token.AccessToken == "" {
		return Token{}, fmt.Errorf("central authentication failed; check account login")
	}
	return token, nil
}

// Auxiliary grants cannot be used by a project or vice versa.
func AuxiliaryBindingID(account string) string {
	return BindingID("", account, "auxiliary:"+BrokeredAccessToken)
}
func validateGrantBinding(g Grant) error {
	if g.Scope == "auxiliary" {
		if e := Validate(g.Account, string(g.Kind())); e != nil {
			return e
		}
		if g.Project != "" || g.Binding != AuxiliaryBindingID(g.Account) {
			return fmt.Errorf("auxiliary binding mismatch")
		}
		return nil
	}
	if g.Scope != "" {
		return fmt.Errorf("unknown token grant scope")
	}
	_, err := ResolveBinding(string(g.Kind()), BrokeredAccessToken, g.Project, g.Account, g.Binding)
	return err
}
func FetchAuxiliaryToken(ctx context.Context, root, account, previous string, refresh bool) (Token, error) {
	g, e := ReadGrant(root, account)
	if e != nil {
		return Token{}, e
	}
	if g.Scope != "auxiliary" || validateGrantBinding(g) != nil || (previous != "" && g.AccountID != previous) {
		return Token{}, fmt.Errorf("auxiliary token grant mismatch")
	}
	return fetchGrantToken(ctx, g, previous, refresh)
}

// RevokeAuxiliaryGrant removes cxz token-supply authorization, not the central
// OAuth login or already-issued provider access tokens.
func RevokeAuxiliaryGrant(root, account string) error {
	if err := Validate(account, "codex"); err != nil {
		return err
	}
	path := filepath.Join(root, "central", "bindings", AuxiliaryBindingID(account)+".json")
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var g Grant
	if json.Unmarshal(b, &g) != nil || g.Scope != "auxiliary" || g.Account != account || validateGrantBinding(g) != nil {
		return fmt.Errorf("invalid auxiliary binding")
	}
	if err = os.Remove(capabilityPath(root, g.Capability)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Remove(path)
}

// RevokeProjectGrants removes token-supply capabilities, preserving central logins.
func RevokeProjectGrants(root, project string) error {
	paths, err := filepath.Glob(filepath.Join(root, "central", "bindings", "*.json"))
	if err != nil {
		return err
	}
	for _, path := range paths {
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var g Grant
		if err := json.Unmarshal(b, &g); err != nil {
			return err
		}
		if g.Project != project {
			continue
		}
		if err := validateGrantBinding(g); err != nil {
			return err
		}
		if filepath.Base(path) != g.Binding+".json" {
			return fmt.Errorf("binding filename mismatch")
		}
		if err := os.Remove(capabilityPath(root, g.Capability)); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	return nil
}

func revokeAccountGrants(ctx context.Context, root, account string) error {
	paths, err := filepath.Glob(filepath.Join(root, "central", "bindings", "*.json"))
	if err != nil {
		return err
	}
	for _, path := range paths {
		if err := ctx.Err(); err != nil {
			return err
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("cannot read token-supply authorization")
		}
		var grant Grant
		if json.Unmarshal(raw, &grant) != nil {
			return fmt.Errorf("invalid token-supply authorization")
		}
		if grant.Account != account {
			continue
		}
		if validateGrantBinding(grant) != nil || filepath.Base(path) != grant.Binding+".json" || len(grant.Capability) != 64 {
			return fmt.Errorf("invalid token-supply authorization")
		}
		for _, target := range []string{capabilityPath(root, grant.Capability), path} {
			if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
				return fmt.Errorf("cannot revoke token-supply authorization")
			}
		}
	}
	return nil
}
