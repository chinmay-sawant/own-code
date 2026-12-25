package app

import (
	"context"
	"reflect"
	"strings"
	"testing"
)

func TestWhitespaceSegmentsSplitsRunsOfSpaces(t *testing.T) {
	in := []segment{
		{Text: "if  x", Class: "keyword"},
		{Text: "y", Class: "plain"},
		{Text: " ", Class: "plain"},
	}

	got := whitespaceSegments(in, 0, nil)

	want := []segment{
		{Text: "if", Class: "keyword"},
		{Text: "··", Class: segmentClassWhitespace},
		{Text: "x", Class: "keyword"},
		{Text: "y", Class: "plain"},
		{Text: "·", Class: segmentClassWhitespace},
	}

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}

	// Same cell count as the input: carets and selections do not move.
	var before, after int
	for _, s := range in {
		before += len([]rune(s.Text))
	}

	for _, s := range got {
		after += len([]rune(s.Text))
	}

	if before != after {
		t.Fatalf("cell count changed from %d to %d", before, after)
	}

	// The input is shared with the document cache and must stay as it was.
	if in[0].Text != "if  x" {
		t.Fatalf("input was modified: %+v", in[0])
	}
}

func TestWhitespaceSegmentsReusesRowsWithoutSpaces(t *testing.T) {
	in := []segment{{Text: "main()", Class: "fn"}}

	got := whitespaceSegments(in, 0, nil)
	if &got[0] != &in[0] {
		t.Fatal("a row with no spaces was copied")
	}
}

// rowsText joins the segments of every visible row of a view.
func rowsText(rows []codeRow) string {
	var b strings.Builder

	for _, row := range rows {
		for _, seg := range row.Segments {
			b.WriteString(seg.Text)
		}

		b.WriteByte('\n')
	}

	return b.String()
}

func hasWhitespaceSegment(rows []codeRow) bool {
	for _, row := range rows {
		for _, seg := range row.Segments {
			if seg.Class == segmentClassWhitespace {
				return true
			}
		}
	}

	return false
}

func TestWhitespaceToggleDrawsDotsInBothPanes(t *testing.T) {
	for _, wrap := range []bool{true, false} {
		name := "wrapped"
		if !wrap {
			name = "unwrapped"
		}

		t.Run(name, func(t *testing.T) {
			app := newTestApp(t)
			app.openFile("README.md")
			app.wrap = wrap
			app.toggleSplit()
			app.openFileIn(1, "backend/probe.go")

			if hasWhitespaceSegment(app.View().Rows) {
				t.Fatal("dots drawn while the toggle is off")
			}

			app.toggleWhitespace()

			view := app.View()
			if !hasWhitespaceSegment(view.Rows) {
				t.Fatalf("no dots in the first pane: %q", rowsText(view.Rows))
			}

			if !hasWhitespaceSegment(view.Second.Rows) {
				t.Fatalf("no dots in the second pane: %q", rowsText(view.Second.Rows))
			}

			// The document cache keeps its plain spaces.
			doc := app.docs["README.md"]
			for _, row := range doc.Tokens {
				for _, seg := range row {
					if strings.Contains(seg.Text, wsDot) || seg.Class == segmentClassWhitespace {
						t.Fatalf("whitespace dots leaked into the token cache: %+v", seg)
					}
				}
			}

			app.toggleWhitespace()

			if hasWhitespaceSegment(app.View().Rows) {
				t.Fatal("dots stayed after toggling back")
			}
		})
	}
}

