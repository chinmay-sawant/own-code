package app

import (
	"context"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

func openCommandPalette(t *testing.T, width, height int) *App {
	t.Helper()

	app := newTestApp(t)
	ctx := context.Background()
	app.Page().SetSize(width, height)
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.onClick(ctx, ownframe.Box{Action: "palette-open"}); err != nil {
		t.Fatal(err)
	}
	app.paletteQuery = ">"
	redrawPalette(t, app)

	return app
}

func redrawPalette(t *testing.T, app *App) {
	t.Helper()

	app.refresh()
	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func mustBox(t *testing.T, app *App, id string) ownframe.Box {
	t.Helper()

	box, ok := boxByID(app.Page().Boxes(), id)
	if !ok {
		t.Fatalf("no box %q", id)
	}

	return box
}

// requirePaletteFits checks the panel, its footer and the highlighted row.
func requirePaletteFits(t *testing.T, app *App, height int) {
	t.Helper()

	panel := mustBox(t, app, "palette-panel")
	foot := mustBox(t, app, "palette-foot")
	list := mustBox(t, app, "palette-list")
	if width := float64(app.Page().Boxes()[0].W); panel.X < 0 || panel.X+panel.W > width {
		t.Fatalf("panel %.1f..%.1f outside the %.0f wide window", panel.X, panel.X+panel.W, width)
	}
	if panel.Y+panel.H > float64(height) {
		t.Fatalf("panel bottom %.1f past the %d window", panel.Y+panel.H, height)
	}
	if foot.H < 1 || foot.Y+foot.H > panel.Y+panel.H {
		t.Fatalf("footer %+v not inside panel %+v", foot, panel)
	}
	rows := app.paletteRows()
	row := mustBox(t, app, "palette-cmd-"+rows[app.paletteIndex].Cmd)
	if row.Y < list.Y || row.Y+row.H > list.Y+list.H {
		t.Fatalf("selected row %d %+v outside list %+v", app.paletteIndex, row, list)
	}
}

func TestPaletteCommandListFitsAndFollowsSelection(t *testing.T) {
	for _, size := range []struct {
		name          string
		width, height int
		zoomIns       int
	}{
		{"1400x900", 1400, 900, 0},
		{"1280x720", 1280, 720, 0},
		{"zoomed", 1280, 720, 4},
		{"small", 800, 540, 0},
	} {
		t.Run(size.name, func(t *testing.T) {
			app := openCommandPalette(t, size.width, size.height)
			for range size.zoomIns {
				if err := app.zoomIn(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			redrawPalette(t, app)
			if !app.view.Palette.Scroll {
				t.Fatal("command list does not scroll")
			}
			requirePaletteFits(t, app, size.height)

			count := len(app.paletteRows())
			for _, delta := range []int{1, -1} {
				for range count {
					if !app.movePalettePatched(context.Background(), delta) {
						if err := app.Page().Redraw(context.Background()); err != nil {
							t.Fatal(err)
						}
					}
					requirePaletteFits(t, app, size.height)
				}
			}
			if app.paletteIndex != 0 || app.palScroll.Offset != 0 {
				t.Fatalf("back at top: index %d offset %d", app.paletteIndex, app.palScroll.Offset)
			}
		})
	}
}

func TestPaletteCommandHeadings(t *testing.T) {
	app := openCommandPalette(t, 1400, 900)
	app.notePaletteCommand(paletteCmdBlame)
	redrawPalette(t, app)

	var heads []string
	seen := map[string]bool{}
	group := ""
	for _, row := range app.paletteItems(app.paletteRows()) {
		if row.Head != "" {
			if seen[row.Head] {
				t.Fatalf("heading %q repeats", row.Head)
			}
			seen[row.Head] = true
			group = row.Head
			heads = append(heads, row.Head)
		} else if paletteGroupOf(row) != group {
			t.Fatalf("%q sits under %q", row.Name, group)
		}
	}
	if len(heads) < 3 || heads[0] != paletteGroupRecent {
		t.Fatalf("headings = %v", heads)
	}
	if app.view.Palette.Rows[0].Head != paletteGroupRecent || app.view.Palette.Count != len(app.paletteRows()) {
		t.Fatalf("view starts %+v, count %d", app.view.Palette.Rows[0], app.view.Palette.Count)
	}

	// A heading is not a control: clicking it keeps the palette and the choice.
	list := mustBox(t, app, "palette-list")
	if err := app.Page().Click(context.Background(), list.X+list.W/2, list.Y+15); err != nil {
		t.Fatal(err)
	}
	if !app.paletteOpen || app.paletteIndex != 0 {
		t.Fatalf("heading click: open %v index %d", app.paletteOpen, app.paletteIndex)
	}

	app.paletteQuery = ">git"
	redrawPalette(t, app)
	for _, row := range app.view.Palette.Rows {
		if row.Head != "" {
			t.Fatalf("typed query has heading %q", row.Head)
		}
	}
}

func TestPaletteCommandWheelDragAndQueryReset(t *testing.T) {
	app := openCommandPalette(t, 1280, 720)
	ctx := context.Background()
	list := mustBox(t, app, "palette-list")

	for range 4 {
		handled, err := app.onWheel(ctx, list.X+list.W/2, list.Y+list.H/2, 0, -1)
		if err != nil || !handled {
			t.Fatalf("wheel handled %v, err %v", handled, err)
		}
		requirePaletteFits(t, app, 720)
	}
	wheeled := app.palScroll.Offset
	if wheeled == 0 {
		t.Fatal("wheel did not scroll")
	}

	thumb := mustBox(t, app, "pal-thumb")
	if ok, err := app.onDragStart(ctx, thumb); err != nil || !ok {
		t.Fatalf("thumb drag start %v, err %v", ok, err)
	}
	if err := app.onDragMove(ctx, 0, 2000); err != nil {
		t.Fatal(err)
	}
	if app.palScroll.Offset <= wheeled {
		t.Fatalf("drag offset %d, wheel left %d", app.palScroll.Offset, wheeled)
	}
	requirePaletteFits(t, app, 720)

	app.paletteQuery = "> "
	redrawPalette(t, app)
	app.paletteQuery = ">"
	app.paletteIndex = 0
	redrawPalette(t, app)
	if app.palScroll.Offset != 0 {
		t.Fatalf("new query keeps offset %d", app.palScroll.Offset)
	}
}

func TestPaletteEnterAndClickRunTheShownRow(t *testing.T) {
	for _, how := range []string{"enter", "click"} {
		t.Run(how, func(t *testing.T) {
			app := openCommandPalette(t, 1280, 720)
			ctx := context.Background()
			target := -1
			for i, row := range app.paletteRows() {
				if row.Cmd == paletteCmdMinimap {
					target = i
				}
			}
			if target < 0 {
				t.Fatal("no minimap command")
			}
			app.movePalette(target)
			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}
			requirePaletteFits(t, app, 720)

			var err error
			if how == "enter" {
				err = app.onSubmit(ctx)
			} else {
				row := mustBox(t, app, "palette-cmd-"+paletteCmdMinimap)
				err = app.Page().Click(ctx, row.X+row.W/2, row.Y+row.H/2)
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(app.palx.recent) == 0 || app.palx.recent[0] != paletteCmdMinimap {
				t.Fatalf("ran %v, want %s", app.palx.recent, paletteCmdMinimap)
			}
		})
	}
}

// The search panel shares .palette, whose zoom rule centres with a negative
// margin; both panels must stay centred when zoomed.
func TestZoomedPalettePanelsStayCentred(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)
	if err := app.setZoom(ctx, 1.25); err != nil {
		t.Fatal(err)
	}

	for _, id := range []string{"palette-panel", "search-panel"} {
		app.paletteOpen, app.searchOpen = id == "palette-panel", id == "search-panel"
		app.refresh()
		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}

		box, ok := boxByID(app.Page().Boxes(), id)
		pageW, _ := app.Page().Size()
		if left, right := box.X, float64(pageW)-box.X-box.W; !ok || left-right > 2 || right-left > 2 {
			t.Errorf("%s left gap %v, right gap %v", id, left, right)
		}
	}
}
