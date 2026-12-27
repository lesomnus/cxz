package skillconfig

import (
	"errors"
	"fmt"

	"github.com/lesomnus/cxz/internal/filemap"
)

// The limits of skills, all of them. What each is for is in docs/skills.md, and
// what a browser needs of them in ts/src/shared/content/skill-files.ts.
//
// They are not settings. A skill goes from a hub to a Manager to a project's
// runtime, each of which holds it to them again, and one that was set lower on
// the way would refuse what the one before took.
const (
	// MaxSkills is how many a library holds. The hub reads a node's in one page,
	// which has 500.
	MaxSkills = 256

	// MaxFiles and MaxBytes bound one skill. It is held in memory while it is
	// stored, sent and downloaded, and a download is one message, which has to
	// stay below what a Manager sends: 20 MiB.
	MaxFiles = 2000
	MaxBytes = 16 << 20

	// MaxProjectFiles and MaxProjectBytes bound all the skills that are on for a
	// project, for any of its sessions. Each session has its own copy on disk.
	MaxProjectFiles = 20000
	MaxProjectBytes = 256 << 20

	// MaxUpload bounds an archive that is sent, and MaxArchive one that is
	// fetched. One archive may hold many skills. Both wait on disk.
	MaxUpload  = 32 << 20
	MaxArchive = 64 << 20

	// MaxInline bounds an archive that is sent within a call: a browser sends it
	// in base64, which is a third longer, and a Manager takes messages of 8 MiB.
	// A larger one goes ahead of the call, in pieces of at most MaxPiece.
	MaxInline = 5 << 20
	MaxPiece  = 1 << 20
	// InlineFiles and InlineBytes bound a skill that is sent as its files within
	// a call. They are all that a version from before Upload takes, so what it
	// cannot take is what it is told of by a call that it does not know.
	InlineFiles = 512
	InlineBytes = 2 << 20

	// What a runtime from before digests takes for a whole project.
	legacyFiles = 512
	legacyBytes = filemap.Limit

	maxPath = 256
	// maxSkillFile bounds SKILL.md, which an agent reads whole.
	maxSkillFile = 256 * 1024

	// maxExpanded bounds what an archive may expand to, with what is outside
	// the skill that is asked for.
	maxExpanded = 256 << 20
	// maxRatio is how many times its own size an archive may expand to, once
	// that is more than ratioFrom. Text and code compress to a tenth.
	maxRatio   = 100
	ratioFrom  = 2 << 20
	maxEntries = 20000
	// maxFound is how many skills are told of one archive.
	maxFound = 256
	// maxMatter bounds the SKILL.md files of an archive that are held at once.
	maxMatter = 16 << 20
)

// ErrLimit is what is over a limit of these. Its text says which, how much there
// is and what to do.
var ErrLimit = errors.New("over a limit of skills")

type limitError struct{ text string }

func (e limitError) Error() string        { return e.text }
func (e limitError) Is(target error) bool { return target == ErrLimit }

func over(format string, args ...any) error { return limitError{fmt.Sprintf(format, args...)} }

// SizeText is a number of bytes for a person. One that is next to a limit is
// told from it.
func SizeText(n int64) string {
	switch {
	case n < 1<<10:
		return fmt.Sprintf("%d bytes", n)
	case n < 1<<20:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	case n%(1<<20) == 0:
		return fmt.Sprintf("%d MiB", n>>20)
	case n%(1<<20) < 1<<20/20 || n%(1<<20) > 1<<20-1<<20/20:
		return fmt.Sprintf("%d bytes", n)
	}
	return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
}

// withinSkill refuses a skill of too much. n and bytes are what there is, or
// what was counted when it was too much already.
func withinSkill(what string, files int, bytes int64) error {
	switch {
	case files > MaxFiles:
		return over("%s has %d files, and a skill holds at most %d files; leave out what it does not need, such as installed dependencies, or make several skills of it", what, files, MaxFiles)
	case bytes > MaxBytes:
		return over("%s has %s, and a skill holds at most %s; leave out what it does not need, such as installed dependencies, or have a script fetch what is large", what, SizeText(bytes), SizeText(MaxBytes))
	}
	return nil
}

// TooLongToSend refuses an archive that is not to be sent.
func TooLongToSend(size int64) error {
	return over("the archive has %s, and one that is sent holds at most %s; leave out what the skill does not need, or put it at a URL, which may have %s", SizeText(size), SizeText(MaxUpload), SizeText(MaxArchive))
}

// total is what skills come to.
type total struct {
	files int
	bytes int64
}

func (t total) with(s Skill) total { return total{t.files + s.Files, t.bytes + s.Size} }

func (t total) within(files int, bytes int64) bool { return t.files <= files && t.bytes <= bytes }

// room refuses a change that would have more skills on for a project than it may
// have. A project that has too many already, from before, may still have fewer.
func (c Config) room(before Config) error {
	projects := map[string]bool{"": true}
	for _, a := range c.Activations {
		projects[a.Project] = true
	}
	for project := range projects {
		t, names := total{}, c.carried(project)
		for _, name := range names {
			t = t.with(c.Skills[name])
		}
		if t.within(MaxProjectFiles, MaxProjectBytes) {
			continue
		}
		had := total{}
		for _, name := range before.carried(project) {
			had = had.with(before.Skills[name])
		}
		if t.within(had.files, had.bytes) {
			continue
		}
		return over("the %d skills on for a project would have %d files and %s together, and may have at most %d files and %s; turn some off, or have large ones on only for the projects that use them", len(names), t.files, SizeText(t.bytes), MaxProjectFiles, SizeText(MaxProjectBytes))
	}
	return nil
}
