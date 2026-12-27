// Package supervisor owns one Claude process independently of the daemon.
package supervisor

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/mcpruntime"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/lesomnus/cxz/internal/agentview"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/filemap"
	"github.com/lesomnus/cxz/internal/historypolicy"
	"github.com/lesomnus/cxz/internal/sessionfork"
	"github.com/lesomnus/cxz/internal/sessionstore"
	"github.com/lesomnus/cxz/internal/skillconfig"
	"github.com/lesomnus/cxz/internal/telemetry"
)

type Supervisor struct {
	telemetry        *telemetry.Publisher
	mcpInstructions  string
	lastActivity     time.Time
	updateClients    map[string]updateClient
	updateTools      map[string]bool
	updateBackground agentview.BackgroundState
	updateUnknown    bool
	updateBlocked    bool
	mu               sync.Mutex
	session          core.Session
	log              *sessionstore.Log
	// store is this session's own conversation file. Derived while the journal
	// is still written, so a failure to write it never stops a recording.
	store            *sessionstore.Store
	snap             core.Snapshot
	pending          map[string]core.Event
	receipts         map[string]record
	cmd              *exec.Cmd
	stdin            io.WriteCloser
	done             chan struct{}
	stopping         bool
	interrupted      bool
	batch            []core.Event
	buffering        bool
	codex            *codexProtocol
	quotaPolledAt    time.Time
	quotaRoot        string
	quotaDisabled    bool
	quotaRequested   time.Time
	modelOptions     []agentview.ModelOption
	modelRequested   time.Time
	modelAsked       bool
	modelDisabled    bool
	modelSource      string
	modelPages       []agentview.ModelOption
	effort           string
	appliedModel     string
	appliedEffort    string
	settingsSequence uint64
	settingsRequest  string
	settingsFor      string
	settingPending   string
	responseContext  core.ResponseMetadata
	responseTracking responseTracking
	// subagent is whose work the envelope being handled right now is. Claude
	// reports it as `parent_tool_use_id` on every line a subagent produces;
	// everything derived from that line is recorded as theirs. Set and cleared
	// inside consume, which holds the lock for its whole run.
	subagent *core.EventAgent
	// latest is the meaning of each polled state as it was last recorded, so a
	// poll that answers what the conversation already says records nothing.
	// See latest.go.
	latest map[string]string
	// recording is what of this session is written down. See recording.go.
	recording recording
	// retaining is whether a category's removal is not finished. See history.go.
	retaining bool
	// emptying is the last record a pass over a session from before the limits
	// per category still has to empty.
	emptying uint64
	// forking is the fork being copied out of this session, or nil. The copy
	// runs without mu, so this is what holds back the input that must come
	// after it. See fork.go.
	forking *forkState
	// forkClosed refuses further forks once this process is on its way out.
	forkClosed bool
	// forkHistory stands in for the provider history a fork copies, so a test
	// can hold a copy open.
	forkHistory func(sessionfork.HistorySource) sessionfork.HistorySource
	// secret is the token this agent was started with, if any. It is only kept
	// to be looked for in what the agent says.
	secret []byte
}
type record struct {
	Digest string `json:"digest,omitempty"`
	// Setting marks a command that changed a setting rather than speaking to the
	// agent, once its text is gone.
	Setting bool         `json:"setting,omitempty"`
	Op      string       `json:"op"`
	Command core.Command `json:"command"`
	Status  string       `json:"status"`
}

func Replay(events []core.Event) core.Snapshot {
	return ReplayFrom(core.Snapshot{State: "stopped", PermissionMode: "full"}, events)
}

