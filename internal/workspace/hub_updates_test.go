package workspace

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lesomnus/cxz/api"
	"github.com/lesomnus/cxz/internal/core"
	"github.com/lesomnus/cxz/internal/cxzupdate"
	"github.com/lesomnus/cxz/internal/hubupdate"
	"github.com/lesomnus/cxz/internal/installationid"
	"github.com/lesomnus/cxz/internal/kube"
	"github.com/lesomnus/cxz/internal/releasechannel"
	"github.com/lesomnus/cxz/internal/versionpin"
)

const (
	testHub  = "https://hub.example"
	otherHub = "https://other.example"
)

// hubLab is a Manager with a release source and a Docker that are not there. The
// helper that would replace the Manager is the test: see its done methods.
type hubLab struct {
	*Manager
	t      *testing.T
	id     string
	mu     sync.Mutex
	files  map[string]cxzupdate.Release // by tag
	asked  []string
	offIt  bool
	docker string
}

func labRelease(letter, tag string, sequence int64, ancestors ...string) cxzupdate.Release {
	revision := strings.Repeat(letter, 40)
	version := tag
	if tag == "edge" {
		version = "source-" + revision[:12]
	}
	r := cxzupdate.Release{Tag: tag, Version: version, Revision: revision, Sequence: sequence, Protocol: cxzupdate.Protocol, Schema: cxzupdate.Schema,
		Image: "ghcr.io/lesomnus/cxz@sha256:" + strings.Repeat(letter, 64), Assets: map[string]cxzupdate.Asset{}}
	for _, a := range ancestors {
		r.Ancestors = append(r.Ancestors, strings.Repeat(a, 40))
	}
	for _, p := range []string{"linux/amd64", "linux/arm64", "windows/amd64", "windows/arm64"} {
		name := "cxz-" + revision + "-" + strings.ReplaceAll(p, "/", "-")
		if strings.HasPrefix(p, "windows/") {
			name += ".exe"
		}
		r.Assets[p] = cxzupdate.Asset{Name: name, SHA256: strings.Repeat("0", 64)}
	}
	return r
}

func (l *hubLab) RoundTrip(r *http.Request) (*http.Response, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.asked = append(l.asked, r.URL.String())
	answer := func(code int, v any) (*http.Response, error) {
		b, _ := json.Marshal(v)
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b)), Request: r}, nil
	}
	if l.offIt {
		return nil, &os.PathError{Op: "dial", Path: "/var/lib/secret/place", Err: os.ErrDeadlineExceeded}
	}
	if strings.HasPrefix(r.URL.String(), releasechannel.APIBase) {
		var rows []map[string]any
		for tag := range l.files {
			rows = append(rows, map[string]any{"tag_name": tag, "prerelease": tag == "edge"})
		}
		return answer(200, rows)
	}
	name, ok := strings.CutPrefix(r.URL.String(), releasechannel.DownloadBase)
	tag, isManifest := strings.CutSuffix(name, "/cxz-update.json")
	if v, found := l.files[tag]; ok && isManifest && found {
		return answer(200, v)
	}
	return answer(404, nil)
}

func (l *hubLab) requests() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.asked)
}

