package app

import (
	"context"
	"math"
	"reflect"
	"testing"
)

// swapApp opens a split with two tabs on the left and two on the right, each
// side holding state that must travel with it.
func swapApp(t *testing.T) *App {
	t.Helper()

	app := newTestApp(t)
	ctx := context.Background()

	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	app.openFile("README.md")
	app.openFile("backend/main.go")
	app.toggleSplit()
	app.openFileIn(1, "backend/probe.go")
	app.openFileIn(1, "web/styles.css")

	app.ensurePinnedMaps()
	app.pinned[0]["README.md"] = true
	app.pinned[1]["backend/probe.go"] = true
	app.previewTab[0] = "backend/main.go"
	app.previewTab[1] = "web/styles.css"
	app.tabScroll[0]["README.md"] = 111
	app.tabScroll[1]["backend/probe.go"] = 222
	app.scrollGroup = [2]int{30, 60}
	app.scrollXGrp = [2]int{7, 9}
	app.tabStart = [2]int{1, 0}
	app.splitRatio = 0.4
	app.focusGroup = 1

	return app
}

func TestSwapSplitGroupsMovesEverythingWithItsGroup(t *testing.T) {
	app := swapApp(t)

	leftTabs, rightTabs := append([]string(nil), app.tabs...), append([]string(nil), app.tabs2...)
	leftActive, rightActive := app.active, app.active2

	app.swapSplitGroups()

	if !reflect.DeepEqual(app.tabs, rightTabs) || !reflect.DeepEqual(app.tabs2, leftTabs) {
		t.Fatalf("tabs after swap: left %v right %v", app.tabs, app.tabs2)
	}

	if app.active != rightActive || app.active2 != leftActive {
		t.Fatalf("active after swap: %d/%d, want %d/%d", app.active, app.active2, rightActive, leftActive)
	}

	if !app.pinned[0]["backend/probe.go"] || !app.pinned[1]["README.md"] || app.pinned[0]["README.md"] {
		t.Fatalf("pins did not travel: %v", app.pinned)
	}

	if app.previewTab[0] != "web/styles.css" || app.previewTab[1] != "backend/main.go" {
		t.Fatalf("preview slots did not travel: %v", app.previewTab)
	}

	if app.tabScroll[0]["backend/probe.go"] != 222 || app.tabScroll[1]["README.md"] != 111 {
		t.Fatalf("per-tab scroll memory did not travel: %v", app.tabScroll)
	}

	if app.scrollGroup != [2]int{60, 30} || app.scrollXGrp != [2]int{9, 7} || app.tabStart != [2]int{0, 1} {
		t.Fatalf("offsets did not travel: y %v x %v strip %v", app.scrollGroup, app.scrollXGrp, app.tabStart)
	}

	// Focus follows the content, and each side keeps its width.
	if app.focusGroup != 0 {
		t.Fatalf("focus = %d, want 0 (the focused content moved left)", app.focusGroup)
	}

	if math.Abs(app.splitRatio-0.6) > 1e-9 {
		t.Fatalf("ratio = %v, want 0.6", app.splitRatio)
	}

	// The page scroll mirrors the new left group.
	if app.scrollY != 60 {
		t.Fatalf("scrollY = %d, want the new left group's 60", app.scrollY)
	}

	if !app.split {
		t.Fatal("the split closed")
	}
}

func TestSwapSplitGroupsTwiceRestoresEverything(t *testing.T) {
	app := swapApp(t)

	tabs, tabs2 := append([]string(nil), app.tabs...), append([]string(nil), app.tabs2...)
	pinned0, pinned1 := app.pinned[0]["README.md"], app.pinned[1]["backend/probe.go"]
	scroll, scrollX, ratio, focus := app.scrollGroup, app.scrollXGrp, app.splitRatio, app.focusGroup

	app.swapSplitGroups()
	app.swapSplitGroups()

	if !reflect.DeepEqual(app.tabs, tabs) || !reflect.DeepEqual(app.tabs2, tabs2) {
		t.Fatalf("tabs: %v / %v, want %v / %v", app.tabs, app.tabs2, tabs, tabs2)
	}

	if app.pinned[0]["README.md"] != pinned0 || app.pinned[1]["backend/probe.go"] != pinned1 {
		t.Fatal("pins changed across two swaps")
	}

	if app.scrollGroup != scroll || app.scrollXGrp != scrollX || app.focusGroup != focus {
		t.Fatalf("state changed across two swaps: y %v x %v focus %d", app.scrollGroup, app.scrollXGrp, app.focusGroup)
	}

	if math.Abs(app.splitRatio-ratio) > 1e-9 {
		t.Fatalf("ratio = %v, want %v", app.splitRatio, ratio)
	}
}

