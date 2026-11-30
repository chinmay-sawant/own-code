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

func TestCtrlTabTogglesLastTwoFiles(t *testing.T) {
	a := newTestApp(t)
	ctx := context.Background()

	first := activePathOf(a)
	second := "Makefile"

	if a.ws.ByPath[second] == nil {
		t.Fatalf("fixture lacks %s", second)
	}

	// With a single used file there is nothing to switch to.
	a.recent = []string{first}

	a.ctrl = true
	if err := a.onKeyDown(ctx, "tab"); err != nil {
		t.Fatal(err)
	}

	if got := activePathOf(a); got != first {
		t.Fatalf("switched to %q with no other recent file", got)
	}

	if !a.View().Toast.Show {
		t.Fatal("no toast when there is no previous file")
	}

	a.openFile(second)

	for i, want := range []string{first, second, first} {
		if err := a.onKeyDown(ctx, "tab"); err != nil {
			t.Fatal(err)
		}

		if got := activePathOf(a); got != want {
			t.Fatalf("press %d: active = %q, want %q", i+1, got, want)
		}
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
