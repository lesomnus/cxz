package tui

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/multiclient"
	"github.com/lesomnus/cxz/internal/versionpin"
)

const (
	// A draft nobody came back to is forgotten.
	draftLifetime = 90 * 24 * time.Hour
	// More than the pastes one TUI holds, so that what was written can be read.
	maxDraftFile = 256 << 20
)

// draftStore keeps what was typed and not sent between one TUI and the next, a
// private file per session under the client's state directory. It is this
// client's alone: the server never sees a draft. A nil store keeps nothing.
type draftStore struct {
	dir string
	// held is the text a session's file has, for those this TUI read or wrote.
	held map[string]string
}

type storedDraft struct {
	Text   string        `json:"text"`
	Pastes []storedPaste `json:"pastes,omitempty"`
	// Dropped is that something was left out: a secret is never written here,
	// and an upload that did not finish has nothing to refer to.
	Dropped bool `json:"dropped,omitempty"`
}

// storedPaste is what a chip in the text stands for.
type storedPaste struct {
	Token string `json:"token"`
	Body  string `json:"body,omitempty"`
	Path  string `json:"path,omitempty"`
	File  bool   `json:"file,omitempty"`
	// Label, Name and Size are of an attached file.
	Label string `json:"label,omitempty"`
	Name  string `json:"name,omitempty"`
	Size  int64  `json:"size,omitempty"`
}

func newDraftStore(c versionpin.Client, ok bool) *draftStore {
	if !ok || c.Root == "" {
		return nil
	}
	return &draftStore{dir: filepath.Join(c.Root, "drafts"), held: map[string]string{}}
}

var draftName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// path is by the session's own ID, which is the same over every connection
// that leads to it.
func (d *draftStore) path(session string) string {
	_, id := multiclient.Split(session)
	if d == nil || !draftName.MatchString(id) {
		return ""
	}
	return filepath.Join(d.dir, id+".json")
}

func (d *draftStore) load(session string) (storedDraft, error) {
	var v storedDraft
	path := d.path(session)
	if path == "" {
		return v, nil
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxDraftFile+1))
	if err != nil {
		return v, err
	}
	if len(b) > maxDraftFile {
		return v, fmt.Errorf("it is too large")
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return storedDraft{}, fmt.Errorf("it is damaged")
	}
	d.held[session] = v.Text
	return v, nil
}

func (d *draftStore) save(session string, v storedDraft) error {
	path := d.path(session)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(d.dir, 0700); err != nil {
		return err
	}
	if err := core.WriteJSON(path, v); err != nil {
		return err
	}
	d.held[session] = v.Text
	return nil
}

// forget removes the file this TUI knows a session to have.
func (d *draftStore) forget(session string) error {
	if d == nil || d.held[session] == "" {
		return nil
	}
	return d.remove(session)
}

func (d *draftStore) remove(session string) error {
	if d.path(session) == "" {
		return nil
	}
	delete(d.held, session)
	if err := os.Remove(d.path(session)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (d *draftStore) prune(now time.Time) {
	if d == nil {
		return
	}
	entries, _ := os.ReadDir(d.dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) > draftLifetime {
			os.Remove(filepath.Join(d.dir, e.Name()))
		}
	}
}

// loadDraft reads a session's draft from before this TUI, once.
func (m *model) loadDraft(id string) {
	if m.draftStore == nil || m.draftsLoaded[id] {
		return
	}
	if m.draftsLoaded == nil {
		m.draftsLoaded = map[string]bool{}
	}
	m.draftsLoaded[id] = true
	if m.drafts[id] != "" {
		return
	}
	v, err := m.draftStore.load(id)
	if err != nil {
		m.notice = "The saved draft could not be read: " + safeText(err.Error())
		return
	}
	if v.Text == "" {
		return
	}
	if m.pastes == nil {
		m.pastes = map[string]*pastedText{}
	}
	text := v.Text
	for _, s := range v.Pastes {
		if s.Token == "" || !strings.Contains(text, s.Token) {
			continue
		}
		p := &pastedText{token: s.Token, body: s.Body, path: s.Path, file: s.File, owner: id}
		if s.Label != "" {
			p.attachment = &fileUpload{session: id, name: s.Name, label: m.attachmentLabel(s.Label), size: s.Size, received: s.Size, done: true}
			p.token = p.fileChip()
			text = strings.ReplaceAll(text, s.Token, p.token)
		}
		m.pastes[p.token] = p
	}
	if m.drafts == nil {
		m.drafts = map[string]string{}
	}
	m.drafts[id] = text
	m.draftStore.held[id] = text
	m.notice = "Unsent draft restored"
	if v.Dropped {
		m.notice += " without its secrets and unfinished uploads"
	}
}

// takeDraft gives the composer to the session that was just opened by name. What
// was typed before it was there goes behind the draft it had.
func (m *model) takeDraft() {
	s := m.current()
	if s == nil || m.projectView || m.creating || m.composerID == s.Id {
		return
	}
	typed := m.input.Value()
	if m.composerID != "" {
		if m.drafts == nil {
			m.drafts = map[string]string{}
		}
		m.drafts[m.composerID], typed = typed, ""
	}
	m.restoreDraft()
	if typed != "" {
		m.input.SetValue(m.input.Value() + typed)
		m.resize()
	}
}

// keepDrafts writes what was not sent when the TUI is left.
func (m *model) keepDrafts() error {
	if m.draftStore == nil {
		return nil
	}
	if !m.projectView && !m.creating {
		if owner := cmp.Or(m.composerID, m.wantID); owner != "" {
			text := m.input.Value()
			if m.composerID == "" {
				m.loadDraft(owner)
				text = m.drafts[owner] + text
			}
			if m.drafts == nil {
				m.drafts = map[string]string{}
			}
			m.drafts[owner] = text
		}
	}
	var failed error
	for id, text := range m.drafts {
		v := m.storable(text)
		var err error
		switch {
		case strings.TrimSpace(v.Text) == "":
			err = m.draftStore.forget(id)
		case v.Text != m.draftStore.held[id]:
			err = m.draftStore.save(id, v)
		}
		if err != nil {
			failed = err
		}
	}
	m.draftStore.prune(time.Now())
	return failed
}

// storable is a draft with what its chips stand for, and without the ones that
// must not or cannot be kept.
func (m *model) storable(text string) storedDraft {
	v := storedDraft{Text: text}
	for token, p := range m.pastes {
		if !strings.Contains(text, token) {
			continue
		}
		if p.secret || p.attachment != nil && !p.attachment.done {
			v.Text, v.Dropped = strings.ReplaceAll(v.Text, token, ""), true
			continue
		}
		s := storedPaste{Token: token, Body: p.body, Path: p.path, File: p.file}
		if u := p.attachment; u != nil {
			s.Label, s.Name, s.Size = u.label, u.name, u.size
		}
		v.Pastes = append(v.Pastes, s)
	}
	return v
}

// sentDraft forgets a draft as it is sent. If the message is refused it is a
// draft again, and leaving keeps it.
func (m *model) sentDraft(id string) {
	if err := m.draftStore.forget(id); err != nil {
		m.notice = "The sent draft's file could not be removed: " + safeText(err.Error())
	}
}

// ForgetDraft removes what was typed for a session and not sent, for a session
// that is no longer there. root is the client's state directory.
func ForgetDraft(root, session string) error {
	return newDraftStore(versionpin.Client{Root: root}, root != "").remove(session)
}
