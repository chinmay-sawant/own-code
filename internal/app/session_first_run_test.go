package app

import "testing"

// A first run in a workspace has no saved session. The defaults must stay:
// restoring an empty state used to turn soft wrap off, which is not what the
// README promises.
func TestFirstRunKeepsTheDefaults(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	dir := t.TempDir()
	writeFile(t, dir, "a.txt", "one\n")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	defaultWrap := app.wrap
	app.EnableSession()

	if !defaultWrap || !app.wrap {
		t.Fatalf("soft wrap: default %v, after EnableSession %v, want on", defaultWrap, app.wrap)
	}

	if !app.sessionReady {
		t.Fatal("saving did not start on a first run")
	}
}
