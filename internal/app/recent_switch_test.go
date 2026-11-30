package app

import (
	"context"
	"testing"
)

func activePathOf(a *App) string {
	tabs := a.groupTabs(a.activeGroup())
	active := a.groupActive(a.activeGroup())

	if active < 0 || active >= len(tabs) {
		return ""
	}

	return tabs[active]
}

func TestCtrlTabOpensRecentSwitcher(t *testing.T) {
	a := newTestApp(t)
	ctx := context.Background()

	first := activePathOf(a)
	second := "Makefile"

	if a.ws.ByPath[second] == nil {
		t.Fatalf("fixture lacks %s", second)
	}

	// One recent file still opens the switcher without changing the active tab.
	a.recent = []string{first}

	a.ctrl = true
	if err := a.onKeyDown(ctx, "tab"); err != nil {
		t.Fatal(err)
	}

	if got := activePathOf(a); got != first {
		t.Fatalf("active file changed to %q while opening the switcher", got)
	}
	if !a.View().Palette.Open || a.View().Palette.Mode != paletteModeRecent {
		t.Fatalf("palette = %+v, want recent-file switcher", a.View().Palette)
	}

	a.openFile(second)
	a.ctrl = true
	if err := a.onKeyDown(ctx, "tab"); err != nil {
		t.Fatal(err)
	}
	if got := a.paletteRows()[a.paletteIndex].Path; got != first {
		t.Fatalf("initial selection = %q, want previous file %q", got, first)
	}
	if err := a.onKeyUp(ctx, "control"); err != nil {
		t.Fatal(err)
	}
	if got := activePathOf(a); got != first {
		t.Fatalf("active = %q after releasing Ctrl, want %q", got, first)
	}
}

func TestPreviousFileSkipsMissingPaths(t *testing.T) {
	a := newTestApp(t)

	current := activePathOf(a)
	a.recent = []string{current, "gone/away.go", "Makefile"}

	got, ok := a.previousFile()
	if !ok || got != "Makefile" {
		t.Fatalf("previousFile = %q, %v; want Makefile", got, ok)
	}
}

func TestCtrlTabCatalogEntry(t *testing.T) {
	for _, e := range keymapCatalog() {
		if e.Action == "previous-file" {
			if e.Default != "Ctrl+Tab" || e.Fixed {
				t.Fatalf("catalog entry = %+v", e)
			}

			return
		}
	}

	t.Fatal("catalog misses previous-file")
}
