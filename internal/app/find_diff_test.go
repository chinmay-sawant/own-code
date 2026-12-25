package app

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// findDiffApp opens a repo with two changed files on the Source Control view.
// one.go holds "needle" on a context line, a deleted line, an added line and
// far down a long added line.
func findDiffApp(t *testing.T) *App {
	t.Helper()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")

	var tail strings.Builder
	for i := range 80 {
		fmt.Fprintf(&tail, "row %d\n", i)
	}

	writeFile(t, dir, "one.go", "needle context\nold needle\nsame\n")
	writeFile(t, dir, "two.go", "a\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "base")
	writeFile(t, dir, "one.go", "needle context\nnew Needle\nsame\n"+tail.String()+strings.Repeat("x ", 300)+"needle\n")
	writeFile(t, dir, "two.go", "needle\nneedle\n")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	app.ReloadChanges(ctx, false)
	app.setMode(ctx, "changes")
	app.selectDiff("one.go")
	app.scrollTo(0)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	return app
}

func findFor(t *testing.T, app *App, query string) {
	t.Helper()
	if err := app.openFind(context.Background()); err != nil {
		t.Fatal(err)
	}
	app.patchFindQuery(context.Background(), query)
}

// markedText joins the marked segments of the visible diff rows.
func markedText(rows []diffRow, class string) string {
	var b strings.Builder
	for _, row := range rows {
		for _, segs := range [][]segment{row.Left, row.Right} {
			for _, seg := range segs {
				if strings.Contains(seg.Class, class) {
					b.WriteString(seg.Text)
				}
			}
		}
	}

	return b.String()
}

func TestDiffFindCountsAndOptions(t *testing.T) {
	app := findDiffApp(t)
	findFor(t, app, "needle")

	for _, split := range []bool{false, true} {
		app.setSplit(split)
		view := app.View()
		if !view.FindOpen || view.FindTotal != 4 || view.FindCurrent != 1 {
			t.Fatalf("split=%v: open=%v %d/%d, want 1/4", split, view.FindOpen, view.FindCurrent, view.FindTotal)
		}
		if markedText(view.Diff.Rows, "find-cur") == "" {
			t.Fatalf("split=%v: no current mark", split)
		}
	}

	app.toggleFindCase()
	if got := app.View().FindTotal; got != 3 {
		t.Fatalf("match case total = %d, want 3", got)
	}
	app.toggleFindCase()
	app.patchFindQuery(context.Background(), "ne+dl")
	app.toggleFindRegex()
	if got := app.View().FindTotal; got != 4 {
		t.Fatalf("regex total = %d, want 4", got)
	}
	app.toggleFindWholeWord()
	if got := app.View().FindTotal; got != 0 {
		t.Fatalf("whole word total = %d, want 0", got)
	}
	app.toggleFileMatchKey("alt+l")
	if app.findInSelection() {
		t.Fatal("find in selection turned on in a diff")
	}
}

func TestDiffFindStepWrapAndCache(t *testing.T) {
	for _, wrap := range []bool{true, false} {
		for _, split := range []bool{false, true} {
			app := findDiffApp(t)
			app.wrap = wrap
			app.setSplit(split)
			app.refresh()
			before := cloneDiffSegments(app.diffDisplayRows())
			findFor(t, app, "needle")

			for range 3 {
				app.findStep(1)
			}
			view := app.View()
			if view.FindCurrent != 4 || app.scrollY == 0 {
				t.Fatalf("wrap=%v split=%v: current=%d scrollY=%d", wrap, split, view.FindCurrent, app.scrollY)
			}
			if !wrap {
				// Like the file view, stepping does not scroll sideways.
				app.scrollHorizontal(1 << 20)
				app.scrollHorizontal(-40 * int(app.cellW("editor")))
			}
			if wrap && !strings.Contains(markedText(app.View().Diff.Rows, "find-cur"), "needle") {
				t.Fatalf("wrap=%v split=%v: current mark %q is off screen", wrap, split, markedText(app.View().Diff.Rows, "find-cur"))
			}
			if !reflect.DeepEqual(before, cloneDiffSegments(app.diffDisplayRows())) {
				t.Fatalf("wrap=%v split=%v: cached rows were marked", wrap, split)
			}
		}
	}
}

func cloneDiffSegments(rows []diffRow) [][]segment {
	var out [][]segment
	for _, row := range rows {
		out = append(out, append([]segment(nil), row.Left...), append([]segment(nil), row.Right...))
	}

	return out
}

// A match cut by a wrap boundary is marked on both pieces, and a horizontal
// window keeps the part that is inside it.
func TestDiffFindAcrossWrapAndScroll(t *testing.T) {
	app := findDiffApp(t)
	app.wrap = true
	app.refresh()
	unified, _ := app.diffColumns()
	query := strings.Repeat("x ", unified)
	findFor(t, app, query[:unified+10])
	app.findStep(1)
	app.findStep(-1)

	pieces := 0
	for _, row := range app.View().Diff.Rows {
		if markedText([]diffRow{row}, "find-cur") != "" {
			pieces++
		}
	}
	if pieces < 2 {
		t.Fatalf("current match marked on %d wrapped rows, want at least 2", pieces)
	}

	app.changeWrap(func() { app.wrap = false })
	app.patchFindQuery(context.Background(), "needle")
	for app.View().FindCurrent != app.View().FindTotal {
		app.patchFindStep(context.Background(), 1)
	}
	app.scrollHorizontal(1 << 20)
	app.scrollHorizontal(-20 * int(app.cellW("editor")))
	if got := markedText(app.View().Diff.Rows, "find-cur"); got == "" || !strings.HasSuffix("needle", got) {
		t.Fatalf("scrolled mark = %q", got)
	}
}

func TestDiffFindFollowsFileAndCloses(t *testing.T) {
	app := findDiffApp(t)
	ctx := context.Background()
	findFor(t, app, "needle")

	app.selectDiff("two.go")
	if view := app.View(); !view.FindOpen || view.FindTotal != 2 || markedText(view.Diff.Rows, "find-hit") != "needleneedle" {
		t.Fatalf("after switching file: open=%v total=%d marks=%q", view.FindOpen, view.FindTotal, markedText(view.Diff.Rows, "find-hit"))
	}

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	clickID(t, app, "seg-split")
	if view := app.View(); !view.Diff.Split || view.FindTotal != 2 || app.Page().Form().FocusID() != "find" {
		t.Fatalf("after Split: split=%v total=%d focus=%q", view.Diff.Split, view.FindTotal, app.Page().Form().FocusID())
	}

	if err := app.openReplace(ctx); err != nil {
		t.Fatal(err)
	}
	app.refresh()
	if view := app.View(); view.ReplaceOpen || !strings.Contains(view.Toast.Message, "does not apply to a diff") {
		t.Fatalf("replace in a diff: open=%v toast=%q", view.ReplaceOpen, view.Toast.Message)
	}

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.Page().Form().Focus(ctx, "find"); err != nil {
		t.Fatal(err)
	}
	if err := app.onKeyDown(ctx, "escape"); err != nil {
		t.Fatal(err)
	}
	if view := app.View(); view.FindOpen || markedText(view.Diff.Rows, "find-") != "" {
		t.Fatal("escape left the bar or its marks")
	}

	findFor(t, app, "needle")
	app.setMode(ctx, "explorer")
	if view := app.View(); view.FindOpen || view.FindTotal != 0 {
		t.Fatalf("explorer kept the diff bar: open=%v total=%d", view.FindOpen, view.FindTotal)
	}
}

// The window sends a key press and then a submit for one Enter.
func TestDiffFindEnterStepsOnce(t *testing.T) {
	app := findDiffApp(t)
	ctx := context.Background()
	findFor(t, app, "needle")
	if err := app.Page().Form().Focus(ctx, "find"); err != nil {
		t.Fatal(err)
	}

	enter := func() {
		if err := app.onKeyDown(ctx, "enter"); err != nil {
			t.Fatal(err)
		}
		if err := app.onSubmit(ctx); err != nil {
			t.Fatal(err)
		}
	}

	enter()
	if got := app.View().FindCurrent; got != 2 {
		t.Fatalf("after Enter current = %d, want 2", got)
	}
	app.shift = true
	enter()
	if got := app.View().FindCurrent; got != 1 {
		t.Fatalf("after Shift+Enter current = %d, want 1", got)
	}
}

// A command that opens another palette must not also pick its first row.
func TestPaletteEnterRunsOnce(t *testing.T) {
	app := newTestApp(t)
	ctx := context.Background()
	app.openFile("backend/probe.go")
	if err := app.openPalette(ctx); err != nil {
		t.Fatal(err)
	}
	app.paletteQuery = ">Symbol in File"
	app.page.Form().SetFormValue("palette", app.paletteQuery)
	app.refresh()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.Page().Form().Focus(ctx, "palette"); err != nil {
		t.Fatal(err)
	}

	if err := app.onKeyDown(ctx, "enter"); err != nil {
		t.Fatal(err)
	}
	if err := app.onSubmit(ctx); err != nil {
		t.Fatal(err)
	}
	if !app.paletteOpen || app.paletteMode != paletteModeSymbols {
		t.Fatalf("after one Enter: open=%v mode=%v, want the symbol list", app.paletteOpen, app.paletteMode)
	}
}
