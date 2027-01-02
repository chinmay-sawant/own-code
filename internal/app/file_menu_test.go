package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// pressEnter sends Enter the way the window does: a key press, then a Submit.
func pressEnter(t *testing.T, app *App) {
	t.Helper()
	if err := app.onKeyDown(context.Background(), "enter"); err != nil {
		t.Fatal(err)
	}
	if err := app.onSubmit(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func pressKeys(t *testing.T, app *App, keys ...string) {
	t.Helper()
	for _, key := range keys {
		if err := app.onKeyDown(context.Background(), key); err != nil {
			t.Fatal(err)
		}
	}
}

// openDrawer opens the File drawer; the focus lands once it is laid out.
func openDrawer(t *testing.T, app *App) {
	t.Helper()
	ctx := context.Background()
	clickID(t, app, "file-menu")
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.applyPendingFocus(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestFileDrawerKeyboard(t *testing.T) {
	app := newTestApp(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	root := filepath.Join(home, "proj")
	for _, dir := range []string{"proj/alpha/inner", "proj/beta/leaf"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	app.recentRoots = []string{root}

	openDrawer(t, app)
	view := app.View()
	if len(view.RecentRoots) != 1 || view.RecentRoots[0].Short != "~"+string(os.PathSeparator)+"proj" {
		t.Fatalf("recent rows = %+v", view.RecentRoots)
	}
	if got := app.Page().Form().FocusID(); got != "file-new-window" {
		t.Fatalf("focus on open = %q", got)
	}
	pressKeys(t, app, "arrowup")
	if got := app.Page().Form().FocusID(); got != "recent-"+root {
		t.Fatalf("arrow up wraps to %q", got)
	}
	pressKeys(t, app, "escape")
	if app.fileMenu {
		t.Fatal("escape left the drawer open")
	}

	// Enter on Select project opens the browser and does nothing more.
	app.ws.Sample, app.ws.Root = false, root
	openDrawer(t, app)
	pressKeys(t, app, "arrowdown")
	pressEnter(t, app)
	if !app.browseOpen || app.browseRoot != root {
		t.Fatalf("browser open=%v root=%q", app.browseOpen, app.browseRoot)
	}

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := app.applyPendingFocus(context.Background()); err != nil {
		t.Fatal(err)
	}

	// One Enter steps one level, into the row the arrows selected.
	pressKeys(t, app, "arrowdown")
	if rows := app.View().BrowseEntries; len(rows) != 2 || !rows[1].Active {
		t.Fatalf("selected rows = %+v", rows)
	}
	pressEnter(t, app)
	if want := filepath.Join(root, "beta"); app.browseRoot != want {
		t.Fatalf("root = %q, want %q", app.browseRoot, want)
	}
	pressKeys(t, app, "escape")
	if app.browseOpen {
		t.Fatal("escape left the browser open")
	}
}

func TestFileDrawerShortcutsAndOverlay(t *testing.T) {
	app := newRunTestApp(t)
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "alpha"), 0o700); err != nil {
		t.Fatal(err)
	}
	app.openCode.panelOpen = true
	app.refresh()

	app.ctrl = true
	pressKeys(t, app, "o")
	app.ctrl = false
	if !app.browseOpen {
		t.Fatal("Ctrl+O did not open the folder browser")
	}

	// Rows are clicked on their label, with the chat panel open behind.
	app.setBrowseRoot(root)
	app.refresh()
	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
	clickID(t, app, "browse-"+filepath.Join(root, "alpha"))
	if want := filepath.Join(root, "alpha"); app.browseRoot != want {
		t.Fatalf("clicked folder: root = %q, want %q", app.browseRoot, want)
	}
	clickID(t, app, "browse-close")

	app.recentRoots = []string{root}
	openDrawer(t, app)
	clickID(t, app, "recent-"+root)
	if app.ws.Root != root || app.fileMenu {
		t.Fatalf("recent row: root = %q, drawer open = %v", app.ws.Root, app.fileMenu)
	}
}

func TestBrowseSelectionScrolls(t *testing.T) {
	var w browseListWindow
	w.move(12, 30)
	if w.Sel != 12 || w.Offset != 12-browseListVisible+1 {
		t.Fatalf("window = %+v", w)
	}
	w.move(-30, 30)
	if w.Sel != 0 || w.Offset != 0 {
		t.Fatalf("window = %+v", w)
	}
}

func TestDisplayPathAndHeadClip(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := displayPath(home + "/x"); got != "~/x" {
		t.Fatalf("displayPath = %q", got)
	}
	if got := displayPath(home + "x"); got != home+"x" {
		t.Fatalf("sibling of home = %q", got)
	}
	if got := clipPathHead("/aaaa/project", 8); got != "…project" {
		t.Fatalf("clip = %q", got)
	}
}
