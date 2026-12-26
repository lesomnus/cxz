package sessionarchive_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/sessionarchive"
	"github.com/lesomnus/cxz/internal/sessionfork"
	"github.com/lesomnus/cxz/internal/supervisor"
	"github.com/lesomnus/cxz/resource"
)

func init() { sessionarchive.Replay = supervisor.Replay }

// What the archive has to be is restorable, and the only honest test of that is
// to restore it: write one installation's conversation out, read it into
// another that shares nothing with it, and have the child come out a fork.
func TestArchiveRestoresAConversationIntoAnotherInstallation(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			source, session, events := sourceInstallation(t, agent)
			snapshot := supervisor.Replay(events)

			var frames []*resource.Archive
			if err := sessionarchive.Write(context.Background(), source, session, snapshot, events, archivedAccount(), func(f *resource.Archive) error {
				frames = append(frames, f)
				return nil
			}); err != nil {
				t.Fatal(err)
			}

			// Nothing of the source is here: another root, project, account.
			target := t.TempDir()
			if err := core.Prepare(target); err != nil {
				t.Fatal(err)
			}
			credential := []byte(`{"claudeAiOauth":{"accessToken":"elsewhere"}}`)
			if agent == "codex" {
				credential = []byte(`{"tokens":{"access_token":"elsewhere"}}`)
			}
			profile := accounts.SessionRoot(target, "arrived")
			if err := accounts.Install(profile, "away", agent, credential); err != nil {
				t.Fatal(err)
			}

			read := sessionarchive.NewRead()
			staged := filepath.Join(t.TempDir(), "staged")
			read.Stage(staged)
			for _, f := range frames {
				if err := read.Frame(context.Background(), f); err != nil {
					t.Fatal(err)
				}
			}
			if err := read.Complete(); err != nil {
				t.Fatal(err)
			}
			restored, err := read.Accept()
			if err != nil {
				t.Fatal(err)
			}
			// The account came along so the arriving side can make it exist
			// already pinned, rather than let its first login pin whatever it
			// reaches. No credential is in it; there is no field for one.
			if read.Account == nil || read.Account.GetAlias() != "work" {
				t.Fatal("the account did not cross", read.Account)
			}
			if read.Account.GetLoginIdentity() != "a-pinned-provider-account" {
				t.Fatal("the pin did not cross", read.Account.GetLoginIdentity())
			}
			if restored.VendorID != snapshot.VendorID || restored.LastSeq != snapshot.LastSeq {
				t.Fatal("the archive did not carry the conversation's state", restored)
			}
			// The manifest came across as the source described itself; where
			// the child goes is the placement's business, not the archive's.
			if read.Session.ProjectID != "project" || read.Session.Account != "work" {
				t.Fatal("the archive rewrote the source's own placement", read.Session.ProjectID, read.Session.Account)
			}
			// Only this conversation's files arrived.
			if _, err := os.Stat(filepath.Join(staged, "workspace", "vendor-two.jsonl")); !os.IsNotExist(err) {
				t.Fatal("another conversation's transcript came along", err)
			}
			child, err := sessionfork.Prepare(context.Background(), target, read.Session, restored, read.Events, sessionfork.Request{
				ID:       strings.Repeat("e", 24),
				ClientID: "arrived",
				RunID:    restored.RunID,
				Placement: &sessionfork.Placement{
					ProjectID:   "other-project",
					Workspace:   "/elsewhere",
					Account:     "away",
					AuthBackend: accounts.ProjectLocalOAuth,
					AuthBinding: accounts.BindingID("other-project", "away", accounts.ProjectLocalOAuth),
				},
				History: read.History(),
			})
			if err != nil {
				t.Fatal(err)
			}
			if child.Fork == nil || child.Fork.VendorID != snapshot.VendorID {
				t.Fatal("the restored child is not a fork of the archived conversation", child.Fork)
			}
			if child.Account != "away" || child.ProjectID != "other-project" {
				t.Fatal("the child kept the source's placement", child.Account, child.ProjectID)
			}
			if child.Title != session.Title || child.Kind != session.Kind {
				t.Fatal("the manifest did not survive the archive", child.Title, child.Kind)
			}
			// The transcript the provider will resume from is in the child's own
			// profile, under the arriving account.
			if !strings.HasPrefix(child.Fork.NativePath, accounts.Config(accounts.SessionRoot(target, "arrived"), "away")) {
				t.Fatal("the transcript is not in the child's profile", child.Fork.NativePath)
			}
			if body, err := os.ReadFile(child.Fork.NativePath); err != nil {
				t.Fatal(err)
			} else if string(body) != "the conversation's own transcript\n" {
				t.Fatal("the transcript did not arrive intact", string(body))
			}
		})
	}
}

