package app

import (
	"context"
	"math"
	"strconv"
	"testing"
)

// The marks inside the gutter must move with the zoom, or the fold arrow ends
// up on top of the line number.
func TestGutterMarksKeepTheirPlaceAtEveryZoom(t *testing.T) {
	ctx := context.Background()

	for _, zoom := range []float64{1, 1.46, 2} {
		app := newTestApp(t)

		if err := app.setZoom(ctx, zoom); err != nil {
			t.Fatal(err)
		}

		app.openFile("backend/server.go")

		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}

		body, ok := app.Page().BoxByID("code-body")
		if !ok {
			t.Fatal("no code body")
		}

		folds := 0

		for _, row := range app.View().Rows {
			if row.No == 0 {
				continue
			}

			if box, ok := app.Page().BoxByID("bp-" + strconv.Itoa(row.No)); ok && math.Abs(box.X-body.X-app.zf(16)) > 1.5 {
				t.Errorf("zoom %v: breakpoint mark at %.1f, want %.1f", zoom, box.X-body.X, app.zf(16))
			}

			if box, ok := app.Page().BoxByID("fold-" + strconv.Itoa(row.Line)); ok {
				folds++

				if math.Abs(box.X-body.X-app.zf(50)) > 1.5 {
					t.Errorf("zoom %v: fold arrow at %.1f, want %.1f", zoom, box.X-body.X, app.zf(50))
				}
			}
		}

		if folds == 0 {
			t.Fatal("no fold arrows to check")
		}
	}
}

func TestBlameEditAreaScalesWithZoom(t *testing.T) {
	app, ctx, _ := newBlameRunsApp(t)

	if err := app.setZoom(ctx, 2); err != nil {
		t.Fatal(err)
	}

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	body, _ := app.Page().BoxByID("code-body")

	box, ok := app.Page().BoxByID("edit-line-0")
	if !ok {
		t.Fatal("no edit area on the first line")
	}

	if want := app.zf(blameEditLeft); math.Abs(box.X-body.X-want) > 1.5 {
		t.Fatalf("edit area starts at %.1f, want %.1f", box.X-body.X, want)
	}
}
