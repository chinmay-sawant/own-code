package app

import (
	"bytes"
	"context"
	"image/png"
	"math"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/chinmay-sawant/own-code/internal/edit"
	"github.com/chinmay-sawant/ownframe"
)

// selDragCode is short enough that the wrap plan maps one visual row to each
// source line, so a drag row offset is also a source line offset.
const selDragCode = "package main\n\nvar Greeting = \"ownframe drag selection\"\n\nfunc main() {\n\tprintln(Greeting)\n}\n"

// The drag starts on the first rune of line 0 and ends on selDragEndCol of
// selDragEndRow.
const (
	selDragEndRow = 2
	selDragEndCol = 10
)

// TestEditSelectionDrag covers the mouse selection path in the custom editor:
// a press inside the code body anchors it, a drag extends the caret, Ctrl+A
// takes the whole buffer, and Ctrl+C returns the selected text.
func TestEditSelectionDrag(t *testing.T) {
	ctx := context.Background()
	app, body := selDragEditor(t)

	anchorX := body.X + editTextLeft
	anchorY := body.Y + float64(rowH)/halfDivisor

	if _, err := app.onPress(ctx, body, anchorX, anchorY); err != nil {
		t.Fatalf("press: %v", err)
	}

	if !app.dragSelect {
		t.Fatal("a press inside the code body did not start a drag selection")
	}

	if app.editAnchor != app.editCaret {
		t.Fatalf("press anchor=%d caret=%d, want a collapsed anchor", app.editAnchor, app.editCaret)
	}

	targetX := body.X + editTextLeft + float64(selDragEndCol)*codeCellW
	targetY := body.Y + float64(selDragEndRow)*rowH + float64(rowH)/halfDivisor

	if err := app.onDragMove(ctx, targetX-anchorX, targetY-anchorY); err != nil {
		t.Fatalf("drag move: %v", err)
	}

	if app.editAnchor == app.editCaret {
		t.Fatalf("drag left anchor=%d caret=%d, want a range", app.editAnchor, app.editCaret)
	}

	if app.editAnchor != 0 {
		t.Fatalf("drag anchor=%d, want the press point at offset 0", app.editAnchor)
	}

	copied, ok, err := app.onCopy(ctx)
	if err != nil {
		t.Fatalf("copy after drag: %v", err)
	}

	if !ok || copied == "" {
		t.Fatalf("copy after drag = %q ok=%v, want selected text", copied, ok)
	}

	if want := selDragPrefix(app.edit.Text()); copied != want {
		t.Fatalf("copy after drag = %q, want %q", copied, want)
	}

	if !hasEditSel(app.View().Rows) {
		t.Fatalf("no edit-sel segment in %d visible rows", len(app.View().Rows))
	}

	t.Logf("drag selection = %d runes %q", utf8.RuneCountInString(copied), copied)

	if err := app.onSelectAll(ctx); err != nil {
		t.Fatalf("select all: %v", err)
	}

	if app.editAnchor != 0 || app.editCaret != utf8.RuneCountInString(app.edit.Text()) {
		t.Fatalf("select all anchor=%d caret=%d, want 0..%d",
			app.editAnchor, app.editCaret, utf8.RuneCountInString(app.edit.Text()))
	}

	all, ok, err := app.onCopy(ctx)
	if err != nil {
		t.Fatalf("copy after select all: %v", err)
	}

	if !ok {
		t.Fatal("copy after select all reported no selection")
	}

	if all != app.edit.Text() {
		t.Fatalf("copy after select all = %d runes, buffer has %d",
			utf8.RuneCountInString(all), utf8.RuneCountInString(app.edit.Text()))
	}

	if !hasEditSel(app.View().Rows) {
		t.Fatal("select all left no edit-sel segment in the visible rows")
	}

	t.Logf("select all = %d runes, drag = %d runes",
		utf8.RuneCountInString(all), utf8.RuneCountInString(copied))
}

