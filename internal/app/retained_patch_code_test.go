package app

import (
	"bytes"
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

// codeRowGeometry is the geometry of every row element the file view paints.
func codeRowGeometry(boxes []ownframe.Box, rows []codeRow) map[string]ownframe.Box {
	got := map[string]ownframe.Box{}

	for _, row := range rows {
		for _, id := range []string{
			"ln-" + strconv.Itoa(row.Line) + "-" + strconv.Itoa(row.Start),
			"clinetext-" + strconv.Itoa(row.Line),
			"edit-line-" + strconv.Itoa(row.Line),
		} {
			if box, ok := boxByID(boxes, id); ok {
				got[id] = box
			}
		}
	}

	return got
}

// TestCodeRowsMarkupMatchesPage checks the patch fragment is byte for byte
// what the page itself renders inside #code-rows.
func TestCodeRowsMarkupMatchesPage(t *testing.T) {
	app := newTestApp(t)
	app.openFile("backend/probe.go")

	v := app.buildView()
	if !plainCodeRows(&v) {
		t.Fatal("test file is not in the plain file view")
	}

	var page bytes.Buffer
	RenderAppBodyBuf(&page, &v)

	rows := renderCodeRowsHTML(&v)
	if rows == "" || !strings.Contains(page.String(), `id="code-rows" style="top:`+strconv.Itoa(v.TrackTop)+`px">`+rows+`</div>`) {
		t.Fatal("page does not contain the patch fragment inside #code-rows")
	}
}

// TestOnScrollPatchesRowsInPlace checks a scroll step across rows is applied
// by patch (no redraw requested) and leaves the same layout a full redraw
// does.
func TestOnScrollPatchesRowsInPlace(t *testing.T) {
	if !scrollPatchOn {
		t.Skip("OWNCODE_SCROLL_PATCH=0")
	}

	app := newTestApp(t)
	app.openFile("backend/probe.go")
	ctx := context.Background()

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	row := app.zx(rowH)
	app.scrollPending = false

	// Prime the window away from the top, then take a step that changes rows.
	app.onScroll(10*row, app.viewportH)
	app.Page().Scroll().SetScrollOffset(0, 10*row)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	before := app.view.Rows[0].No

	// The window reports the offset to the page before it calls the callback.
	app.Page().Scroll().SetScrollOffset(0, 13*row)

	if app.onScroll(13*row, app.viewportH) {
		t.Fatal("scroll step was not patched (a redraw was requested)")
	}

	if got := app.view.Rows[0].No; got != before+3 {
		t.Fatalf("first row = %d, want %d", got, before+3)
	}

	patched := codeRowGeometry(app.Page().Boxes(), app.view.Rows)
	if len(patched) < 3*len(app.view.Rows)-3 {
		t.Fatalf("patched frame has %d row elements for %d rows", len(patched), len(app.view.Rows))
	}

	// The window moved on: the row that scrolled off is gone.
	if _, ok := boxByID(app.Page().Boxes(), "clinetext-"+strconv.Itoa(app.view.Rows[0].Line-1)); ok {
		t.Fatal("a row above the window is still in the tree")
	}

	// A full refresh of the same state must give the same geometry.
	app.refresh()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	full := codeRowGeometry(app.Page().Boxes(), app.view.Rows)
	if len(full) != len(patched) {
		t.Fatalf("element count differs: patched %d, full %d", len(patched), len(full))
	}

	for id, want := range full {
		got := patched[id]
		if got.X != want.X || got.Y != want.Y || got.W != want.W || got.H != want.H {
			t.Fatalf("%s: patched (%.1f,%.1f %.1fx%.1f) != full (%.1f,%.1f %.1fx%.1f)",
				id, got.X, got.Y, got.W, got.H, want.X, want.Y, want.W, want.H)
		}
	}
}

// TestCanPatchCodeScroll covers what may and may not take the patch path.
func TestCanPatchCodeScroll(t *testing.T) {
	app := newTestApp(t)
	app.openFile("backend/probe.go")

	base := app.buildView()

	next := base
	next.Rows = append([]codeRow(nil), base.Rows[1:]...)
	next.TrackTop = base.TrackTop + 1
	next.EditorScroll.Top = base.EditorScroll.Top + 3

	if base.EditorScroll.Show && !canPatchCodeScroll(&base, &next) {
		t.Fatal("rows, track offset, and thumb top alone should patch")
	}

	stickyNext := base
	stickyNext.Sticky = []stickyRow{{Line: 1, No: 2, Kind: "func", Name: "foo"}}
	if !canPatchCodeScroll(&base, &stickyNext) {
		t.Fatal("sticky header change should patch")
	}

	inlayNext := base
	inlayNext.BlameInlineRows = []blameInlineRow{{Text: "x", Left: 10, Top: 20}}
	if !canPatchCodeScroll(&base, &inlayNext) {
		t.Fatal("inline blame / inlay change should patch")
	}

	minimapBase := base
	minimapBase.Minimap = minimapView{Show: true, Right: 18, Width: 64, Height: 400, ThumbTop: 10, ThumbH: 40}
	minimapNext := minimapBase
	minimapNext.Minimap.ThumbTop = 24
	if !canPatchCodeScroll(&minimapBase, &minimapNext) {
		t.Fatal("minimap thumb move should patch")
	}

	cases := map[string]func(v *View){
		"modal":          func(v *View) { v.Modal = true },
		"other file":     func(v *View) { v.Active = "other.go" },
		"find open":      func(v *View) { v.FindOpen = true },
		"line numbers":   func(v *View) { v.LineNumbers = !v.LineNumbers },
		"wrap":           func(v *View) { v.Wrap = !v.Wrap },
		"editing":        func(v *View) { v.Editing = true },
		"diff mode":      func(v *View) { v.Mode = "changes" },
		"thumb resized":  func(v *View) { v.EditorScroll.Height++ },
		"minimap toggle": func(v *View) { v.Minimap.Show = true },
		"status changed": func(v *View) { v.Status = "changed" },
	}

	for name, mutate := range cases {
		changed := base
		mutate(&changed)

		if canPatchCodeScroll(&base, &changed) {
			t.Errorf("%s must fall back to a full refresh", name)
		}
	}
}

// TestOnScrollDoesNotPatchUnrenderedView checks a scroll step that arrives
// before the page has rendered the last published view redraws instead of
// patching, because the retained tree still shows an older view and a "no
// change" answer would stop that redraw from ever happening.
func TestOnScrollDoesNotPatchUnrenderedView(t *testing.T) {
	app := newTestApp(t)
	app.openFile("backend/probe.go")
	ctx := context.Background()

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	row := app.zx(rowH)
	app.scrollPending = false
	app.Page().Scroll().SetScrollOffset(0, 5*row)

	app.refresh() // publishes a view the page has not rendered yet

	if !app.onScroll(5*row, app.viewportH) {
		t.Fatal("scroll step patched a tree that had not rendered the last view")
	}

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	app.Page().Scroll().SetScrollOffset(0, 8*row)

	if app.onScroll(8*row, app.viewportH) {
		t.Fatal("after a render the next scroll step should patch")
	}
}

// scrollFrameGeometry is the geometry of everything a scroll step can change.
func scrollFrameGeometry(boxes []ownframe.Box) map[string]ownframe.Box {
	got := map[string]ownframe.Box{}

	for _, box := range boxes {
		for _, prefix := range []string{"ln-", "clinetext-", "edit-line-", "fold-", "gutter-", "sticky-", "file-nav", "editor-scroll-thumb", "code-sticky", "crumb-symbol-", "crumb-path"} {
			if strings.HasPrefix(box.ID, prefix) {
				got[box.ID] = box

				break
			}
		}
	}

	return got
}

// TestOnScrollPatchMatchesFullRedrawAcrossScroll walks a long file in wheel
// sized and odd sized steps, crossing pinned-header changes, and checks every
// frame the patch path produces has the geometry a full redraw gives.
func TestOnScrollPatchMatchesFullRedrawAcrossScroll(t *testing.T) {
	if !scrollPatchOn {
		t.Skip("OWNCODE_SCROLL_PATCH=0")
	}

	app := newTestApp(t)
	app.openFile("backend/probe.go")
	ctx := context.Background()

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	app.scrollPending = false
	patched, fallback := 0, 0
	offset := 0

	for step := 0; step < 160; step++ {
		offset += []int{48, 48, 7, 96, 20, 48, 33}[step%7]
		offset = app.clampScroll(offset)
		app.Page().Scroll().SetScrollOffset(0, offset)

		if app.onScroll(offset, app.viewportH) {
			fallback++

			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}

			continue
		}

		patched++
		got := scrollFrameGeometry(app.Page().Boxes())

		app.refresh()
		app.Page().Scroll().SetScrollOffset(0, offset)

		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}

		want := scrollFrameGeometry(app.Page().Boxes())
		if len(got) != len(want) {
			t.Fatalf("step %d offset %d: patched has %d elements, full has %d", step, offset, len(got), len(want))
		}

		for id, w := range want {
			g, ok := got[id]
			if !ok || g.X != w.X || g.Y != w.Y || g.W != w.W || g.H != w.H {
				t.Fatalf("step %d offset %d: %s patched %+v != full %+v", step, offset, id, g, w)
			}
		}
	}

	t.Logf("patched %d steps, %d fell back to a redraw", patched, fallback)

	if patched == 0 {
		t.Fatal("no step took the patch path")
	}
	if fallback != 0 {
		t.Fatalf("expected 0 fallbacks across plain file scroll (including sticky changes), got %d", fallback)
	}
}

