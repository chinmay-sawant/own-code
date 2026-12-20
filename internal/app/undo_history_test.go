package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func undoApp(t *testing.T) *App {
	t.Helper()

	dir := t.TempDir()
	writeFile(t, dir, "a.txt", "alpha\n")
	writeFile(t, dir, "b.txt", "beta\n")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	return app
}

func typeUndoText(t *testing.T, app *App, text string) {
	t.Helper()

	if err := app.onType(context.Background(), text); err != nil {
		t.Fatal(err)
	}
}

func TestUndoHistorySurvivesTabSwitch(t *testing.T) {
	app := undoApp(t)
	ctx := context.Background()

	app.openFile("a.txt")
	app.toggleEdit()
	typeUndoText(t, app, "X")
	app.pushUndo() // a second record: the typing run coalescing must not hide it
	typeUndoText(t, app, "Y")

	before := app.edit.Text()
	if !strings.Contains(before, "XY") && !strings.Contains(before, "X") {
		t.Fatalf("typing did not land: %q", before)
	}

	// Leave the file: the tab switch folds the buffer and used to drop the history.
	app.openFile("b.txt")

	if app.editing {
		t.Fatal("setup: expected the switch to leave edit mode")
	}

	if app.undoPark.byPath["a.txt"] == nil {
		t.Fatal("history of a.txt was not parked")
	}

	app.openFile("a.txt")
	app.toggleEdit()

	if len(app.editUndo) == 0 {
		t.Fatal("history was not restored on returning to the file")
	}

	if app.edit.Text() != before {
		t.Fatalf("buffer = %q, want the unsaved text %q", app.edit.Text(), before)
	}

	if err := app.onUndo(ctx); err != nil {
		t.Fatal(err)
	}

	if app.edit.Text() == before {
		t.Fatal("Ctrl+Z after the tab switch changed nothing")
	}
}

func TestUndoHistoryIsPerFile(t *testing.T) {
	app := undoApp(t)

	app.openFile("a.txt")
	app.toggleEdit()
	typeUndoText(t, app, "A1")

	app.openFile("b.txt")
	app.toggleEdit()

	if len(app.editUndo) != 0 {
		t.Fatalf("b.txt inherited %d records from a.txt", len(app.editUndo))
	}

	typeUndoText(t, app, "B1")
	bUndo := len(app.editUndo)

	app.openFile("a.txt")
	app.toggleEdit()

	if len(app.editUndo) == 0 || strings.Contains(app.edit.Text(), "B1") {
		t.Fatalf("a.txt history wrong: %d records, text %q", len(app.editUndo), app.edit.Text())
	}

	if app.undoPark.byPath["b.txt"] == nil || len(app.undoPark.byPath["b.txt"].undo) != bUndo {
		t.Fatal("b.txt history must stay parked while a.txt is edited")
	}
}

func TestParkedUndoDroppedWhenTextChanged(t *testing.T) {
	app := undoApp(t)

	app.openFile("a.txt")
	app.toggleEdit()
	typeUndoText(t, app, "Z")
	app.openFile("b.txt")

	// An outside change rewrote the file: the parked records no longer fit.
	app.undoPark.byPath["a.txt"].text = "something else entirely"

	app.openFile("a.txt")
	app.toggleEdit()

	if len(app.editUndo) != 0 || app.undoPark.byPath["a.txt"] != nil {
		t.Fatalf("stale history kept: %d records", len(app.editUndo))
	}
}

func TestParkedUndoIsBounded(t *testing.T) {
	app := undoApp(t)

	for i := range undoParkLimit + 5 {
		path := "f" + strings.Repeat("x", i) + ".txt"
		app.edit = nil
		app.undoPark.byPath = nonNilMap(app.undoPark.byPath)
		app.undoPark.byPath[path] = &parkedUndo{}
		app.undoPark.order = append(app.undoPark.order, path)
	}

	app.openFile("a.txt")
	app.toggleEdit()
	typeUndoText(t, app, "Q")
	app.parkUndo()

	if len(app.undoPark.order) > undoParkLimit || len(app.undoPark.byPath) != len(app.undoPark.order) {
		t.Fatalf("parked %d files (order %d), limit %d", len(app.undoPark.byPath), len(app.undoPark.order), undoParkLimit)
	}
}