// ReplayFrom advances a previously committed projection without revisiting its
// old events. Pending approvals are copied so callers retain an immutable snapshot.
func ReplayFrom(s core.Snapshot, events []core.Event) core.Snapshot {
	p := map[string]core.Event{}
	for _, e := range s.Pending {
		p[e.RequestID] = e
	}
	for _, e := range events {
		s.LastSeq = e.Seq
		switch e.Kind {
		case core.HistoryCheckpointKind:
			var checkpoint core.HistoryCheckpoint
			if json.Unmarshal(e.Payload, &checkpoint) == nil {
				s = checkpoint.Snapshot
				p = map[string]core.Event{}
				for _, v := range s.Pending {
					p[v.RequestID] = v
				}
			}
		case "permission":
			if e.Text == "ask" || e.Text == "full" {
				s.PermissionMode = e.Text
			}
		case "state":
			s.State = e.Text
			if s.RunID != e.RunID {
				p = map[string]core.Event{}
				// A message waiting for the previous run is not waiting for
				// this one: the agent it was addressed to is gone.
				s.Queued, s.QueuedID = "", ""
			}
			s.RunID = e.RunID
		case "queued":
			s.Queued, s.QueuedID = e.Text, e.RequestID
		case "input":
			if e.RequestID == s.QueuedID {
				s.Queued, s.QueuedID = "", ""
			}
		case "vendor":
			s.VendorID = e.Text
		case core.ForkBoundaryKind:
			s.State, s.RunID, s.VendorID, s.Queued, s.QueuedID = "stopped", "", "", "", ""
			p = map[string]core.Event{}
		case "approval":
			p[e.RequestID] = e
		case "approval_resolved":
			delete(p, e.RequestID)
		}
	}
	s.Pending = nil
	for _, e := range p {
		s.Pending = append(s.Pending, e)
	}
	sort.Slice(s.Pending, func(i, j int) bool { return s.Pending[i].Seq < s.Pending[j].Seq })
	return s
}
func Run(ctx context.Context, root, id string) error {
	dir := core.Dir(root, id)
	lock, e := core.Lock(filepath.Join(dir, "supervisor.lock"))
	if e != nil {
		return e
	}
	defer lock.Close()
	var session core.Session
	b, e := os.ReadFile(filepath.Join(dir, "session.json"))
	if e != nil {
		return e
	}
	if e = json.Unmarshal(b, &session); e != nil {
		return e
	}
	profile := accounts.SessionRoot(root, session.CreateID)
	if e = accounts.Prepare(profile, session.Account, session.Kind); e != nil {
		return e
	}
	profileLock, e := core.Lock(filepath.Join(accounts.Dir(profile, session.Account), "login.lock"))
	if e != nil {
		return e
	}
	defer profileLock.Close()
	// A later maintenance pass must give this run's interrupted temporary
	// files a fresh grace period after the process-group guard releases them.
	_ = os.Remove(filepath.Join(accounts.Dir(profile, session.Account), "maintenance-idle"))
	old := resume{Snapshot: Replay(nil)}
	l, e := sessionstore.OpenLog(ctx, dir, session.ID, old.add)
	if e != nil {
		return e
	}
	defer l.Close()
	s := &Supervisor{session: session, log: l, snap: core.Snapshot{State: "starting", RunID: core.ID(), VendorID: old.VendorID, PermissionMode: old.PermissionMode}, pending: map[string]core.Event{}, receipts: map[string]record{}, done: make(chan struct{})}
	for _, v := range old.events {
		if v.Kind == "setting" {
			s.restoreSetting(v.Text, v.Payload)
		}
		if v.Kind == historypolicy.AppliedKind {
			s.recording.restore(v)
		}
		if v.Kind == "intent" || v.Kind == "receipt" || (v.Kind == "permission" && v.RequestID != "") {
			var r record
			if json.Unmarshal(v.Payload, &r) == nil {
				s.receipts[r.Command.ClientID] = r
			}
		}
	}
	s.store = l.Store()
	s.recordState(ctx)
	s.quotaRoot = root
	s.event("state", "starting", "", nil, nil)
	s.applyRecording(root)
	// A message was waiting for an agent that no longer exists. This run is not
	// the one it was addressed to, so it is not delivered -- but it was the
	// user's text, and it is not going to vanish without being said.
	if old.Queued != "" {
		s.event("diagnostic", fmt.Sprintf("the message waiting to be sent did not survive the restart: %q", old.Queued), "", nil, nil)
	}
	// A trimmed conversation does not announce its floor again here. It begins
	// with its checkpoint and every reader turns that into the marker it shows
	// (eventview.FromCore), so repeating it appended one more event to the
	// conversation on every start: this session collected thirteen of them for
	// one floor, stacked among the newest messages where they read as though
	// history were being removed over and over. See cxz#286.
	args := claudeSessionArgs(s.session, s.effort, old.VendorID)
	if session.Kind == "codex" {
		// Codex does not persist an empty thread until its first turn. Starting
		// a fresh empty thread is safe only when no send intent ever existed.
		hasInput := false
		for _, r := range s.receipts {
			if r.Op == "send" && !r.Setting && !isSettingCommand(r.Command.Text) {
				hasInput = true
			}
		}
		if !hasInput && (session.Fork == nil || session.Fork.VendorID == "") {
			s.snap.VendorID = ""
		}
		s.codex = &codexProtocol{s: s}
		args = []string{"app-server", "--listen", "stdio://"}
	}
	if session.ProjectID != "" {
		launch, err := mcpruntime.Prepare(root, session.ID, s.snap.RunID)
		if err != nil {
			return err
		}
		exe, err := os.Executable()
		if err != nil {
			return err
		}
		args = mcpArgs(args, session.Kind, exe, root, session.ID, launch.Config)
		s.mcpInstructions = mcpruntime.Instructions(launch.Config)
	}
	auth, err := accounts.LaunchSession(root, session, os.Environ())
	if err != nil {
		return err
	}
	home := filepath.Join(accounts.Dir(accounts.SessionRoot(root, session.CreateID), session.Account), "home")
	if err := skillconfig.ApplyRuntime(root, session.ID, session.Kind, auth.ConfigDir, home, session.Workspace); err != nil {
		return err
	}
	if err := filemap.Apply(root, session.Kind, auth.ConfigDir, home, session.Workspace); err != nil {
		return err
	}
	if session.Kind != "codex" {
		delivered, err := deliverClaude(root, session, s.mcpInstructions)
		if err != nil {
			return err
		}
		args = append(args, delivered...)
	}
	args = append(args, auth.Args...)
	s.telemetry, args, auth.Env = telemetry.Prepare(root, session, s.snap.RunID, args, auth.Env)
	defer s.telemetry.Close()
	if session.AuthBackend == accounts.BrokeredAccessToken {
		fetch := func(previous string, refresh bool) (accounts.Token, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			return accounts.FetchToken(ctx, root, session.Account, session.AuthProjectID(), session.AuthBinding, previous, refresh)
		}
		if s.codex != nil {
			s.codex.token = fetch
		} else {
			token, err := fetch("", false)
			if err != nil {
				// Read as a login that is needed: see authview.
				s.event("diagnostic", "Central authentication unavailable; check account login", "", nil, nil)
				s.event("state", "failed", "", nil, nil)
				return err
			}
			// For this one process and nothing else that is started here.
			auth.Env = accounts.ClaudeEnvironment(auth.Env, token)
			s.secret = []byte(token.AccessToken)
		}
	}
	s.cmd = exec.Command(session.Agent, args...)
	s.cmd.Dir = session.Workspace
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Pdeathsig: syscall.SIGKILL}
	s.cmd.Env = auth.Env
	s.stdin, e = s.cmd.StdinPipe()
	if e != nil {
		return e
	}
	out, e := s.cmd.StdoutPipe()
	if e != nil {
		return e
	}
	// Diagnostics stay local and private. They are never sent through the RPC logs.
	errlog, e := os.OpenFile(filepath.Join(dir, "agent.stderr.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	defer errlog.Close()
	s.cmd.Stderr = errlog
	if e = s.cmd.Start(); e != nil {
		s.event("state", "failed", "", nil, nil)
		return e
	}
	defer s.kill()
	// A separate pipe watcher survives supervisor SIGKILL and reaps the entire
	// agent process group, including active shell children (Pdeathsig alone cannot).
	disarm, e := guard(s.cmd.Process.Pid, errlog, profileLock)
	if e != nil {
		return e
	}
	defer disarm()
	sock := core.Socket(root, id)
	if e = os.Remove(sock); e != nil && !os.IsNotExist(e) {
		return e
	}
	ln, e := net.Listen("unix", sock)
	if e != nil {
		return e
	}
	defer ln.Close()
	defer os.Remove(sock)
	if e = os.Chmod(sock, 0600); e != nil {
		return e
	}
	if e = core.WriteJSON(filepath.Join(dir, "pid.json"), map[string]int{"supervisor": os.Getpid(), "agent": s.cmd.Process.Pid}); e != nil {
		return e
	}
	srv := &http.Server{Handler: http.HandlerFunc(s.serve), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second}
	defer srv.Close()
	go srv.Serve(ln)
	go func() {
		defer close(s.done)
		if s.read(out) != nil {
			s.kill()
		}
		waitErr := s.cmd.Wait()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.clearPending()
		state := "interrupted"
		if s.stopping {
			state = "stopped"
		}
		if waitErr != nil && !s.stopping {
			state = "failed"
		}
		s.event("state", state, "", nil, nil)
	}()
	s.mu.Lock()
	if s.codex != nil {
		e = s.write(rpc("cxz-initialize", "initialize", map[string]any{"clientInfo": map[string]any{"name": "cxz", "version": "0.1.0"}, "capabilities": map[string]any{"experimentalApi": true}}))
	} else {
		e = s.write(map[string]any{"type": "control_request", "request_id": "initialize", "request": map[string]any{"subtype": "initialize", "hooks": map[string]any{}, "sdkMcpServers": []any{}}})
	}
	s.mu.Unlock()
	if e != nil {
		return e
	}
	quotaTick := time.NewTicker(time.Minute)
	defer quotaTick.Stop()
	sharedQuotaTick := time.NewTicker(5 * time.Second)
	defer sharedQuotaTick.Stop()
	for {
		select {
		case <-s.done:
			s.settleFork(ctx)
			return nil
		case <-sharedQuotaTick.C:
			s.mu.Lock()
			if s.codex != nil {
				s.codex.checkProgress(time.Now())
				s.codex.readBackground(time.Now(), false)
			}
			if s.codex == nil && (s.snap.State == "idle" || s.snap.State == "working" || s.snap.State == "waiting_input") {
				s.readClaudeQuota()
			}
			if s.retaining {
				s.maintainHistory(root)
			}
			s.mu.Unlock()
		case <-quotaTick.C:
			s.mu.Lock()
			s.maintainHistory(root)
			s.expireSetting()
			if !s.quotaDisabled && (s.snap.State == "idle" || s.snap.State == "working" || s.snap.State == "waiting_input") {
				if s.codex != nil {
					s.codex.readQuota()
				} else {
					s.readClaudeQuota()
				}
			}
			if s.snap.State == "idle" {
				s.readModels()
			}
			s.mu.Unlock()
		case <-ctx.Done():
			s.kill()
			<-s.done
			s.settleFork(ctx)
			return ctx.Err()
		}
	}
}
func (s *Supervisor) kill() {
	if s.cmd != nil && s.cmd.Process != nil {
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
	}
}

// Every state transition is durable before it is externally observable.
func (s *Supervisor) event(kind, text, id string, payload any, raw []byte, response ...core.ResponseMetadata) core.Event {
	s.observeUpdateEvent(kind, text, id)
	var b []byte
	if payload != nil {
		b, _ = json.Marshal(payload)
	}
	e := core.Event{SessionID: s.session.ID, RunID: s.snap.RunID, Kind: kind, Text: text, RequestID: id, Payload: b, Raw: raw}
	if s.subagent != nil {
		agent := *s.subagent
		e.Agent = &agent
	}
	if (kind == "assistant" || kind == "turn_end") && len(response) > 0 {
		metadata := response[0]
		e.Response = &metadata
	}
	var err error
	if s.buffering {
		e.Seq = s.snap.LastSeq + 1
		e.TimeMS = time.Now().UnixMilli()
		s.batch = append(s.batch, e)
	} else {
		e, err = s.log.Append(e)
	}
	if err != nil {
		s.kill()
		panic(fmt.Sprintf("conversation durability failure: %v", err))
	}
	s.snap.LastSeq = e.Seq
	if kind == "assistant" && e.Response != nil && e.Response.Phase != "subagent" && (e.Response.TurnID == "" || e.Response.TurnID == s.responseContext.TurnID) {
		s.responseTracking.last, s.responseTracking.phase = e.Seq, e.Response.Phase
		if e.Response.Phase == "final_answer" {
			s.responseTracking.final = e.Seq
		}
	}
	if kind == "tool_call" {
		s.responseTracking.tools++
	}
	if kind == "permission" {
		s.snap.PermissionMode = text
	}
	if kind == "state" {
		s.snap.State = text
	}
	// The live projection has to agree with ReplayFrom, which is what a restart
	// reads: the slot is the journal's, not a field that only this process has.
	if kind == "queued" {
		s.snap.Queued, s.snap.QueuedID = text, id
	}
	if kind == "input" && id == s.snap.QueuedID {
		s.snap.Queued, s.snap.QueuedID = "", ""
	}
	// Last, because the state recorded beside the records is the state those
	// records produced. Written before the reduction finished, it would
	// describe the session as it was one record ago.
	if !s.buffering {
		s.telemetry.Observe(e)
		s.recordState(context.Background())
	}
	return e
}
func (s *Supervisor) write(v any) error {
	b, e := json.Marshal(v)
	if e != nil {
		return e
	}
	_, e = s.stdin.Write(append(b, '\n'))
	return e
}
func (s *Supervisor) clearPending() {
	for id := range s.pending {
		s.event("approval_resolved", "canceled", id, nil, nil)
		delete(s.pending, id)
	}
}

// MaxLineBytes bounds one message from the agent. A message this large is a
// malfunction rather than a long answer, so the bound exists to stop a runaway
// stream from filling the journal, not to trim replies. It is the budget this
// reader has always had: an image a tool read comes back base64-encoded on this
// stream, which is the one thing here that legitimately runs to megabytes.
const MaxLineBytes = 16 << 20

// read consumes the agent's stream one line at a time, up to MaxLineBytes. A
// bufio.Scanner used to do this, but it discards the oversized line and then
// stops scanning, so one bad message killed the agent and left no record of
// what had arrived. Here the bytes that were read are journaled and the
// truncation is reported before the stream is abandoned: the rest of that line
// cannot be parsed, and resuming mid-line would feed the projection garbage.
// Only a read failure or an overflow is an error; EOF is the agent exiting.
func (s *Supervisor) read(out io.Reader) error {
	r := bufio.NewReaderSize(out, 64*1024)
	for {
		line, overflow, err := readLine(r, MaxLineBytes)
		line = s.withoutSecret(bytes.TrimRight(line, "\r\n"))
		if overflow {
			s.recordOverflow(line)
			return fmt.Errorf("agent message exceeds %d bytes; recorded %d and stopped reading", MaxLineBytes, len(line))
		}
		if len(line) > 0 {
			s.consume(line)
		}
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
	}
}

// withoutSecret takes the account's token out of what the agent says. The agent
// can read its own environment, and a tool that prints it would otherwise put a
// token that outlives the session into a conversation that is kept, exported
// and shown.
func (s *Supervisor) withoutSecret(line []byte) []byte {
	if len(s.secret) == 0 || !bytes.Contains(line, s.secret) {
		return line
	}
	return bytes.ReplaceAll(line, s.secret, []byte("[token removed by cxz]"))
}

// readLine reads through the next newline, reporting overflow instead of
// silently cutting: the caller has to know that what it holds is a fragment.
func readLine(r *bufio.Reader, limit int) ([]byte, bool, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(line)+len(chunk) > limit {
			// ReadSlice aliases the reader's buffer, so the fragment is copied.
			return append(line, chunk[:limit-len(line)]...), true, nil
		}
		line = append(line, chunk...)
		if err == bufio.ErrBufferFull {
			continue
		}
		return line, false, err
	}
}