func newHubLab(t *testing.T, version, letter string) *hubLab {
	t.Helper()
	root := t.TempDir()
	wasRevision, wasVersion, wasTransport := cxzupdate.Revision, cxzupdate.Version, http.DefaultTransport
	t.Cleanup(func() {
		cxzupdate.Revision, cxzupdate.Version, http.DefaultTransport = wasRevision, wasVersion, wasTransport
	})
	cxzupdate.Revision, cxzupdate.Version = strings.Repeat(letter, 40), version
	db, err := sql.Open("sqlite3", filepath.Join(root, "registry.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err = db.Exec("CREATE TABLE projects(id TEXT PRIMARY KEY,data BLOB NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	l := &hubLab{t: t, files: map[string]cxzupdate.Release{}, docker: filepath.Join(root, "docker.log")}
	http.DefaultTransport = l
	l.Manager = &Manager{DB: db, Root: root, Container: "manager", Owner: core.ID()}
	if err = installationid.Ensure(root); err != nil {
		t.Fatal(err)
	}
	if l.id, err = installationid.Load(root); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	script := `#!/bin/sh
echo "$@" >> "$CXZ_TEST_LOG"
case "$1 $2" in
"inspect manager") printf '[{"Id":"old","Name":"/manager","Config":{"Image":"old","Labels":{"cxz.owner":"%s","cxz.role":"daemon"}},"State":{"Running":true},"Mounts":[{"Type":"volume","Name":"state","Destination":"%s"}]}]' "$CXZ_TEST_OWNER" "$CXZ_TEST_ROOT";;
inspect*) echo "Error: No such object: $2" >&2; exit 1;;
pull*) if [ -e "$CXZ_TEST_ROOT/no-pull" ]; then echo "open /home/someone/.docker/config.json: denied" >&2; exit 1; fi;;
run*) echo helper;;
*) exit 1;;
esac
`
	if err = os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("CXZ_TEST_LOG", l.docker)
	t.Setenv("CXZ_TEST_OWNER", l.Owner)
	t.Setenv("CXZ_TEST_ROOT", root)
	t.Setenv("CXZ_AUTO_UPDATE", "")
	t.Setenv("CXZ_UPDATE_CHANNEL", "")
	t.Setenv("DOCKER_HOST", "")
	return l
}

func (l *hubLab) channel(name string) {
	l.t.Helper()
	if err := core.WriteJSON(filepath.Join(l.Root, "update-channel.json"), map[string]string{"channel": name}); err != nil {
		l.t.Fatal(err)
	}
}

func (l *hubLab) follow(hub string) {
	l.t.Helper()
	if err := cxzupdate.FollowHub(l.Root, hub); err != nil {
		l.t.Fatal(err)
	}
}

func (l *hubLab) ask(target string) hubupdate.Ask {
	now := time.Now().UTC()
	return hubupdate.Ask{ID: uuid.New(), Installation: l.id, Target: target, By: "user somebody", Issued: now, Expires: now.Add(hubupdate.Lifetime)}
}

func (l *hubLab) change(c hubupdate.Change) hubupdate.Answer {
	l.t.Helper()
	b, _ := json.Marshal(c)
	res, err := l.ChangeHubUpdate(l.t.Context(), &api.HubUpdate{Message: b})
	if err != nil {
		l.t.Fatal(err)
	}
	var out hubupdate.Answer
	if err = json.Unmarshal(res.Message, &out); err != nil {
		l.t.Fatal(err)
	}
	return out
}

func (l *hubLab) start(ask hubupdate.Ask) hubupdate.Answer {
	l.t.Helper()
	return l.change(hubupdate.Change{Hub: testHub, Start: &ask})
}

func (l *hubLab) report(q hubupdate.Query) hubupdate.Report {
	l.t.Helper()
	if q.Hub == "" {
		q.Hub = testHub
	}
	b, _ := json.Marshal(q)
	res, err := l.HubUpdates(l.t.Context(), &api.HubUpdate{Message: b})
	if err != nil {
		l.t.Fatal(err)
	}
	var out hubupdate.Report
	if err = json.Unmarshal(res.Message, &out); err != nil {
		l.t.Fatal(err)
	}
	return out
}

func (l *hubLab) state(id uuid.UUID) hubupdate.Progress {
	l.t.Helper()
	p := l.report(hubupdate.Query{ID: id}).Request
	if p == nil {
		l.t.Fatal("the request is not known")
	}
	return *p
}

func (l *hubLab) transaction(change func(*cxzupdate.ManagerTransaction)) cxzupdate.ManagerTransaction {
	l.t.Helper()
	tx, err := cxzupdate.ReadManagerTransaction(l.Root)
	if err != nil {
		l.t.Fatal(err)
	}
	if change != nil {
		change(&tx)
		if err = core.WriteJSON(cxzupdate.ManagerTransactionPath(l.Root), tx); err != nil {
			l.t.Fatal(err)
		}
	}
	return tx
}

func (l *hubLab) helpers() int {
	b, _ := os.ReadFile(l.docker)
	return strings.Count("\n"+string(b), "\nrun ")
}

// replaced is a helper that did it: another Manager runs from here on.
func (l *hubLab) replaced() {
	tx := l.transaction(func(tx *cxzupdate.ManagerTransaction) { tx.State = "healthy" })
	cxzupdate.Revision, cxzupdate.Version = tx.Release.Revision, tx.Release.Version
	l.Manager = &Manager{DB: l.DB, Root: l.Root, Container: l.Container, Owner: l.Owner}
}

// putBack is a helper that had to take it back.
func (l *hubLab) putBack(why string) {
	l.t.Helper()
	tx := l.transaction(func(tx *cxzupdate.ManagerTransaction) { tx.State, tx.Error = "rolled_back", why })
	s, err := cxzupdate.Load(l.Root)
	if err != nil {
		l.t.Fatal(err)
	}
	s.State, s.Reason, s.FailedAt, s.FailedRevision = "rolled_back", why, time.Now(), tx.Release.Revision
	if err = cxzupdate.Save(l.Root, s); err != nil {
		l.t.Fatal(err)
	}
}

func TestANodeTakesAnUpdateFromTheHubItAgreedToOnly(t *testing.T) {
	l := newHubLab(t, "source-aaaaaaaaaaaa", "a")
	l.files["edge"] = labRelease("b", "edge", 2, "a")

	// The three modes, and what each says to the hub.
	for _, tc := range []struct {
		mode, code string
		set        func() error
	}{
		{"self", hubupdate.NotConsented, func() error { return nil }}, // As it was installed.
		{"self", hubupdate.NotConsented, func() error { return cxzupdate.SetPolicy(l.Root, true) }},
		{"manual", hubupdate.NotConsented, func() error { return cxzupdate.SetPolicy(l.Root, false) }},
		{"hub", hubupdate.OtherHub, func() error { return cxzupdate.FollowHub(l.Root, otherHub) }},
	} {
		if err := tc.set(); err != nil {
			t.Fatal(err)
		}
		said := l.report(hubupdate.Query{})
		if said.Mode != tc.mode || said.Hub || said.Refuses != tc.code || said.Installation != l.id {
			t.Fatalf("%+v", said)
		}
		if out := l.start(l.ask("latest")); out.Code != tc.code || out.Progress != nil || out.Later {
			t.Fatalf("%s: %+v", tc.mode, out)
		}
	}
	if asked := l.requests(); len(asked) != 0 {
		t.Fatal("a refused request had the release source asked", asked)
	}
	l.follow(testHub)
	if said := l.report(hubupdate.Query{}); said.Mode != "hub" || !said.Hub || said.Refuses != "" {
		t.Fatalf("%+v", said)
	}
	out := l.start(l.ask("latest"))
	if out.Progress == nil || out.Progress.State != hubupdate.Waiting || out.Progress.From.Named() != "source-aaaaaaaaaaaa" || out.Progress.To.Named() != "source-bbbbbbbbbbbb" {
		t.Fatalf("%+v", out)
	}
	// Another hub is told neither of it nor that it is there.
	if said := l.report(hubupdate.Query{Hub: otherHub, ID: out.Progress.ID}); said.Request != nil || said.Hub || said.Refuses != hubupdate.OtherHub {
		t.Fatalf("%+v", said)
	}
	if got := l.change(hubupdate.Change{Hub: otherHub, Cancel: &out.Progress.ID}); got.Code != hubupdate.Unknown {
		t.Fatalf("%+v", got)
	}
}

func TestANodeIsNotTakenBackOrGivenWhatItsSourceDoesNotHave(t *testing.T) {
	for _, tc := range []struct {
		name, channel, version, letter string
		target, code                   string
	}{
		{"what runs", "stable", "v1.2.0", "c", "v1.2.0", hubupdate.UpToDate},
		{"the newest that runs", "stable", "v1.3.0", "d", "latest", hubupdate.UpToDate},
		{"an older release", "stable", "v1.2.0", "c", "v1.1.0", hubupdate.NotNewer},
		{"a release nobody published", "stable", "v1.2.0", "c", "v9.9.9", hubupdate.Unknown},
		{"a release on edge", "edge", "source-aaaaaaaaaaaa", "a", "v1.3.0", hubupdate.WrongChannel},
		{"edge on stable", "stable", "v1.2.0", "c", "@edge", hubupdate.WrongChannel},
		{"a build on stable", "stable", "v1.2.0", "c", "source-bbbbbbbbbbbb", hubupdate.WrongChannel},
		{"a build edge does not have", "edge", "source-aaaaaaaaaaaa", "a", "source-eeeeeeeeeeee", hubupdate.Unknown},
		{"an edge that is behind", "edge", "source-ffffffffffff", "f", "latest", hubupdate.NotNewer},
		{"a path", "stable", "v1.2.0", "c", "../../evil/v1.3.0", hubupdate.Invalid},
		{"an address", "stable", "v1.2.0", "c", "https://evil.example/v1.3.0", hubupdate.Invalid},
		{"an image", "stable", "v1.2.0", "c", "ghcr.io/evil/cxz:v1", hubupdate.Invalid},
		{"a prerelease", "stable", "v1.2.0", "c", "v1.3.0-rc.1", hubupdate.Invalid},
		{"nothing", "stable", "v1.2.0", "c", "", hubupdate.Invalid},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := newHubLab(t, tc.version, tc.letter)
			l.files["edge"] = labRelease("b", "edge", 2, "a")
			l.files["v1.1.0"] = labRelease("e", "v1.1.0", 1)
			l.files["v1.2.0"] = labRelease("c", "v1.2.0", 2, "e")
			l.files["v1.3.0"] = labRelease("d", "v1.3.0", 3, "c", "e")
			l.channel(tc.channel)
			l.follow(testHub)
			out := l.start(l.ask(tc.target))
			if out.Code != tc.code || out.Progress != nil || out.Reason == "" {
				t.Fatalf("%+v", out)
			}
			for _, u := range l.requests() {
				if strings.Contains(u, "evil") {
					t.Fatal("it was asked for", u)
				}
			}
			l.cxzUpdateStep(t.Context())
			if l.helpers() != 0 {
				t.Fatal("a refused update was begun")
			}
		})
	}
}

func TestAReleaseByItsTagIsTakenFromTheNodesOwnSource(t *testing.T) {
	l := newHubLab(t, "v1.1.0", "e")
	l.files["v1.2.0"] = labRelease("c", "v1.2.0", 2, "e")
	l.files["v1.3.0"] = labRelease("d", "v1.3.0", 3, "c", "e")
	l.channel("stable")
	l.follow(testHub)
	// Not the newest: whoever asks may name any that is ahead.
	out := l.start(l.ask("v1.2.0"))
	if out.Progress == nil || out.Progress.To.Version != "v1.2.0" {
		t.Fatalf("%+v", out)
	}
	if asked := l.requests(); len(asked) != 1 || asked[0] != releasechannel.DownloadBase+"v1.2.0/cxz-update.json" {
		t.Fatal(asked)
	}
	l.cxzUpdateStep(t.Context())
	if tx := l.transaction(nil); tx.Release.Version != "v1.2.0" || tx.Force {
		t.Fatalf("%+v", tx)
	}
}

func TestTheSameRequestIsDoneOnce(t *testing.T) {
	l := newHubLab(t, "source-aaaaaaaaaaaa", "a")
	l.files["edge"] = labRelease("b", "edge", 2, "a")
	l.follow(testHub)
	ask := l.ask("latest")
	if out := l.start(ask); out.Progress == nil || out.Again {
		t.Fatalf("%+v", out)
	}
	if out := l.start(ask); out.Progress == nil || !out.Again || out.Progress.ID != ask.ID {
		t.Fatalf("%+v", out)
	}
	if out := l.start(l.ask("latest")); out.Code != hubupdate.Busy || out.Later {
		t.Fatalf("a second one while the first is not over: %+v", out)
	}
	l.cxzUpdateStep(t.Context())
	if got := l.state(ask.ID); got.State != hubupdate.Applying || l.helpers() != 1 {
		t.Fatalf("%+v %d", got, l.helpers())
	}
	// The Manager restarts before its helper did anything: it goes on with it.
	l.Manager = &Manager{DB: l.DB, Root: l.Root, Container: l.Container, Owner: l.Owner}
	id := l.transaction(nil).ID
	l.cxzUpdateStep(t.Context())
	if tx := l.transaction(nil); tx.ID != id || tx.State != "staged" {
		t.Fatalf("a restart made it another: %+v", tx)
	}
	// The new Manager is not successful for running, but for its helper saying so.
	l.transaction(func(tx *cxzupdate.ManagerTransaction) { tx.State = "starting" })
	cxzupdate.Revision, cxzupdate.Version = strings.Repeat("b", 40), "source-bbbbbbbbbbbb"
	l.cxzUpdateStep(t.Context())
	if got := l.state(ask.ID); got.State != hubupdate.Applying {
		t.Fatalf("%+v", got)
	}
	l.replaced()
	l.cxzUpdateStep(t.Context())
	if got := l.state(ask.ID); got.State != hubupdate.Succeeded || got.From.Named() != "source-aaaaaaaaaaaa" || got.To.Named() != "source-bbbbbbbbbbbb" {
		t.Fatalf("%+v", got)
	}
	helpers := l.helpers()
	// Played again after it is over, it is over.
	if out := l.start(ask); out.Progress == nil || out.Progress.State != hubupdate.Succeeded || !out.Again {
		t.Fatalf("%+v", out)
	}
	l.files["edge"] = labRelease("c", "edge", 3, "b", "a")
	if out := l.start(ask); out.Progress == nil || out.Progress.State != hubupdate.Succeeded {
		t.Fatalf("an old request reached a newer release: %+v", out)
	}
	l.cxzUpdateStep(t.Context())
	if l.helpers() != helpers {
		t.Fatal("it was done again")
	}
}

func TestARequestIsForOneInstallationAndOneTime(t *testing.T) {
	l := newHubLab(t, "source-aaaaaaaaaaaa", "a")
	l.files["edge"] = labRelease("b", "edge", 2, "a")
	l.follow(testHub)
	now := time.Now().UTC()
	for name, tc := range map[string]struct {
		code   string
		change func(*hubupdate.Ask)
	}{
		"another installation": {hubupdate.OtherNode, func(a *hubupdate.Ask) { a.Installation = "somebody else's" }},
		"none named":           {hubupdate.Invalid, func(a *hubupdate.Ask) { a.Installation = "" }},
		"no id":                {hubupdate.Invalid, func(a *hubupdate.Ask) { a.ID = uuid.Nil }},
		"nobody":               {hubupdate.Invalid, func(a *hubupdate.Ask) { a.By = "" }},
		"a line of a log":      {hubupdate.Invalid, func(a *hubupdate.Ask) { a.By = "x\nuser admin" }},
		"over":                 {hubupdate.ExpiredCode, func(a *hubupdate.Ask) { a.Issued, a.Expires = now.Add(-2*time.Hour), now.Add(-time.Hour) }},
		"for ever":             {hubupdate.Invalid, func(a *hubupdate.Ask) { a.Expires = now.Add(1000 * time.Hour) }},
		"from tomorrow":        {hubupdate.Invalid, func(a *hubupdate.Ask) { a.Issued, a.Expires = now.Add(20*time.Hour), now.Add(21*time.Hour) }},
	} {
		ask := l.ask("latest")
		tc.change(&ask)
		if out := l.start(ask); out.Code != tc.code || out.Progress != nil {
			t.Errorf("%s: %+v", name, out)
		}
	}
	// So many are looked at, and those that are not are none that were taken.
	last := hubupdate.Answer{}
	for range hubAskedMost + 1 {
		last = l.start(l.ask("v1.0.0"))
	}
	if last.Code != hubupdate.RateLimited {
		t.Fatalf("%+v", last)
	}
	l.Manager.hubAsked = nil
	if out := l.start(l.ask("latest")); out.Progress == nil {
		t.Fatalf("%+v", out)
	}
}

func TestWhatElseKeepsAnInstallationFromTheHub(t *testing.T) {
	for name, tc := range map[string]struct {
		code string
		set  func(l *hubLab)
	}{
		"pinned": {hubupdate.Pinned, func(l *hubLab) {
			if err := versionpin.Save(l.Root, versionpin.Pin{Version: "v1.0.0", Ready: true}); err != nil {
				l.t.Fatal(err)
			}
		}},
		"switching": {hubupdate.Busy, func(l *hubLab) {
			if err := versionpin.Save(l.Root, versionpin.Pin{Version: "v1.0.0"}); err != nil {
				l.t.Fatal(err)
			}
		}},
		"kubernetes": {hubupdate.Deployment, func(l *hubLab) { l.kube = &kube.Client{} }},
		"held":       {hubupdate.Held, func(l *hubLab) { l.t.Setenv("CXZ_AUTO_UPDATE", "0") }},
		"its own":    {hubupdate.Unmanaged, func(l *hubLab) { cxzupdate.Revision = "" }},
	} {
		t.Run(name, func(t *testing.T) {
			l := newHubLab(t, "source-aaaaaaaaaaaa", "a")
			l.files["edge"] = labRelease("b", "edge", 2, "a")
			l.follow(testHub)
			tc.set(l)
			if said := l.report(hubupdate.Query{}); said.Refuses != tc.code {
				t.Fatalf("%+v", said)
			}
			if out := l.start(l.ask("latest")); out.Code != tc.code {
				t.Fatalf("%+v", out)
			}
		})
	}
}

func TestAnUpdateFromTheHubRacesWithOthers(t *testing.T) {
	l := newHubLab(t, "source-aaaaaaaaaaaa", "a")
	l.files["edge"] = labRelease("b", "edge", 2, "a")
	l.follow(testHub)
	was := rolloutWait
	rolloutWait = 50 * time.Millisecond
	t.Cleanup(func() { rolloutWait = was })
	// A self-update has the lock: not now, which is not no.
	lock, err := core.Lock(filepath.Join(l.Root, "rollout.lock"))
	if err != nil {
		t.Fatal(err)
	}
	ask := l.ask("latest")
	if out := l.start(ask); !out.Later || out.Progress != nil {
		t.Fatalf("%+v", out)
	}
	lock.Close()
	// One that is half done stays the one there is.
	if err = core.WriteJSON(cxzupdate.ManagerTransactionPath(l.Root), cxzupdate.ManagerTransaction{ID: core.ID(), State: "starting", Release: labRelease("c", "edge", 3)}); err != nil {
		t.Fatal(err)
	}
	if out := l.start(ask); out.Code != hubupdate.Busy || out.Later {
		t.Fatalf("%+v", out)
	}
	if err = os.Remove(cxzupdate.ManagerTransactionPath(l.Root)); err != nil {
		t.Fatal(err)
	}
	// Two at once: one is taken.
	rolloutWait = 5 * time.Second
	answers := make(chan hubupdate.Answer, 2)
	for range 2 {
		one := l.ask("latest")
		go func() { answers <- l.startHubUpdate(t.Context(), testHub, one) }()
	}
	a, b := <-answers, <-answers
	if (a.Progress == nil) == (b.Progress == nil) {
		t.Fatalf("%+v %+v", a, b)
	}
	// Somebody updates it on its host first, past what was asked for.
	cxzupdate.Revision, cxzupdate.Version = strings.Repeat("c", 40), "source-cccccccccccc"
	l.cxzUpdateStep(t.Context())
	taken := a
	if taken.Progress == nil {
		taken = b
	}
	if got := l.state(taken.Progress.ID); got.State != hubupdate.Cancelled || got.Code != hubupdate.Superseded || l.helpers() != 0 {
		t.Fatalf("%+v", got)
	}
}

func TestAFailedUpdateIsReportedWithoutPathsOfTheHost(t *testing.T) {
	l := newHubLab(t, "source-aaaaaaaaaaaa", "a")
	l.files["edge"] = labRelease("b", "edge", 2, "a")
	l.follow(testHub)
	ask := l.ask("latest")
	l.start(ask)
	l.cxzUpdateStep(t.Context())
	l.putBack("open /var/lib/cxz/secret/token: no such file\nand /home/someone/more")
	l.cxzUpdateStep(t.Context())
	got := l.state(ask.ID)
	if got.State != hubupdate.Failed || got.Code != hubupdate.RolledBack || !strings.Contains(got.Reason, "no such file") || strings.Contains(got.Reason, "/var") || strings.Contains(got.Reason, "/home") {
		t.Fatalf("%+v", got)
	}
	helpers := l.helpers()
	l.cxzUpdateStep(t.Context())
	if l.helpers() != helpers {
		t.Fatal("it was tried again by itself")
	}
	// Somebody may ask for the same again, which is not held against it.
	again := l.ask("latest")
	if out := l.start(again); out.Progress == nil {
		t.Fatalf("%+v", out)
	}
	l.cxzUpdateStep(t.Context())
	if got = l.state(again.ID); got.State != hubupdate.Applying || l.helpers() != helpers+1 {
		t.Fatalf("%+v", got)
	}

	// The release source's words and Docker's have none either.
	l = newHubLab(t, "source-aaaaaaaaaaaa", "a")
	l.follow(testHub)
	l.offIt = true
	if out := l.start(l.ask("latest")); out.Code != hubupdate.Unavailable || strings.Contains(out.Reason, "secret") {
		t.Fatalf("%+v", out)
	}
	l.offIt = false
	l.files["edge"] = labRelease("b", "edge", 2, "a")
	if err := os.WriteFile(filepath.Join(l.Root, "no-pull"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	ask = l.ask("latest")
	l.start(ask)
	for range hubTries {
		if got = l.state(ask.ID); got.State != hubupdate.Waiting || strings.Contains(got.Reason, "/home") {
			t.Fatalf("%+v", got)
		}
		l.cxzUpdateStep(t.Context())
	}
	if got = l.state(ask.ID); got.State != hubupdate.Failed || got.Code != hubupdate.NotScheduled || !strings.Contains(got.Reason, "denied") || strings.Contains(got.Reason, "/home") {
		t.Fatalf("%+v", got)
	}
}

func TestAnUpdateWaitsForTurnsAndIsTakenBackOrExpires(t *testing.T) {
	l := newHubLab(t, "source-aaaaaaaaaaaa", "a")
	l.files["edge"] = labRelease("b", "edge", 2, "a")
	l.follow(testHub)
	p := &Project{ID: "secret-project", Workspace: "/home/someone/secret", ContainerID: "container", RemoteUser: "cxz",
		Sessions: []*api.Session{{Id: "one", State: "working"}, {Id: "two", State: "waiting_input"}, {Id: "three", State: "idle"}}}
	if err := l.save(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	refused := func() {
		t.Helper()
		l.cxzUpdateStep(t.Context())
		if err := cxzupdate.RecordAttempt(l.Root, cxzupdate.Attempt{At: time.Now(), Outcome: "refused", Reason: "session one: agent not idle"}); err != nil {
			t.Fatal(err)
		}
	}
	ask := l.ask("latest")
	l.start(ask)
	refused()
	got := l.state(ask.ID)
	if got.State != hubupdate.Waiting || got.Turns != 2 || got.Code != hubupdate.Turns {
		t.Fatalf("%+v", got)
	}
	whole, _ := json.Marshal(l.report(hubupdate.Query{ID: ask.ID}))
	for _, secret := range []string{"secret-project", "/home", l.Root, `"one"`} {
		if strings.Contains(string(whole), secret) {
			t.Errorf("the hub is told of %s: %s", secret, whole)
		}
	}
	helpers := l.helpers()
	l.cxzUpdateStep(t.Context())
	if l.helpers() != helpers {
		t.Fatal("it asked the sessions again at once")
	}
	if out := l.change(hubupdate.Change{Hub: testHub, Cancel: &ask.ID, By: "user somebody"}); out.Progress == nil || out.Progress.State != hubupdate.Cancelled {
		t.Fatalf("%+v", out)
	}
	if tx := l.transaction(nil); tx.State != "rolled_back" {
		t.Fatalf("its helper would still do it: %+v", tx)
	}
	l.cxzUpdateStep(t.Context())
	if l.helpers() != helpers {
		t.Fatal("it was begun after it was taken back")
	}

	// One whose time is over ends the same way.
	late := l.ask("latest")
	late.Issued, late.Expires = time.Now().Add(-time.Minute), time.Now().Add(1500*time.Millisecond)
	if out := l.start(late); out.Progress == nil {
		t.Fatalf("%+v", out)
	}
	l.transaction(func(tx *cxzupdate.ManagerTransaction) { tx.State = "staged" })
	time.Sleep(time.Until(late.Expires) + 10*time.Millisecond)
	l.cxzUpdateStep(t.Context())
	if got = l.state(late.ID); got.State != hubupdate.Expired || !strings.Contains(got.Reason, "2 turns") {
		t.Fatalf("%+v", got)
	}
	if tx := l.transaction(nil); tx.State != "rolled_back" {
		t.Fatalf("%+v", tx)
	}

	// What is under way is not taken back halfway, though its time is over.
	under := l.ask("latest")
	l.start(under)
	l.transaction(func(tx *cxzupdate.ManagerTransaction) { tx.State = "starting" })
	if out := l.change(hubupdate.Change{Hub: testHub, Cancel: &under.ID}); out.Code != hubupdate.TooLate {
		t.Fatalf("%+v", out)
	}
	l.transaction(func(tx *cxzupdate.ManagerTransaction) { tx.State = "staged" })

	// And consent that is taken back on the node ends it there.
	if err := cxzupdate.SetPolicy(l.Root, false); err != nil {
		t.Fatal(err)
	}
	helpers = l.helpers()
	l.cxzUpdateStep(t.Context())
	if got = l.state(under.ID); got.State != hubupdate.Cancelled || got.Code != hubupdate.ConsentTaken || l.transaction(nil).State != "rolled_back" || l.helpers() != helpers {
		t.Fatalf("%+v", got)
	}
}

// The Manager was idle itself, and a project then was not.
func TestAProjectThatIsNotIdleIsWaitedForToo(t *testing.T) {
	l := newHubLab(t, "source-aaaaaaaaaaaa", "a")
	l.files["edge"] = labRelease("b", "edge", 2, "a")
	l.follow(testHub)
	ask := l.ask("latest")
	l.start(ask)
	l.cxzUpdateStep(t.Context())
	if err := cxzupdate.RecordAttempt(l.Root, cxzupdate.Attempt{At: time.Now(), Outcome: "granted"}); err != nil {
		t.Fatal(err)
	}
	if got := l.state(ask.ID); got.State != hubupdate.Applying {
		t.Fatalf("%+v", got)
	}
	s, err := cxzupdate.Load(l.Root)
	if err != nil {
		t.Fatal(err)
	}
	s.State, s.Reason = "waiting", "session one in /home/someone/secret: agent not idle"
	if err = cxzupdate.Save(l.Root, s); err != nil {
		t.Fatal(err)
	}
	if got := l.state(ask.ID); got.State != hubupdate.Waiting || got.Code != hubupdate.NotIdle || got.Reason != "" {
		t.Fatalf("%+v", got)
	}
	// It is still waiting while it is tried again, until that gets further.
	l.cxzUpdateStep(t.Context())
	if got := l.state(ask.ID); got.State != hubupdate.Waiting || got.Code != hubupdate.NotIdle {
		t.Fatalf("%+v", got)
	}
	l.transaction(func(tx *cxzupdate.ManagerTransaction) { tx.State = "prepared" })
	if got := l.state(ask.ID); got.State != hubupdate.Applying || got.Code != "" {
		t.Fatalf("%+v", got)
	}
}

func TestAnInstallationOfTheHubLooksButDoesNotUpdateItself(t *testing.T) {
	l := newHubLab(t, "source-aaaaaaaaaaaa", "a")
	l.files["edge"] = labRelease("b", "edge", 2, "a")
	l.follow(testHub)
	l.cxzUpdateStep(t.Context())
	l.cxzUpdateStep(t.Context())
	if said := l.report(hubupdate.Query{}); said.Available == nil || said.Available.Named() != "source-bbbbbbbbbbbb" || said.Checked.IsZero() {
		t.Fatalf("%+v", said)
	}
	if l.helpers() != 0 || len(l.requests()) != 1 {
		t.Fatal(l.helpers(), l.requests())
	}
	// By itself it does, as it did before there was a choice.
	if err := cxzupdate.SetPolicy(l.Root, true); err != nil {
		t.Fatal(err)
	}
	l.cxzUpdateStep(t.Context())
	if l.helpers() != 1 {
		t.Fatal("it does not update itself")
	}
}

func TestAResultIsKeptUntilItIsRecorded(t *testing.T) {
	l := newHubLab(t, "source-aaaaaaaaaaaa", "a")
	l.files["edge"] = labRelease("b", "edge", 2, "a")
	l.follow(testHub)
	ask := l.ask("latest")
	l.start(ask)
	if got := l.report(hubupdate.Query{Unrecorded: true}).Unrecorded; len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	l.cxzUpdateStep(t.Context())
	l.replaced()
	l.cxzUpdateStep(t.Context())
	got := l.report(hubupdate.Query{Unrecorded: true}).Unrecorded
	if len(got) != 1 || got[0].ID != ask.ID || got[0].State != hubupdate.Succeeded || got[0].By != ask.By {
		t.Fatalf("%+v", got)
	}
	l.change(hubupdate.Change{Hub: testHub, Recorded: []uuid.UUID{ask.ID}})
	if got = l.report(hubupdate.Query{Unrecorded: true}).Unrecorded; len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}
