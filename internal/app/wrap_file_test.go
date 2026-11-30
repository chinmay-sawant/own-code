package app

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

// rowsWrap reports whether a view's rows came from a wrap plan: wrapped rows
// carry continuation rows (No == 0) for long lines.
func hasContinuationRows(rows []codeRow) bool {
	for _, row := range rows {
		if row.No == 0 {
			return true
		}
	}

	return false
}

func wrapTestApp(t *testing.T) *App {
	t.Helper()

	dir := t.TempDir()
	long := strings.Repeat("word ", 120)
	writeFile(t, dir, "a.txt", long+"\nshort\n")
	writeFile(t, dir, "b.txt", long+"\nshort\n")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(app.Close)

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	app.openFile("a.txt")
	app.openFile("b.txt")

	return app
}

func TestWrapOverrideAppliesToOneFile(t *testing.T) {
	app := wrapTestApp(t)

	if !app.wrap {
		t.Fatal("wrap starts off")
	}

	if !app.wrapForPath("a.txt") || !app.wrapForPath("b.txt") {
		t.Fatal("files do not follow the global setting")
	}

	app.toggleWrapThisFile() // b.txt is active

	if app.wrapForPath("b.txt") || !app.wrapForPath("a.txt") || !app.wrap {
		t.Fatalf("override leaked: b %v a %v global %v", app.wrapForPath("b.txt"), app.wrapForPath("a.txt"), app.wrap)
	}

	if !app.hasWrapOverride("b.txt") || app.hasWrapOverride("a.txt") {
		t.Fatalf("overrides = %v", app.wrapByFile)
	}

	// The view of the unwrapped file has no continuation rows; the other does.
	if hasContinuationRows(app.View().Rows) {
		t.Fatal("the overridden file still wraps")
	}

	app.selectTabIn(0, 0)

	if !hasContinuationRows(app.View().Rows) {
		t.Fatal("a file without an override stopped wrapping")
	}
}

func TestZFlipsTheOverrideWhenThereIsOne(t *testing.T) {
	app := wrapTestApp(t)
	app.toggleWrapThisFile() // b.txt: no wrap by override

	app.toggleWrap() // Z

	if !app.wrapForPath("b.txt") || !app.wrap {
		t.Fatalf("Z should flip only the override: b %v global %v", app.wrapForPath("b.txt"), app.wrap)
	}

	if !app.hasWrapOverride("b.txt") {
		t.Fatal("Z dropped the override")
	}

	// A file without one: Z flips the global setting, as it always did.
	app.selectTabIn(0, 0)
	app.toggleWrap()

	if app.wrap || app.wrapForPath("a.txt") {
		t.Fatal("Z did not flip the global setting for a file without an override")
	}

	// b.txt keeps its own setting while the global one moved.
	if !app.wrapForPath("b.txt") {
		t.Fatal("the override followed the global change")
	}
}

func TestClearWrapOverride(t *testing.T) {
	app := wrapTestApp(t)

	app.clearWrapThisFile()

	if !app.toast.Show || !strings.Contains(app.toast.Message, "already follows") {
		t.Fatalf("toast = %+v", app.toast)
	}

	app.toggleWrapThisFile()
	app.clearWrapThisFile()

	if app.hasWrapOverride("b.txt") || len(app.wrapByFile) != 0 {
		t.Fatalf("override survived: %v", app.wrapByFile)
	}

	if !app.wrapForPath("b.txt") {
		t.Fatal("the file did not return to the global setting")
	}
}

func TestWrapOverridesAreIndependentPerPane(t *testing.T) {
	app := wrapTestApp(t)
	app.toggleSplit()
	app.openFileIn(1, "a.txt")

	app.toggleWrapThisFile() // focused group shows a.txt

	if app.wrapForGroup(1) || !app.wrapForGroup(0) {
		t.Fatalf("pane wrap: left %v right %v", app.wrapForGroup(0), app.wrapForGroup(1))
	}

	view := app.View()
	if !view.Wrap || view.Second.Wrap {
		t.Fatalf("view flags: first %v second %v, want true/false", view.Wrap, view.Second.Wrap)
	}

	if !view.WrapFile || view.WrapActive {
		t.Fatalf("toggle button: file %v active %v, want override on and wrap off", view.WrapFile, view.WrapActive)
	}
}

func TestDiffViewsKeepTheGlobalWrap(t *testing.T) {
	app := wrapTestApp(t)
	app.toggleWrapThisFile() // b.txt overridden to no wrap
	app.mode = "changes"
	app.refresh()

	if !app.wrapNow() || app.View().Wrap != true {
		t.Fatal("a file override changed the diff view's wrap")
	}
}

func TestWrapOverridesPersist(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	dir := t.TempDir()
	writeFile(t, dir, "a.txt", "one\n")
	writeFile(t, dir, "b.txt", "two\n")

	first, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	first.EnableSession()
	first.openFile("a.txt")
	first.toggleWrapThisFile()

	second, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	second.EnableSession()

	if !reflect.DeepEqual(second.wrapByFile, map[string]bool{"a.txt": false}) {
		t.Fatalf("restored overrides = %v", second.wrapByFile)
	}
}

func TestWrapOverridesSanitize(t *testing.T) {
	got := cleanWrapOverrides(map[string]bool{
		"ok.txt":      true,
		"../escape":   true,
		"/abs/path":   false,
		"dir/ok2.txt": false,
	})

	want := map[string]bool{"ok.txt": true, "dir/ok2.txt": false}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("clean = %v, want %v", got, want)
	}

	big := map[string]bool{}
	for i := 0; i < maxWrapOverrides+50; i++ {
		big[strings.Repeat("x", 1)+"/"+string(rune('a'+i%26))+strings.Repeat("y", i)] = true
	}

	if len(cleanWrapOverrides(big)) > maxWrapOverrides {
		t.Fatal("override list is not bounded")
	}

	if cleanWrapOverrides(nil) != nil {
		t.Fatal("nil should stay nil")
	}
}

func TestWrapPaletteCommands(t *testing.T) {
	app := wrapTestApp(t)
	ctx := context.Background()

	if err := app.runPaletteCommand(ctx, paletteCmdWrapFile); err != nil {
		t.Fatal(err)
	}

	if !app.hasWrapOverride("b.txt") {
		t.Fatal("the palette command set no override")
	}

	if err := app.runPaletteCommand(ctx, paletteCmdWrapReset); err != nil {
		t.Fatal(err)
	}

	if app.hasWrapOverride("b.txt") {
		t.Fatal("the reset command kept the override")
	}

	names := map[string]bool{}
	for _, row := range app.paletteCommandRows() {
		names[row.Name] = true
	}

	for _, want := range []string{"View: Toggle Wrap for This File", "View: Use Global Wrap for This File"} {
		if !names[want] {
			t.Fatalf("palette is missing %q", want)
		}
	}
}