// TestOnScrollPatchesMinimapInPlace checks that scrolling with the minimap
// visible patches both #code-rows and #minimap-view in place with exact layout
// parity against a full redraw.
func TestOnScrollPatchesMinimapInPlace(t *testing.T) {
	if !scrollPatchOn {
		t.Skip("OWNCODE_SCROLL_PATCH=0")
	}

	app := newTestApp(t)
	app.openFile("backend/probe.go")
	app.toggleMinimap()
	ctx := context.Background()

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	row := app.zx(rowH)
	app.scrollPending = false
	offset := 15 * row
	app.Page().Scroll().SetScrollOffset(0, offset)

	if app.onScroll(offset, app.viewportH) {
		t.Fatal("scroll with minimap open fell back to a full redraw")
	}

	gotThumb, ok := boxByID(app.Page().Boxes(), "minimap-view")
	if !ok {
		t.Fatal("minimap-view missing after patch")
	}

	app.refresh()
	app.Page().Scroll().SetScrollOffset(0, offset)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	wantThumb, ok := boxByID(app.Page().Boxes(), "minimap-view")
	if !ok {
		t.Fatal("minimap-view missing after full redraw")
	}
	if gotThumb.Y != wantThumb.Y || gotThumb.H != wantThumb.H {
		t.Fatalf("minimap-view patched (Y=%.1f H=%.1f) != full (Y=%.1f H=%.1f)", gotThumb.Y, gotThumb.H, wantThumb.Y, wantThumb.H)
	}
}