func nonNilMap(m map[string]*parkedUndo) map[string]*parkedUndo {
	if m == nil {
		return map[string]*parkedUndo{}
	}

	return m
}

func TestUndoHistorySurvivesTabSwitchWithTabs(t *testing.T) {
	dir := t.TempDir()
	initial := "package main\n\nfunc main() {\n\tprintln(\"hi\")\n\tif true {\n\t\tprintln(\"nested\")\n\t}\n}\n"
	writeFile(t, dir, "a.go", initial)
	writeFile(t, dir, "b.txt", "beta\n")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	app.openFile("a.go")
	app.toggleEdit()
	typeUndoText(t, app, "// one\n")
	app.pushUndo()
	typeUndoText(t, app, "// two\n")

	before := app.edit.Text()
	if !strings.Contains(before, "\tprintln") || !strings.Contains(before, "\t\tprintln(\"nested\")") {
		t.Fatalf("buffer lost tabs before switch: %q", before)
	}

	baseBefore := app.diskBase["a.go"]

	// Switching tabs folds the buffer (expanding doc.Lines while recording doc.Tabs)
	// and parks the undo/redo records.
	app.openFile("b.txt")
	if app.editing {
		t.Fatal("expected tab switch to leave edit mode")
	}
	if !app.isDirty("a.go") {
		t.Fatal("a.go must remain dirty after switching tabs")
	}
	if app.undoPark.byPath["a.go"] == nil {
		t.Fatal("undo history of a.go was not parked")
	}

	// Return to a.go and re-enter edit mode.
	app.openFile("a.go")
	app.toggleEdit()

	if app.edit.Text() != before {
		t.Fatalf("reopened buffer = %q, want %q", app.edit.Text(), before)
	}
	if !strings.Contains(app.edit.Text(), "\tprintln") || !strings.Contains(app.edit.Text(), "\t\tprintln(\"nested\")") {
		t.Fatalf("tabs were expanded after tab switch: %q", app.edit.Text())
	}
	if !app.edit.Dirty || !app.isDirty("a.go") {
		t.Fatalf("dirty flags lost: buffer=%v app=%v", app.edit.Dirty, app.isDirty("a.go"))
	}
	if len(app.editUndo) == 0 {
		t.Fatal("undo history was dropped after tab switch on tabbed file")
	}
	if app.diskBase["a.go"] != baseBefore {
		t.Fatal("diskBase was overwritten for dirty file on re-entering edit mode")
	}

	// Leaving edit mode immediately without typing keeps the dirty state.
	app.toggleEdit()
	if !app.isDirty("a.go") {
		t.Fatal("dirty flag cleared when leaving edit mode without new typing")
	}
	app.toggleEdit()

	// Undo then Redo must both work and keep tabs intact.
	if err := app.onUndo(ctx); err != nil {
		t.Fatal(err)
	}
	afterUndo := app.edit.Text()
	if afterUndo == before {
		t.Fatal("Ctrl+Z after tab switch changed nothing")
	}
	if !strings.Contains(afterUndo, "\tprintln") || !strings.Contains(afterUndo, "\t\tprintln(\"nested\")") {
		t.Fatalf("undo lost tabs: %q", afterUndo)
	}
	if !app.edit.Dirty || !app.isDirty("a.go") {
		t.Fatal("partial undo cleared dirty flag while unsaved edits remain")
	}

	if err := app.onRedo(ctx); err != nil {
		t.Fatal(err)
	}
	if app.edit.Text() != before {
		t.Fatalf("redo = %q, want %q", app.edit.Text(), before)
	}

	// Saving writes raw tabs back to disk.
	app.saveEdit()
	disk, err := os.ReadFile(filepath.Join(dir, "a.go")) //nolint:gosec // t.TempDir fixture
	if err != nil {
		t.Fatal(err)
	}
	if string(disk) != before {
		t.Fatalf("saved disk content = %q, want %q", string(disk), before)
	}
}

