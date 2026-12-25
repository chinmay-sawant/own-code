package app

import (
	"context"
	"strings"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

// A label sized to its text must not clip it: the clip has to reach the end of
// the run the display list paints.
func TestShortLabelsAreNotClipped(t *testing.T) {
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

		painted := (op.X + op.W) * scale
		if right := (cx + cw) * scale; right < painted-0.1 {
			t.Errorf("%q: clip ends at %.1f, glyphs reach %.1f", op.Text, right, painted)
		}
	}

	if hunks == 0 || shells == 0 {
		t.Fatalf("text ops: %d hunk headers, %d shell names", hunks, shells)
	}
}
