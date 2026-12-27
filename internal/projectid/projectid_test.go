package projectid

import (
	"crypto/sha256"
	"testing"

	"github.com/google/uuid"
)

func TestStandaloneWorkspaceHasStableResourceUUID(t *testing.T) {
	workspace := "0123456789abcdef01234567"
	h := sha256.Sum256([]byte("cxz.resource:" + workspace))
	want := uuid.UUID(h[:16])
	want[6] = want[6]&15 | 0x80
	want[8] = want[8]&63 | 0x80
	want[9] = 7
	if got := Canonical(workspace); got != want.String() {
		t.Fatalf("%s != %s", got, want)
	}
	if Canonical(want.String()) != want.String() || String(Bytes(workspace)) != want.String() {
		t.Fatal("UUID was reallocated")
	}
	if !Same(workspace, want.String()) || Same(workspace, New()) || Same("", "") {
		t.Fatal("identity comparison crossed project scope")
	}
}

func TestNewProjectIdentityIsIndependent(t *testing.T) {
	a, b := New(), New()
	if a == b || Canonical(a) != a {
		t.Fatal(a, b)
	}
	v := uuid.MustParse(a)
	if v[9] != 7 || v.Version() != 8 {
		t.Fatal("not a payday project UUID", a)
	}
}
