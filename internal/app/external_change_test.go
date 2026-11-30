package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const extOriginal = "package main\n\nfunc main() {}\n"

// externalWrite replaces a file the way another program would, and moves its
// mtime so the stamp differs even on coarse clocks.
func externalWrite(t *testing.T, dir, path, text string, minutes int) {
	t.Helper()

	full := filepath.Join(dir, filepath.FromSlash(path))
	if err := os.WriteFile(full, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}

	when := time.Now().Add(time.Duration(minutes) * time.Minute)
	if err := os.Chtimes(full, when, when); err != nil {
		t.Fatal(err)
	}
}

func externalApp(t *testing.T) (*App, string) {
	t.Helper()

	dir := t.TempDir()
	writeFile(t, dir, "main.go", extOriginal)

	return dirtyTestFile(t, dir, "main.go"), dir
}

func TestExternalChangeBlocksSave(t *testing.T) {
	app, dir := externalApp(t)

	const outside = "package main // changed outside\n"
	externalWrite(t, dir, "main.go", outside, 1)

	app.saveEdit()

	if got := diskText(t, dir, "main.go"); got != outside {
		t.Fatalf("save overwrote the outside change: %q", got)
	}

	if !app.confirmOpen || app.confirmKind != confirmKindExternal {
		t.Fatalf("dialog = open %v kind %q, want the external-change prompt", app.confirmOpen, app.confirmKind)
	}

	if !app.isDirty("main.go") {
		t.Fatal("the unsaved edit was lost")
	}

	view := app.confirmViewState()
	if !strings.Contains(view.Message, "changed outside") || !strings.Contains(view.Message, "First difference at line 1") {
		t.Fatalf("message = %q", view.Message)
	}

	// Keep Mine performs the save the user asked for.
	if err := app.externalKeep(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := diskText(t, dir, "main.go"); !strings.HasPrefix(got, "xpackage main") {
		t.Fatalf("Keep Mine did not save the buffer: %q", got)
	}

	if app.confirmOpen || app.isDirty("main.go") {
		t.Fatalf("after Keep Mine: confirm %v dirty %v", app.confirmOpen, app.isDirty("main.go"))
	}
}

func TestExternalChangeReloadDiscardsEdits(t *testing.T) {
	app, dir := externalApp(t)

	const outside = "package main // changed outside\n"
	externalWrite(t, dir, "main.go", outside, 1)

	app.saveEdit()

	if err := app.externalReload(context.Background()); err != nil {
		t.Fatal(err)
	}

	if app.isDirty("main.go") || app.editing {
		t.Fatalf("after Reload: dirty %v editing %v", app.isDirty("main.go"), app.editing)
	}

	if got := diskText(t, dir, "main.go"); got != outside {
		t.Fatalf("Reload changed the disk file: %q", got)
	}

	doc := app.docs["main.go"]
	if doc == nil || !strings.Contains(strings.Join(doc.Lines, "\n"), "changed outside") {
		t.Fatalf("the document does not show the disk version: %+v", doc)
	}

	if _, ok := app.diskBase["main.go"]; ok {
		t.Fatal("baseline survived a reload")
	}
}

func TestExternalChangeKeys(t *testing.T) {
	ctx := context.Background()

	t.Run("enter keeps mine", func(t *testing.T) {
		app, dir := externalApp(t)
		externalWrite(t, dir, "main.go", "other\n", 1)
		app.saveEdit()

		if err := app.onKeyDown(ctx, "enter"); err != nil {
			t.Fatal(err)
		}

		if got := diskText(t, dir, "main.go"); !strings.HasPrefix(got, "xpackage main") {
			t.Fatalf("Enter did not keep mine: %q", got)
		}
	})

	t.Run("r reloads", func(t *testing.T) {
		app, dir := externalApp(t)
		externalWrite(t, dir, "main.go", "other\n", 1)
		app.saveEdit()

		if err := app.onKeyDown(ctx, "r"); err != nil {
			t.Fatal(err)
		}

		if app.isDirty("main.go") || diskText(t, dir, "main.go") != "other\n" {
			t.Fatal("R did not reload the disk version")
		}
	})

	t.Run("escape decides later", func(t *testing.T) {
		app, dir := externalApp(t)
		externalWrite(t, dir, "main.go", "other\n", 1)
		app.saveEdit()

		if err := app.onKeyDown(ctx, "escape"); err != nil {
			t.Fatal(err)
		}

		if app.confirmOpen || !app.isDirty("main.go") || diskText(t, dir, "main.go") != "other\n" {
			t.Fatal("Esc must change nothing")
		}

		// The next save asks again.
		app.saveEdit()

		if !app.confirmOpen || app.confirmKind != confirmKindExternal {
			t.Fatal("a later save did not ask again")
		}
	})
}

// A touch that leaves the bytes alone (common on WSL and network mounts) is
// not a conflict.
func TestExternalTouchWithSameContentIsNotAConflict(t *testing.T) {
	app, dir := externalApp(t)

	externalWrite(t, dir, "main.go", extOriginal, 5)

	app.saveEdit()

	if app.confirmOpen {
		t.Fatal("a touch with identical content raised the prompt")
	}

	if got := diskText(t, dir, "main.go"); !strings.HasPrefix(got, "xpackage main") {
		t.Fatalf("the save did not go through: %q", got)
	}
}

func TestOwnSaveIsNotReportedBack(t *testing.T) {
	app, dir := externalApp(t)

	app.saveEdit()

	if app.confirmOpen {
		t.Fatal("first save prompted")
	}

	if err := app.Page().Edit().Type(context.Background(), "y"); err != nil {
		t.Fatal(err)
	}

	app.saveEdit()

	if app.confirmOpen {
		t.Fatal("saving twice prompted: the app saw its own write as an outside change")
	}

	if got := diskText(t, dir, "main.go"); !strings.Contains(got, "y") {
		t.Fatalf("second save missing: %q", got)
	}
}

func TestExternalDeletedFilePrompts(t *testing.T) {
	app, dir := externalApp(t)

	if err := os.Remove(filepath.Join(dir, "main.go")); err != nil {
		t.Fatal(err)
	}

	app.saveEdit()

	if !app.confirmOpen || !strings.Contains(app.confirmMsg, "deleted or moved") {
		t.Fatalf("no deleted-file prompt: open %v msg %q", app.confirmOpen, app.confirmMsg)
	}

	// Keep Mine writes the unsaved text back.
	if err := app.externalKeep(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := diskText(t, dir, "main.go"); !strings.HasPrefix(got, "xpackage main") {
		t.Fatalf("file was not restored from the buffer: %q", got)
	}
}

// pollUntil runs the background check until cond holds or within passes.
func pollUntil(t *testing.T, app *App, within time.Duration, cond func() bool) bool {
	t.Helper()

	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		app.extLast = time.Time{}
		app.pollExternalChanges(context.Background())

		if cond() {
			return true
		}

		time.Sleep(15 * time.Millisecond)
	}

	return false
}

func TestExternalPollPromptsOncePerDiskVersion(t *testing.T) {
	app, dir := externalApp(t)

	externalWrite(t, dir, "main.go", "package main // one\n", 1)

	if !pollUntil(t, app, 3*time.Second, func() bool { return app.confirmOpen }) {
		t.Fatal("the background check never raised the prompt")
	}

	if app.confirmKind != confirmKindExternal || app.extSave {
		t.Fatalf("kind %q saveAfter %v", app.confirmKind, app.extSave)
	}

	// Decide later: the same disk version must not nag again.
	app.closeConfirm()

	if pollUntil(t, app, 400*time.Millisecond, func() bool { return app.confirmOpen }) {
		t.Fatal("the prompt came back for the same disk version")
	}

	// A new outside change does ask again.
	externalWrite(t, dir, "main.go", "package main // two, longer\n", 2)

	if !pollUntil(t, app, 3*time.Second, func() bool { return app.confirmOpen }) {
		t.Fatal("a second outside change was not reported")
	}
}

func TestExternalPollIgnoresCleanFiles(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "main.go", extOriginal)

	app := dirtyTestFile(t, dir, "main.go")

	app.saveEdit() // clean again

	if app.isDirty("main.go") {
		t.Fatal("save left the file dirty")
	}

	externalWrite(t, dir, "main.go", "package main // later\n", 1)

	if pollUntil(t, app, 400*time.Millisecond, func() bool { return app.confirmOpen }) {
		t.Fatal("a clean file raised the prompt")
	}

	if len(app.externalJobs()) != 0 {
		t.Fatal("clean files are still being probed")
	}

	// The open buffer is clean but stale. Typing makes it dirty again, and
	// the save guard still catches the outside change.
	if err := app.Page().Edit().Type(context.Background(), "z"); err != nil {
		t.Fatal(err)
	}

	app.saveEdit()

	if !app.confirmOpen || app.confirmKind != confirmKindExternal {
		t.Fatal("saving over an outside change was not stopped after the buffer went clean")
	}
}

// probeDisk must never turn "could not read it" into a conflict: on a WSL
// root the distro host can be unreachable for a moment.
func TestProbeDiskUnreadableIsNotAConflict(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.txt")

	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	base := diskBaseline{stamp: mergeFileStamp{exists: true, size: 1, mod: 1}}

	// A file used as a directory: Stat fails, but not with "not found".
	if p := probeDisk(filepath.Join(file, "child"), base); !p.failed || p.changed {
		t.Fatalf("unreadable path: %+v", p)
	}

	// A missing file is a real change when the baseline had one.
	if p := probeDisk(filepath.Join(dir, "gone.txt"), base); !p.changed || p.failed {
		t.Fatalf("missing path: %+v", p)
	}
}