// TestSaveFoldedDocPreservesTabs covers the folded-document save fallback
// (savePath with no live edit buffer): doc.Lines holds tab-expanded text, so
// the fallback must reconstruct raw text via doc.Tabs instead of writing the
// expanded lines verbatim.
func TestSaveFoldedDocPreservesTabs(t *testing.T) {
	dir := t.TempDir()
	initial := "package main\n\nfunc main() {\n\tprintln(\"hi\")\n\tif true {\n\t\tprintln(\"nested\")\n\t}\n}\n"
	writeFile(t, dir, "a.go", initial)

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	app.openFile("a.go")
	app.toggleEdit()
	typeUndoText(t, app, "// one\n")

	// Fold the buffer: no live edit buffer remains, doc.Lines is expanded.
	app.finishEdit()
	if app.edit != nil {
		t.Fatal("expected folded buffer (nil edit) after finishEdit")
	}

	if !app.savePath("a.go") {
		t.Fatal("savePath returned false for folded dirty doc")
	}

	disk, err := os.ReadFile(filepath.Join(dir, "a.go")) //nolint:gosec // t.TempDir fixture
	if err != nil {
		t.Fatal(err)
	}

	content := string(disk)
	if !strings.Contains(content, "// one") {
		t.Fatalf("saved content lost the typed edit: %q", content)
	}
	if !strings.Contains(content, "\tprintln(\"hi\")") || !strings.Contains(content, "\t\tprintln(\"nested\")") {
		t.Fatalf("folded save expanded tabs to spaces: %q", content)
	}
	if strings.Contains(content, "    println") {
		t.Fatalf("folded save wrote space indentation: %q", content)
	}
}

func TestIndentationDetectionMatchesDisk(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		want    string
	}{
		{"tabs", "package main\n\nfunc main() {\n\tprintln(1)\n\tif true {\n\t\tprintln(2)\n\t}\n}\n", "Tabs"},
		{"spaces", "package main\n\nfunc main() {\n    println(1)\n    if true {\n        println(2)\n    }\n}\n", "Spaces: 4"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFile(t, dir, "a.go", tc.content)

			app, err := New(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(app.Close)

			app.openFile("a.go")

			if got := app.docs["a.go"].Indent; got != tc.want {
				t.Fatalf("indent = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestUndoHistorySurvivesTabSwitchWithTabsAndCRLF(t *testing.T) {
	dir := t.TempDir()
	initial := "package main\r\n\r\nfunc main() {\r\n\tprintln(\"hi\")\r\n}\r\n"
	writeFile(t, dir, "crlf.go", initial)
	writeFile(t, dir, "b.txt", "beta\n")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	app.openFile("crlf.go")
	if doc := app.docs["crlf.go"]; doc == nil || doc.EOL != eolCRLF {
		t.Fatalf("EOL = %v, want %s", doc, eolCRLF)
	}

	app.toggleEdit()
	typeUndoText(t, app, "// header\n")

	before := app.edit.Text()
	app.openFile("b.txt")
	app.openFile("crlf.go")
	app.toggleEdit()

	if app.edit.Text() != before {
		t.Fatalf("reopened CRLF buffer = %q, want %q", app.edit.Text(), before)
	}
	if len(app.editUndo) == 0 {
		t.Fatal("undo history dropped for CRLF tabbed file")
	}

	if err := app.onUndo(ctx); err != nil {
		t.Fatal(err)
	}
	if app.edit.Dirty || app.isDirty("crlf.go") {
		t.Fatal("undoing back to original disk state should clear dirty flag")
	}

	if err := app.onRedo(ctx); err != nil {
		t.Fatal(err)
	}
	if !app.edit.Dirty || !app.isDirty("crlf.go") {
		t.Fatal("redo should restore dirty flag")
	}

	app.saveEdit()
	disk, err := os.ReadFile(filepath.Join(dir, "crlf.go")) //nolint:gosec // t.TempDir fixture
	if err != nil {
		t.Fatal(err)
	}
	want := []byte(strings.ReplaceAll(before, "\n", "\r\n"))
	if !bytes.Equal(disk, want) {
		t.Fatalf("saved CRLF file = %q, want %q", disk, want)
	}
}

func TestCollapseTabsRoundTrip(t *testing.T) {
	t.Parallel()

	cases := []string{
		"",
		"no tabs here",
		"\tprintln(\"hi\")",
		"\t\t// double tab",
		"\t  \t// mixed spaces and tabs",
		"é\t// multibyte rune before tab",
	}

	for _, raw := range cases {
		expanded := expandTabs(raw)
		starts := tabStartsOf(raw)
		if got := collapseTabs(expanded, starts); got != raw {
			t.Errorf("collapseTabs(%q, %v) = %q, want %q", expanded, starts, got, raw)
		}
	}
}
