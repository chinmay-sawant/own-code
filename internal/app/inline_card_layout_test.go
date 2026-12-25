package app

import (
	"context"
	"testing"
)

// The file name under the card's title must be drawn whole, and the card must
// grow with the zoom.
func TestInlineCardShowsFileNameAtEveryZoom(t *testing.T) {
	ctx := context.Background()

	for _, zoom := range []float64{1, 1.6} {
		app := newTestApp(t)

		if err := app.setZoom(ctx, zoom); err != nil {
			t.Fatal(err)
		}

		app.openFile("web/theme.css")
		app.showInlineCard(2)

		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}

		card, ok := app.Page().BoxByID("inline-card")
		if !ok {
			t.Fatal("no card")
		}

		if want := float64(app.zx(inlineCardWidth)); card.W < want-1 || card.W > want+1 {
			t.Errorf("zoom %v: card is %.1f wide, want %.1f", zoom, card.W, want)
		}

		display := app.Page().Probe().Display()
		scale := display.PixelPerPoint

		if scale == 0 {
			scale = 96.0 / 72.0
		}

		found := false

		for i := range display.Ops {
			op := &display.Ops[i]
			if op.Text != app.inlineCard.Path || op.Y*scale < card.Y || op.Y*scale > card.Y+card.H || op.X*scale < card.X {
				continue
			}

			found = true

			// Text that is not cut has no clip.
			_, cy, _, ch, clipped := op.OverflowClip()
			if !clipped {
				continue
			}

			if minH := app.zf(9); ch*scale < minH {
				t.Errorf("zoom %v: file name is clipped to %.1fpx at y %.1f, want at least %.1f", zoom, ch*scale, cy*scale, minH)
			}
		}

		if !found {
			t.Errorf("zoom %v: file name is not painted in the card", zoom)
		}
	}
}
