package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/xli"
	"google.golang.org/grpc"
)

type skillSink struct {
	api.SessionsClient
	call    string
	project string
	session string
	name    string
	enabled bool
	files   []string
	resolve [2]string
}

func (s *skillSink) ResolveSkills(_ context.Context, r *api.SkillsInput, _ ...grpc.CallOption) (*api.SkillsReply, error) {
	s.resolve = [2]string{r.Project, r.Session}
	if s.call == "" {
		s.call, s.project, s.session = "ResolveSkills", r.Project, r.Session
	}
	return &api.SkillsReply{}, nil
}
func (s *skillSink) EraseSkill(_ context.Context, r *api.SkillNameInput, _ ...grpc.CallOption) (*api.SkillRecord, error) {
	s.call, s.name = "EraseSkill", r.Name
	return &api.SkillRecord{}, nil
}
func (s *skillSink) SetSkillEnabled(_ context.Context, r *api.SkillEnabledInput, _ ...grpc.CallOption) (*api.SkillRecord, error) {
	s.call, s.name, s.enabled = "SetSkillEnabled", r.Name, r.Enabled
	return &api.SkillRecord{}, nil
}
func (s *skillSink) SetSkillActivation(_ context.Context, r *api.SkillActivationInput, _ ...grpc.CallOption) (*api.SkillActivationRecord, error) {
	s.call, s.project, s.session, s.name, s.enabled = "SetSkillActivation", r.Project, r.Session, r.Skill, r.Enabled
	return &api.SkillActivationRecord{}, nil
}
func (s *skillSink) EraseSkillActivation(_ context.Context, r *api.SkillActivationEraseInput, _ ...grpc.CallOption) (*api.SkillActivationRecord, error) {
	s.call, s.project, s.session, s.name = "EraseSkillActivation", r.Project, r.Session, r.Skill
	return &api.SkillActivationRecord{}, nil
}
func (s *skillSink) PutSkill(_ context.Context, r *api.SkillPutInput, _ ...grpc.CallOption) (*api.SkillPutReply, error) {
	s.call, s.name = "PutSkill", r.Name
	for _, f := range r.Files {
		s.files = append(s.files, f.Path)
	}
	return &api.SkillPutReply{Skill: &api.SkillRecord{Name: r.Name}, Created: true}, nil
}

// Each command names the call it makes. enable and disable split by scope:
// with nothing named they set the installation's default, with a project or a
// session they record that scope's decision, and inherit erases it. Every
// change answers with the view of the scope it was made in.
func TestEachSkillCommandNamesItsCall(t *testing.T) {
	for _, tc := range []struct {
		op, project, session, want string
		enabled                    bool
	}{
		{op: "list", want: "ResolveSkills"},
		{op: "list", project: "P", want: "ResolveSkills"},
		{op: "list", session: "S", want: "ResolveSkills"},
		{op: "remove", want: "EraseSkill"},
		{op: "enable", want: "SetSkillEnabled", enabled: true},
		{op: "disable", want: "SetSkillEnabled"},
		{op: "enable", project: "P", want: "SetSkillActivation", enabled: true},
		{op: "disable", project: "P", want: "SetSkillActivation"},
		{op: "enable", session: "S", want: "SetSkillActivation", enabled: true},
		{op: "inherit", project: "P", want: "EraseSkillActivation"},
		{op: "inherit", session: "S", want: "EraseSkillActivation"},
	} {
		sink := &skillSink{}
		if _, _, err := callSkill(t.Context(), sink, tc.op, tc.project, tc.session, "review", skillAdd{}); err != nil {
			t.Fatal(tc.op, err)
		}
		if sink.call != tc.want {
			t.Fatalf("%s with project %q session %q called %s, want %s", tc.op, tc.project, tc.session, sink.call, tc.want)
		}
		if sink.project != tc.project || sink.session != tc.session {
			t.Fatalf("%s lost its scope: %q %q", tc.op, sink.project, sink.session)
		}
		if sink.enabled != tc.enabled {
			t.Fatalf("%s carried enabled=%v", tc.op, sink.enabled)
		}
		if sink.resolve != [2]string{tc.project, tc.session} {
			t.Fatalf("%s answered with another scope's view: %+v", tc.op, sink.resolve)
		}
	}
}

// add takes a local directory and stores it whole, named after the directory.
func TestAddUploadsALocalDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "review")
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0700); err != nil {
		t.Fatal(err)
	}
	for path, body := range map[string]string{"SKILL.md": "---\nname: review\ndescription: d\n---\n", "scripts/run.sh": "#!/bin/sh\n"} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	sink := &skillSink{}
	_, message, err := callSkill(t.Context(), sink, "add", "", "", dir, skillAdd{})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(sink.files)
	if sink.call != "PutSkill" || sink.name != "review" || strings.Join(sink.files, ",") != "SKILL.md,scripts/run.sh" || !strings.Contains(message, "stored") {
		t.Fatalf("%+v %q", sink, message)
	}
	if _, _, err := callSkill(t.Context(), &skillSink{}, "add", "", "", "not-a-local-dir", skillAdd{}); err == nil {
		t.Fatal("a name that is not a directory was accepted")
	}
}

// Printing tells whose decision each answer is.
func TestPrintedStateSaysWhoseDecisionItIs(t *testing.T) {
	on := true
	var buf bytes.Buffer
	c := &xli.Command{Name: "list", Writer: &buf}
	err := printSkills(c, "", &api.SkillsReply{Entries: []*api.SkillEntry{
		{Name: "review", Effective: true, Override: &on},
		{Name: "deploy", Effective: true},
		{Name: "ship", Effective: true, SessionOverride: &on},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		for prefix, want := range map[string]string{"review": "on (project)", "deploy": "on (inherited)", "ship": "on (session)"} {
			if strings.HasPrefix(line, prefix) && !strings.Contains(line, want) {
				t.Fatalf("%s should read %q: %s", prefix, want, line)
			}
		}
	}
}

// `add` takes a directory, an archive or a URL, and says what each one needs.
func TestSkillAddSources(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "review")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: review\ndescription: x\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(t.TempDir(), "skills.zip")
	if err := os.WriteFile(archive, []byte("PK\x03\x04"), 0o644); err != nil {
		t.Fatal(err)
	}

	in, err := skillPutInput(dir, skillAdd{})
	if err != nil || in.Name != "review" || len(in.Files) != 1 || in.Archive != nil {
		t.Fatal(in, err)
	}
	in, err = skillPutInput(archive, skillAdd{Path: "skills/review"})
	if err != nil || in.Name != "" || string(in.Archive) != "PK\x03\x04" || in.ArchivePath != "skills/review" {
		t.Fatal(in, err)
	}
	in, err = skillPutInput("https://example.com/r.tar.gz", skillAdd{Digest: "sha256:ab", Path: "skills/review", Name: "review"})
	if err != nil || in.ArchiveUrl != "https://example.com/r.tar.gz" || in.ArchiveDigest != "sha256:ab" || in.Name != "review" {
		t.Fatal(in, err)
	}
	for why, tc := range map[string]struct {
		source string
		add    skillAdd
	}{
		"a URL with no digest":  {"https://example.com/r.tar.gz", skillAdd{}},
		"a digest for a file":   {archive, skillAdd{Digest: "sha256:ab"}},
		"a path in a directory": {dir, skillAdd{Path: "x"}},
		"nothing there":         {filepath.Join(dir, "missing"), skillAdd{}},
	} {
		if _, err := skillPutInput(tc.source, tc.add); err == nil {
			t.Errorf("%s was taken", why)
		}
	}
}
