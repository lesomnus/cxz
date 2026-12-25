package hostgit

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCredentialsAreFoundAndNotRepeated(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git unavailable")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	path := filepath.Join(home, "config")
	t.Setenv("GIT_CONFIG_GLOBAL", path)
	for _, tc := range []struct{ config, found string }{
		{"[user]\n name = Me\n email = me@example.com\n signingkey = ABCDEF\n", ""},
		{"[url \"ssh://git@github.com/\"]\n insteadOf = https://github.com/\n", ""},
		{"[url \"https://me@example.com/\"]\n insteadOf = x:\n", ""},
		{"[credential]\n helper = store\n helper = !gh auth git-credential\n", ""},
		{"[credential]\n helper = \"!f() { echo password=s3cret; }; f\"\n", "credential.helper"},
		{"[http]\n extraheader =\n", ""},
		{"[http \"https://example.com/\"]\n extraheader = Authorization: Basic s3cret\n", "http.extraheader"},
		{"[http]\n proxy = http://me:s3cret@proxy:3128\n", "http.proxy"},
		{"[url \"https://me:s3cret@example.com/\"]\n insteadOf = https://example.com/\n", "url.insteadof"},
		{"[url \"https://s3cret0123456789012345678@example.com/\"]\n insteadOf = https://example.com/\n", "url.insteadof"},
		{"[sendemail]\n smtpPass = s3cret\n[github]\n token = s3cret\n", "github.token sendemail.smtppass"},
	} {
		if err := os.WriteFile(path, []byte(tc.config), 0600); err != nil {
			t.Fatal(err)
		}
		b, err := Snapshot(t.Context())
		if err != nil {
			t.Fatal(tc.config, err)
		}
		found := strings.ToLower(strings.Join(b.Credentials(), " "))
		if found != tc.found || strings.Contains(found, "s3cret") {
			t.Errorf("%s: %q, not %q", tc.config, found, tc.found)
		}
	}
	// In a file that is included, too.
	if err := os.WriteFile(filepath.Join(home, "more"), []byte("[http]\n extraheader = X: s3cret\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[include]\n path = more\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if b, err := Snapshot(t.Context()); err != nil || !slices.Equal(b.Credentials(), []string{"http.extraheader"}) {
		t.Fatal(b.Credentials(), err)
	}
}
