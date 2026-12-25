package app

import (
	"context"
	"os"
	"strings"
	"testing"
)

// TestOnePaletteOrSearch checks that opening either overlay closes the other.
func TestOnePaletteOrSearch(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)

	openers := map[string]func(context.Context) error{
		"quick open": app.openPalette,
		"recent":     app.openRecentPalette,
		"goto":       app.openGotoPalette,
		"symbols":    app.openSymbolPalette,
		"ws symbols": app.openWorkspaceSymbols,
	}
	for name, open := range openers {
		for _, search := range []func(context.Context) error{app.openWorkspaceSearch, app.openWorkspaceReplace} {
			if err := search(ctx); err != nil {
				t.Fatal(err)
			}
			if app.paletteOpen || !app.searchOpen {
				t.Fatalf("search after %s: palette=%v search=%v", name, app.paletteOpen, app.searchOpen)
			}
			app.searchQuery = "probe"
			if err := open(ctx); err != nil {
				t.Fatal(err)
			}
			if !app.paletteOpen || app.searchOpen || app.searchQuery != "" {
				t.Fatalf("%s over search: palette=%v search=%v", name, app.paletteOpen, app.searchOpen)
			}
		}
		if err := app.closePalette(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Escape from a search opened over the palette leaves nothing behind.
	if err := app.openPalette(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.openWorkspaceSearch(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.onKeyDown(ctx, "escape"); err != nil {
		t.Fatal(err)
	}
	if app.paletteOpen || app.searchOpen || app.page.Form().FocusID() == "palette" {
		t.Fatalf("after escape: palette=%v search=%v focus=%q", app.paletteOpen, app.searchOpen, app.page.Form().FocusID())
	}
}

// TestPaletteFootFitsMode checks the footer hint follows the palette mode.
func TestPaletteFootFitsMode(t *testing.T) {
	app := newTestApp(t)
	app.paletteOpen, app.paletteMode = true, paletteModeFiles

	for query, want := range map[string]string{"": "click previews", ">": "Enter run", ">zzzzqq": "0 commands"} {
		app.paletteQuery = query
		app.refresh()
		view := app.View()
		foot := renderPaletteFootHTML(&view)
		if !strings.Contains(foot, want) {
			t.Fatalf("query %q: foot %q lacks %q", query, foot, want)
		}
		if query != "" && strings.Contains(foot, "preview") {
			t.Fatalf("query %q: file hint in command foot %q", query, foot)
		}
	}
}

// TestSelectedPaletteRowBeatsHover checks the keyboard selection does not
// share its look with the hovered row.
func TestSelectedPaletteRowBeatsHover(t *testing.T) {
	raw, err := os.ReadFile("../../components/css/palette.css")
	if err != nil {
		t.Fatal(err)
	}
	css := string(raw)
	hover := strings.Index(css, ".palette-row:hover { background-color: var(--panel-3); }")
	on := strings.Index(css, ".palette-row.on { border-left-color: var(--accent); background-color: var(--accent-soft); }")
	if hover < 0 || on < hover || strings.Contains(css, "#palette-panel .palette-row:hover") {
		t.Fatal("selected palette row must differ from hover and override it")
	}
}

// TestFileNavStaysInEditor checks the navigator against the drawer, the chat
// dock and the bottom panel.
func TestFileNavStaysInEditor(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)

	for _, tc := range []struct {
		w, h              int
		zoom              float64
		term, chat, shown bool
	}{
		{1500, 900, 1, false, false, true},
		{1500, 900, 1, true, true, true},
		{1100, 700, 1.5, true, false, true},
		{800, 600, 1, false, true, true},
		{1100, 700, 2, true, true, false},
	} {
		app.page.SetSize(tc.w, tc.h)
		app.termOpen, app.problemsOpen, app.openCode.panelOpen = false, tc.term, tc.chat
		if err := app.setZoom(ctx, tc.zoom); err != nil {
			t.Fatal(err)
		}
		app.refresh()
		if err := app.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}

		bar, ok := findBoxID(app.page.Boxes(), "file-nav")
		if !ok {
			if tc.shown {
				t.Fatalf("%+v: no navigator, view %+v", tc, app.view.FileNav)
			}
			continue
		}

		left := float64(app.windowControlLeftPx())
		right := float64(tc.w - app.agentDockWidth())
		bottom := float64(tc.h - app.zx(windowControlBottom))
		if tc.term {
			bottom -= float64(app.termPanelHeight())
		}
		if bar.X < left || bar.X+bar.W > right || bar.Y+bar.H > bottom {
			t.Fatalf("%+v: bar %+v outside x %v..%v, bottom %v", tc, bar, left, right, bottom)
		}
		next, ok := findBoxID(app.page.Boxes(), "file-nav-next")
		if !ok || next.X+next.W > bar.X+bar.W {
			t.Fatalf("%+v: next arrow %+v leaves bar %+v", tc, next, bar)
		}
	}
}

// TestEscapeRepaintsClosedPalette covers the native window, which clears field
// focus before the app sees Escape: closing must repaint on its own.
func TestEscapeRepaintsClosedPalette(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)
	if err := app.openPalette(ctx); err != nil {
		t.Fatal(err)
	}
	if err := app.page.Form().Focus(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err := app.onKeyDown(ctx, "escape"); err != nil {
		t.Fatal(err)
	}
	if _, ok := findBoxID(app.page.Boxes(), "palette-panel"); ok || app.paletteOpen {
		t.Fatal("palette still painted after Escape")
	}
}

// TestMissingKeyNoteArticle checks "an OpenCode Console key", not "a OpenCode".
func TestMissingKeyNoteArticle(t *testing.T) {
	app := newTestApp(t)
	app.openCode.connected = false

	var v openCodePanelView
	app.fillOpenCodeChrome(&v)

	if !strings.HasPrefix(v.ModelNote, "Add an OpenCode Console key") {
		t.Fatalf("note = %q", v.ModelNote)
	}
}
