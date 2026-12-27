package lifecycle

import (
	"github.com/aymanbagabas/go-udiff"
	"github.com/pmezard/go-difflib/difflib"
)

// Diff at rune boundaries so a changed Korean character or emoji contributes
// its full UTF-8 length, without counting the rest of its unchanged paragraph.
func memoryByteChanges(before, after string) (added, removed uint64) {
	for _, edit := range udiff.Strings(before, after) {
		added += uint64(len(edit.New))
		removed += uint64(edit.End - edit.Start)
	}
	return
}

// Use the same line matching as Read's unified diff, without counting headers,
// context or the EOF marker as content lines. A newline-only change replaces
// its last line, just as it does in the displayed diff.
func memoryLineChanges(before, after string) (added, removed uint32) {
	for _, op := range difflib.NewMatcher(memoryDiffLines(before), memoryDiffLines(after)).GetOpCodes() {
		switch op.Tag {
		case 'r':
			added += uint32(op.J2 - op.J1)
			removed += uint32(op.I2 - op.I1)
		case 'i':
			added += uint32(op.J2 - op.J1)
		case 'd':
			removed += uint32(op.I2 - op.I1)
		}
	}
	return
}