func TestSelectionKeepsTextRunsAndCoversLineBreaks(t *testing.T) {
	ctx := context.Background()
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
	x, y := body.X+editTextLeft, body.Y+rowH/2
	if err := app.Page().Edit().Press(ctx, x, y); err != nil {
		t.Fatal(err)
	}
	if err := app.Page().Edit().Release(ctx); err != nil {
		t.Fatal(err)
	}
	before := cloneCodeRows(app.View().Rows)
	// Start the drag outside the double-click window so it is a drag, not a word double-click.
	app.pressAt = app.pressAt.Add(-doubleClickWindow)
	claimed, err := app.Page().Testing().BeginDrag(ctx, x, y)
	if err != nil || !claimed {
		t.Fatalf("begin drag = %v, %v", claimed, err)
	}
	if err := app.Page().Testing().MoveDrag(ctx, x+2*codeCellW, y+2*rowH); err != nil {
		t.Fatal(err)
	}
	if err := app.Page().Testing().EndDrag(ctx); err != nil {
		t.Fatal(err)
	}
	after := app.View().Rows
	if len(before) != len(after) {
		t.Fatalf("row count changed from %d to %d", len(before), len(after))
	}
	for i := range before {
		if !slices.Equal(before[i].Segments, after[i].Segments) {
			t.Fatalf("selection changed line %d text runs: before=%+v after=%+v", i, before[i].Segments, after[i].Segments)
		}
	}
	if !after[0].Selection || float64(after[0].SelectionWidth) <= 10*codeCellW ||
		!after[1].Selection || after[1].SelectionWidth < 7 ||
		!after[2].Selection || after[2].SelectionWidth < 14 {
		t.Fatalf("selection geometry = %+v", after[:3])
	}
}

func TestPageDragSelectionAndPaste(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeFile(t, dir, "README.md", "first line\nsecond line\nthird line\n")
	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	app.openFile("README.md")
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.Page().Form().Focus(ctx, "filter"); err != nil {
		t.Fatal(err)
	}
	body, ok := boxByID(app.Page().Boxes(), "code-body")
	if !ok {
		t.Fatal("missing editor body")
	}
	x := body.X + editTextLeft + 2*codeCellW
	y := body.Y + rowH/2
	claimed, err := app.Page().Testing().BeginDrag(ctx, x, y)
	if err != nil || !claimed {
		t.Fatalf("begin drag = %v, %v", claimed, err)
	}
	for _, point := range [][2]float64{
		{x + 2*codeCellW, y + rowH},
		{x + 3*codeCellW, y + 2*rowH},
	} {
		if err := app.Page().Testing().MoveDrag(ctx, point[0], point[1]); err != nil {
			t.Fatal(err)
		}
	}
	if err := app.Page().Testing().EndDrag(ctx); err != nil {
		t.Fatal(err)
	}
	text, copied, err := app.Page().Edit().Copy(ctx)
	if err != nil || !copied || text != "rst line\nsecond line\nthird" {
		t.Fatalf("copy = %q, %v, %v", text, copied, err)
	}
	if !hasEditSel(app.View().Rows) {
		t.Fatal("drag selection is not highlighted")
	}
	rows := app.contextMenuForPage("code-body")
	if len(rows) < 3 || !rows[0].Enabled || !rows[1].Enabled || !rows[2].Enabled {
		t.Fatalf("selection context menu = %+v", rows)
	}
	if err := app.Page().Edit().Paste(ctx, text); err != nil {
		t.Fatal(err)
	}
	if got := app.edit.Text(); got != "first line\nsecond line\nthird line\n" {
		t.Fatalf("paste over selection = %q", got)
	}
}

