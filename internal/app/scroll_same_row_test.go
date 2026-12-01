package app

import "testing"

// TestOnScrollSameRowSkipsRebuild checks that a pixel move inside one row in
// file mode reports no change (so the page is not re-laid out), keeps the
// stored offset current, and still rebuilds once the row changes.
func TestOnScrollSameRowSkipsRebuild(t *testing.T) {
	app := newTestApp(t)
	app.openFile("backend/probe.go")

	row := app.zx(rowH)
	base := 40 * row

	app.scrollPending = false
	app.onScroll(base, app.viewportH)

	first := app.View().Rows[0].No

	for _, off := range []int{base + 1, base + row/2, base + row - 1} {
		if app.onScroll(off, app.viewportH) {
			t.Fatalf("offset %d inside the same row rebuilt the view", off)
		}

		if app.scrollY != off || app.scrollGroup[0] != off {
			t.Fatalf("offset %d not stored: scrollY=%d group=%d", off, app.scrollY, app.scrollGroup[0])
		}

		if got := app.View().Rows[0].No; got != first {
			t.Fatalf("rows moved inside one row: %d -> %d", first, got)
		}
	}

	// Crossing into the next row changes the window; it is published either
	// by patch or by a redraw request, so check the rows, not the result.
	app.onScroll(base+row, app.viewportH)

	if got := app.View().Rows[0].No; got != first+1 {
		t.Fatalf("first row = %d, want %d", got, first+1)
	}
}

// TestOnScrollWheelNotchRebuilds documents that one mouse wheel notch (48px)
// is more than a row, so it always changes the window. The same-row shortcut
// cannot help wheel scrolling; the row patch does.
func TestOnScrollWheelNotchRebuilds(t *testing.T) {
	app := newTestApp(t)
	app.openFile("backend/probe.go")

	const notch = 48

	if notch <= app.zx(rowH) {
		t.Skip("a wheel notch no longer exceeds one row")
	}

	app.scrollPending = false
	app.onScroll(10*app.zx(rowH), app.viewportH)

	before := app.View().Rows[0].No
	app.onScroll(10*app.zx(rowH)+notch, app.viewportH)

	if after := app.View().Rows[0].No; after == before {
		t.Fatalf("a wheel notch left the row window at line %d", after)
	}
}

// TestSameRowScrollDeclines covers the cases the shortcut must not take.
func TestSameRowScrollDeclines(t *testing.T) {
	app := newTestApp(t)
	app.openFile("backend/probe.go")

	row := app.zx(rowH)
	app.scrollPending = false
	app.onScroll(20*row, app.viewportH)

	if !app.sameRowScroll(20*row+1, app.viewportH, app.viewportCols) {
		t.Fatal("baseline same-row move was declined")
	}

	if app.sameRowScroll(20*row+1, app.viewportH+1, app.viewportCols) {
		t.Fatal("a viewport height change must rebuild")
	}

	if app.sameRowScroll(20*row+1, app.viewportH, app.viewportCols+1) {
		t.Fatal("a wrap column change must rebuild")
	}

	app.inlineCard.Show = true
	if app.sameRowScroll(20*row+1, app.viewportH, app.viewportCols) {
		t.Fatal("an open inline card follows the pixel offset and must rebuild")
	}
	app.inlineCard.Show = false

	if limit := app.pageScrollLimit(); limit > 0 {
		app.scrollY = limit
		if app.sameRowScroll(limit+1, app.viewportH, app.viewportCols) {
			t.Fatal("the scroll limit pins the window to the tail and must rebuild")
		}
	}

	app.mode = "merge"
	if app.sameRowScroll(20*row+1, app.viewportH, app.viewportCols) {
		t.Fatal("merge mode must rebuild")
	}
}
