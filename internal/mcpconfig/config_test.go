package mcpconfig

import (
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestDefaultsAndProjectOverrides(t *testing.T) {
	root := t.TempDir()
	for _, id := range []string{"A", "B", "C"} {
		_, e := Put(root, id, Server{Name: id, Kind: "stdio", Command: "test", Enabled: id != "C"}, Keep{})
		if e != nil {
			t.Fatal(e)
		}
	}
	if _, e := SetProject(root, "P", "B", false); e != nil {
		t.Fatal(e)
	}
	if _, e := SetProject(root, "P", "C", true); e != nil {
		t.Fatal(e)
	}
	check := func(project string, want ...string) {
		t.Helper()
		c, e := Load(root)
		if e != nil {
			t.Fatal(e)
		}
		v := c.Resolve(project)
		if len(v.Servers) != len(want) {
			t.Fatal(project, v)
		}
		for _, id := range want {
			if _, ok := v.Servers[id]; !ok {
				t.Fatal(project, id)
			}
		}
	}
	check("P", "A", "C")
	check("Q", "A", "B")
	if _, e := SetDefault(root, "A", false); e != nil {
		t.Fatal(e)
	}
	check("P", "C")
	check("Q", "B")
	// Restoring the default is its own call now; it used to be the same verb
	// with the on/off left out.
	if _, e := ClearProject(root, "P", "B"); e != nil {
		t.Fatal(e)
	}
	check("P", "B", "C")
}
func TestConcurrentOverridesAndSecretRedaction(t *testing.T) {
	root := t.TempDir()
	_, e := Put(root, "a", Server{Name: "a", Kind: "stdio", Command: "test", Env: map[string]string{"TOKEN": "secret"}}, Keep{})
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for _, id := range []string{"p", "q", "r"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, e := SetProject(root, id, "a", true); e != nil {
				t.Error(e)
			}
		}()
	}
	wg.Wait()
	c, e := Load(root)
	if e != nil {
		t.Fatal(e)
	}
	for _, id := range []string{"p", "q", "r"} {
		if len(c.Resolve(id).Servers) != 1 {
			t.Fatal(id)
		}
	}
	if c.View("").Entries[0].Server.Env != nil {
		t.Fatal("secret leaked")
	}
}

// Whoever edits a definition cannot read its values, so they are kept by name.
func TestPutKeepsWhatIsNamed(t *testing.T) {
	root := t.TempDir()
	put := func(s Server, keep Keep) (Listing, error) {
		s.Name = "a"
		return Put(root, "a", s, keep)
	}
	stored := func() Server {
		c, e := Load(root)
		if e != nil {
			t.Fatal(e)
		}
		return c.Servers["a"]
	}
	first := map[string]string{"TOKEN": "secret", "MODE": "fast", "OLD": "gone"}
	if _, e := put(Server{Kind: "stdio", Command: "test", Env: first}, Keep{}); e != nil {
		t.Fatal(e)
	}
	out, e := put(Server{Kind: "stdio", Command: "other", Env: map[string]string{"MODE": "slow"}}, Keep{Env: []string{"TOKEN", "MODE"}})
	if e != nil {
		t.Fatal(e)
	}
	if v := stored(); v.Command != "other" || !maps.Equal(v.Env, map[string]string{"TOKEN": "secret", "MODE": "slow"}) {
		t.Fatal(v)
	}
	if v := out.Entries[0]; !slices.Equal(v.EnvKeys, []string{"MODE", "TOKEN"}) || v.Server.Env != nil {
		t.Fatal(v)
	}

	// Nothing is saved when a value that should be kept is not there.
	_, e = put(Server{Kind: "stdio", Command: "third"}, Keep{Env: []string{"TOKEN", "OLD"}})
	if e == nil || strings.Contains(e.Error(), "secret") {
		t.Fatal(e)
	}
	if v := stored(); v.Command != "other" || len(v.Env) != 2 {
		t.Fatal(v)
	}
	// An environment does not become an HTTP server's.
	if _, e = put(Server{Kind: "http", URL: "https://example.test"}, Keep{Env: []string{"TOKEN"}}); e == nil {
		t.Fatal("kept what the kind does not have")
	}

	if _, e = put(Server{Kind: "http", URL: "https://example.test", Headers: map[string]string{"Authorization": "secret"}}, Keep{}); e != nil {
		t.Fatal(e)
	}
	if out, e = put(Server{Kind: "http", URL: "https://example.test/mcp"}, Keep{Headers: []string{"Authorization"}}); e != nil {
		t.Fatal(e)
	}
	if v := stored(); v.Headers["Authorization"] != "secret" || len(v.Env) != 0 {
		t.Fatal(v)
	}
	if v := out.Entries[0]; !slices.Equal(v.HeaderKeys, []string{"Authorization"}) || v.Server.Headers != nil {
		t.Fatal(v)
	}
	// Without a name a definition is still replaced whole, as before.
	if _, e = put(Server{Kind: "http", URL: "https://example.test"}, Keep{}); e != nil || len(stored().Headers) != 0 {
		t.Fatal(e, stored())
	}
}