func TestLineNumberToggleBlanksDigitsAndShrinksTheColumn(t *testing.T) {
	app := newTestApp(t)
	app.openFile("README.md")

	redraw := func() {
		t.Helper()

		if err := app.Page().Redraw(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	redraw()

	if !app.View().LineNumbers {
		t.Fatal("line numbers start hidden")
	}

	before, ok := boxByID(app.Page().Boxes(), "ln-0-0")
	if !ok || strings.TrimSpace(before.Text) != "1" {
		t.Fatalf("first gutter cell = %+v (found %v), want the digit 1", before, ok)
	}

	if before.W != float64(app.zx(lnFullW)) {
		t.Fatalf("number column = %v wide, want %d", before.W, app.zx(lnFullW))
	}

	app.toggleLineNumbers()
	redraw()

	if app.View().LineNumbers {
		t.Fatal("the view still reports line numbers")
	}

	after, ok := boxByID(app.Page().Boxes(), "ln-0-0")
	if !ok || strings.TrimSpace(after.Text) != "" {
		t.Fatalf("gutter cell after hiding = %+v (found %v), want blank", after, ok)
	}

	// The column shrank to the slim stub, from the same left edge.
	if after.X != before.X || after.W != float64(app.zx(lnSlimW)) {
		t.Fatalf("column: before x %v w %v, after x %v w %v, want width %d", before.X, before.W, after.X, after.W, app.zx(lnSlimW))
	}

	// And the text origin Go computes for caret, clicks, hover and popups is
	// exactly where the column now ends.
	body, ok := boxByID(app.Page().Boxes(), "code-body")
	if !ok {
		t.Fatal("no code body")
	}

	if got, want := after.X+after.W, body.X+float64(app.editTextLeftPx()); got != want {
		t.Fatalf("text starts at %v by the column but %v by editTextLeftPx", got, want)
	}

	if app.editTextLeftPx() != app.zx(gutterMarkW+lnSlimW) {
		t.Fatalf("editTextLeftPx = %d", app.editTextLeftPx())
	}

	// Rows still carry their numbers for everything that reads them.
	if app.View().Rows[0].No != 1 {
		t.Fatalf("row number = %d, want 1", app.View().Rows[0].No)
	}
}

// The click-to-edit surface starts where the text starts, with or without the
// digits, so a press lands on the column the user pointed at.
func TestLineNumberToggleMovesTheEditSurface(t *testing.T) {
	for _, off := range []bool{false, true} {
		app := newTestApp(t)
		app.openFile("README.md")
		app.lineNumbersOff = off

		if err := app.Page().Redraw(context.Background()); err != nil {
			t.Fatal(err)
		}

		body, _ := boxByID(app.Page().Boxes(), "code-body")

		surface, ok := boxByID(app.Page().Boxes(), "edit-surface")
		if !ok {
			t.Fatalf("off=%v: no edit surface", off)
		}

		if got, want := surface.X-body.X, float64(app.editTextLeftPx()); got != want {
			t.Fatalf("off=%v: edit surface starts %v from the body, text starts %v", off, got, want)
		}
	}
}

func TestLineNumberToggleKeepsClicksOnTheirColumn(t *testing.T) {
	for _, off := range []bool{false, true} {
		app := newTestApp(t)
		ctx := context.Background()
		app.lineNumbersOff = off
		enterEditAtFirstLine(t, app)
		app.edit.SetText("abcdefghij\n")
		app.commitEditBuffer()
		app.refresh()

		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}

		body, ok := boxByID(app.Page().Boxes(), "code-body")
		if !ok {
			t.Fatal("no code body")
		}

		x := body.X + float64(app.editTextLeftPx()) + 4*codeCellW
		y := body.Y + float64(app.View().TrackTop) + rowH/2

		if err := app.Page().Edit().Press(ctx, x, y); err != nil {
			t.Fatal(err)
		}

		if app.editCaret != 4 {
			t.Fatalf("off=%v: a press 4 cells into the text put the caret at %d, want 4", off, app.editCaret)
		}
	}
}

func TestLineNumberToggleGivesWrapMoreColumns(t *testing.T) {
	app := newTestApp(t)
	width := 900

	shown := app.codeColsFor(width)

	app.lineNumbersOff = true
	hidden := app.codeColsFor(width)

	want := int(float64(app.zx(lnFullW-lnSlimW)) / app.cellW("editor"))
	if hidden-shown < want-1 || hidden-shown > want+1 {
		t.Fatalf("columns %d to %d, want about %d more", shown, hidden, want)
	}
}

func TestEditTextLeftFollowsZoom(t *testing.T) {
	app := newTestApp(t)

	for _, zoom := range []float64{1, 1.5, 2} {
		app.zoom = zoom

		for _, off := range []bool{false, true} {
			app.lineNumbersOff = off

			col := lnFullW
			if off {
				col = lnSlimW
			}

			if got, want := app.editTextLeftPx(), app.zx(gutterMarkW+col); got != want {
				t.Fatalf("zoom %v off %v: %d, want %d", zoom, off, got, want)
			}
		}
	}

	app.zoom, app.lineNumbersOff = 1, false
	if app.editTextLeftPx() != editTextLeft {
		t.Fatalf("the default origin changed: %d, want %d", app.editTextLeftPx(), editTextLeft)
	}
}

func TestDisplayTogglesRunFromThePalette(t *testing.T) {
	app := newTestApp(t)
	app.openFile("README.md")
	ctx := context.Background()

	if err := app.runPaletteCommand(ctx, paletteCmdLineNumbers); err != nil {
		t.Fatal(err)
	}

	if !app.lineNumbersOff {
		t.Fatal("Toggle Line Numbers did nothing")
	}

	if err := app.runPaletteCommand(ctx, paletteCmdWhitespace); err != nil {
		t.Fatal(err)
	}

	if !app.whitespaceOn {
		t.Fatal("Toggle Whitespace did nothing")
	}

	names := map[string]bool{}
	for _, row := range app.paletteCommandRows() {
		names[row.Name] = true
	}

	for _, want := range []string{"View: Toggle Line Numbers", "View: Toggle Whitespace"} {
		if !names[want] {
			t.Fatalf("palette is missing %q", want)
		}
	}
}

func TestDisplayTogglesPersistInTheSession(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())

	dir := t.TempDir()
	writeFile(t, dir, "main.go", "package main\n")

	first, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	first.EnableSession()
	first.toggleLineNumbers()
	first.toggleWhitespace()

	second, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	second.EnableSession()

	if !second.lineNumbersOff || !second.whitespaceOn {
		t.Fatalf("restored lineNumbersOff=%v whitespaceOn=%v, want both true",
			second.lineNumbersOff, second.whitespaceOn)
	}

	// Defaults for a workspace with no session: numbers on, dots off.
	fresh := newTestApp(t)
	if fresh.lineNumbersOff || fresh.whitespaceOn {
		t.Fatal("a fresh app starts with a display toggle changed")
	}
}

