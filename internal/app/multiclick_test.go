package app

import (
	"os"
	"testing"
	"time"
)

func TestWordRangeAt(t *testing.T) {
	r := []rune("func main() {\n\tfoo_bar(1)\n}")
	cases := []struct {
		caret      int
		start, end int
	}{
		{1, 0, 4},    // inside "func"
		{4, 0, 4},    // right edge of "func" picks the word on its left
		{5, 5, 9},    // "main"
		{9, 5, 9},    // boundary after "main" picks the word on its left
		{14, 14, 15}, // tab
		{18, 15, 22}, // foo_bar
	}
	for _, c := range cases {
		s, e := wordRangeAt(r, c.caret)
		if s != c.start || e != c.end {
			t.Fatalf("caret %d = %d..%d, want %d..%d", c.caret, s, e, c.start, c.end)
		}
	}
}

func TestLineRangeAt(t *testing.T) {
	r := []rune("ab\ncd\nef")
	if s, e := lineRangeAt(r, 4); s != 3 || e != 6 {
		t.Fatalf("middle line = %d..%d, want 3..6", s, e)
	}
	if s, e := lineRangeAt(r, 7); s != 6 || e != 8 {
		t.Fatalf("last line = %d..%d, want 6..8", s, e)
	}
}

func TestPressCountCycles(t *testing.T) {
	app := newTestApp(t)
	if n := app.pressCount(5); n != 1 {
		t.Fatalf("first press = %d, want 1", n)
	}
	for i, want := range []int{2, 3, 1} {
		app.pressAt = app.pressAt.Add(-100 * time.Millisecond)
		if n := app.pressCount(5); n != want {
			t.Fatalf("press %d = %d, want %d", i+2, n, want)
		}
	}
	if n := app.pressCount(40); n != 1 {
		t.Fatalf("press elsewhere = %d, want 1", n)
	}
}

func TestEditorClickSelectsWordAndLine(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	writeFile(t, dir, "README.md", "alpha beta\n\nlast line\n")
	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	app.openFile("README.md")

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	body, ok := boxByID(app.Page().Boxes(), "code-body")
	if !ok {
		t.Fatal("missing editor body")
	}

	x, y := body.X+editTextLeft+2*codeCellW, body.Y+rowH/2
	press := func() {
		t.Helper()
		if claimed, err := app.Page().Testing().BeginDrag(ctx, x, y); err != nil || !claimed {
			t.Fatalf("begin drag = %v, %v", claimed, err)
		}
		if err := app.Page().Testing().EndDrag(ctx); err != nil {
			t.Fatal(err)
		}
		app.pressAt = app.pressAt.Add(-100 * time.Millisecond)
	}

	press()
	if app.editAnchor != app.editCaret {
		t.Fatalf("single click selected %d..%d, want a bare caret", app.editAnchor, app.editCaret)
	}

	press()
	if app.editAnchor == app.editCaret {
		t.Fatalf("double click should select the word: %d..%d count=%d text=%q", app.editAnchor, app.editCaret, app.pressCountN, string([]rune(app.edit.Text())[:5]))
	}

	press()
	text := []rune(app.edit.Text())
	if app.editAnchor != 0 || text[app.editCaret-1] != '\n' {
		t.Fatalf("triple click selected %d..%d, want the whole first line", app.editAnchor, app.editCaret)
	}
}

// The native window starts a claimed drag on mouse-down, then replays a tap
// after ending a stationary drag on release.
func TestEditorStationaryGestureSelectsOnlyOnMultipleClicks(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	writeFile(t, dir, "main.go", "defaultRequestTime = 3\n")
	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { app.Close() })
	app.openFile("main.go")
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	body, ok := app.Page().BoxByID("code-body")
	if !ok {
		t.Fatal("missing editor body")
	}
	y := body.Y + float64(app.zx(rowH))/2
	click := func(col int) {
		t.Helper()
		x := body.X + float64(app.editTextLeftPx()) + float64(col)*app.cellW("editor")
		if claimed, err := app.Page().Testing().BeginDrag(ctx, x, y); err != nil || !claimed {
			t.Fatalf("begin drag = %v, %v", claimed, err)
		}
		// Model a normal mouse hold or a slow redraw, longer than the old 40 ms debounce.
		app.pressAt = app.pressAt.Add(-100 * time.Millisecond)
		if err := app.Page().Testing().EndDrag(ctx); err != nil {
			t.Fatal(err)
		}
		if err := app.Page().Edit().Press(ctx, x, y); err != nil {
			t.Fatal(err)
		}
		if err := app.Page().Click(ctx, x, y); err != nil {
			t.Fatal(err)
		}
		if err := app.Page().Edit().Release(ctx); err != nil {
			t.Fatal(err)
		}
	}
	assertSelection := func(anchor, caret int) {
		t.Helper()
		if app.editAnchor != anchor || app.editCaret != caret {
			t.Fatalf("selection = %d..%d, want %d..%d", app.editAnchor, app.editCaret, anchor, caret)
		}
	}
	click(17)
	assertSelection(17, 17)
	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") == "1" {
		writeShot(t, app, "editor-single-click-caret")
	}
	click(19)
	assertSelection(19, 19)
	click(19)
	assertSelection(19, 20)
	click(19)
	assertSelection(0, 23)
}
