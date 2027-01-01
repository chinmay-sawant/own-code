package app

import (
	"context"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

var settingsTabs = []string{"appearance", "keyboard", "files", "lsp", "opencode", "mcp", "help", "about"}

func showSettingsTab(t *testing.T, a *App, tab string) {
	t.Helper()
	ctx := context.Background()
	if err := a.onClick(ctx, ownframe.Box{Action: "settings-tab:" + tab}); err != nil {
		t.Fatal(err)
	}
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	a.updateSettingsScrollMetrics()
	a.refresh()
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}
}

// TestSettingsFrameSteadyAndScrollable checks the dialog keeps one size on
// every tab, stays inside the window, and scrolls to the end of each tab.
func TestSettingsFrameSteadyAndScrollable(t *testing.T) {
	for _, c := range []struct {
		name string
		w, h int
		zoom float64
	}{
		{"desktop", 1500, 900, 1},
		{"desktop-161", 1500, 900, 1.61},
		{"minimum", minWidth, minHeight, 1},
		{"minimum-161", minWidth, minHeight, 1.61},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := newTestApp(t)
			ctx := context.Background()
			a.page.SetSize(c.w, c.h)
			if err := a.page.Redraw(ctx); err != nil {
				t.Fatal(err)
			}
			if c.zoom != 1 {
				if err := a.setZoom(ctx, c.zoom); err != nil {
					t.Fatal(err)
				}
			}
			if err := a.onClick(ctx, ownframe.Box{Action: "settings-open"}); err != nil {
				t.Fatal(err)
			}

			var first ownframe.Box
			for i, tab := range settingsTabs {
				showSettingsTab(t, a, tab)
				panel, ok := boxByID(a.page.Boxes(), "settings-panel")
				if !ok {
					t.Fatal("settings-panel is missing")
				}
				if i == 0 {
					first = panel
					if panel.X < 0 || panel.Y < 0 || panel.X+panel.W > float64(c.w) || panel.Y+panel.H > float64(c.h) {
						t.Fatalf("dialog leaves the %dx%d window: %+v", c.w, c.h, panel)
					}
				}
				if panel.X != first.X || panel.Y != first.Y || panel.W != first.W || panel.H != first.H {
					t.Fatalf("%s: dialog %+v differs from %+v", tab, panel, first)
				}
				vp, _ := boxByID(a.page.Boxes(), "settings-viewport")
				if vp.Y+vp.H > panel.Y+panel.H+0.5 {
					t.Fatalf("%s: content ends at %.1f, dialog at %.1f", tab, vp.Y+vp.H, panel.Y+panel.H)
				}

				a.settingsScrollOffset = a.settingsMaxOffset()
				a.refresh()
				if err := a.page.Redraw(ctx); err != nil {
					t.Fatal(err)
				}
				inner, _ := boxByID(a.page.Boxes(), "settings-scroll")
				if inner.Y+inner.H > vp.Y+vp.H+1 {
					t.Fatalf("%s: last row ends at %.1f below the viewport end %.1f", tab, inner.Y+inner.H, vp.Y+vp.H)
				}
			}

			if c.zoom == 1 && c.w == 1500 {
				if first.W != 860 || first.H != 640 {
					t.Fatalf("dialog = %.0fx%.0f, want 860x640", first.W, first.H)
				}
				showSettingsTab(t, a, "appearance")
				vp, _ := boxByID(a.page.Boxes(), "settings-viewport")
				for _, th := range themeCatalog() {
					b, ok := boxByID(a.page.Boxes(), "theme-"+th.ID)
					if !ok || b.Y+b.H > vp.Y+vp.H {
						t.Fatalf("theme %s is not visible without scrolling: %+v", th.ID, b)
					}
				}
			}
		})
	}
}

func TestKeymapGroupsCoverCatalog(t *testing.T) {
	var rows []keymapRow
	for _, e := range keymapCatalog() {
		rows = append(rows, keymapRow{Action: e.Action, Chord: e.Default})
	}
	if got := len(groupKeymapRows(rows)); got != len(rows) {
		t.Fatalf("grouped rows = %d, want %d: add new actions to keymapGroups", got, len(rows))
	}
	if got := chordKeys("Ctrl++"); len(got) != 2 || got[1] != "+" {
		t.Fatalf("chordKeys(Ctrl++) = %q", got)
	}
}