func TestWhitespaceTabsAreDrawnApartFromSpaces(t *testing.T) {
	cases := []struct {
		name  string
		in    []segment
		start int
		tabs  []int
		want  []segment
	}{
		{"one tab", []segment{{Text: "    foo", Class: "plain"}}, 0, []int{0},
			[]segment{{Text: "→   ", Class: segmentClassWhitespace}, {Text: "foo", Class: "plain"}}},
		{"tab then spaces", []segment{{Text: "      x", Class: "plain"}}, 0, []int{0},
			[]segment{{Text: "→   ··", Class: segmentClassWhitespace}, {Text: "x", Class: "plain"}}},
		{"two tabs", []segment{{Text: "        a", Class: "plain"}}, 0, []int{0, 4},
			[]segment{{Text: "→   →   ", Class: segmentClassWhitespace}, {Text: "a", Class: "plain"}}},
		{"tab after text", []segment{{Text: "x", Class: "plain"}, {Text: "    y", Class: "plain"}}, 0, []int{1},
			[]segment{{Text: "x", Class: "plain"}, {Text: "→   ", Class: segmentClassWhitespace}, {Text: "y", Class: "plain"}}},
		// A wrapped row can begin inside a tab: its first cells are the tail.
		{"continuation inside a tab", []segment{{Text: "  foo", Class: "plain"}}, 2, []int{0},
			[]segment{{Text: "  ", Class: segmentClassWhitespace}, {Text: "foo", Class: "plain"}}},
		{"spaces only", []segment{{Text: "    foo", Class: "plain"}}, 0, nil,
			[]segment{{Text: "····", Class: segmentClassWhitespace}, {Text: "foo", Class: "plain"}}},
	}

	for _, c := range cases {
		got := whitespaceSegments(c.in, c.start, c.tabs)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}

		var before, after int
		for _, seg := range c.in {
			before += len([]rune(seg.Text))
		}

		for _, seg := range got {
			after += len([]rune(seg.Text))
		}

		if before != after {
			t.Errorf("%s: cell count changed from %d to %d", c.name, before, after)
		}
	}
}

