package app

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
)

// Every indentation level gets one thin guide at the left of its cell, and the
// text after the guides stays in its column.
func TestIndentGuideAtEveryLevel(t *testing.T) {
	const tabs = "package a\n\nfunc f() {\n\tif x {\n\t\tif y {\n\t\t\tz()\n\t\t}\n\t}\n}\n"

	for name, text := range map[string]string{"tabs": tabs, "spaces": strings.ReplaceAll(tabs, "\t", "    ")} {
		for _, wrap := range []bool{false, true} {
			for _, zoom := range []float64{1, 1.5} {
				t.Run(fmt.Sprintf("%s wrap=%v zoom=%v", name, wrap, zoom), func(t *testing.T) {
					app, _, _ := lspTestApp(t, map[string]string{"a.go": text})
					app.openFile("a.go")
					app.wrap = wrap
					if err := app.setZoom(context.Background(), zoom); err != nil {
						t.Fatal(err)
					}
					app.refresh()
					checkGuides(t, app, "clinetext-", 3, 5)
				})
			}
		}
	}
}

// checkGuides looks at the line holding "z()", id prefix+line.
func checkGuides(t *testing.T, app *App, prefix string, levels, line int) {
	t.Helper()

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	box, ok := boxByID(app.Page().Boxes(), fmt.Sprint(prefix, line))
	if !ok {
		t.Fatalf("missing line %d", line)
	}

	display := app.Page().Probe().Display()
	scale := display.PixelPerPoint
	if scale == 0 {
		scale = 96.0 / 72.0
	}

	advance := app.cellW("editor")

	middle := box.Y + box.H/2
	origin := math.Inf(1)

	for _, op := range display.Ops {
		if op.Text != "" && math.Abs(op.Y*scale-middle) <= box.H/2 && op.X*scale >= box.X-2 {
			origin = math.Min(origin, op.X*scale)
		}
	}

	var guides []float64

	text := -1.0

	for _, op := range display.Ops {
		if op.Text != "" && math.Abs(op.Y*scale-middle) <= box.H/2 && strings.Contains(op.Text, "z") {
			text = (op.X*scale-origin)/advance + float64(strings.IndexRune(op.Text, 'z'))
		}

		if op.Text == "" && op.Y*scale <= middle && (op.Y+op.H)*scale > middle && math.Abs(op.Alpha-0.10) < 0.005 && math.Abs(op.B*255-190) < 1 {
			// One pixel wide at any zoom the text survives, and as tall as the
			// row, so guides on neighbouring lines meet.
			if w, h := op.W*scale, op.H*scale; w > 1.6 || math.Abs(h-box.H) > 1.5 {
				t.Errorf("guide is %.1f x %.1f px on a %.1f px row", w, h, box.H)
			}

			guides = append(guides, math.Round((op.X*scale-origin)/advance*10)/10)
		}
	}

	want := make([]float64, levels)
	for i := range want {
		want[i] = float64(i * 4)
	}

	slices.Sort(guides)

	if !slices.Equal(guides, want) {
		t.Errorf("guides at columns %v, want %v", guides, want)
	}

	if math.Abs(text-float64(levels*4)) > 0.05 {
		t.Errorf("z() painted at column %.2f, want %d", text, levels*4)
	}
}

// Guides past one box's reach, and widths without shadow rules, still appear.
func TestIndentGuideDeepAndOddWidths(t *testing.T) {
	for _, step := range []int{2, 3, 4, 8} {
		rows := []codeRow{{Segments: []segment{{Text: strings.Repeat(" ", 10*step) + "x", Class: classPlain}}}}
		markIndentGuideRows(rows, step)

		var cols []int

		col := 0

		for _, seg := range rows[0].Segments {
			if at := strings.Index(seg.Class, "indent-guide"); at >= 0 {
				levels := 1
				if _, err := fmt.Sscanf(seg.Class[at:], fmt.Sprintf("indent-guide ig%dx%%d", step), &levels); err != nil {
					levels = 1
				}

				for k := range levels {
					cols = append(cols, col+k*step)
				}
			}

			col += len(seg.Text)
		}

		want := make([]int, 10)
		for i := range want {
			want[i] = i * step
		}

		if !slices.Equal(cols, want) {
			t.Errorf("step %d: guides at %v, want %v", step, cols, want)
		}
	}
}
