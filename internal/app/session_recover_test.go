package app

import (
	"os"
	"strings"
	"testing"
)

// newSessionApp opens a workspace with its config dir redirected to a temp
// dir and returns the app plus the session file path it will use.
func newSessionApp(t *testing.T, body *string) (*App, string) {
	t.Helper()

	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	dir := t.TempDir()
	writeFile(t, dir, "main.go", "package main\n")

	a, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	path, err := defaultSessionPath(a.ws.Root)
	if err != nil {
		t.Fatal(err)
	}

	if body != nil {
		if err := os.MkdirAll(pathDir(path), sessionDirMode); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(path, []byte(*body), sessionFileMode); err != nil {
			t.Fatal(err)
		}
	}

	return a, path
}

func pathDir(path string) string {
	return path[:strings.LastIndexByte(path, os.PathSeparator)]
}

func TestCorruptSessionIsSetAsideAndSavingResumes(t *testing.T) {
	broken := "{not json"
	a, path := newSessionApp(t, &broken)

	a.EnableSession()

	if !a.sessionReady {
		t.Fatal("saving stayed off after a damaged session")
	}

	if !a.toast.Show || a.toast.Kind != "error" || !strings.Contains(a.toast.Title, "damaged") {
		t.Fatalf("toast = %+v, want the damaged-session error", a.toast)
	}

	kept, err := os.ReadFile(path + ".corrupt")
	if err != nil || string(kept) != broken {
		t.Fatalf("damaged file was not kept: %q, %v", kept, err)
	}

	state, err := loadSession(path)
	if err != nil {
		t.Fatalf("fresh session did not load: %v", err)
	}

	if state.Version != sessionVersion {
		t.Fatalf("version = %d, want %d", state.Version, sessionVersion)
	}
}

func TestNewerSessionVersionIsLeftAlone(t *testing.T) {
	future := `{"version": 99, "root": "x"}`
	a, path := newSessionApp(t, &future)

	a.EnableSession()
	a.persistSession()

	if a.sessionReady {
		t.Fatal("saving is on for a session from a newer own-code")
	}

	if got, err := os.ReadFile(path); err != nil || string(got) != future {
		t.Fatalf("newer session was modified: %q, %v", got, err)
	}

	if !a.toast.Show || !strings.Contains(a.toast.Message, "newer") {
		t.Fatalf("toast = %+v, want the newer-version notice", a.toast)
	}
}

func TestUnreadableSessionDoesNotEnableSaving(t *testing.T) {
	a, path := newSessionApp(t, nil)

	// A directory where the file should be makes the read fail without
	// being a decode error.
	if err := os.MkdirAll(path, sessionDirMode); err != nil {
		t.Fatal(err)
	}

	a.EnableSession()

	if a.sessionReady {
		t.Fatal("saving is on after a read error that is not corruption")
	}
}

func TestSessionWritesVersion(t *testing.T) {
	a, path := newSessionApp(t, nil)

	a.EnableSession()
	a.mode = "changes"
	a.persistSession()

	state, err := loadSession(path)
	if err != nil || state.Version != sessionVersion {
		t.Fatalf("saved version = %d, %v; want %d", state.Version, err, sessionVersion)
	}
}
