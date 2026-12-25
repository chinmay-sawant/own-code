package app

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/chinmay-sawant/ownframe"
)

// The painter lays glyphs out at the font size rounded up, while layout
// measures the true size. A clipped monospace label at 9.5px paints at the
// 10px advance, so its clip needs room for that.
func TestShortLabelsLeaveRoomForPaintedGlyphs(t *testing.T) {
	const paintedAdvance = 10 * 0.6

	app := newTestApp(t)
	app.mode = "changes"
	app.selectDiff("web/theme.css")

	if err := app.onClick(context.Background(), ownframe.Box{Action: "terminal-toggle"}); err != nil {
		t.Fatal(err)
	}

	app.scrollY = 0 // the hunk header is the first row
	app.refresh()

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	display := app.Page().Probe().Display()
	scale := display.PixelPerPoint

	if scale == 0 {
		scale = 96.0 / 72.0
	}

	hunks, shells := 0, 0

	for i := range display.Ops {
		op := &display.Ops[i]

		switch {
		case strings.HasPrefix(op.Text, "@@ "):
			hunks++
		case op.Text == app.view.Terminal.Shell:
			shells++
		default:
			continue
		}

		cx, _, cw, _, ok := op.OverflowClip()
		if !ok {
			continue
		}

		painted := op.X*scale + paintedAdvance*float64(utf8.RuneCountInString(op.Text))
		if right := (cx + cw) * scale; right < painted {
			t.Errorf("%q: clip ends at %.1f, glyphs reach %.1f", op.Text, right, painted)
		}
	}

	if hunks == 0 || shells == 0 {
		t.Fatalf("text ops: %d hunk headers, %d shell names", hunks, shells)
	}
}
