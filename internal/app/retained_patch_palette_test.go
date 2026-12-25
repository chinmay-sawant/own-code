package app

import (
	"bytes"
	"context"
	"image/png"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

func TestPaletteMovePatchesListInPlace(t *testing.T) {
	if !scrollPatchOn {
		t.Skip("OWNCODE_SCROLL_PATCH=0")
	}

	app := newTestApp(t)
	ctx := context.Background()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	if err := app.onClick(ctx, ownframe.Box{Action: "palette-open"}); err != nil {
		t.Fatal(err)
	}
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	if len(app.view.Palette.Rows) < 2 {
		t.Fatalf("expected >= 2 palette rows, got %d", len(app.view.Palette.Rows))
	}

	if !app.movePalettePatched(ctx, 1) {
		t.Fatal("movePalettePatched fell back to a full redraw")
	}

	if app.paletteIndex != 1 {
		t.Fatalf("paletteIndex = %d, want 1", app.paletteIndex)
	}
	if app.viewUnrendered {
		t.Fatal("viewUnrendered should stay false after an in-place patch")
	}

	gotList, ok := boxByID(app.Page().Boxes(), "palette-list")
	if !ok {
		t.Fatal("palette-list missing after patch")
	}
	gotFoot, ok := boxByID(app.Page().Boxes(), "palette-foot")
	if !ok {
		t.Fatal("palette-foot missing after patch")
	}

	// Compare against a full redraw of the same state.
	app.refresh()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	wantList, _ := boxByID(app.Page().Boxes(), "palette-list")
	wantFoot, _ := boxByID(app.Page().Boxes(), "palette-foot")
	if gotList.X != wantList.X || gotList.Y != wantList.Y || gotList.W != wantList.W || gotList.H != wantList.H {
		t.Fatalf("palette-list patched %+v != full %+v", gotList, wantList)
	}
	if gotFoot.X != wantFoot.X || gotFoot.Y != wantFoot.Y || gotFoot.W != wantFoot.W || gotFoot.H != wantFoot.H {
		t.Fatalf("palette-foot patched %+v != full %+v", gotFoot, wantFoot)
	}
}

func TestPaletteScrollingMovePatchMatchesFullRedraw(t *testing.T) {
	if !scrollPatchOn {
		t.Skip("OWNCODE_SCROLL_PATCH=0")
	}

	app := openCommandPalette(t, 1280, 720)
	ctx := context.Background()
	for app.palScroll.Offset == 0 {
		if !app.movePalettePatched(ctx, 1) {
			t.Fatal("movePalettePatched fell back to a full redraw")
		}
	}
	got := app.Page().Probe().PNG()
	gotBoxes := app.Page().Boxes()

	redrawPalette(t, app)
	// Paint op ids are renumbered by a patch, so compare what each box is.
	wantBoxes := app.Page().Boxes()
	if len(gotBoxes) != len(wantBoxes) {
		t.Fatalf("patched %d boxes, full redraw %d", len(gotBoxes), len(wantBoxes))
	}
	for i, want := range wantBoxes {
		got := gotBoxes[i]
		if got.ID != want.ID || got.Action != want.Action || got.X != want.X || got.Y != want.Y || got.W != want.W || got.H != want.H {
			t.Fatalf("box %d patched %q %v,%v %vx%v != full %q %v,%v %vx%v", i, got.ID, got.X, got.Y, got.W, got.H, want.ID, want.X, want.Y, want.W, want.H)
		}
	}
	// Compare from the list down: the caret in the search box above it may
	// differ between the two frames.
	list := mustBox(t, app, "palette-list")
	gotImage, err := png.Decode(bytes.NewReader(got))
	if err != nil {
		t.Fatal(err)
	}
	wantImage, err := png.Decode(bytes.NewReader(app.Page().Probe().PNG()))
	if err != nil {
		t.Fatal(err)
	}
	for y := int(list.Y); y < wantImage.Bounds().Dy(); y++ {
		for x := range wantImage.Bounds().Dx() {
			if gotImage.At(x, y) != wantImage.At(x, y) {
				t.Fatalf("patched frame differs from a full redraw at %d,%d", x, y)
			}
		}
	}
}

func TestPaletteChangePatchesWhenRowCountUnchanged(t *testing.T) {
	if !scrollPatchOn {
		t.Skip("OWNCODE_SCROLL_PATCH=0")
	}

	app := newTestApp(t)
	ctx := context.Background()
	if err := app.onClick(ctx, ownframe.Box{Action: "palette-open"}); err != nil {
		t.Fatal(err)
	}
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	// Type a query that yields 0 rows, redraw once to settle into empty state,
	// then refine to another 0-row query and verify it patches without SetData.
	app.view.PaletteQuery = "zzzz_no_match_1"
	if err := app.onChange(ctx, ownframe.Box{ID: "palette"}); err != nil {
		t.Fatal(err)
	}
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	app.view.PaletteQuery = "zzzz_no_match_2"
	if err := app.onChange(ctx, ownframe.Box{ID: "palette"}); err != nil {
		t.Fatal(err)
	}
	if app.viewUnrendered {
		t.Fatal("same-count palette query fell back to publishView instead of patching in place")
	}
}

func TestSidebarModeSwitchSkipsNoOpRedraw(t *testing.T) {
	app := newTestApp(t)
	ctx := context.Background()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	// Already in explorer mode: pressing "1" should be a no-op (0 redraws).
	gen := app.Page().Probe().Generation()
	if err := app.onKeyDown(ctx, "1"); err != nil {
		t.Fatal(err)
	}
	if got := app.Page().Probe().Generation(); got != gen {
		t.Fatalf("pressing 1 while already in explorer redrew: gen %d -> %d", gen, got)
	}

	// Switching to changes mode ("2") should do exactly 1 redraw and not leave
	// scrollPending set when already at scroll 0.
	if err := app.onKeyDown(ctx, "2"); err != nil {
		t.Fatal(err)
	}
	if got := app.Page().Probe().Generation(); got != gen+1 {
		t.Fatalf("switching to changes did %d redraws, want 1", got-gen)
	}
	if app.scrollPending {
		t.Fatal("scrollPending set even though scroll was already at 0")
	}
}
