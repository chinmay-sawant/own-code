package app

import (
	"bytes"
	"context"
	"image/png"
	"testing"
)

func TestThemeRowHoverKeepsLabel(t *testing.T) {
	a := newTestApp(t)
	ctx := context.Background()
	a.page.SetSize(1100, 800)
	if err := a.chooseTheme("glass"); err != nil {
		t.Fatal(err)
	}
	clickID(t, a, "act-settings")
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	panel, ok := boxByID(a.page.Boxes(), "settings-panel")
	if !ok {
		t.Fatal("no settings panel")
	}
	scrollSettingsInto(t, a, "theme-midnight", panel)

	assertThemeRowLabelVisible(t, a, "theme-midnight", "before hover")

	box, ok := boxByID(a.page.Boxes(), "theme-midnight")
	if !ok {
		t.Fatal("no midnight row")
	}
	if err := a.page.Edit().Hover(ctx, box.X+box.W/2, box.Y+box.H/2); err != nil {
		t.Fatal(err)
	}
	stats := a.page.Probe().Stats()
	if stats.HoverPatchErrors != 0 || len(stats.HoverPatchFailures) != 0 {
		t.Fatalf("hover patch failed: errors=%d failures=%v", stats.HoverPatchErrors, stats.HoverPatchFailures)
	}
	assertThemeRowLabelVisible(t, a, "theme-midnight", "on hover")

	if err := a.page.Edit().Hover(ctx, 2, 2); err != nil {
		t.Fatal(err)
	}
	assertThemeRowLabelVisible(t, a, "theme-midnight", "after leave")
}

func assertThemeRowLabelVisible(t *testing.T, a *App, id, phase string) {
	t.Helper()
	d := a.page.Probe().Display()
	if d == nil {
		t.Fatalf("%s: nil display", phase)
	}
	var sawName, sawDesc bool
	for i := range d.Ops {
		op := &d.Ops[i]
		if op.W <= 0 || op.H <= 0 {
			continue
		}
		switch op.Text {
		case "Midnight":
			sawName = true
		case "The original Code Review dark theme":
			sawDesc = true
		}
	}
	if !sawName || !sawDesc {
		t.Fatalf("%s: missing Midnight row text ops (name=%v desc=%v)", phase, sawName, sawDesc)
	}

	box, ok := boxByID(a.page.Boxes(), id)
	if !ok {
		t.Fatalf("%s: missing box %s", phase, id)
	}
	img, err := png.Decode(bytes.NewReader(a.page.Probe().PNG()))
	if err != nil {
		t.Fatalf("%s: decode png: %v", phase, err)
	}
	light := 0
	x0, y0 := int(box.X), int(box.Y)
	x1, y1 := int(box.X+box.W), int(box.Y+box.H)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			if r>>8 > 160 && g>>8 > 160 && b>>8 > 160 {
				light++
			}
		}
	}
	if light == 0 {
		t.Fatalf("%s: expected visible light label pixels in %s row (%d,%d %dx%d)", phase, id, x0, y0, x1-x0, y1-y0)
	}
}
