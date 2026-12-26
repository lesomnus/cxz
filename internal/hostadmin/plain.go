package hostadmin

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"
)

// hostPath is an absolute path, or one of the home directory, in a sentence. An
// address and the name of an image have none: theirs follow a host's name.
var hostPath = regexp.MustCompile(`(^|[\s"'` + "`" + `=(\[<,;:|])(~[\w.-]*)?/[^\s/"'` + "`" + `][^\s"'` + "`" + `<>|,;)\]]*`)

// Plain is what a browser is told of an error that something on the host made: a
// file operation, Docker, Compose or Git. Those name files of the host, and the
// lines after the first quote them. Which file it is can be read on the host.
//
// It is for what is wrong with the host. What is wrong with a browser's own
// input is said by whoever checks it, before anything of the host is read.
func Plain(err error) string {
	line, _, _ := strings.Cut(strings.TrimSpace(err.Error()), "\n")
	// Exactly, since a path may have spaces in it.
	for _, name := range named(err) {
		if name != "" && name != "." {
			line = strings.ReplaceAll(line, name, "<path>")
		}
	}
	line = hostPath.ReplaceAllStringFunc(line, func(found string) string {
		at := strings.IndexAny(found, "/~")
		path := found[at:]
		// What ends a sentence or introduces a reason is not the path's.
		return found[:at] + "<path>" + path[len(strings.TrimRight(path, ".:")):]
	})
	return line
}

func named(err error) (out []string) {
	if e := (*fs.PathError)(nil); errors.As(err, &e) {
		out = append(out, e.Path)
	}
	if e := (*os.LinkError)(nil); errors.As(err, &e) {
		out = append(out, e.Old, e.New)
	}
	if many, ok := err.(interface{ Unwrap() []error }); ok {
		for _, err := range many.Unwrap() {
			out = append(out, named(err)...)
		}
	}
	return out
}
