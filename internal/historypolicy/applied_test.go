package historypolicy

import "testing"

// What was set for a category wins over the older budgets, which win over the
// defaults, and a budget nobody wrote is still not a zero.
func TestRecordsPutTheOlderBudgetsUnderTheCategories(t *testing.T) {
	root := t.TempDir()
	if err := Save(root, Policy{MaxMiB: 50, RawMiB: 7, Categories: map[Category]CategoryPolicy{
		CategoryWorkDetail:    {MiB: ptr(0)},
		CategoryProviderReply: {Storage: StorageDisk},
	}}); err != nil {
		t.Fatal(err)
	}
	p, err := Load(root)
	if err != nil {
		t.Fatal(err)
	}
	records := p.Records()
	if _, bounded := records.Bytes(CategoryWorkDetail); bounded {
		t.Fatal("an explicit unlimited budget was lost")
	}
	for c, want := range map[Category]int64{CategoryWorkSummary: 8, CategoryProviderStream: 7, CategoryProviderReply: 8, CategoryConversation: 64} {
		if got, ok := records.Bytes(c); !ok || got != want*MiB {
			t.Errorf("%s: %d %v, want %d MiB", c, got, ok, want)
		}
	}
	if records.Storage(CategoryProviderReply) != StorageDisk {
		t.Fatal("replies were asked for and are off")
	}
	if (Policy{}).Records().Storage(CategoryProviderReply) != StorageOff {
		t.Fatal("replies are recorded when nobody asked for them")
	}
	if err := Save(root, Policy{Categories: map[Category]CategoryPolicy{CategoryControl: {Storage: StorageOff}}}); err == nil {
		t.Fatal("saved a policy that drops what a restart needs")
	}
}

// What a session says it recorded under does not lean on this version's
// defaults, and says what was done rather than what was asked for.
func TestInForceNamesEveryCategory(t *testing.T) {
	p := RecordPolicy{Categories: map[Category]CategoryPolicy{CategoryConversation: {Storage: StorageOff}}}.InForce()
	if len(p.Categories) != len(Categories) || p.Categories[CategoryConversation].Storage != StorageDisk {
		t.Fatal(p)
	}
}