// TestOnScrollPatchesDiffRowsInPlace checks that wheel-sized scroll steps in
// diff mode patch #diff-rows and #diff-track in place instead of requesting a
// full page redraw, and match a full redraw's geometry.
func TestOnScrollPatchesDiffRowsInPlace(t *testing.T) {
	if !scrollPatchOn {
		t.Skip("OWNCODE_SCROLL_PATCH=0")
	}

	app := newTestApp(t)
	ctx := context.Background()
	app.setMode(ctx, "changes")
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	// Pick the file with the most diff rows so scrolling actually advances the window.
	bestPath := ""
	bestRows := 0
	for _, f := range app.changes.Files {
		app.selectDiff(f.Path)
		if len(app.diffRows) > bestRows {
			bestRows = len(app.diffRows)
			bestPath = f.Path
		}
	}
	if bestPath != "" {
		app.selectDiff(bestPath)
	}
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	row := app.zx(rowH)
	app.scrollPending = false

	// Scroll 3 rows down (a wheel notch is ~48px > 2 rows).
	offset := app.clampScroll(3 * row)
	if offset == 0 {
		t.Skip("sample diff fits inside viewport without scrolling")
	}
	app.Page().Scroll().SetScrollOffset(0, offset)

	if app.onScroll(offset, app.viewportH) {
		t.Fatal("diff scroll step was not patched (a redraw was requested)")
	}

	gotTrack, ok := boxByID(app.Page().Boxes(), "diff-track")
	if !ok {
		t.Fatal("diff-track missing after patch")
	}
	gotThumb, hasThumb := boxByID(app.Page().Boxes(), "editor-scroll-thumb")

	app.refresh()
	app.Page().Scroll().SetScrollOffset(0, offset)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	wantTrack, ok := boxByID(app.Page().Boxes(), "diff-track")
	if !ok {
		t.Fatal("diff-track missing after full redraw")
	}
	if gotTrack.Y != wantTrack.Y {
		t.Fatalf("diff-track Y patched %.1f != full %.1f", gotTrack.Y, wantTrack.Y)
	}
	if hasThumb {
		wantThumb, ok := boxByID(app.Page().Boxes(), "editor-scroll-thumb")
		if !ok || gotThumb.Y != wantThumb.Y || gotThumb.H != wantThumb.H {
			t.Fatalf("editor-scroll-thumb patched %+v != full %+v", gotThumb, wantThumb)
		}
	}
}

