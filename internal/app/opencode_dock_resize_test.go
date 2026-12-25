package app

import (
	"bytes"
	"context"
	"image/png"
	"math"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

// TestDockResizeHandlePointerDrag drives the chat handle the way the window
// does: the press is hit-tested by the page, then moved and released.
func TestDockResizeHandlePointerDrag(t *testing.T) {
	for _, zoom := range []float64{1, 1.5, 0.75} {
		a := newRunTestApp(t)
		ctx := context.Background()
		a.Page().SetSize(1600, 900)
		a.openCode.panelOpen = true
		if zoom != 1 {
			if err := a.setZoom(ctx, zoom); err != nil {
				t.Fatal(err)
			}
		}
		redraw := func() (panel, grip ownframe.Box) {
			t.Helper()
			a.refresh()
			if err := a.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}
			panel, ok1 := findBoxID(a.Page().Boxes(), "opencode-panel")
			grip, ok2 := findBoxID(a.Page().Boxes(), openCodeDockGripID)
			if !ok1 || !ok2 {
				t.Fatal("chat panel or its handle is missing")
			}
			return panel, grip
		}
		// The divider is painted without hovering, and hover recolors it.
		pixel := func(x, y float64) [3]uint32 {
			t.Helper()
			img, err := png.Decode(bytes.NewReader(a.Page().Probe().PNG()))
			if err != nil {
				t.Fatal(err)
			}
			r, g, b, _ := img.At(int(x), int(y)).RGBA()
			return [3]uint32{r, g, b}
		}

		panel, grip := redraw()
		if grip.X != panel.X || grip.W < 6 || grip.H != panel.H {
			t.Fatalf("zoom %v: handle %+v is not the full left edge of %+v", zoom, grip, panel)
		}
		if head, ok := findBoxID(a.Page().Boxes(), "opencode-panel-heading"); !ok || head.X < grip.X+grip.W {
			t.Errorf("zoom %v: content starts under the handle", zoom)
		}
		x, y := grip.X+grip.W/2, grip.Y+grip.H/2
		idle := pixel(x, y)
		if idle == pixel(x+grip.W+2, y) {
			t.Errorf("zoom %v: no visible divider", zoom)
		}
		if err := a.Page().Edit().Hover(ctx, x, y); err != nil {
			t.Fatal(err)
		}
		if pixel(x, y) == idle {
			t.Errorf("zoom %v: hover does not highlight the divider", zoom)
		}

		drag := func(dx float64) {
			t.Helper()
			_, grip := redraw()
			x, y := grip.X+grip.W/2, grip.Y+grip.H/2
			claimed, err := a.Page().Testing().BeginDrag(ctx, x, y)
			if err != nil || !claimed || !a.openCode.dockDrag {
				t.Fatalf("zoom %v: handle drag claim = %v %v", zoom, claimed, err)
			}
			// Two steps, as a window delivers them.
			for _, f := range []float64{0.05, 1} {
				if err := a.Page().Testing().MoveDrag(ctx, x+dx*f, y); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.Page().Testing().EndDrag(ctx); err != nil {
				t.Fatal(err)
			}
		}
		for _, dx := range []float64{-90, 40} {
			before, _ := redraw()
			drag(dx)
			after, _ := redraw()
			if got := after.X - before.X; math.Abs(got-dx) > 1 {
				t.Errorf("zoom %v: drag %v moved the edge %v", zoom, dx, got)
			}
			if saved := a.settings.OpenCode.DockWidth; math.Abs(float64(a.zx(saved))-after.W) > 1 {
				t.Errorf("zoom %v: saved width %d, painted %v", zoom, saved, after.W)
			}
		}
		drag(-5000)
		if wide, _ := redraw(); math.Abs(wide.W-float64(a.agentDockMax())) > 1 {
			t.Errorf("zoom %v: width %v, want max %d", zoom, wide.W, a.agentDockMax())
		}
		drag(5000)
		if narrow, _ := redraw(); math.Abs(narrow.W-float64(a.zx(openCodeDockMin))) > 1 {
			t.Errorf("zoom %v: width %v, want min %d", zoom, narrow.W, a.zx(openCodeDockMin))
		}
	}
}

// TestResizeHandlesLiveAcrossWidth hovers and presses every pixel column of
// both side handles: the whole painted handle must answer, also after a drag
// has left it focused.
func TestResizeHandlesLiveAcrossWidth(t *testing.T) {
	for _, panel := range []string{"none", "terminal", "problems"} {
		t.Run(panel, func(t *testing.T) { checkResizeHandleColumns(t, panel) })
	}
}

func checkResizeHandleColumns(t *testing.T, panel string) {
	t.Helper()
	a := newRunTestApp(t)
	ctx := context.Background()
	a.Page().SetSize(1440, 900)
	a.openCode.panelOpen = true
	a.termOpen, a.problemsOpen = panel == "terminal", panel == "problems"
	for range 2 {
		a.refresh()
		if err := a.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"drawer-resize", openCodeDockGripID} {
		box, ok := findBoxID(a.Page().Boxes(), id)
		if !ok {
			t.Fatalf("no %s", id)
		}
		// The bottom row is beside the bottom panel when one is open.
		for _, y := range []float64{box.Y + box.H/3, box.Y + box.H - 10} {
			line := func() [3]uint32 {
				img, err := png.Decode(bytes.NewReader(a.Page().Probe().PNG()))
				if err != nil {
					t.Fatal(err)
				}
				r, g, b, _ := img.At(int(box.X+box.W/2), int(y)).RGBA()
				return [3]uint32{r, g, b}
			}
			idle := line()
			for x := box.X + 0.5; x < box.X+box.W; x++ {
				if err := a.Page().Edit().Hover(ctx, x, y); err != nil {
					t.Fatal(err)
				}
				if line() == idle {
					t.Errorf("%s: no hover at x=%v y=%v", id, x, y)
				}
				claimed, err := a.Page().Testing().BeginDrag(ctx, x, y)
				if err != nil || !claimed || (!a.drawerDrag && !a.openCode.dockDrag) {
					t.Errorf("%s: no drag at x=%v y=%v", id, x, y)
				}
				if err := a.Page().Testing().EndDrag(ctx); err != nil {
					t.Fatal(err)
				}
				if err := a.Page().Edit().Hover(ctx, 700, 400); err != nil {
					t.Fatal(err)
				}
				if line() != idle {
					t.Errorf("%s: divider changed after a drag at x=%v y=%v", id, x, y)
				}
			}
		}
	}
}

// TestResizeHandlesInertBehindDialog presses both side handles while Settings
// covers the workspace: neither may resize what is behind the dialog.
func TestResizeHandlesInertBehindDialog(t *testing.T) {
	a := newRunTestApp(t)
	ctx := context.Background()
	a.Page().SetSize(1440, 900)
	a.openCode.panelOpen = true
	a.settingsOpen = true
	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"drawer-resize", openCodeDockGripID} {
		box, ok := findBoxID(a.Page().Boxes(), id)
		if !ok {
			t.Fatalf("no %s", id)
		}
		if _, err := a.Page().Testing().BeginDrag(ctx, box.X+box.W/2, box.Y+box.H/2); err != nil {
			t.Fatal(err)
		}
		if a.drawerDrag || a.openCode.dockDrag {
			t.Errorf("%s: drag started behind Settings", id)
		}
		if err := a.Page().Testing().EndDrag(ctx); err != nil {
			t.Fatal(err)
		}
	}
}
