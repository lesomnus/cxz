package tui

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/viewport"
	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/versionpin"
	"google.golang.org/grpc"
)

const draftID, otherDraftID = "aaaaaaaaaaaaaaaaaaaaaaaa", "bbbbbbbbbbbbbbbbbbbbbbbb"

func emptyModel() *model {
	return &model{ctx: context.Background(), client: draftClient{}, input: newComposer(), view: viewport.New(80, 15), events: map[string][]*api.Event{}, cursor: map[string]uint64{}, width: 80, height: 24}
}

// draftClient has nothing to say about a session.
type draftClient struct{ api.SessionsClient }

func (draftClient) Watch(context.Context, *api.WatchRequest, ...grpc.CallOption) (grpc.ServerStreamingClient[api.Event], error) {
	return nil, io.EOF
}

// draftModel is a TUI that was started on a session and has just listed it.
func draftModel(t *testing.T, root, id string) *model {
	t.Helper()
	m := emptyModel()
	m.draftStore = newDraftStore(versionpin.Client{Root: root}, true)
	m.sessions, m.wantID = nil, id
	m.projectView = id == ""
	m.Update(draftSessions(id))
	return m
}
func draftSessions(id string) listing {
	prefix, _, ok := strings.Cut(id, "::")
	if ok {
		prefix += "::"
	} else {
		prefix = ""
	}
	return listing{sessions: []*api.Session{
		{Id: prefix + draftID, RunId: "run", ProjectId: prefix + "p", State: "idle"},
		{Id: prefix + otherDraftID, RunId: "run", ProjectId: prefix + "p", State: "idle"},
	}}
}

func TestDraftIsThereForTheNextTUI(t *testing.T) {
	root := t.TempDir()
	m := draftModel(t, root, draftID)
	m.input.SetValue("half a\nthought")
	if err := m.keepDrafts(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "drafts", draftID+".json")
	if info, err := os.Stat(path); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal(info, err)
	}
	if info, err := os.Stat(filepath.Dir(path)); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0700 {
		t.Fatal(info, err)
	}

	// It is the session's: not another's, and the same over a connection.
	if got := draftModel(t, root, otherDraftID); got.input.Value() != "" {
		t.Fatal(got.input.Value())
	}
	m = draftModel(t, root, "far::"+draftID)
	if m.input.Value() != "half a\nthought" || !strings.Contains(m.notice, "restored") {
		t.Fatalf("%q %q", m.input.Value(), m.notice)
	}
	// Leaving it as it was does not write it again.
	old := time.Now().Add(-time.Hour)
	os.Chtimes(path, old, old)
	if err := m.keepDrafts(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || time.Since(info.ModTime()) < time.Minute {
		t.Fatal("rewritten", err)
	}
	// Clearing it is forgetting it.
	m.input.Reset()
	if err := m.keepDrafts(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestDraftOfEachSessionIsKept(t *testing.T) {
	root := t.TempDir()
	m := draftModel(t, root, draftID)
	m.input.SetValue("one")
	// Opened from a search result.
	m.wantID = otherDraftID
	m.Update(draftSessions(""))
	if m.input.Value() != "" || m.current().Id != otherDraftID {
		t.Fatalf("%q followed to %s", m.input.Value(), m.current().Id)
	}
	m.input.SetValue("two")
	if err := m.keepDrafts(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{draftID: "one", otherDraftID: "two"} {
		if got := draftModel(t, root, id).input.Value(); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}

func TestSentDraftIsForgottenAtOnce(t *testing.T) {
	root := t.TempDir()
	m := draftModel(t, root, draftID)
	m.input.SetValue("send me")
	m.keepDrafts()
	m = draftModel(t, root, draftID)
	m.sendPastes("send me", "send me")
	if entries, _ := os.ReadDir(filepath.Join(root, "drafts")); len(entries) != 0 {
		t.Fatal("a sent draft would come back", entries)
	}
}

func TestDraftKeepsItsChipsButNoSecret(t *testing.T) {
	root := t.TempDir()
	m := draftModel(t, root, draftID)
	upload := func(label string, done bool) string {
		p := &pastedText{file: true, path: "/uploads/" + label, owner: draftID, attachment: &fileUpload{label: label, name: label, size: 2048, done: done}}
		p.token = p.fileChip()
		m.pastes[p.token] = p
		return p.token
	}
	paste := "[Paste 01234567 · 4L · 9B]"
	m.pastes = map[string]*pastedText{
		paste:        {token: paste, body: "a\nb\nc\nd", owner: draftID},
		"[Redacted]": {token: "[Redacted]", owner: draftID, secret: true},
		"[Paste x]":  {token: "[Paste x]", body: "not in the draft"},
	}
	m.redactions = map[string]*redaction{"[Redacted]": {body: []byte("hunter2"), id: draftID, run: "run"}}
	done, unfinished := upload("a.txt", true), upload("b.txt", false)
	m.input.SetValue("see " + paste + " and " + done + " with [Redacted]" + unfinished + "!")
	if err := m.keepDrafts(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "drafts", draftID+".json"))
	if err != nil || strings.Contains(string(b), "hunter2") || strings.Contains(string(b), "Redacted") || strings.Contains(string(b), "not in the draft") {
		t.Fatal(string(b), err)
	}

	m = draftModel(t, root, draftID)
	want := "see a\nb\nc\nd and [Attached file: /uploads/a.txt — read this file for the content] with !"
	if got := expandPastes(m.input.Value(), m.pastes); got != want {
		t.Fatalf("%q", got)
	}
	if !m.fileAttachmentsReady(m.input.Value()) || !strings.Contains(m.notice, "without its secrets") {
		t.Fatal(m.notice)
	}
}

func TestTypingBeforeTheSessionIsListedIsKept(t *testing.T) {
	root := t.TempDir()
	m := draftModel(t, root, draftID)
	m.input.SetValue("first ")
	m.keepDrafts()

	early := func() *model {
		m := emptyModel()
		m.draftStore = newDraftStore(versionpin.Client{Root: root}, true)
		m.sessions, m.wantID = nil, draftID
		m.input.SetValue("second")
		return m
	}
	m = early()
	m.Update(draftSessions(""))
	if m.input.Value() != "first second" {
		t.Fatalf("%q", m.input.Value())
	}
	m = early()
	if err := m.keepDrafts(); err != nil {
		t.Fatal(err)
	}
	if got := draftModel(t, root, draftID).input.Value(); got != "first second" {
		t.Fatalf("%q", got)
	}
}

func TestDraftFilesThatAreNotUsable(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "drafts")
	os.Mkdir(dir, 0700)
	path := filepath.Join(dir, draftID+".json")
	os.WriteFile(path, []byte("{"), 0600)
	m := draftModel(t, root, draftID)
	if m.input.Value() != "" || !strings.Contains(m.notice, "could not be read") {
		t.Fatal(m.notice)
	}
	if err := m.keepDrafts(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("what could not be read was removed", err)
	}
	old := time.Now().Add(-draftLifetime - time.Hour)
	os.Chtimes(path, old, old)
	m.keepDrafts()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("an old draft stayed", err)
	}
	for _, id := range []string{"../token", "", "a/b", `a\b`} {
		if p := m.draftStore.path(id); p != "" {
			t.Error(id, p)
		}
	}
	// Without a directory of the client's there is nowhere to keep one.
	m = emptyModel()
	m.draftStore = newDraftStore(versionpin.Client{}, false)
	m.input.SetValue("x")
	if err := m.keepDrafts(); err != nil {
		t.Fatal(err)
	}
}