// recordOverflow keeps the fragment in the journal as the vendor bytes it is,
// and states the truncation where a reader will see it. The raw event is not
// parsed by anyone, so an incomplete JSON object is stored, not projected.
func (s *Supervisor) recordOverflow(fragment []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := "the first %d were recorded and"
	if !s.recordRaw(fragment) {
		kept = "the %d that arrived were not recorded, and"
	}
	s.event("diagnostic", fmt.Sprintf("agent message exceeded %d bytes; "+kept+" the session stopped reading", MaxLineBytes, len(fragment)), "", nil, nil)
}
func (s *Supervisor) consume(raw []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observeUpdateRaw(raw)
	s.buffering = true
	s.batch = nil
	defer func() {
		completed := false
		for _, e := range s.batch {
			completed = completed || e.Kind == "turn_end"
		}
		// A reply that changed nothing leaves nothing to record.
		var committed []core.Event
		var err error
		if len(s.batch) > 0 {
			committed, err = s.log.AppendBatch(s.batch)
		}
		s.buffering = false
		s.batch = nil
		if err != nil {
			s.kill()
			panic(fmt.Sprintf("conversation durability failure: %v", err))
		}
		if len(committed) > 0 {
			s.recordState(context.Background())
		}
		for _, e := range committed {
			s.telemetry.Observe(e)
		}
		s.approvePending()
		s.deliverQueued()
		if completed && s.quotaRoot != "" {
			s.maintainHistory(s.quotaRoot)
		}
	}()
	s.recordRaw(raw)
	if s.codex != nil {
		s.codex.consume(raw)
		return
	}
	var v struct {
		Type            string         `json:"type"`
		Subtype         string         `json:"subtype"`
		SessionID       string         `json:"session_id"`
		RequestID       string         `json:"request_id"`
		ParentToolUseID *string        `json:"parent_tool_use_id"`
		SubagentType    string         `json:"subagent_type"`
		Request         map[string]any `json:"request"`
		Response        struct {
			RequestID string          `json:"request_id"`
			Subtype   string          `json:"subtype"`
			Response  json.RawMessage `json:"response"`
			Error     string          `json:"error"`
		} `json:"response"`
		Message struct {
			Model   string          `json:"model"`
			Usage   json.RawMessage `json:"usage"`
			Content json.RawMessage `json:"content"`
		} `json:"message"`
		Result  string `json:"result"`
		IsError bool   `json:"is_error"`
	}
	if json.Unmarshal(raw, &v) != nil {
		s.event("diagnostic", "invalid agent JSON", "", nil, nil)
		return
	}
	// Whose line this is, for everything recorded while it is handled. The raw
	// event above keeps the field in its own body either way.
	if v.ParentToolUseID != nil && *v.ParentToolUseID != "" {
		s.subagent = &core.EventAgent{ID: *v.ParentToolUseID, Type: v.SubagentType}
		defer func() { s.subagent = nil }()
	}
	if v.SessionID != "" && v.SessionID != s.snap.VendorID {
		if s.session.Fork != nil && v.SessionID == s.session.Fork.VendorID {
			s.event("diagnostic", "Claude did not create an independent fork", "", nil, nil)
			s.event("state", "failed", "", nil, nil)
			s.kill()
			return
		}
		s.snap.VendorID = v.SessionID
		s.event("vendor", v.SessionID, "", nil, nil)
	}
	switch v.Type {
	case "rate_limit_event":
		s.event("usage", "rate_limit_event", "", json.RawMessage(raw), nil)
	case "system":
		if v.Subtype == "compact_boundary" {
			s.event("compact", "completed", "", json.RawMessage(raw), nil)
		}
	case "control_response":
		if strings.HasPrefix(v.Response.RequestID, "cxz-settings-") {
			s.receiveClaudeSettings(v.Response.RequestID, v.Response.Subtype == "success", v.Response.Response)
			return
		}
		if v.Response.RequestID == "cxz-models" {
			if v.Response.Subtype == "success" {
				s.modelOptions = agentview.Models("claude", v.Response.Response)
				s.modelSource = "list_models"
				s.publishModels()
			} else {
				text := strings.ToLower(v.Response.Error)
				s.modelDisabled = strings.Contains(text, "unsupported") || strings.Contains(text, "unknown")
				s.event("models_status", "unavailable", "", nil, nil)
			}
			return
		}
		if strings.HasPrefix(v.Response.RequestID, "cxz-setting-") {
			id := strings.TrimPrefix(v.Response.RequestID, "cxz-setting-")
			if id != s.settingPending {
				return
			}
			if v.Response.Subtype == "success" {
				// A successful control can still be capped or ignored. Persist
				// effort only after the CLI reports what it actually applied.
				if fields := strings.Fields(s.receipts[id].Command.Text); len(fields) == 2 && fields[0] == "/effort" {
					s.readClaudeSettings(id)
					return
				}
				s.appliedModel, s.appliedEffort = "", ""
			}
			s.finishSetting(id, v.Response.Subtype == "success")
			if v.Response.Subtype == "success" {
				s.readClaudeSettings("")
			}
			return
		}
		if v.Response.RequestID == "cxz-quota" {
			s.quotaRequested = time.Time{}
			if v.Response.Subtype == "success" {
				s.publishClaudeQuota(v.Response.Response)
			} else if text := strings.ToLower(v.Response.Error); strings.Contains(text, "unsupported") || strings.Contains(text, "unknown control") {
				s.quotaDisabled = true
				s.event("usage_status", "unsupported", "", nil, nil)
			} else {
				s.event("usage_status", "error", "", nil, nil)
			}
			return
		}
		if v.Response.RequestID == "initialize" {
			if v.Response.Subtype == "success" {
				s.modelOptions = agentview.Models("claude", v.Response.Response)
				s.publishModels()
				s.event("state", "idle", "", nil, nil)
				s.readClaudeQuota()
				s.readModels()
			} else {
				s.event("state", "failed", "", nil, nil)
				s.kill()
			}
		}
	case "control_request":
		if v.Request["subtype"] != "can_use_tool" {
			_ = s.write(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "error", "request_id": v.RequestID, "error": "unsupported control request"}})
			return
		}
		name, _ := v.Request["tool_name"].(string)
		p := s.event("approval", name, v.RequestID, v.Request, nil)
		s.pending[v.RequestID] = p
		s.event("state", "waiting_input", "", nil, nil)
	case "control_cancel_request":
		delete(s.pending, v.RequestID)
		s.event("approval_resolved", "canceled", v.RequestID, nil, nil)
		if len(s.pending) == 0 && s.snap.State == "waiting_input" {
			s.event("state", "working", "", nil, nil)
		}
	case "assistant", "user":
		if v.Type == "assistant" && len(v.Message.Usage) > 0 {
			s.event("usage", "context/message", "", map[string]any{"model": v.Message.Model, "usage": v.Message.Usage}, nil)
		}
		var blocks []struct {
			Type      string `json:"type"`
			Text      string `json:"text"`
			Name      string `json:"name"`
			ID        string `json:"id"`
			Content   any    `json:"content"`
			Input     any    `json:"input"`
			ToolUseID string `json:"tool_use_id"`
			IsError   bool   `json:"is_error"`
		}
		if json.Unmarshal(v.Message.Content, &blocks) != nil {
			return
		}
		for _, b := range blocks {
			switch b.Type {
			case "text":
				if v.Type == "assistant" {
					metadata := s.responseContext
					if s.subagent != nil {
						metadata = core.ResponseMetadata{Phase: "subagent"}
					}
					if v.Message.Model != "" {
						metadata.Model, metadata.ModelSource = v.Message.Model, "response"
					}
					s.event("assistant", b.Text, "", nil, nil, metadata)
				}
			case "tool_use":
				s.event("tool_call", b.Name, b.ID, b.Input, nil)
			case "tool_result":
				s.event("tool_result", "", b.ToolUseID, map[string]any{"content": b.Content, "is_error": b.IsError, "tool_use_id": b.ToolUseID}, nil)
			}
		}
	case "result":
		s.clearPending()
		result := "completed"
		if v.IsError || strings.HasPrefix(v.Subtype, "error") {
			result = "failed"
		}
		if s.interrupted {
			result = "interrupted"
		}
		s.interrupted = false
		metadata := s.completeResponse(result, raw)
		s.event("turn_end", result, "", json.RawMessage(raw), nil, metadata)
		s.responseContext = core.ResponseMetadata{}
		s.responseTracking = responseTracking{}
		s.event("state", "idle", "", nil, nil)
		s.readClaudeQuota()
	}
}
func (s *Supervisor) execute(op string, c core.Command) (core.Receipt, error) {
	return s.executeContext(context.Background(), op, c)
}

