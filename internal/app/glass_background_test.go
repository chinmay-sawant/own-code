package app

import (
	"context"
	"testing"
)

// A Glass gradient that tiles into the border gets its edge tiles cropped, and
// the engine decodes and re-encodes the PNG for each one on every layout, which
// made each Glass redraw (a discard draws several) twice as slow.
func TestGlassGradientsPaintWithoutEdgeTiles(t *testing.T) {
	for _, theme := range []string{"glass", "glass-light"} {
		a := newTestApp(t)
		if err := a.chooseTheme(theme); err != nil {
			t.Fatal(err)
		}

		if err := a.Page().Redraw(context.Background()); err != nil {
			t.Fatal(err)
		}

		backgrounds := 0

		for _, op := range a.Page().Probe().Display().Ops {
			if !op.IsBackground || len(op.Image) == 0 {
				continue
			}

			backgrounds++

			// 1.5pt is wider than any border and thinner than any surface.
			if op.W < 1.5 || op.H < 1.5 {
				t.Fatalf("%s: a gradient tile covers only a border: %.2fx%.2f at %.1f,%.1f", theme, op.W, op.H, op.X, op.Y)
			}
		}

		if backgrounds == 0 {
			t.Fatalf("%s: no gradient background was painted", theme)
		}
	}
}
