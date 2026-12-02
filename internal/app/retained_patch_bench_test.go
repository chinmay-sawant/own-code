package app

import (
	"context"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

func BenchmarkCodeScrollStep(b *testing.B) {
	app := newBenchApp(b)
	ctx := context.Background()
	app.openFile("backend/probe.go")
	if err := app.Page().Redraw(ctx); err != nil {
		b.Fatal(err)
	}
	app.scrollPending = false

	maxScroll := app.clampScroll(100000)
	if maxScroll <= 0 {
		b.Fatal("expected scrollable file")
	}

	offset := 0
	redraws := 0
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		offset += 48
		if offset > maxScroll {
			offset = 0
		}
		app.Page().Scroll().SetScrollOffset(0, offset)
		if app.onScroll(offset, app.viewportH) {
			redraws++
			if err := app.Page().Redraw(ctx); err != nil {
				b.Fatal(err)
			}
		}
	}

	b.ReportMetric(float64(redraws)/float64(b.N), "redraws/op")
}

func BenchmarkCodeScrollWithMinimapStep(b *testing.B) {
	app := newBenchApp(b)
	ctx := context.Background()
	app.openFile("backend/probe.go")
	app.toggleMinimap()
	if err := app.Page().Redraw(ctx); err != nil {
		b.Fatal(err)
	}
	app.scrollPending = false

	maxScroll := app.clampScroll(100000)
	offset := 0
	redraws := 0
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		offset += 48
		if offset > maxScroll {
			offset = 0
		}
		app.Page().Scroll().SetScrollOffset(0, offset)
		if app.onScroll(offset, app.viewportH) {
			redraws++
			if err := app.Page().Redraw(ctx); err != nil {
				b.Fatal(err)
			}
		}
	}

	b.ReportMetric(float64(redraws)/float64(b.N), "redraws/op")
}

func BenchmarkDiffScrollStep(b *testing.B) {
	app := newBenchApp(b)
	ctx := context.Background()
	app.setMode(ctx, "changes")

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
		b.Fatal(err)
	}
	app.scrollPending = false

	maxScroll := app.clampScroll(100000)
	if maxScroll <= 0 {
		b.Skip("diff fits in viewport")
	}

	offset := 0
	redraws := 0
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		offset += 48
		if offset > maxScroll {
			offset = 0
		}
		app.Page().Scroll().SetScrollOffset(0, offset)
		if app.onScroll(offset, app.viewportH) {
			redraws++
			if err := app.Page().Redraw(ctx); err != nil {
				b.Fatal(err)
			}
		}
	}

	b.ReportMetric(float64(redraws)/float64(b.N), "redraws/op")
}

func BenchmarkPaletteMoveStep(b *testing.B) {
	app := newBenchApp(b)
	ctx := context.Background()
	if err := app.onClick(ctx, ownframe.Box{Action: "palette-open"}); err != nil {
		b.Fatal(err)
	}
	if err := app.Page().Redraw(ctx); err != nil {
		b.Fatal(err)
	}

	redraws := 0
	b.ReportAllocs()
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		delta := 1
		if i%2 == 1 {
			delta = -1
		}
		if !app.movePalettePatched(ctx, delta) {
			redraws++
			if err := app.Page().Redraw(ctx); err != nil {
				b.Fatal(err)
			}
		}
	}

	b.ReportMetric(float64(redraws)/float64(b.N), "redraws/op")
}
