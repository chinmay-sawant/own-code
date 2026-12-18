package app

import (
	"context"
	"testing"
)

// at returns the offset of the "|" marker in s and s without the marker.
func at(t *testing.T, s string) (int, []rune) {
	t.Helper()

	runes := []rune(s)
	for i, r := range runes {
		if r == '|' {
			return i, append(append([]rune{}, runes[:i]...), runes[i+1:]...)
		}
	}

	t.Fatalf("no | marker in %q", s)

	return 0, nil
}

// withCaret renders runes with a | marker at caret.
func withCaret(runes []rune, caret int) string {
	return string(runes[:caret]) + "|" + string(runes[caret:])
}

func TestWordLeft(t *testing.T) {
	cases := []struct{ in, want string }{
		{"foo bar|", "foo |bar"},
		{"foo |bar", "|foo bar"},
		{"foo bar   |", "foo |bar   "},
		{"foo.bar|", "foo.|bar"},
		{"foo.|bar", "foo|.bar"},
		{"foo|.bar", "|foo.bar"},
		{"call(|", "call|("},
		{"a_b9 |", "|a_b9 "},
		{"héllo wörld|", "héllo |wörld"},
		{"x((|", "x|(("},
		{"|abc", "|abc"},
		// Newlines take their own step.
		{"one\n|two", "one|\ntwo"},
		{"one\n  |two", "one\n|  two"},
		{"one\n\n|", "one\n|\n"},
		{"one|\ntwo", "|one\ntwo"},
		{"\t\tfoo|", "\t\t|foo"},
	}

	for _, c := range cases {
		caret, runes := at(t, c.in)
		if got := withCaret(runes, wordLeft(runes, caret)); got != c.want {
			t.Errorf("wordLeft(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestWordRight(t *testing.T) {
	cases := []struct{ in, want string }{
		{"|foo bar", "foo| bar"},
		{"foo| bar", "foo bar|"},
		{"|foo.bar", "foo|.bar"},
		{"foo|.bar", "foo.|bar"},
		{"foo.|bar", "foo.bar|"},
		{"|(a)", "(|a)"},
		{"|   foo", "   foo|"},
		{"|héllo wörld", "héllo| wörld"},
		{"abc|", "abc|"},
		// Newlines take their own step; trailing spaces stop at line end.
		{"one|\ntwo", "one\n|two"},
		{"|one  \ntwo", "one|  \ntwo"},
		{"one|  \ntwo", "one  |\ntwo"},
		{"one  |\ntwo", "one  \n|two"},
		{"|\n\nx", "\n|\nx"},
	}

	for _, c := range cases {
		caret, runes := at(t, c.in)
		if got := withCaret(runes, wordRight(runes, caret)); got != c.want {
			t.Errorf("wordRight(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// Walking right then left across a line never gets stuck or skips a rune
// class, and always makes progress.
func TestWordNavProgress(t *testing.T) {
	runes := []rune("func (a *App) x(y int) {\n\treturn a.b[0] + 1 // ok  \n}\n")

	for i, prev := 0, -1; i < len(runes); prev = i {
		next := wordRight(runes, i)
		if next <= i || next <= prev {
			t.Fatalf("wordRight stuck at %d -> %d", i, next)
		}

		i = next
	}

	for i := len(runes); i > 0; {
		next := wordLeft(runes, i)
		if next >= i {
			t.Fatalf("wordLeft stuck at %d -> %d", i, next)
		}

		i = next
	}
}

func TestEditCtrlWordKeys(t *testing.T) {
	ctx := context.Background()

	setup := func(t *testing.T, text string, caret int) *App {
		t.Helper()

		app := newTestApp(t)
		enterEditAtFirstLine(t, app)
		app.edit.SetText(text)
		app.editCaret, app.editAnchor = caret, caret

		return app
	}

	press := func(t *testing.T, app *App, key string, ctrl, shift bool) {
		t.Helper()

		app.ctrl, app.shift = ctrl, shift
		defer func() { app.ctrl, app.shift = false, false }()

		if err := app.onKeyDown(ctx, key); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("move", func(t *testing.T) {
		app := setup(t, "foo bar baz", 11)

		press(t, app, "arrowleft", true, false)
		if app.editCaret != 8 || app.editAnchor != 8 {
			t.Fatalf("Ctrl+Left: caret %d anchor %d, want 8/8", app.editCaret, app.editAnchor)
		}

		press(t, app, "arrowright", true, false)
		if app.editCaret != 11 {
			t.Fatalf("Ctrl+Right: caret %d, want 11", app.editCaret)
		}
	})

	t.Run("select", func(t *testing.T) {
		app := setup(t, "foo bar baz", 11)

		press(t, app, "arrowleft", true, true)
		press(t, app, "arrowleft", true, true)

		if app.editCaret != 4 || app.editAnchor != 11 {
			t.Fatalf("Ctrl+Shift+Left x2: caret %d anchor %d, want 4/11", app.editCaret, app.editAnchor)
		}

		if app.edit.Text() != "foo bar baz\n" {
			t.Fatalf("selecting changed the text: %q", app.edit.Text())
		}
	})

	t.Run("plain arrow still moves one rune", func(t *testing.T) {
		app := setup(t, "foo bar", 7)

		press(t, app, "arrowleft", false, false)
		if app.editCaret != 6 {
			t.Fatalf("Left: caret %d, want 6", app.editCaret)
		}
	})

	t.Run("ctrl delete", func(t *testing.T) {
		app := setup(t, "foo bar baz", 4)

		press(t, app, "delete", true, false)

		if got := app.edit.Text(); got != "foo  baz\n" {
			t.Fatalf("Ctrl+Delete: %q, want %q", got, "foo  baz\n")
		}

		if app.editCaret != 4 {
			t.Fatalf("caret = %d, want 4", app.editCaret)
		}
	})

	t.Run("ctrl delete at line end joins lines", func(t *testing.T) {
		app := setup(t, "one\ntwo", 3)

		press(t, app, "delete", true, false)

		if got := app.edit.Text(); got != "onetwo\n" {
			t.Fatalf("Ctrl+Delete at line end: %q, want %q", got, "onetwo\n")
		}
	})

	t.Run("delete with a selection removes only the selection", func(t *testing.T) {
		app := setup(t, "foo bar baz", 0)
		app.editAnchor, app.editCaret = 0, 3

		press(t, app, "delete", true, false)

		if got := app.edit.Text(); got != " bar baz\n" {
			t.Fatalf("Ctrl+Delete with selection: %q", got)
		}
	})

	t.Run("ctrl backspace after punctuation", func(t *testing.T) {
		app := setup(t, "call(", 5)

		if err := app.onDeleteWord(ctx); err != nil {
			t.Fatal(err)
		}

		if got := app.edit.Text(); got != "call\n" {
			t.Fatalf("Ctrl+Backspace after '(': %q, want %q", got, "call\n")
		}
	})

	t.Run("ctrl backspace deletes word and trailing spaces", func(t *testing.T) {
		app := setup(t, "foo bar  ", 9)

		if err := app.onDeleteWord(ctx); err != nil {
			t.Fatal(err)
		}

		if got := app.edit.Text(); got != "foo \n" {
			t.Fatalf("Ctrl+Backspace: %q, want %q", got, "foo \n")
		}
	})

	t.Run("ctrl backspace is one undo step", func(t *testing.T) {
		app := setup(t, "foo bar", 7)

		before := len(app.editUndo)
		if err := app.onDeleteWord(ctx); err != nil {
			t.Fatal(err)
		}

		if len(app.editUndo) != before+1 {
			t.Fatalf("undo points grew by %d, want 1", len(app.editUndo)-before)
		}

		if err := app.onUndo(ctx); err != nil {
			t.Fatal(err)
		}

		if got := app.edit.Text(); got != "foo bar\n" {
			t.Fatalf("undo restored %q", got)
		}
	})
}

func TestMultiCursorWordAndLineNav(t *testing.T) {
	ctx := context.Background()

	app := newTestApp(t)
	enterEditAtFirstLine(t, app)
	app.edit.SetText("alpha beta\ngamma delta\n")
	app.setSingleCursor(0, 0)

	if err := app.addCursorBelow(ctx); err != nil {
		t.Fatal(err)
	}
	if !app.hasMultiCursor() || len(app.edit.Cursors.Selections) != 2 {
		t.Fatalf("expected 2 cursors, got %+v", app.edit.Cursors)
	}

	press := func(key string, ctrl, shift bool) {
		app.ctrl, app.shift = ctrl, shift
		defer func() { app.ctrl, app.shift = false, false }()
		if err := app.onKeyDown(ctx, key); err != nil {
			t.Fatal(err)
		}
	}

	// Ctrl+Right moves both cursors past first word on each line.
	press("arrowright", true, false)
	sels := app.edit.Cursors.Selections
	if sels[0].Caret != 5 || sels[1].Caret != 16 {
		t.Fatalf("after Ctrl+Right: %+v, want carets 5 and 16", sels)
	}

	// Shift+End selects to end of each line.
	press("end", false, true)
	sels = app.edit.Cursors.Selections
	if sels[0].Anchor != 5 || sels[0].Caret != 10 || sels[1].Anchor != 16 || sels[1].Caret != 22 {
		t.Fatalf("after Shift+End: %+v", sels)
	}

	// Typing replaces both selections in one edit.
	if err := app.onType(ctx, "!"); err != nil {
		t.Fatal(err)
	}
	if got := app.edit.Text(); got != "alpha!\ngamma!\n" {
		t.Fatalf("after multi-cursor type: %q", got)
	}

	// Escape collapses back to primary cursor while remaining in edit mode.
	press("escape", false, false)
	if !app.editing {
		t.Fatal("first Escape should stay in edit mode after collapsing multi-cursor")
	}
	if app.hasMultiCursor() {
		t.Fatalf("multi-cursor still active after Escape: %+v", app.edit.Cursors)
	}
	if app.editCaret != 13 {
		t.Fatalf("primary caret = %d, want 13", app.editCaret)
	}
}