func TestTabStartsOf(t *testing.T) {
	cases := []struct {
		raw  string
		want []int
	}{
		{"plain", nil},
		{"\tfoo", []int{0}},
		{"\t\tfoo", []int{0, 4}},
		{"ab\tc\td", []int{2, 7}},
		{"\tfoo\r", []int{0}},
		{"é\tx", []int{1}},
	}

	for _, c := range cases {
		if got := tabStartsOf(c.raw); !reflect.DeepEqual(got, c.want) {
			t.Errorf("tabStartsOf(%q) = %v, want %v", c.raw, got, c.want)
		}
	}

	if tabMapOf([]string{"a", "b"}) != nil {
		t.Error("a file without tabs should have no tab map")
	}

	if got := tabMapOf([]string{"a", "\tb"}); !reflect.DeepEqual(got, map[int][]int{1: {0}}) {
		t.Errorf("tabMapOf = %v", got)
	}
}

// rowTextOf returns the painted text of the row for one source line.
func rowTextOf(rows []codeRow, line int) string {
	var b strings.Builder

	for _, row := range rows {
		if row.Line != line || row.No == 0 {
			continue
		}

		for _, seg := range row.Segments {
			b.WriteString(seg.Text)
		}
	}

	return b.String()
}

func TestWhitespaceViewDistinguishesRealTabs(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "tabs.go", "\tfoo\n\t\tbar  baz\n")
	writeFile(t, dir, "spaces.go", "    foo\n")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(app.Close)

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	app.whitespaceOn = true
	app.openFile("tabs.go")

	rows := app.View().Rows
	if got := rowTextOf(rows, 0); got != "→   foo" {
		t.Fatalf("tab line = %q, want %q", got, "→   foo")
	}

	if got := rowTextOf(rows, 1); got != "→   →   bar··baz" {
		t.Fatalf("two-tab line = %q", got)
	}

	app.openFile("spaces.go")

	if got := rowTextOf(app.View().Rows, 0); got != "····foo" {
		t.Fatalf("space-indented line = %q, want dots", got)
	}

	// Plain view: nothing is drawn at all.
	app.whitespaceOn = false
	app.openFile("tabs.go")

	if got := rowTextOf(app.View().Rows, 0); got != "    foo" {
		t.Fatalf("with the toggle off the line = %q", got)
	}
}

// Editing keeps the tab record current, so the view stays right as you type.
func TestWhitespaceTabsSurviveEditing(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "tabs.go", "\tfoo\n")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(app.Close)

	ctx := context.Background()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	app.whitespaceOn = true
	app.openFile("tabs.go")
	app.toggleEdit()

	if err := app.Page().Edit().Type(ctx, "x"); err != nil {
		t.Fatal(err)
	}

	// "x\tfoo": the tab now begins at column 1.
	if got := rowTextOf(app.View().Rows, 0); got != "x→   foo" {
		t.Fatalf("after typing = %q, want %q", got, "x→   foo")
	}

	if want := map[int][]int{0: {1}}; !reflect.DeepEqual(app.docs["tabs.go"].Tabs, want) {
		t.Fatalf("doc.Tabs = %v, want %v", app.docs["tabs.go"].Tabs, want)
	}
}

// The zoom CSS overrides are generated separately from the stylesheet, so the
// slim column and the edit surface must agree with the Go origin when zoomed.
func TestLineNumberToggleAgreesWithTheZoomCSS(t *testing.T) {
	for _, zoom := range []float64{1.25, 1.5} {
		app := newTestApp(t)
		ctx := context.Background()

		if err := app.setZoom(ctx, zoom); err != nil {
			t.Fatal(err)
		}

		app.openFile("README.md")
		app.lineNumbersOff = true
		app.refresh()

		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}

		body, _ := boxByID(app.Page().Boxes(), "code-body")
		ln, ok := boxByID(app.Page().Boxes(), "ln-0-0")
		surface, ok2 := boxByID(app.Page().Boxes(), "edit-surface")

		if !ok || !ok2 {
			t.Fatalf("zoom %v: gutter cell %v, edit surface %v", zoom, ok, ok2)
		}

		origin := float64(app.editTextLeftPx())

		if got := ln.X + ln.W - body.X; got != origin {
			t.Fatalf("zoom %v: the number column ends %v from the body, Go origin %v", zoom, got, origin)
		}

		if got := surface.X - body.X; got != origin {
			t.Fatalf("zoom %v: the edit surface starts %v from the body, Go origin %v", zoom, got, origin)
		}
	}
}
