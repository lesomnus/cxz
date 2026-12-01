package connectioncatalog

import (
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/lesomnus/cxz/internal/settings"
)

func TestOriginIsItselfAndKeepsItsIdentityAcrossRestarts(t *testing.T) {
	first, err := Origin{Target: "https://cxz.example"}.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 {
		t.Fatalf("a gateway serves one connection, got %d", len(first))
	}
	row := first[0]
	// Named, defaulted and unforgettable: the origin a page came from is not
	// something the page may drop.
	if row.GetName() != "local" || !row.GetIsDefault() || !row.GetReadOnly() {
		t.Fatal("wrong origin row", row)
	}
	if row.GetTransport() != "origin" || row.GetTarget() != "https://cxz.example" {
		t.Fatal("wrong origin reach", row)
	}
	// A bookmark has to keep resolving, so the derived id is a function of the
	// origin rather than of this process.
	again, err := Origin{Target: "https://cxz.example"}.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if string(again[0].GetId()) != string(row.GetId()) {
		t.Fatal("derived id is not stable")
	}
	elsewhere, err := Origin{Target: "https://other.example"}.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if string(elsewhere[0].GetId()) == string(row.GetId()) {
		t.Fatal("two origins share one id")
	}
	// A configured identity wins over the derived one.
	given := uuid.MustParse("3f1a232d-563f-416d-aea4-844b3a39ec4f")
	named, err := Origin{Alias: "k8s", ID: given, Target: "https://cxz.example"}.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if named[0].GetName() != "k8s" || string(named[0].GetId()) != string(given[:]) {
		t.Fatal("configured alias or id ignored", named[0])
	}
}

func TestSettingsReportsWhatTheClientWillAttachBy(t *testing.T) {
	cfg := settings.Config{Connections: &settings.Connections{
		Default: "box",
		Entries: map[string]settings.Connection{
			"box":   {Target: "ssh://box"},
			"alpha": {Target: "tcp://10.0.0.5:7349"},
			"home":  {Target: "local://${STATE}"},
		},
	}}
	asked := map[string]string{}
	rows, err := Settings{Config: cfg, State: "/state", Transport: func(name, resolved string) (string, string) {
		asked[name] = resolved
		if name == "box" {
			// An enrolled ssh entry reaches a relay over mutual TLS.
			return "mtls", "expires 2027-01-01"
		}
		return "", ""
	}}.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("expected three rows, got %d", len(rows))
	}
	// Sorted by name, so a list does not reshuffle between invocations.
	if rows[0].GetName() != "alpha" || rows[1].GetName() != "box" || rows[2].GetName() != "home" {
		t.Fatal("rows are not ordered by name", rows[0].GetName(), rows[1].GetName(), rows[2].GetName())
	}
	if rows[1].GetTransport() != "mtls" {
		t.Fatal("an enrolled ssh entry is reported as ssh", rows[1])
	}
	// Falling back to the target's own scheme when the client has nothing to say.
	if rows[0].GetTransport() != "tcp" || rows[2].GetTransport() != "local" {
		t.Fatal("wrong fallback scheme", rows[0].GetTransport(), rows[2].GetTransport())
	}
	// The target is what was configured, unexpanded, because that is what a
	// person wrote and will edit.
	if rows[2].GetTarget() != "local://${STATE}" {
		t.Fatal("target was rewritten", rows[2].GetTarget())
	}
	// What the client is asked about is the resolved one, though.
	if asked["home"] != "local:///state" {
		t.Fatal("transport was asked about an unresolved target", asked["home"])
	}
	if rows[1].GetIsDefault() != true || rows[0].GetIsDefault() || rows[2].GetIsDefault() {
		t.Fatal("wrong default", rows[0].GetIsDefault(), rows[1].GetIsDefault(), rows[2].GetIsDefault())
	}
	// Every row is addressable, and the address survives a restart and an edit
	// elsewhere in the file.
	seen := map[string]bool{}
	for _, row := range rows {
		if len(row.GetId()) != 16 {
			t.Fatal("row is not addressable", row.GetName(), row.GetId())
		}
		seen[string(row.GetId())] = true
	}
	if len(seen) != 3 {
		t.Fatal("two rows share one id")
	}
	again, err := Settings{Config: cfg, State: "/elsewhere"}.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range again {
		if !seen[string(row.GetId())] {
			// Derived from the name, so resolving ${STATE} differently -- or
			// changing a target -- does not move the address.
			t.Fatal("id moved with the state directory", row.GetName())
		}
	}
}

func TestResolveTakesANameOrAnAddress(t *testing.T) {
	cfg := settings.Config{Connections: &settings.Connections{Entries: map[string]settings.Connection{
		"box": {Target: "ssh://box"}, "My_Box": {Target: "ssh://other"},
	}}}
	rows, err := Settings{Config: cfg, State: "/state"}.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	box := byName(rows, "box")
	if box == nil {
		t.Fatal("missing row")
	}
	id := uuid.UUID(box.GetId()).String()
	for _, handle := range []string{"box", "@box", id, strings.ToUpper(id)} {
		if got := Resolve(rows, handle); got == nil || got.GetName() != "box" {
			t.Fatalf("handle %q did not resolve to box: %v", handle, got)
		}
	}
	// A name settings.jsonc allows but a URL path segment does not is still
	// reachable, which is the point of addressing by id.
	upper := byName(rows, "My_Box")
	if got := Resolve(rows, uuid.UUID(upper.GetId()).String()); got == nil || got.GetName() != "My_Box" {
		t.Fatal("a display name was not reachable by address", got)
	}
	if got := Resolve(rows, "My_Box"); got == nil || got.GetName() != "My_Box" {
		t.Fatal("a name that is not a path segment is still a name", got)
	}
	for _, handle := range []string{"", "@", "nope", "@nope", "3f1a232d-563f-416d-aea4-844b3a39ec4f"} {
		if got := Resolve(rows, handle); got != nil {
			// A well-formed id that names nothing must not fall back to being
			// tried as a name: that would turn a stale address into a
			// different connection.
			t.Fatalf("handle %q resolved to %s", handle, got.GetName())
		}
	}
}

func TestSettingsWithoutConnectionsIsEmptyRatherThanAnError(t *testing.T) {
	rows, err := Settings{}.List(t.Context())
	if err != nil || len(rows) != 0 {
		t.Fatal("expected an empty catalog", rows, err)
	}
}

// No row carries a credential, which is what lets a gateway publish its catalog
// before anyone has signed in.
func TestNoRowCarriesACredential(t *testing.T) {
	cfg := settings.Config{Connections: &settings.Connections{Entries: map[string]settings.Connection{
		"box": {Target: "tcp://box:7349", TokenFile: "secrets/remote-token"},
	}}}
	rows, err := Settings{Config: cfg, State: "/state"}.List(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		text := row.String()
		for _, secret := range []string{"token", "secrets", "remote-token"} {
			if strings.Contains(text, secret) {
				t.Fatalf("catalog row mentions %q: %s", secret, text)
			}
		}
	}
}
