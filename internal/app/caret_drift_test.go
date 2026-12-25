package app

import (
	"context"
	"math"
	"strings"
	"testing"
)

// The caret is placed by column arithmetic, so its cell must be the painted
// one at every zoom and font size, not the nominal one.
func TestCellWidthMatchesPaintedText(t *testing.T) {
	line := strings.Repeat("m", 80)

	for _, tc := range []struct{ zoom, font float64 }{{1, 12}, {1.1, 12}, {1.5, 12}, {1, 14}} {
		app, _, _ := lspTestApp(t, map[string]string{"a.txt": line + "\n"})
		app.openFile("a.txt")

		if err := app.setFontSize(context.Background(), tc.font); err != nil {
			t.Fatal(err)
		}

		if err := app.setZoom(context.Background(), tc.zoom); err != nil {
			t.Fatal(err)
		}

		app.refresh()

		if err := app.Page().Redraw(context.Background()); err != nil {
			t.Fatal(err)
		}

		display := app.Page().Probe().Display()
		scale := display.PixelPerPoint
		if scale == 0 {
			scale = 96.0 / 72.0
		}

		found := false

		for _, op := range display.Ops {
			if !strings.HasPrefix(op.Text, "mmmm") {
				continue
			}

			found = true
			got, want := app.cellW("editor")*float64(len(op.Text)), op.W*scale

			if math.Abs(got-want) > 1 {
				t.Errorf("zoom %v font %v: %d columns are %.1f px painted, caret math says %.1f", tc.zoom, tc.font, len(op.Text), want, got)
			}
		}

		if !found {
			t.Fatal("the line was not painted")
		}
	}
}
