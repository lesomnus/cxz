package workspace

import (
	"github.com/lesomnus/cxz/internal/accounts"
	"github.com/lesomnus/cxz/internal/auxiliary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEraseAccountClearsAuxiliaryProfilesAndOnlyItsOwnedVolume(t *testing.T) {
	for _, scenario := range []string{"owned", "unowned", "missing", "unreachable"} {
		t.Run(scenario, func(t *testing.T) {
			unowned := scenario == "unowned"
			root := t.TempDir()
			bin := t.TempDir()
			log := filepath.Join(root, "docker.log")
			t.Setenv("CXZ_ACCOUNT_ERASE_LOG", log)
			t.Setenv("CXZ_ACCOUNT_ERASE_MISSING", scenario)
			if unowned {
				t.Setenv("CXZ_ACCOUNT_ERASE_UNOWNED", "1")
			} else {
				t.Setenv("CXZ_ACCOUNT_ERASE_UNOWNED", "0")
			}
			script := `#!/bin/sh
printf '%s\n' "$*" >> "$CXZ_ACCOUNT_ERASE_LOG"
case "$1 $2" in
 "volume ls")
  if [ "$CXZ_ACCOUNT_ERASE_MISSING" = unreachable ]; then echo 'failed to connect to the docker API' >&2; exit 1; fi
  if [ "$CXZ_ACCOUNT_ERASE_MISSING" = missing ]; then printf '%s\n' 'cxz-owner-aux-other'; else printf '%s\n' 'cxz-owner-aux-work'; fi ;;
 "volume inspect")
  if [ "$CXZ_ACCOUNT_ERASE_UNOWNED" = 1 ]; then owner=foreign; else owner=owner; fi
  printf '[{"Labels":{"cxz.owner":"%s","cxz.project":"auxiliary:work"}}]\n' "$owner" ;;
 "volume rm") exit 0 ;;
 *) exit 90 ;;
esac
`
			if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			m := &Manager{Root: root, Owner: "owner"}
			c, err := m.auxiliaryController()
			if err != nil {
				t.Fatal(err)
			}
			profile := auxiliary.Profile{Enabled: true, Account: "work", Agent: "claude", Backend: accounts.ProjectLocalOAuth, Model: "model"}
			if _, err := c.Save("summary", profile); err != nil {
				t.Fatal(err)
			}
			profile.Account = "other"
			if _, err := c.Save("suggestion", profile); err != nil {
				t.Fatal(err)
			}
			if err := accounts.Prepare(filepath.Join(root, "central"), "work", "codex"); err != nil {
				t.Fatal(err)
			}
			subject := filepath.Join(accounts.Dir(filepath.Join(root, "central"), "work"), "subject.json")
			if err := os.WriteFile(subject, []byte("private identity"), 0600); err != nil {
				t.Fatal(err)
			}
			err = m.EraseAccount(t.Context(), "work", "claude", accounts.ProjectLocalOAuth)
			if unowned || scenario == "unreachable" {
				if err == nil {
					t.Fatal("erased without its auth volume")
				}
				if _, err := os.Stat(subject); err != nil {
					t.Fatal("the login is gone and the account is not", err)
				}
				if unowned {
					return
				}
				// Docker answers again.
				t.Setenv("CXZ_ACCOUNT_ERASE_MISSING", "owned")
				scenario = "owned"
				err = m.EraseAccount(t.Context(), "work", "claude", accounts.ProjectLocalOAuth)
			}
			if err != nil {
				t.Fatal(err)
			}
			if c.Config().Account != "other" || c.Config().Summary.Enabled || c.Config().Summary.Model != "" || c.Config().Suggestion.Account != "other" {
				t.Fatal("profile cleanup affected other accounts", c.Config())
			}
			calls, _ := os.ReadFile(log)
			if strings.Contains(string(calls), "volume rm") != (scenario == "owned") {
				t.Fatal("volume deletion mismatch", string(calls))
			}
			if _, err := os.Stat(subject); !os.IsNotExist(err) {
				t.Fatal("private profile retained", err)
			}
		})
	}
}

// Projects that are pods have no Docker to ask. Erasing asked it all the same,
// and after the login was gone. See cxz#493.
func TestEraseAccountOnKubernetes(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho 'failed to connect to the docker API' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	m := kubeManager(t, nil)
	central := filepath.Join(m.Root, "central")
	if err := accounts.Prepare(central, "work", "claude"); err != nil {
		t.Fatal(err)
	}
	login := filepath.Join(accounts.Dir(central, "work"), "subject.json")
	if err := os.WriteFile(login, []byte("private identity"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := m.EraseAccount(t.Context(), "work", "claude", accounts.BrokeredAccessToken); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(login); !os.IsNotExist(err) {
		t.Fatal("the login was kept", err)
	}
	// An account whose login the last attempt erased is one to erase again.
	if err := m.EraseAccount(t.Context(), "work", "claude", accounts.BrokeredAccessToken); err != nil {
		t.Fatal("half erased, and not to be erased again:", err)
	}
}
