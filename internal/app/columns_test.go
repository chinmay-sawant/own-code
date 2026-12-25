package app

import (
	"context"
	"strings"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

func TestFitColumns(t *testing.T) {
	// Room is the window less the 46 px activity bar.
	in := func(window, det, chat int, newer bool) columnsInput {
		return columnsInput{
			Room: window - activityW, Editor: paneMinWidth, Side: sideWidth, SideMin: sideMinW,
			Details: det, Chat: chat, ChatFloor: openCodeDockFloor, DetailsNewer: newer,
		}
	}
	for _, c := range []struct {
		name string
		in   columnsInput
		want columns
	}{
		{"all fit", in(1500, 280, 400, false), columns{268, 280, 400}},
		{"chat shrinks", in(1100, 280, 400, false), columns{268, 280, 286}},
		{"older details goes", in(860, 280, 400, false), columns{268, 0, 326}},
		{"older chat goes", in(860, 280, 400, true), columns{268, 280, 0}},
		{"sidebar narrows for the last panel", in(720, 0, 400, false), columns{214, 0, 240}},
		{"no room for a panel", in(587, 280, 400, false), columns{268, 0, 0}},
		{"a panel too wide leaves the other", in(670, 280, 400, true), columns{164, 0, 240}},
		{"sidebar clamps", in(430, 280, 400, false), columns{164, 0, 0}},
		{"sidebar floor", in(360, 0, 0, false), columns{150, 0, 0}},
		{"tiny", in(246, 0, 0, false), columns{100, 0, 0}},
	} {
		if got := fitColumns(c.in); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestTitleBarKeepsWindowButtons(t *testing.T) {
	for _, c := range []struct {
		width int
		want  titleHidden
	}{
		{1500, titleHidden{}},
		{587, titleHidden{Dir: true}},
		{550, titleHidden{Dir: true, Name: true}},
		{430, titleHidden{Dir: true, Name: true, Nav: true}},
		{360, titleHidden{Dir: true, Name: true, Nav: true, Brand: true, Shrink: true}},
		{260, titleHidden{Dir: true, Name: true, Nav: true, Brand: true, Shrink: true, Cmd: true}},
	} {
		if got := titleBar(c.width, 1, "own-code", c.width > 1300, true); got != c.want {
			t.Errorf("width %d: %+v, want %+v", c.width, got, c.want)
		}
	}
}

// Nothing may end past the window or cover its neighbour at any size, zoom or
// set of open panels, and the chosen widths come back when the window grows.
func TestSideColumnsStayInsideWindow(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)
	app.drawerExtra = 60
	app.openCode.dockWidth = 500

	redraw := func(w, h int) {
		app.Page().SetSize(w, h)
		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}

	for _, state := range []string{"closed", "chat", "details", "both", "split"} {
		app.details = state == "details" || state == "both" || state == "split"
		app.openCode.panelOpen = state == "chat" || state == "both" || state == "split"
		if state == "split" {
			app.toggleSplit()
		}
		for _, zoom := range []float64{1, 1.46, 2} {
			if err := app.setZoom(ctx, zoom); err != nil {
				t.Fatal(err)
			}
			app.refresh()
			// Only the width changes between these, as when a window is dragged.
			for _, w := range []int{1500, 1100, 860, 720} {
				redraw(w, 700)

				edges := map[string][2]float64{}
				for _, b := range app.Page().Boxes() {
					id := b.ID
					if id == "sidebar" || strings.HasPrefix(id, "editor-window") || id == "details-panel" && app.View().Details ||
						id == "opencode-panel" || id == "file-menu" || id == "brand" || id == "cmdbar" || id == "nav-forward" {
						edges[id] = [2]float64{b.X, b.X + b.W}
						if b.X+b.W > float64(w)+0.5 {
							t.Errorf("%s z%v w%d: %s ends at %.0f", state, zoom, w, id, b.X+b.W)
						}
					}
				}
				for _, pair := range [][2]string{
					{"sidebar", "editor-window"}, {"editor-window", "editor-window-2"},
					{"editor-window", "details-panel"}, {"editor-window-2", "details-panel"},
					{"editor-window", "opencode-panel"}, {"editor-window-2", "opencode-panel"},
					{"details-panel", "opencode-panel"}, {"brand", "cmdbar"}, {"cmdbar", "nav-forward"},
				} {
					a, okA := edges[pair[0]]
					b, okB := edges[pair[1]]
					if okA && okB && a[1] > b[0]+1.5 {
						t.Errorf("%s z%v w%d: %s ends at %.0f over %s at %.0f", state, zoom, w, pair[0], a[1], pair[1], b[0])
					}
				}
				if got, want := app.View().SideW, app.columns().Side; got != want {
					t.Errorf("%s z%v w%d: painted sidebar %d, want %d", state, zoom, w, got, want)
				}
			}
		}
	}

	if app.drawerExtra != 60 || app.openCode.dockWidth != 500 || !app.details || !app.openCode.panelOpen {
		t.Fatalf("chosen layout changed: drawer %d dock %d", app.drawerExtra, app.openCode.dockWidth)
	}
	app.toggleSplit()
	if err := app.setZoom(ctx, 1); err != nil {
		t.Fatal(err)
	}
	redraw(2000, 900)
	if got, want := app.columns(), (columns{sideWidth + 60, detailsWidth, 500}); got != want {
		t.Fatalf("grown window: %+v, want %+v", got, want)
	}
}

// A drag that cannot move the clamped dock must not replace the chosen width,
// and a hidden drawer's button brings it to the front.
func TestHiddenPanelsKeepChoices(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)
	app.openCode.panelOpen = true
	app.openCode.dockWidth = 600
	app.Page().SetSize(860, 700)
	app.refresh()

	app.startOpenCodeDockDrag()
	app.moveOpenCodeDockDrag(-40)
	if app.openCode.dockWidth != 600 {
		t.Fatalf("clamped drag wrote %d", app.openCode.dockWidth)
	}

	app.toggleDetails()
	if app.detailsPx() == 0 || app.agentDockWidth() != 0 {
		t.Fatalf("details not in front: %d, chat %d", app.detailsPx(), app.agentDockWidth())
	}
	if err := app.onClick(ctx, ownframe.Box{Action: "opencode-panel-toggle"}); err != nil {
		t.Fatal(err)
	}
	if app.agentDockWidth() == 0 || app.detailsPx() != 0 || !app.details {
		t.Fatalf("chat not in front: chat %d, details %d %v", app.agentDockWidth(), app.detailsPx(), app.details)
	}
	// The hidden drawer is still wanted, so its button shows it.
	app.toggleDetails()
	if !app.details || app.detailsPx() == 0 {
		t.Fatalf("hidden drawer closed instead of shown: %v %d", app.details, app.detailsPx())
	}
}