// selDragEditor writes the fixture, opens it, and enters edit mode through the
// edit surface the way a pointer click does.
func selDragEditor(t *testing.T) (*App, ownframe.Box) {
	t.Helper()

	dir := t.TempDir()
	writeFile(t, dir, "main.go", selDragCode)

	app, err := New(dir)
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	app.openFile("main.go")

	ctx := context.Background()

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatalf("redraw: %v", err)
	}

	surface, ok := boxByID(app.Page().Boxes(), "edit-surface")
	if !ok {
		t.Fatal("no edit surface over the code body")
	}

	scrollX, scrollY := app.Page().Scroll().ScrollOffset()

	if err := app.Page().Click(ctx, surface.X+surface.W/2+float64(scrollX), surface.Y+surface.H/2+float64(scrollY)); err != nil {
		t.Fatalf("click edit surface: %v", err)
	}

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatalf("redraw after edit: %v", err)
	}

	if !app.View().Editing || app.edit == nil {
		t.Fatal("clicking the edit surface did not enter edit mode")
	}

	if app.edit.Text() != selDragCode {
		t.Fatalf("edit buffer = %q, want the fixture", app.edit.Text())
	}

	body, ok := boxByID(app.Page().Boxes(), "code-body")
	if !ok {
		t.Fatal("no code body while editing")
	}

	return app, body
}

// selDragPrefix returns the buffer prefix the drag covers. The anchor is the
// first rune of line 0, so the range ends at selDragEndCol on selDragEndRow.
func selDragPrefix(text string) string {
	offset := 0

	for line, part := range strings.Split(text, "\n") {
		length := utf8.RuneCountInString(part)
		if line == selDragEndRow {
			return string([]rune(text)[:offset+min(selDragEndCol, length)])
		}

		offset += length + 1
	}

	return text
}

// TestSelectionSpanCoversTheCell checks the highlight reaches the far edge of
// the last selected cell. Rounding the cell width down leaves the last glyph
// outside the box on some columns.
func TestSelectionSpanCoversTheCell(t *testing.T) {
	t.Parallel()

	for col := 1; col <= 80; col++ {
		left, width := selectionSpan(0, col, 0, false, codeCellW)
		want := int(math.Ceil(float64(col) * codeCellW))
		if left != 0 || left+width < want {
			t.Fatalf("col %d span %d+%d, want the right edge at %d", col, left, width, want)
		}
	}

	left, width := selectionSpan(3, 3, 0, true, codeCellW)
	want := int(math.Ceil(4 * codeCellW))
	if left+width < want {
		t.Fatalf("newline span ends at %d, want %d", left+width, want)
	}
}

// hasEditSel reports whether any visible row carries the selection class the
// edit view paints.
func hasEditSel(rows []codeRow) bool {
	for _, row := range rows {
		if row.Selection {
			return true
		}
	}

	return false
}