func (s *Supervisor) executeContext(ctx context.Context, op string, c core.Command) (core.Receipt, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if WaitsForFork(op) {
		if err := s.awaitFork(ctx); err != nil {
			return core.Receipt{ClientID: c.ClientID}, err
		}
	}
	return s.executeLocked(op, c)
}

func (s *Supervisor) executeLocked(op string, c core.Command) (core.Receipt, error) {
	receipt := core.Receipt{ClientID: c.ClientID}
	if c.ClientID == "" {
		return receipt, errors.New("client_id required")
	}
	if old, ok := s.receipts[c.ClientID]; ok {
		a, _ := json.Marshal(old.Command)
		b, _ := json.Marshal(c)
		if old.Op != op || (old.Digest != "" && old.Digest != commandDigest(c)) || (old.Digest == "" && !bytes.Equal(a, b)) {
			return receipt, errors.New("client_id reused with different command")
		}
		receipt.Status = old.Status
		return receipt, nil
	}
	if c.RunID != s.snap.RunID {
		return receipt, errors.New("stale run_id; refresh session")
	}
	if op == "permission" {
		return s.setPermission(c)
	}
	if op == "update-stop" {
		if reason := s.updateReason(time.Now(), s.busyProcess()); reason != "" {
			return receipt, errors.New(reason)
		}
		op = "stop"
		s.event("update", "applying agent update", "", nil, nil)
	}
	if op == "unqueue" {
		return s.unqueue(c)
	}
	if op == "models" {
		return s.refreshModels(c)
	}
	if op == "send" {
		if isSettingCommand(c.Text) {
			return s.configure(c)
		}
		if s.settingPending != "" {
			return receipt, errors.New("model/effort update pending; wait for confirmation")
		}
		if c.Text == "" {
			return receipt, errors.New("text required")
		}
		// One slot: what is waiting stays one nameable thing that can be shown
		// and cancelled. Delivery of that message is the exception, since it is
		// the slot emptying rather than a second message arriving.
		if s.snap.Queued != "" && s.snap.QueuedID != c.ClientID {
			return receipt, errors.New("a message is already waiting for the agent; cancel it or wait")
		}
	}
	var wire any
	if s.codex != nil {
		var err error
		wire, err = s.codex.command(op, c)
		if errors.Is(err, errQueueInput) {
			return s.enqueue(c)
		}
		if err != nil {
			return receipt, err
		}
	} else {
		switch op {
		case "send":
			// Claude takes one message per turn, so a message sent into a turn
			// waits for its end. The wait is cxz's, not the agent's: the CLI
			// would queue it too, but once written it cannot be taken back.
			if s.snap.State != "idle" {
				return s.enqueue(c)
			}
			wire = map[string]any{"type": "user", "session_id": "", "parent_tool_use_id": nil, "message": map[string]any{"role": "user", "content": c.Text}}
			s.responseContext = s.claudeResponseContext()
			s.responseTracking = responseTracking{started: time.Now()}
		case "reply":
			p, ok := s.pending[c.RequestID]
			if !ok {
				return receipt, errors.New("approval is stale or already resolved")
			}
			var request struct {
				Tool  string         `json:"tool_name"`
				Input map[string]any `json:"input"`
			}
			if e := json.Unmarshal(p.Payload, &request); e != nil {
				return receipt, e
			}
			response := map[string]any{"behavior": "deny", "message": "User denied this request."}
			if c.Allow {
				if request.Tool == "AskUserQuestion" {
					answerValues := c.Answers
					if len(c.Selections) > 0 {
						questions, err := agentview.Questions("claude", request.Tool, p.Payload)
						if err != nil {
							return receipt, err
						}
						values, err := agentview.NormalizeAnswers(questions, c.Selections)
						if err != nil {
							return receipt, err
						}
						answers, annotations := agentview.ClaudeAnswerAnnotations(questions, values)
						answerValues = answers
						if len(annotations) > 0 {
							request.Input["annotations"] = annotations
						}
					}
					qs, _ := request.Input["questions"].([]any)
					if len(qs) == 0 {
						return receipt, errors.New("question payload missing")
					}
					for _, q := range qs {
						m, _ := q.(map[string]any)
						key, _ := m["question"].(string)
						if answerValues[key] == "" {
							return receipt, fmt.Errorf("answer required for %q", key)
						}
					}
					request.Input["answers"] = answerValues
				}
				response = map[string]any{"behavior": "allow", "updatedInput": request.Input}
			}
			wire = map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": c.RequestID, "response": response}}
		case "interrupt":
			if s.snap.State != "working" && s.snap.State != "waiting_input" {
				return receipt, errors.New("no active turn")
			}
			wire = map[string]any{"type": "control_request", "request_id": c.ClientID, "request": map[string]any{"subtype": "interrupt"}}
		case "stop":
		default:
			return receipt, errors.New("unknown command")
		}
	}
	r := record{Op: op, Command: c, Status: "delivery_unknown"}
	asyncReply := op == "reply" && s.pending[c.RequestID].Text == agentview.CodexAsyncQuestion
	resolved := map[bool]string{true: "allowed", false: "denied"}[c.Allow]
	if s.codex != nil && op == "reply" && s.pending[c.RequestID].Text == agentview.CodexElicitation {
		reply := wire.(map[string]any)["result"].(map[string]any)
		switch reply["action"] {
		case "decline":
			resolved = "denied"
		case "cancel":
			resolved = "canceled"
		}
	}

	s.event("intent", op, c.ClientID, r, nil)
	s.receipts[c.ClientID] = r
	switch op {
	case "send":
		// A steered message is not in the conversation until Codex says it took
		// it, so it stays in the slot and the journal records it as waiting.
		if s.codex != nil && s.codex.steering[`"`+c.ClientID+`"`].ClientID != "" {
			s.event("queued", c.Text, c.ClientID, nil, nil)
			break
		}
		s.event("input", c.Text, c.ClientID, nil, nil)
		// A turn waiting on an approval is still waiting on it: saying "working"
		// here would bury the approval the session is blocked on.
		if s.snap.State != "working" && s.snap.State != "waiting_input" {
			s.event("state", "working", "", nil, nil)
		}
	case "reply":
		pending := s.pending[c.RequestID]
		answerRecord := agentview.QuestionReply(s.session.Kind, pending.Text, pending.Payload, resolved, c.Answers, c.Selections)
		delete(s.pending, c.RequestID)
		// Keep ordinary permission resolutions unchanged, including nil payloads.
		if answerRecord != nil {
			s.event("approval_resolved", resolved, c.RequestID, answerRecord, nil)
		} else {
			s.event("approval_resolved", resolved, c.RequestID, nil, nil)
		}
		if asyncReply {
			if c.Allow {
				s.event("state", "working", "", nil, nil)
			}
		} else if !s.hasBlockingPending() {
			s.event("state", "working", "", nil, nil)
		}
	case "interrupt":
		s.interrupted = true
		s.clearPending()
		// You interrupted to change direction, so a message written for the old
		// one is not what you want delivered the moment the turn stops.
		s.dropQueued("the turn was interrupted")
		s.event("state", "working", "", nil, nil)
	case "stop":
		s.stopping = true
		s.cancelFork(errForkStopped)
		s.dropQueued("the agent was stopped")
		s.event("state", "stopping", "", nil, nil)
	}
	if wire != nil {
		if e := s.write(wire); e != nil {
			s.kill()
			return core.Receipt{ClientID: c.ClientID, Status: "delivery_unknown"}, nil
		}
	}
	r.Status = "accepted"
	r = s.settle(op, r)
	receipt.Status = r.Status
	return receipt, nil
}
func (s *Supervisor) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if s.serveFork(w, r) {
		return
	}
	if s.serveUpdate(w, r) {
		return
	}
	if r.Method == "GET" && r.URL.Path == "/status" {
		s.mu.Lock()
		v := s.snap
		v.Pending = nil
		for _, p := range s.pending {
			v.Pending = append(v.Pending, p)
		}
		s.mu.Unlock()
		json.NewEncoder(w).Encode(v)
		return
	}
	if r.Method != "POST" {
		http.NotFound(w, r)
		return
	}
	var c core.Command
	if e := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024*1024)).Decode(&c); e != nil {
		http.Error(w, e.Error(), 400)
		return
	}
	if WaitsForFork(r.URL.Path[1:]) {
		extendForFork(w)
	}
	v, e := s.executeContext(r.Context(), r.URL.Path[1:], c)
	if e != nil {
		http.Error(w, e.Error(), 409)
		return
	}
	json.NewEncoder(w).Encode(v)
	if r.URL.Path == "/stop" || r.URL.Path == "/update-stop" {
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		s.kill()
	}
}
func Call(ctx context.Context, root, id, op string, in, out any) error {
	tr := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", core.Socket(root, id))
	}}
	defer tr.CloseIdleConnections()
	method := "GET"
	var body io.Reader
	if in != nil {
		b, e := json.Marshal(in)
		if e != nil {
			return e
		}
		body = bytes.NewReader(b)
		method = "POST"
	}
	req, e := http.NewRequestWithContext(ctx, method, "http://unix/"+op, body)
	if e != nil {
		return e
	}
	timeout := 5 * time.Second
	if op == "fork" {
		// The supervisor ends the fork itself; this only has to outlast it, so
		// that what comes back is its reason rather than a broken connection.
		timeout = sessionfork.Deadline + forkGrace
	}
	res, e := (&http.Client{Transport: tr, Timeout: timeout}).Do(req)
	if e != nil {
		return e
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return fmt.Errorf("supervisor %s: %s", strconv.Itoa(res.StatusCode), b)
	}
	return json.NewDecoder(res.Body).Decode(out)
}
