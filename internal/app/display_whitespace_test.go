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

	got := whitespaceSegments(in)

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

	got := whitespaceSegments(in)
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

func TestLineNumberToggleBlanksDigitsAndKeepsTheGutter(t *testing.T) {
	app := newTestApp(t)
	app.openFile("README.md")

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	if !app.View().LineNumbers {
		t.Fatal("line numbers start hidden")
	}

	before, ok := boxByID(app.Page().Boxes(), "ln-0-0")
	if !ok || strings.TrimSpace(before.Text) != "1" {
		t.Fatalf("first gutter cell = %+v (found %v), want the digit 1", before, ok)
	}

	app.toggleLineNumbers()

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	if app.View().LineNumbers {
		t.Fatal("the view still reports line numbers")
	}

	after, ok := boxByID(app.Page().Boxes(), "ln-0-0")
	if !ok || strings.TrimSpace(after.Text) != "" {
		t.Fatalf("gutter cell after hiding = %+v (found %v), want blank", after, ok)
	}

	// Same box: the text origin, hit tests, and fold chevrons stay put.
	if after.X != before.X || after.W != before.W || after.H != before.H {
		t.Fatalf("the gutter moved: before %+v after %+v", before, after)
	}

	// Rows still carry their numbers for everything that reads them.
	if app.View().Rows[0].No != 1 {
		t.Fatalf("row number = %d, want 1", app.View().Rows[0].No)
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
