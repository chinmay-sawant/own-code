package app

import (
	"context"
	"strings"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/edit"
)

// The names are the ones the window sends for Home, End and Page keys. Page
// keys keep their plain name, with Shift sent as its own event.
func TestEditorCaretKeysByWindowName(t *testing.T) {
	const text = "one two\nthree\n\tfour five\n" // the last line ends at 24

	cases := []struct {
		key           string
		shift         bool
		start         int
		anchor, caret int
	}{
		{"ctrl+home", false, 10, 0, 0},
		{"ctrl+end", false, 10, 24, 24},
		{"ctrl+shift+home", false, 10, 10, 0},
		{"ctrl+shift+end", false, 10, 10, 24},
		{"home", false, 10, 8, 8},
		{"end", false, 10, 13, 13},
		{"shift+home", false, 10, 10, 8},
		{"shift+end", false, 10, 10, 13},
		{"pageup", false, 10, 2, 2}, // the column stays
		{"pagedown", false, 10, 24, 24},
		{"pageup", true, 10, 10, 2},
		{"pagedown", true, 10, 10, 24},
		// Nothing goes past the last line.
		{"arrowdown", false, 24, 24, 24},
		{"arrowright", false, 24, 24, 24},
	}

	for _, c := range cases {
		name := c.key
		if c.shift {
			name = "shift, " + name
		}

		t.Run(name, func(t *testing.T) {
			app := newTestApp(t)
			enterEditAtFirstLine(t, app)
			app.edit.SetText(text)
			app.setSingleCursor(c.start, c.start)

			keys := []string{c.key}
			if c.shift {
				keys = []string{"shift", c.key}
			}

			for _, key := range keys {
				if err := app.onKeyDown(context.Background(), key); err != nil {
					t.Fatal(err)
				}
			}

			if app.editAnchor != c.anchor || app.editCaret != c.caret {
				t.Fatalf("anchor %d caret %d, want %d and %d", app.editAnchor, app.editCaret, c.anchor, c.caret)
			}
		})
	}
}

func TestDocumentEndKeysWithSeveralCarets(t *testing.T) {
	cases := []struct {
		key  string
		want edit.TextSelection
	}{
		{"ctrl+home", edit.TextSelection{}},
		{"ctrl+end", edit.TextSelection{Anchor: 18, Caret: 18}},
		{"ctrl+shift+home", edit.TextSelection{Anchor: 9, Caret: 0}},
		{"ctrl+shift+end", edit.TextSelection{Anchor: 2, Caret: 18}},
	}

	for _, c := range cases {
		t.Run(c.key, func(t *testing.T) {
			app := newTestApp(t)
			enterEditAtFirstLine(t, app)
			app.edit.SetText("one two\nthree\nfour\n")
			app.setCursorSet(edit.CursorSet{Selections: []edit.TextSelection{{Anchor: 2, Caret: 2}, {Anchor: 9, Caret: 9}}})

			if err := app.onKeyDown(context.Background(), c.key); err != nil {
				t.Fatal(err)
			}

			got := app.cursorSet().Selections
			if len(got) != 1 || got[0].Anchor != c.want.Anchor || got[0].Caret != c.want.Caret {
				t.Fatalf("selections = %+v, want one %+v", got, c.want)
			}
		})
	}
}

// The window keeps Ctrl+A to itself unless a field has focus, so the app
// selects the buffer from the key.
func TestCtrlASelectsTheBuffer(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)
	enterEditAtFirstLine(t, app)
	app.edit.SetText("one\ntwo\n")
	app.setSingleCursor(2, 2)

	for _, key := range []string{"control", "a"} {
		if err := app.onKeyDown(ctx, key); err != nil {
			t.Fatal(err)
		}
	}

	if app.editAnchor != 0 || app.editCaret != 8 {
		t.Fatalf("anchor %d caret %d, want 0 and 8", app.editAnchor, app.editCaret)
	}

	if err := app.onType(ctx, "Z"); err != nil {
		t.Fatal(err)
	}

	if got := app.edit.Text(); got != "Z\n" {
		t.Fatalf("text = %q, want %q", got, "Z\n")
	}
}

// longGoFile has a header to pin, one long line and a final newline.
func longGoFile() string {
	return "package a\n\nfunc long() {\n\tx := \"" + strings.Repeat("y", 400) + "\"\n" +
		strings.Repeat("\t_ = x\n", 200) + "}\n"
}

func openLongGoFile(t *testing.T) *App {
	t.Helper()

	app := newDiskGotoTestApp(t, map[string]string{"long.go": longGoFile()})
	app.openFile("long.go")
	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	return app
}

func TestCtrlEndShowsTheCaret(t *testing.T) {
	app := openLongGoFile(t)
	app.toggleEdit()

	if err := app.onKeyDown(context.Background(), "ctrl+end"); err != nil {
		t.Fatal(err)
	}

	line, _ := app.editDisplayLineCol()
	row := caretVisualRow(app.rowPlan(app.groupDoc(0), 0).Rows, line, 1)
	bottom := app.scrollY/app.zx(rowH) + (app.editorClearHeight()-app.stickyTopPx(0))/app.zx(rowH) + len(app.stickyForGroup(0))

	if line != 204 || row >= bottom {
		t.Fatalf("line %d row %d, want line 204 above row %d", line, row, bottom)
	}
}

func TestEndScrollsSidewaysWithoutWrap(t *testing.T) {
	ctx := context.Background()
	app := openLongGoFile(t)
	app.wrap = false
	app.refresh()
	app.toggleEdit()
	app.setSingleCursor(30, 30) // on the long line

	if err := app.onKeyDown(ctx, "end"); err != nil {
		t.Fatal(err)
	}

	if app.scrollXFor(0) == 0 {
		t.Fatal("End on a long line did not scroll sideways")
	}

	if err := app.onKeyDown(ctx, "home"); err != nil {
		t.Fatal(err)
	}

	if got := app.scrollXFor(0); got != 0 {
		t.Fatalf("Home left scrollX at %d", got)
	}
}

// Reading a file, Ctrl+Home and Ctrl+End scroll like Home and End. This
// already worked; the test keeps it.
func TestDocumentEndKeysScrollWhenNotEditing(t *testing.T) {
	ctx := context.Background()
	app := openLongGoFile(t)

	for _, key := range []string{"ctrl+end", "ctrl+home"} {
		if err := app.onKeyDown(ctx, key); err != nil {
			t.Fatal(err)
		}

		if atTop := app.scrollY == 0; atTop != (key == "ctrl+home") {
			t.Fatalf("%s left scrollY at %d", key, app.scrollY)
		}
	}
}

func TestDocumentEndKeysStayInAnInput(t *testing.T) {
	ctx := context.Background()

	for _, input := range []string{"goto", "filter"} {
		for _, editing := range []bool{false, true} {
			app := openLongGoFile(t)
			if editing {
				app.toggleEdit()
			}

			var err error
			if input == "goto" {
				err = app.openGotoPalette(ctx)
			} else {
				err = app.page.Form().Focus(ctx, "filter")
			}

			if err != nil {
				t.Fatal(err)
			}

			caret, scroll := app.editCaret, app.scrollY

			for _, key := range []string{"ctrl+end", "ctrl+shift+end", "end"} {
				if err := app.onKeyDown(ctx, key); err != nil {
					t.Fatal(err)
				}

				if app.editCaret != caret || app.scrollY != scroll {
					t.Fatalf("%s, editing %v, %s: caret %d scroll %d, want %d and %d",
						input, editing, key, app.editCaret, app.scrollY, caret, scroll)
				}
			}
		}
	}
}
