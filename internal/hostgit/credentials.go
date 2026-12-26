package hostgit

import (
	"net/url"
	"slices"
	"strings"
)

// Credentials names the settings of a snapshot that hold a credential
// themselves, rather than say where to get one: a header, a token or password,
// an address with a password in it, or a helper that is a shell command. Only
// section and option are named, since the part between them may be such an
// address.
//
// It knows Git's own settings and the usual ones of others, not every tool's.
func (b Bundle) Credentials() []string {
	var out []string
	for _, data := range b.Files {
		section, subsection := "", ""
		for line := range strings.Lines(string(data)) {
			line = strings.TrimSuffix(line, "\n")
			if head, ok := strings.CutPrefix(line, "["); ok {
				section, subsection, _ = strings.Cut(strings.TrimSuffix(head, "]"), " ")
				continue
			}
			option, value, _ := strings.Cut(strings.TrimPrefix(line, "\t"), " = ")
			if holdsCredential(strings.ToLower(section), unquote(subsection), strings.ToLower(option), unquote(value)) {
				out = append(out, section+"."+option)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func holdsCredential(section, subsection, option, value string) bool {
	if hasPassword(subsection) || value != "" && hasPassword(value) {
		return true
	}
	if value == "" {
		return false
	}
	switch {
	case option == "extraheader":
		return true
	case section == "credential" && option == "helper":
		// Git runs what follows the mark, and it is the place to print one.
		return strings.HasPrefix(strings.TrimSpace(value), "!") && strings.Contains(strings.ToLower(value), "pass")
	}
	for _, name := range []string{"token", "password", "passwd", "smtppass", "secret", "apikey"} {
		if strings.HasSuffix(option, name) {
			return true
		}
	}
	return false
}

// hasPassword reports an address with user information that is more than the
// user name that ssh and https addresses commonly have.
func hasPassword(s string) bool {
	scheme, _, ok := strings.Cut(s, "://")
	if !ok {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		// Not one that can be told to be harmless.
		return strings.Contains(s, "@")
	}
	if u.User == nil {
		return false
	}
	_, password := u.User.Password()
	// A token is given as the name of the user, too.
	return password || strings.HasPrefix(scheme, "http") && len(u.User.Username()) >= 20
}

// unquote undoes [quote].
func unquote(s string) string {
	s = strings.TrimSuffix(strings.TrimPrefix(s, "\""), "\"")
	return strings.NewReplacer("\\\\", "\\", "\\\"", "\"", "\\n", "\n", "\\t", "\t", "\\b", "\b").Replace(s)
}