// A login must not be able to leave in an archive. It is excluded by where the
// walk goes rather than by a filter, so the test looks for it by name anywhere
// in what was written.
func TestArchiveCarriesNoCredential(t *testing.T) {
	source, session, events := sourceInstallation(t, "claude")
	var paths []string
	var blobs [][]byte
	if err := sessionarchive.Write(context.Background(), source, session, supervisor.Replay(events), events, archivedAccount(), func(f *resource.Archive) error {
		switch f.WhichPart() {
		case resource.Archive_File_case:
			paths = append(paths, f.GetFile().GetPath())
		case resource.Archive_Chunk_case:
			blobs = append(blobs, f.GetChunk())
		case resource.Archive_Header_case:
			blobs = append(blobs, f.GetHeader().GetManifest())
		case resource.Archive_Account_case:
			a := f.GetAccount()
			blobs = append(blobs, []byte(a.GetAlias()+a.GetName()+a.GetDesc()+a.GetAgent()+a.GetAuthBackend()+a.GetLoginIdentity()))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("the archive carried no provider history at all")
	}
	for _, path := range paths {
		if strings.Contains(path, "credential") || strings.Contains(path, "auth.json") {
			t.Fatal("a credential file was archived:", path)
		}
	}
	for _, blob := range blobs {
		if strings.Contains(string(blob), "accessToken") || strings.Contains(string(blob), "access_token") {
			t.Fatal("an archive frame carried a token")
		}
	}
}

func TestArchiveRefusesWhatDoesNotAddUp(t *testing.T) {
	source, session, events := sourceInstallation(t, "claude")
	snapshot := supervisor.Replay(events)
	collect := func() []*resource.Archive {
		var frames []*resource.Archive
		if err := sessionarchive.Write(context.Background(), source, session, snapshot, events, archivedAccount(), func(f *resource.Archive) error {
			frames = append(frames, f)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return frames
	}
	feed := func(t *testing.T, frames []*resource.Archive, folder string) (*sessionarchive.Read, error) {
		read := sessionarchive.NewRead()
		read.Stage(folder)
		for _, f := range frames {
			if err := read.Frame(context.Background(), f); err != nil {
				return read, err
			}
		}
		return read, read.Complete()
	}

	t.Run("truncated", func(t *testing.T) {
		frames := collect()
		if _, err := feed(t, frames[:len(frames)-1], filepath.Join(t.TempDir(), "staged")); err == nil {
			t.Fatal("an archive without its trailer was accepted")
		}
	})
	t.Run("declared more events than it carried", func(t *testing.T) {
		frames := collect()
		frames[0].GetHeader().SetEvents(frames[0].GetHeader().GetEvents() + 1)
		read, err := feed(t, frames, filepath.Join(t.TempDir(), "staged"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := read.Accept(); err == nil {
			t.Fatal("a header that disagrees with its events was accepted")
		}
	})
	t.Run("declared a provider conversation it does not have", func(t *testing.T) {
		frames := collect()
		frames[0].GetHeader().SetVendorId("someone-else")
		// Its files are another's, and without any its events are.
		if _, err := feed(t, frames, filepath.Join(t.TempDir(), "staged")); err == nil || !strings.Contains(err.Error(), "not of this conversation") {
			t.Fatal("files of another conversation were accepted", err)
		}
		read, _ := feed(t, slices.DeleteFunc(frames, func(f *resource.Archive) bool { return f.HasFile() || f.HasChunk() }), t.TempDir())
		if _, err := read.Accept(); err == nil {
			t.Fatal("a header naming another conversation was accepted")
		}
	})
	t.Run("a file that arrived wrong is named", func(t *testing.T) {
		frames := collect()
		var corrupted string
		for i, f := range frames {
			if chunk := f.GetChunk(); len(chunk) > 0 {
				chunk[0] ^= 0xff
				for j := i; j >= 0; j-- {
					if file := frames[j].GetFile(); file != nil {
						corrupted = filepath.Base(file.GetPath())
						break
					}
				}
				break
			}
		}
		if corrupted == "" {
			t.Fatal("the archive carried no file to corrupt")
		}
		_, err := feed(t, frames, filepath.Join(t.TempDir(), "staged"))
		if err == nil {
			t.Fatal("a corrupted file was accepted")
		}
		if !strings.Contains(err.Error(), corrupted) {
			t.Fatalf("the refusal does not name %s: %v", corrupted, err)
		}
	})
	t.Run("a path that leaves its folder", func(t *testing.T) {
		folder := filepath.Join(t.TempDir(), "staged")
		read := sessionarchive.NewRead()
		read.Stage(folder)
		header := collect()[0]
		if err := read.Frame(context.Background(), header); err != nil {
			t.Fatal(err)
		}
		escape, size := "../escape.jsonl", uint64(1)
		err := read.Frame(context.Background(), resource.Archive_builder{
			File: resource.ArchiveFile_builder{Path: &escape, Size: &size}.Build(),
		}.Build())
		if err == nil {
			t.Fatal("a path outside the folder was accepted")
		}
		if _, statErr := os.Stat(filepath.Join(filepath.Dir(folder), "escape.jsonl")); !os.IsNotExist(statErr) {
			t.Fatal("a file was written outside the folder")
		}
	})
}

func sourceInstallation(t *testing.T, agent string) (string, core.Session, []core.Event) {
	t.Helper()
	root := t.TempDir()
	if err := core.Prepare(root); err != nil {
		t.Fatal(err)
	}
	session := core.Session{
		ID: strings.Repeat("a", 24), CreateID: "parent", Kind: agent, Account: "work",
		ProjectID: "project", AuthBackend: accounts.ProjectLocalOAuth,
		AuthBinding: accounts.BindingID("project", "work", accounts.ProjectLocalOAuth),
		Workspace:   "/workspace", Model: "a-model", Title: "Same conversation",
	}
	credential := []byte(`{"claudeAiOauth":{"accessToken":"synthetic"}}`)
	folder, name := "projects", "vendor-one.jsonl"
	if agent == "codex" {
		credential = []byte(`{"tokens":{"access_token":"synthetic"}}`)
		folder, name = "sessions", "rollout-vendor-one.jsonl"
	}
	profile := accounts.SessionRoot(root, session.CreateID)
	if err := accounts.Install(profile, session.Account, agent, credential); err != nil {
		t.Fatal(err)
	}
	config := accounts.Config(profile, session.Account)
	write := func(rel, body string) {
		path := filepath.Join(config, folder, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join("workspace", name), "the conversation's own transcript\n")
	write(filepath.Join("workspace", "vendor-one", "subagents", "a.jsonl"), "a subagent of this conversation\n")
	write(filepath.Join("workspace", "memory", "notes.md"), "remembered\n")
	// Another conversation in the same profile, which the archive must leave.
	write(filepath.Join("workspace", "vendor-two.jsonl"), "someone else's transcript\n")
	events := []core.Event{
		{Kind: "state", Text: "idle", RunID: "parent-run"},
		{Kind: "vendor", Text: "vendor-one"},
		{Kind: "input", Text: "remember this"},
		{Kind: "assistant", Text: "remembered"},
		{Kind: "setting", Text: "model", Payload: json.RawMessage(`{"value":"a-model"}`)},
		{Kind: "state", Text: "idle", RunID: "parent-run"},
	}
	for i := range events {
		events[i].SessionID = session.ID
		events[i].Seq = uint64(i + 1)
		events[i].TimeMS = int64(1000 + i)
	}
	return root, session, events
}

func archivedAccount() *resource.ArchiveAccount {
	alias, name, agent := "work", "Work", "claude"
	backend, pin := accounts.ProjectLocalOAuth, "a-pinned-provider-account"
	return resource.ArchiveAccount_builder{
		Alias: &alias, Name: &name, Agent: &agent, AuthBackend: &backend, LoginIdentity: &pin,
	}.Build()
}

// The agent can write where its transcript is. A link it puts there while the
// conversation is read must not have the login read in its place.
func TestArchiveDoesNotFollowALinkOutOfTheHistory(t *testing.T) {
	source, session, events := sourceInstallation(t, "claude")
	config := accounts.Config(accounts.SessionRoot(source, session.CreateID), session.Account)
	transcript := filepath.Join(config, "projects", "workspace", "vendor-one.jsonl")
	var carried []byte
	err := sessionarchive.Write(t.Context(), source, session, supervisor.Replay(events), events, archivedAccount(), func(f *resource.Archive) error {
		if f.HasHeader() {
			// The files have been listed by now and none was opened.
			if err := os.Remove(transcript); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink("../../.credentials.json", transcript); err != nil {
				t.Fatal(err)
			}
			if raw, err := os.ReadFile(transcript); err != nil || !strings.Contains(string(raw), "synthetic") {
				t.Fatal("the link does not lead to the login", err)
			}
		}
		carried = append(carried, f.GetChunk()...)
		return nil
	})
	if err == nil || strings.Contains(string(carried), "synthetic") {
		t.Fatal("the login was read", err)
	}
}

// An archive is written by whoever sends it.
func TestArchiveFromAnybodyIsHeldToLimits(t *testing.T) {
	source, session, events := sourceInstallation(t, "claude")
	feed := func(t *testing.T, change func(*resource.Archive) *resource.Archive) error {
		read := sessionarchive.NewRead()
		staged := filepath.Join(t.TempDir(), "staged")
		read.Stage(staged)
		defer read.Close()
		return sessionarchive.Write(t.Context(), source, session, supervisor.Replay(events), events, archivedAccount(), func(f *resource.Archive) error {
			return read.Frame(t.Context(), change(f))
		})
	}
	header := func(change func(*resource.ArchiveHeader)) func(*resource.Archive) *resource.Archive {
		return func(f *resource.Archive) *resource.Archive {
			if f.HasHeader() {
				change(f.GetHeader())
			}
			return f
		}
	}
	file := func(change func(*resource.ArchiveFile)) func(*resource.Archive) *resource.Archive {
		return func(f *resource.Archive) *resource.Archive {
			if f.HasFile() {
				change(f.GetFile())
			}
			return f
		}
	}
	event := func(e core.Event) func(*resource.Archive) *resource.Archive {
		return func(f *resource.Archive) *resource.Archive {
			if f.HasEvents() {
				raw, err := json.Marshal(e)
				if err != nil {
					t.Fatal(err)
				}
				f.GetEvents().SetEvents([][]byte{raw})
			}
			return f
		}
	}
	model := core.Event{Kind: "setting", Text: "model", Payload: json.RawMessage(`{"value":"--settings=/tmp/x y"}`)}
	checkpoint, err := json.Marshal(core.HistoryCheckpoint{Resume: []core.Event{model}})
	if err != nil {
		t.Fatal(err)
	}
	const tooLarge = "larger than an import takes"
	for name, tc := range map[string]struct {
		change func(*resource.Archive) *resource.Archive
		says   string
	}{
		"as it was written":      {func(f *resource.Archive) *resource.Archive { return f }, ""},
		"newer":                  {header(func(h *resource.ArchiveHeader) { h.SetVersion(sessionarchive.Version + 1) }), "cannot be read by this build"},
		"without a version":      {header(func(h *resource.ArchiveHeader) { h.SetVersion(0) }), "cannot be read by this build"},
		"events declared":        {header(func(h *resource.ArchiveHeader) { h.SetEvents(sessionarchive.MaxEvents + 1) }), tooLarge},
		"files declared":         {header(func(h *resource.ArchiveHeader) { h.SetFiles(sessionarchive.MaxFiles + 1) }), tooLarge},
		"bytes declared":         {header(func(h *resource.ArchiveHeader) { h.SetBytes(sessionarchive.MaxFileBytes + 1) }), tooLarge},
		"a file's size":          {file(func(f *resource.ArchiveFile) { f.SetSize(sessionarchive.MaxFileBytes + 1) }), tooLarge},
		"a flag as conversation": {header(func(h *resource.ArchiveHeader) { h.SetVendorId("--continue") }), "can be resumed"},
		"a path as conversation": {header(func(h *resource.ArchiveHeader) { h.SetVendorId("../x") }), "can be resumed"},
		"another file":           {file(func(f *resource.ArchiveFile) { f.SetPath("workspace/settings.json") }), "not of this conversation"},
		"a model that is a flag": {event(model), "invalid model"},
		"in a checkpoint":        {event(core.Event{Kind: core.HistoryCheckpointKind, Payload: checkpoint}), "invalid model"},
	} {
		t.Run(name, func(t *testing.T) {
			err := feed(t, tc.change)
			if (tc.says == "") != (err == nil) || err != nil && !strings.Contains(err.Error(), tc.says) {
				t.Fatal(err)
			}
		})
	}
}
