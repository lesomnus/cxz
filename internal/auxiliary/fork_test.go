package auxiliary

import "testing"

func TestForkInheritsPreferencesAndTitleWithoutSharingFutureChanges(t *testing.T) {
	controller, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	if err = controller.SetSession("parent", "summary", false); err != nil {
		t.Fatal(err)
	}
	if err = controller.SetTitle("parent", "Current title"); err != nil {
		t.Fatal(err)
	}
	if err = controller.InheritSession("parent", "child"); err != nil {
		t.Fatal(err)
	}
	title, err := controller.Title("child")
	if err != nil || title.Text != "Current title" || !title.Manual || title.Job != "" {
		t.Fatal("title not inherited", title, err)
	}
	preferences, err := controller.SessionConfig("child")
	if err != nil || preferences.Summary {
		t.Fatal("preferences not inherited", preferences, err)
	}
	if err = controller.SetTitle("child", "Independent child"); err != nil {
		t.Fatal(err)
	}
	if err = controller.InheritSession("parent", "child"); err != nil {
		t.Fatal(err)
	}
	title, _ = controller.Title("child")
	parent, _ := controller.Title("parent")
	if title.Text != "Independent child" || parent.Text != "Current title" {
		t.Fatal("retry overwrote independent metadata", title, parent)
	}
}

func TestForkTakesTheNameItWasGiven(t *testing.T) {
	controller, err := New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	if err = controller.SetSession("parent", "summary", false); err != nil {
		t.Fatal(err)
	}
	if err = controller.SetTitle("parent", "Current title"); err != nil {
		t.Fatal(err)
	}
	// A request that ended between the two files left the parent's title, as
	// one that a sweep saw first left the runtime's.
	if err = controller.SetTitle("child", "Current title"); err != nil {
		t.Fatal(err)
	}
	named := func(name, want string) {
		t.Helper()
		if err := controller.InheritSessionAs("parent", "child", name); err != nil {
			t.Fatal(err)
		}
		if title, err := controller.Title("child"); err != nil || title.Text != want || !title.Manual {
			t.Fatal("not the title of the child", title, err)
		}
	}
	named(" Second\ndirection ", "Second direction")
	named("Third direction", "Second direction")
	if preferences, err := controller.SessionConfig("child"); err != nil || preferences.Summary {
		t.Fatal("preferences not inherited", preferences, err)
	}
	if parent, _ := controller.Title("parent"); parent.Text != "Current title" {
		t.Fatal("the parent was renamed", parent)
	}
}