func TestMultiCursorOccurrencesAndRender(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeFile(t, dir, "main.go", "foo + foo\nbar + foo\n")
	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	app.openFile("main.go")
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	app.toggleEdit()
	app.setSingleCursor(1, 1) // inside first "foo"

	// First addNextOccurrence selects word under caret; second adds same-row match;
	// third adds next-row match.
	if err := app.addNextOccurrence(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.addNextOccurrence(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.addNextOccurrence(ctx); err != nil {
		t.Fatal(err)
	}

	if got := len(app.edit.Cursors.Selections); got != 3 {
		t.Fatalf("occurrences = %d, want 3", got)
	}

	rows := app.View().Rows
	if len(rows) < 2 {
		t.Fatalf("rows = %d, want >= 2", len(rows))
	}
	// Row 0 has two selections ("foo" at 0..3 and 6..9) and two carets (both secondary,
	// since the 3rd match on row 1 is primary).
	if !rows[0].Selection || len(rows[0].ExtraSelections) != 1 {
		t.Fatalf("row 0 selections = %v extras=%+v", rows[0].Selection, rows[0].ExtraSelections)
	}
	if len(rows[0].ExtraCarets) != 2 {
		t.Fatalf("row 0 extra carets = %+v, want 2", rows[0].ExtraCarets)
	}
	if !rows[1].Caret || !rows[1].Selection {
		t.Fatalf("row 1 caret=%v sel=%v, want both true", rows[1].Caret, rows[1].Selection)
	}

	// Verify rendered display list and PNG include all 3 carets (2 on row 0, 1 on row 1).
	ops := app.Page().Probe().Display().Ops
	if len(ops) == 0 {
		t.Fatal("expected display ops after multi-cursor redraw")
	}
	caretAnimBoxes := 0
	for _, box := range app.Page().Boxes() {
		for _, anim := range box.Animations {
			if anim.Name == "edit-blink" {
				caretAnimBoxes++
			}
		}
	}
	if caretAnimBoxes != 3 {
		t.Fatalf("edit-blink caret boxes = %d, want 3", caretAnimBoxes)
	}
	if _, err := png.Decode(bytes.NewReader(app.Page().Probe().PNG())); err != nil {
		t.Fatalf("decode multi-cursor PNG: %v", err)
	}

	// Copy and cut join selections with newlines; paste round-trips.
	copied, ok, err := app.onCopy(ctx)
	if err != nil || !ok || copied != "foo\nfoo\nfoo" {
		t.Fatalf("multiCopy = %q ok=%v err=%v", copied, ok, err)
	}

	// Select all occurrences from collapsed caret and type replacement.
	app.setSingleCursor(17, 17)
	if err := app.selectAllOccurrences(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.onType(ctx, "qux"); err != nil {
		t.Fatal(err)
	}
	if got := app.edit.Text(); got != "qux + qux\nbar + qux\n" {
		t.Fatalf("after selectAll + type = %q", got)
	}
}

func TestColumnSelectionBoxAndMultiEditOps(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)
	enterEditAtFirstLine(t, app)
	app.edit.SetText("alpha\nbeta\ngamma\n")
	app.setSingleCursor(1, 1) // line 0 col 1

	app.columnSelectTo(2, 4)
	app.refresh()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	wantSels := []edit.TextSelection{
		{Anchor: 1, Caret: 4},
		{Anchor: 7, Caret: 10},
		{Anchor: 12, Caret: 15},
	}
	if !slices.Equal(app.edit.Cursors.Selections, wantSels) {
		t.Fatalf("columnSelectTo = %+v, want %+v", app.edit.Cursors.Selections, wantSels)
	}

	// Crossing back above/left keeps original box origin (0, 1).
	app.columnSelectTo(1, 0)
	wantRev := []edit.TextSelection{
		{Anchor: 1, Caret: 0},
		{Anchor: 7, Caret: 6},
	}
	if !slices.Equal(app.edit.Cursors.Selections, wantRev) {
		t.Fatalf("crossed columnSelectTo = %+v, want %+v", app.edit.Cursors.Selections, wantRev)
	}

	// Backspace deletes both selected 1-char slices, then newline with indent splits both lines.
	if err := app.onBackspace(ctx); err != nil {
		t.Fatal(err)
	}
	if got := app.edit.Text(); got != "lpha\neta\ngamma\n" {
		t.Fatalf("after multi backspace = %q", got)
	}

	// Enter with multi-cursor inserts indented newline at every cursor.
	app.edit.SetText("  one\n  two\n")
	app.setCursorSet(edit.CursorSet{
		Selections: []edit.TextSelection{{Anchor: 5, Caret: 5}, {Anchor: 11, Caret: 11}},
		Primary:    1,
	})
	if err := app.insertNewlineWithIndent(ctx); err != nil {
		t.Fatal(err)
	}
	if got := app.edit.Text(); got != "  one\n  \n  two\n  \n" {
		t.Fatalf("multi insertNewlineWithIndent = %q", got)
	}
}

func TestAltClickAddsAndTogglesCursors(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeFile(t, dir, "main.go", "alpha\nbeta\ngamma\n")
	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	app.openFile("main.go")
	app.toggleEdit()
	app.setSingleCursor(0, 0)
	app.refresh()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	body, ok := boxByID(app.Page().Boxes(), "code-body")
	if !ok {
		t.Fatal("missing code-body")
	}

	if err := app.onKeyDown(ctx, "altleft"); err != nil {
		t.Fatal(err)
	}
	if !app.alt {
		t.Fatal("altleft did not set app.alt")
	}

	// Alt+Click on line 1 col 2 adds a second caret and makes it primary.
	x1 := body.X + float64(app.editTextLeftPx()) + 2*codeCellW
	y1 := body.Y + 1*float64(app.zx(rowH)) + float64(app.zx(rowH))/2
	used, err := app.onPress(ctx, body, x1, y1)
	if err != nil || !used {
		t.Fatalf("alt+click 1 = (%v, %v)", used, err)
	}

	wantTwo := []edit.TextSelection{{Anchor: 0, Caret: 0}, {Anchor: 8, Caret: 8}}
	if !slices.Equal(app.edit.Cursors.Selections, wantTwo) || app.edit.Cursors.Primary != 1 {
		t.Fatalf("after alt+click 1 = %+v, want %+v primary 1", app.edit.Cursors, wantTwo)
	}

	// Alt+Click on line 2 col 1 adds a third caret.
	x2 := body.X + float64(app.editTextLeftPx()) + 1*codeCellW
	y2 := body.Y + 2*float64(app.zx(rowH)) + float64(app.zx(rowH))/2
	if used, err := app.onPress(ctx, body, x2, y2); err != nil || !used {
		t.Fatalf("alt+click 2 = (%v, %v)", used, err)
	}
	if len(app.edit.Cursors.Selections) != 3 {
		t.Fatalf("after alt+click 2 len = %d, want 3", len(app.edit.Cursors.Selections))
	}

	// Alt+Click on the second caret toggles it off.
	if used, err := app.onPress(ctx, body, x1, y1); err != nil || !used {
		t.Fatalf("alt+click toggle = (%v, %v)", used, err)
	}
	wantToggled := []edit.TextSelection{{Anchor: 0, Caret: 0}, {Anchor: 12, Caret: 12}}
	if !slices.Equal(app.edit.Cursors.Selections, wantToggled) {
		t.Fatalf("after alt+click toggle = %+v, want %+v", app.edit.Cursors.Selections, wantToggled)
	}

	if err := app.onKeyUp(ctx, "altleft"); err != nil {
		t.Fatal(err)
	}
	if app.alt {
		t.Fatal("altleft release did not clear app.alt")
	}

	// Typing inserts at both remaining carets.
	if err := app.onType(ctx, "!"); err != nil {
		t.Fatal(err)
	}
	if got := app.edit.Text(); got != "!alpha\nbeta\ng!amma\n" {
		t.Fatalf("after multi-cursor type = %q", got)
	}

	// Toggling off the second-to-last cursor (now at offset 1 after "!") leaves 1,
	// and Alt+Clicking the remaining cursor keeps 1.
	if err := app.onKeyDown(ctx, "alt"); err != nil {
		t.Fatal(err)
	}
	x0 := body.X + float64(app.editTextLeftPx()) + 1*codeCellW
	y0 := body.Y + float64(app.zx(rowH))/2
	if _, err := app.onPress(ctx, body, x0, y0); err != nil {
		t.Fatal(err)
	}
	if len(app.edit.Cursors.Selections) != 1 {
		t.Fatalf("expected 1 cursor after removing one, got %+v", app.edit.Cursors)
	}
	xLast := body.X + float64(app.editTextLeftPx()) + 2*codeCellW
	if _, err := app.onPress(ctx, body, xLast, y2); err != nil {
		t.Fatal(err)
	}
	if len(app.edit.Cursors.Selections) != 1 {
		t.Fatalf("toggling sole cursor should keep 1 cursor, got %+v", app.edit.Cursors)
	}
}

func TestAltShiftDragBoxSelection(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	writeFile(t, dir, "main.go", "alpha\nbeta\ngamma\n")
	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	app.openFile("main.go")
	app.toggleEdit()
	app.setSingleCursor(0, 0)
	app.refresh()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	body, ok := boxByID(app.Page().Boxes(), "code-body")
	if !ok {
		t.Fatal("missing code-body")
	}

	if err := app.onKeyDown(ctx, "alt"); err != nil {
		t.Fatal(err)
	}
	if err := app.onKeyDown(ctx, "shift"); err != nil {
		t.Fatal(err)
	}

	startX := body.X + float64(app.editTextLeftPx()) + 1*codeCellW
	startY := body.Y + float64(app.zx(rowH))/2
	claimed, err := app.Page().Testing().BeginDrag(ctx, startX, startY)
	if err != nil || !claimed {
		t.Fatalf("BeginDrag = (%v, %v)", claimed, err)
	}
	if app.edit.BoxOrigin == nil || *app.edit.BoxOrigin != [2]int{0, 1} {
		t.Fatalf("BoxOrigin on drag start = %v, want [0 1]", app.edit.BoxOrigin)
	}

	endX := body.X + float64(app.editTextLeftPx()) + 4*codeCellW
	endY := body.Y + 2*float64(app.zx(rowH)) + float64(app.zx(rowH))/2
	if err := app.Page().Testing().MoveDrag(ctx, endX, endY); err != nil {
		t.Fatal(err)
	}

	wantSels := []edit.TextSelection{
		{Anchor: 1, Caret: 4},
		{Anchor: 7, Caret: 10},
		{Anchor: 12, Caret: 15},
	}
	if !slices.Equal(app.edit.Cursors.Selections, wantSels) {
		t.Fatalf("live box selection = %+v, want %+v", app.edit.Cursors.Selections, wantSels)
	}

	if err := app.Page().Testing().EndDrag(ctx); err != nil {
		t.Fatal(err)
	}
	if app.edit.BoxOrigin != nil {
		t.Fatalf("BoxOrigin not cleared on EndDrag: %v", app.edit.BoxOrigin)
	}
	if !slices.Equal(app.edit.Cursors.Selections, wantSels) {
		t.Fatalf("box selection lost after EndDrag: %+v", app.edit.Cursors.Selections)
	}

	_ = app.onKeyUp(ctx, "alt")
	_ = app.onKeyUp(ctx, "shift")

	if err := app.onType(ctx, "X"); err != nil {
		t.Fatal(err)
	}
	if got := app.edit.Text(); got != "aXa\nbX\ngXa\n" {
		t.Fatalf("after typing over box selection = %q", got)
	}
}

func TestCtrlAltArrowMultiCursor(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)
	enterEditAtFirstLine(t, app)
	app.edit.SetText("foo a\nfoo b\nfoo c\n")
	app.setSingleCursor(1, 1)

	if err := app.onKeyDown(ctx, "controlleft"); err != nil {
		t.Fatal(err)
	}
	if err := app.onKeyDown(ctx, "altright"); err != nil {
		t.Fatal(err)
	}

	if err := app.onKeyDown(ctx, "ctrl+arrowdown"); err != nil {
		t.Fatal(err)
	}
	wantDown := []edit.TextSelection{{Anchor: 1, Caret: 1}, {Anchor: 7, Caret: 7}}
	if !slices.Equal(app.edit.Cursors.Selections, wantDown) {
		t.Fatalf("ctrl+arrowdown with alt = %+v, want %+v", app.edit.Cursors.Selections, wantDown)
	}

	// Add cursor above from bottom line (line 2 -> line 1 and line 0 -> line 1 already present).
	app.setSingleCursor(13, 13)
	if err := app.onKeyDown(ctx, "ctrl+arrowup"); err != nil {
		t.Fatal(err)
	}
	wantUp := []edit.TextSelection{{Anchor: 7, Caret: 7}, {Anchor: 13, Caret: 13}}
	if !slices.Equal(app.edit.Cursors.Selections, wantUp) {
		t.Fatalf("ctrl+arrowup with alt = %+v, want %+v", app.edit.Cursors.Selections, wantUp)
	}

	// Ctrl+Alt+D adds next occurrence via key="d" while alt is tracked.
	app.setSingleCursor(1, 1)
	if err := app.onKeyDown(ctx, "d"); err != nil {
		t.Fatal(err)
	}
	if err := app.onKeyDown(ctx, "d"); err != nil {
		t.Fatal(err)
	}
	if got := len(app.edit.Cursors.Selections); got != 2 {
		t.Fatalf("ctrl+alt+d cursors = %d, want 2", got)
	}

	// Ctrl+Alt+L selects all occurrences via key="l" while alt is tracked.
	if err := app.onKeyDown(ctx, "l"); err != nil {
		t.Fatal(err)
	}
	if got := len(app.edit.Cursors.Selections); got != 3 {
		t.Fatalf("ctrl+alt+l cursors = %d, want 3", got)
	}

	_ = app.onKeyUp(ctx, "controlleft")
	_ = app.onKeyUp(ctx, "altright")
}