func TestSwapSplitGroupsNeedsASplit(t *testing.T) {
	app := newTestApp(t)
	app.openFile("README.md")

	tabs := append([]string(nil), app.tabs...)
	app.swapSplitGroups()

	if !reflect.DeepEqual(app.tabs, tabs) || app.split {
		t.Fatal("swap changed a single-pane layout")
	}

	if !app.toast.Show {
		t.Fatal("no toast explaining why nothing happened")
	}
}

// Editing lives in the left pane. A swap folds the buffer like a focus change
// does: the unsaved text stays with its document and nothing is written.
func TestSwapSplitGroupsKeepsUnsavedEdits(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "a.go", "package a\n")
	writeFile(t, dir, "b.go", "package b\n")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	app.openFile("a.go")
	app.toggleSplit()
	app.openFileIn(1, "b.go")
	app.setFocusGroup(0)
	app.toggleEdit()

	if !app.editing {
		t.Fatal("did not enter edit mode")
	}

	if err := app.Page().Edit().Type(ctx, "x"); err != nil {
		t.Fatal(err)
	}

	app.swapSplitGroups()

	if app.editing {
		t.Fatal("the buffer stayed open in a pane that no longer holds its file")
	}

	if !app.isDirty("a.go") {
		t.Fatal("the unsaved edit was lost")
	}

	if got := diskText(t, dir, "a.go"); got != "package a\n" {
		t.Fatalf("the swap wrote to disk: %q", got)
	}

	if app.groupDoc(1) == nil || app.groupDoc(1).Path != "a.go" {
		t.Fatal("the edited file did not move to the right pane")
	}
}

func TestSwapSplitGroupsIsPersisted(t *testing.T) {
	app := swapApp(t)

	app.swapSplitGroups()

	state := app.sessionState()
	if !reflect.DeepEqual(state.Tabs, app.tabs) || !reflect.DeepEqual(state.Tabs2, app.tabs2) {
		t.Fatalf("session tabs %v / %v out of step with %v / %v", state.Tabs, state.Tabs2, app.tabs, app.tabs2)
	}

	if state.FocusGroup != 0 || math.Abs(state.SplitRatio-0.6) > 1e-9 {
		t.Fatalf("session focus %d ratio %v", state.FocusGroup, state.SplitRatio)
	}
}

func TestSwapSplitGroupsFromPaletteAndContextMenu(t *testing.T) {
	ctx := context.Background()

	t.Run("palette", func(t *testing.T) {
		app := swapApp(t)
		before := append([]string(nil), app.tabs...)

		if err := app.runPaletteCommand(ctx, paletteCmdSwapGroups); err != nil {
			t.Fatal(err)
		}

		if reflect.DeepEqual(app.tabs, before) {
			t.Fatal("the palette command did not swap")
		}

		found := false

		for _, row := range app.paletteCommandRows() {
			found = found || row.Name == "View: Swap Editor Groups"
		}

		if !found {
			t.Fatal("palette is missing the swap command")
		}
	})

	t.Run("context menu", func(t *testing.T) {
		app := swapApp(t)

		rows := app.ContextMenuFor("tabstrip-2")
		if len(rows) == 0 || rows[len(rows)-1].Label != "Swap Editors" {
			t.Fatalf("split menu = %+v, want a trailing Swap Editors row", rows)
		}

		before := append([]string(nil), app.tabs...)

		if err := app.MenuAction(ctx, rows[len(rows)-1].ID); err != nil {
			t.Fatal(err)
		}

		if reflect.DeepEqual(app.tabs, before) {
			t.Fatal("the menu row did not swap")
		}
	})
}