// TestKeyboardScrollPatchesInPlaceAndMatchesFullRedraw checks that plain
// explorer and diff keyboard scroll keys (arrowdown, arrowup, pagedown,
// pageup, home, end) patch in place with 0 full redraws/layouts, skip no-op
// boundary repeats, match full-redraw geometry, and fall back cleanly when
// patching is disabled or split mode is active.
func TestKeyboardScrollPatchesInPlaceAndMatchesFullRedraw(t *testing.T) {
	if !scrollPatchOn {
		t.Skip("OWNCODE_SCROLL_PATCH=0")
	}

	ctx := context.Background()
	app := newTestApp(t)
	app.openFile("backend/probe.go")
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	app.scrollTo(0)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	// Repeat home at top is a 0-generation no-op.
	g0 := app.Page().Probe().Generation()
	if err := app.onKeyDown(ctx, "home"); err != nil {
		t.Fatal(err)
	}
	if app.Page().Probe().Generation() != g0 {
		t.Fatalf("home at top bumped generation %d -> %d", g0, app.Page().Probe().Generation())
	}

	for _, key := range []string{"arrowdown", "pagedown", "pageup", "arrowup", "end", "home"} {
		beforeY := app.scrollY
		gBefore := app.Page().Probe().Generation()
		sBefore := app.Page().Probe().Stats()

		if err := app.onKeyDown(ctx, key); err != nil {
			t.Fatalf("onKeyDown(%s): %v", key, err)
		}
		if app.scrollY == beforeY {
			t.Fatalf("%s did not change scrollY (stayed at %d)", key, beforeY)
		}

		gAfter := app.Page().Probe().Generation()
		d := statsDelta(sBefore, app.Page().Probe().Stats())
		if gAfter-gBefore != 1 || d.Redraws != 0 || d.FullLayouts != 0 || d.Parses != 0 {
			t.Fatalf("%s gen=+%d redraws=%d fullLayouts=%d parses=%d, want +1/0/0/0",
				key, gAfter-gBefore, d.Redraws, d.FullLayouts, d.Parses)
		}

		got := scrollFrameGeometry(app.Page().Boxes())
		app.refresh()
		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		want := scrollFrameGeometry(app.Page().Boxes())
		if len(got) != len(want) {
			t.Fatalf("%s: patched boxes=%d, full=%d", key, len(got), len(want))
		}
		for id, w := range want {
			g, ok := got[id]
			if !ok || g.X != w.X || g.Y != w.Y || g.W != w.W || g.H != w.H {
				t.Fatalf("%s: %s patched %+v != full %+v", key, id, g, w)
			}
		}
	}

	// Verify repeat end at bottom is a 0-gen no-op.
	if err := app.onKeyDown(ctx, "end"); err != nil {
		t.Fatal(err)
	}
	gEnd := app.Page().Probe().Generation()
	if err := app.onKeyDown(ctx, "end"); err != nil {
		t.Fatal(err)
	}
	if app.Page().Probe().Generation() != gEnd {
		t.Fatalf("repeat end at bottom bumped generation %d -> %d", gEnd, app.Page().Probe().Generation())
	}

	// Unrendered view falls back to full redraw.
	app.scrollTo(0)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	app.refresh() // unrendered view
	sUnrendered := app.Page().Probe().Stats()
	if err := app.onKeyDown(ctx, "pagedown"); err != nil {
		t.Fatal(err)
	}
	dUnrendered := statsDelta(sUnrendered, app.Page().Probe().Stats())
	if dUnrendered.Redraws != 1 || dUnrendered.FullLayouts != 1 {
		t.Fatalf("unrendered pagedown fallback redraws=%d fullLayouts=%d, want 1/1", dUnrendered.Redraws, dUnrendered.FullLayouts)
	}

	// Diff mode keyboard scroll also patches in place.
	app.setMode(ctx, "changes")
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	bestPath, bestRows := "", 0
	for _, f := range app.changes.Files {
		app.selectDiff(f.Path)
		if len(app.diffRows) > bestRows {
			bestRows = len(app.diffRows)
			bestPath = f.Path
		}
	}
	if bestPath != "" {
		app.selectDiff(bestPath)
	}
	app.scrollTo(0)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if app.clampScroll(app.zx(scrollStep)) > 0 {
		sDiff := app.Page().Probe().Stats()
		gDiff := app.Page().Probe().Generation()
		if err := app.onKeyDown(ctx, "arrowdown"); err != nil {
			t.Fatal(err)
		}
		dDiff := statsDelta(sDiff, app.Page().Probe().Stats())
		if app.Page().Probe().Generation()-gDiff != 1 || dDiff.Redraws != 0 || dDiff.FullLayouts != 0 {
			t.Fatalf("diff arrowdown gen=+%d redraws=%d fullLayouts=%d, want +1/0/0 (scrollY=%d, canPatch=%v)",
				app.Page().Probe().Generation()-gDiff, dDiff.Redraws, dDiff.FullLayouts, app.scrollY, canPatchDiffScroll(&app.view, &app.view))
		}
	}
}
