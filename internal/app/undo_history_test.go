package app

import (
	"context"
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
