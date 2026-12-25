package app

import (
	"context"
	"fmt"
	"testing"

	"github.com/chinmay-sawant/own-code/internal/opencode"
)

// A row scrolled out above the history list must paint nothing there. The
// engine does not clip an inset box-shadow, so the active row's accent bar
// used to show over the chat header.
func TestHistoryScrollPaintsNothingAboveTheList(t *testing.T) {
	a := newRunTestApp(t)
	ctx := context.Background()
	a.Page().SetSize(1400, 900)
	a.openCode.panelOpen = true
	for i := range 20 {
		a.openCode.sessions = append(a.openCode.sessions, opencode.Session{
			ID: fmt.Sprintf("s%d", i), Title: "Chat", Location: opencode.LocationRef{Directory: a.ws.Root},
		})
	}
	a.openCode.selectedSessionID = "s0"
	a.openCode.historyOpen = true
	a.openCode.historyScroll = openCodeTranscriptScroll{detached: true, top: 120}
	for range 3 {
		a.refresh()
		if err := a.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		a.updateOpenCodeTranscriptMetrics()
	}
	menu, ok := a.page.BoxByID(openCodeHistoryMenuID)
	if !ok || a.openCode.historyScroll.offset() == 0 {
		t.Fatalf("setup: menu=%v offset=%d", ok, a.openCode.historyScroll.offset())
	}
	d := a.Page().Probe().Display()
	for _, op := range d.Ops {
		// Ops are in points.
		x, y, h := op.X/d.PointsPerPixel, op.Y/d.PointsPerPixel, op.H/d.PointsPerPixel
		if x >= menu.X && x < menu.X+menu.W && y < menu.Y-20 && h > 20 && h < 60 && op.W/d.PointsPerPixel < 6 {
			t.Errorf("op kind %d paints above the list at x=%.0f y=%.0f h=%.0f (list top %.0f)", op.Kind, x, y, h, menu.Y)
		}
	}
}
