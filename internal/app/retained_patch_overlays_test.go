package app

import (
	"context"
	"math"
	"strconv"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

var findBarControlIDs = []string{
	"findbar",
	"find",
	"find-count",
	"find-case",
	"find-regex",
	"find-word",
	"find-prev",
	"find-next",
	"find-close",
}

var replaceBarControlIDs = []string{
	"replace-row",
	"find-replace",
	"replace-one",
	"replace-all",
}

func sameBox(a, b ownframe.Box) bool {
	return math.Abs(a.X-b.X) <= 0.01 &&
		math.Abs(a.Y-b.Y) <= 0.01 &&
		math.Abs(a.W-b.W) <= 0.01 &&
		math.Abs(a.H-b.H) <= 0.01
}

func assertFindBarBoxesMatchFull(t *testing.T, a *App, ctx context.Context, withReplace bool, expectError bool) {
	t.Helper()

	ids := append([]string(nil), findBarControlIDs...)
	if withReplace {
		ids = append(ids, replaceBarControlIDs...)
	}
	if expectError {
		ids = append(ids, "find-error")
	}

	patchedBoxes := map[string]ownframe.Box{}
	for _, id := range ids {
		box, ok := boxByID(a.Page().Boxes(), id)
		if !ok {
			t.Fatalf("missing patched box %q", id)
		}
		patchedBoxes[id] = box
	}
	if !expectError {
		if _, ok := boxByID(a.Page().Boxes(), "find-error"); ok {
			t.Fatal("unexpected find-error box in patched frame")
		}
	}
	patchedRows := codeRowGeometry(a.Page().Boxes(), a.view.Rows)

	a.refresh()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatalf("full redraw: %v", err)
	}

	for _, id := range ids {
		want, ok := boxByID(a.Page().Boxes(), id)
		if !ok {
			t.Fatalf("missing full box %q", id)
		}
		got := patchedBoxes[id]
		if !sameBox(got, want) {
			t.Fatalf("%s: patched (%.4f,%.4f %.4fx%.4f) != full (%.4f,%.4f %.4fx%.4f)",
				id, got.X, got.Y, got.W, got.H, want.X, want.Y, want.W, want.H)
		}
	}

	fullRows := codeRowGeometry(a.Page().Boxes(), a.view.Rows)
	if len(patchedRows) != len(fullRows) {
		t.Fatalf("code row box count: patched %d, full %d", len(patchedRows), len(fullRows))
	}
	for id, want := range fullRows {
		got := patchedRows[id]
		if !sameBox(got, want) {
			t.Fatalf("row %s: patched (%.4f,%.4f %.4fx%.4f) != full (%.4f,%.4f %.4fx%.4f)",
				id, got.X, got.Y, got.W, got.H, want.X, want.Y, want.W, want.H)
		}
	}
}

func TestOverlayFindQueryPatchParityAndStats(t *testing.T) {
	if !scrollPatchOn {
		t.Skip("OWNCODE_SCROLL_PATCH=0")
	}

	a := newTestApp(t)
	defer a.Close()
	a.openFile("backend/probe.go")
	// Typing scrolls to a match below, which redraws; start on it.
	a.scrollToSourceLine(45)
	ctx := context.Background()

	if err := a.openFind(ctx); err != nil {
		t.Fatal(err)
	}

	beforeStats := a.Page().Probe().Stats()
	genBefore := a.Page().Probe().Generation()

	if !a.patchFindQuery(ctx, "func") {
		t.Fatal("patchFindQuery(\"func\") fell back instead of patching in place")
	}
	if a.viewUnrendered {
		t.Fatal("viewUnrendered should stay false after in-place query patch")
	}
	if a.Page().Form().FocusID() != "find" {
		t.Fatalf("focus = %q, want find", a.Page().Form().FocusID())
	}
	if a.Page().Probe().Generation() != genBefore+1 {
		t.Fatalf("generation = %d, want %d", a.Page().Probe().Generation(), genBefore+1)
	}
	afterStats := a.Page().Probe().Stats()
	if afterStats.Redraws != beforeStats.Redraws {
		t.Fatalf("Redraws incremented on patch: %d -> %d", beforeStats.Redraws, afterStats.Redraws)
	}
	if afterStats.FullLayouts != beforeStats.FullLayouts {
		t.Fatalf("FullLayouts incremented on patch: %d -> %d", beforeStats.FullLayouts, afterStats.FullLayouts)
	}
	if afterStats.Parses != beforeStats.Parses {
		t.Fatalf("Parses incremented on patch: %d -> %d", beforeStats.Parses, afterStats.Parses)
	}

	wantCount := strconv.Itoa(a.View().FindCurrent) + "/" + strconv.Itoa(a.View().FindTotal)
	if !displayContainsText(t, a, wantCount) {
		t.Fatalf("display missing patched count %q", wantCount)
	}

	assertFindBarBoxesMatchFull(t, a, ctx, false, false)

	// Refine to another query with different count and verify parity again.
	beforeStats = a.Page().Probe().Stats()
	if !a.patchFindQuery(ctx, "err") {
		t.Fatal("patchFindQuery(\"err\") fell back instead of patching in place")
	}
	if a.Page().Probe().Stats().FullLayouts != beforeStats.FullLayouts {
		t.Fatalf("FullLayouts incremented on second query patch")
	}
	assertFindBarBoxesMatchFull(t, a, ctx, false, false)
}

func TestOverlayFindStepPatchParityAndRedrawCount(t *testing.T) {
	if !scrollPatchOn {
		t.Skip("OWNCODE_SCROLL_PATCH=0")
	}

	a := newTestApp(t)
	defer a.Close()
	a.openFile("README.md")
	ctx := context.Background()

	if err := a.openFind(ctx); err != nil {
		t.Fatal(err)
	}
	if !a.patchFindQuery(ctx, "Beacon") {
		t.Fatal("patchFindQuery fell back")
	}
	if a.View().FindTotal < 2 {
		t.Fatalf("expected >= 2 matches, got %d", a.View().FindTotal)
	}

	beforeStats := a.Page().Probe().Stats()
	genBefore := a.Page().Probe().Generation()

	if !a.patchFindStep(ctx, 1) {
		t.Fatal("patchFindStep(1) fell back instead of patching in place")
	}
	if a.View().FindCurrent != 2 {
		t.Fatalf("FindCurrent = %d, want 2", a.View().FindCurrent)
	}
	if a.viewUnrendered {
		t.Fatal("viewUnrendered should stay false after patchFindStep")
	}
	if a.Page().Probe().Generation() != genBefore+1 {
		t.Fatalf("generation = %d, want %d", a.Page().Probe().Generation(), genBefore+1)
	}
	afterStats := a.Page().Probe().Stats()
	if afterStats.Redraws != beforeStats.Redraws || afterStats.FullLayouts != beforeStats.FullLayouts {
		t.Fatalf("unexpected full redraw on step: redraws %d->%d fullLayouts %d->%d",
			beforeStats.Redraws, afterStats.Redraws, beforeStats.FullLayouts, afterStats.FullLayouts)
	}
	wantCount := "2/" + strconv.Itoa(a.View().FindTotal)
	if !displayContainsText(t, a, wantCount) {
		t.Fatalf("display missing stepped count %q", wantCount)
	}

	assertFindBarBoxesMatchFull(t, a, ctx, false, false)

	// Step backwards to wrap around (scrolls back to top if needed).
	if !a.patchFindStep(ctx, -1) {
		t.Fatal("patchFindStep(-1) fell back instead of patching in place")
	}
	if a.View().FindCurrent != 1 {
		t.Fatalf("FindCurrent = %d, want 1", a.View().FindCurrent)
	}
	assertFindBarBoxesMatchFull(t, a, ctx, false, false)
}

func TestOverlayFindToggleMatchKeysPatchParityAndGenCount(t *testing.T) {
	if !scrollPatchOn {
		t.Skip("OWNCODE_SCROLL_PATCH=0")
	}

	for _, replaceOpen := range []bool{false, true} {
		name := "find-only"
		if replaceOpen {
			name = "replace-open"
		}
		t.Run(name, func(t *testing.T) {
			a := newTestApp(t)
			defer a.Close()
			a.openFile("backend/probe.go")
			// Typing scrolls to a match below, which redraws; start on it.
			a.scrollToSourceLine(45)
			ctx := context.Background()

			if replaceOpen {
				if err := a.openReplace(ctx); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := a.openFind(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if !a.patchFindQuery(ctx, "Probe") {
				t.Fatal("patchFindQuery fell back")
			}

			for _, key := range []string{"alt+c", "alt+r", "alt+w", "alt+c"} {
				beforeStats := a.Page().Probe().Stats()
				genBefore := a.Page().Probe().Generation()

				if err := a.toggleMatchKeys(ctx, key); err != nil {
					t.Fatalf("%s: %v", key, err)
				}
				if a.viewUnrendered {
					t.Fatalf("%s: viewUnrendered = true, want in-place patch", key)
				}
				if a.Page().Form().FocusID() != "find" {
					t.Fatalf("%s: focus = %q, want find", key, a.Page().Form().FocusID())
				}
				if a.Page().Probe().Generation() != genBefore+1 {
					t.Fatalf("%s: generation = %d, want %d", key, a.Page().Probe().Generation(), genBefore+1)
				}
				afterStats := a.Page().Probe().Stats()
				if afterStats.Redraws != beforeStats.Redraws || afterStats.FullLayouts != beforeStats.FullLayouts {
					t.Fatalf("%s: full redraw occurred (redraws %d->%d, fullLayouts %d->%d)",
						key, beforeStats.Redraws, afterStats.Redraws, beforeStats.FullLayouts, afterStats.FullLayouts)
				}

				assertFindBarBoxesMatchFull(t, a, ctx, replaceOpen, false)
			}
		})
	}
}

func TestOverlayFindBarFallbacks(t *testing.T) {
	a := newTestApp(t)
	defer a.Close()
	a.openFile("backend/probe.go")
	ctx := context.Background()

	if err := a.openReplace(ctx); err != nil {
		t.Fatal(err)
	}
	if !a.patchFindQuery(ctx, "(unclosed") {
		t.Fatal("literal invalid-regex query should patch in place")
	}

	// Enabling regex with "(unclosed" introduces #find-error and disables
	// #replace-one/#replace-all -> must fall back cleanly to refresh + Redraw.
	beforeRedraws := a.Page().Probe().Stats().Redraws
	if err := a.toggleMatchKeys(ctx, "alt+r"); err != nil {
		t.Fatal(err)
	}
	if a.View().FindError == "" {
		t.Fatal("expected FindError after enabling regex on invalid pattern")
	}
	if a.Page().Probe().Stats().Redraws != beforeRedraws+1 {
		t.Fatalf("Redraws = %d, want %d on #find-error appearance", a.Page().Probe().Stats().Redraws, beforeRedraws+1)
	}
	if _, ok := boxByID(a.Page().Boxes(), "find-error"); !ok {
		t.Fatal("find-error box missing after fallback redraw")
	}

	// Changing one invalid regex to another keeps #find-error in DOM and
	// patches its text in place.
	if scrollPatchOn {
		beforeStats := a.Page().Probe().Stats()
		if !a.patchFindQuery(ctx, "[stillbad") {
			t.Fatal("invalid -> invalid regex query should patch #find-error in place")
		}
		if a.Page().Probe().Stats().Redraws != beforeStats.Redraws {
			t.Fatal("Redraws incremented when #find-error stayed present")
		}
		assertFindBarBoxesMatchFull(t, a, ctx, true, true)
	}

	// Disabling regex removes #find-error -> must fall back cleanly.
	beforeRedraws = a.Page().Probe().Stats().Redraws
	if err := a.toggleMatchKeys(ctx, "alt+r"); err != nil {
		t.Fatal(err)
	}
	if a.View().FindError != "" {
		t.Fatal("FindError did not clear")
	}
	if a.Page().Probe().Stats().Redraws != beforeRedraws+1 {
		t.Fatalf("Redraws = %d, want %d on #find-error disappearance", a.Page().Probe().Stats().Redraws, beforeRedraws+1)
	}
	if _, ok := boxByID(a.Page().Boxes(), "find-error"); ok {
		t.Fatal("find-error box survived after fallback redraw")
	}

	// Unrendered tree must decline patching and fall back cleanly.
	a.refresh()
	if a.treeShowsView() {
		t.Fatal("treeShowsView should be false right after refresh")
	}
	prev, next := a.view, a.view
	next.FindCase = !next.FindCase
	if a.patchFindBar(ctx, &prev, &next) {
		t.Fatal("patchFindBar patched an unrendered tree")
	}
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	// scrollPatchOn == false must decline patching.
	orig := scrollPatchOn
	scrollPatchOn = false
	defer func() { scrollPatchOn = orig }()
	if a.patchFindBar(ctx, &prev, &next) {
		t.Fatal("patchFindBar patched with scrollPatchOn=false")
	}
}

func TestOverlayFindOpenCloseAndReplaceGenerationCounts(t *testing.T) {
	a := newTestApp(t)
	defer a.Close()
	a.openFile("README.md")
	ctx := context.Background()

	// Fresh openFind with empty query skips SelectAll's redundant redraw (<= 2 gens).
	genBefore := a.Page().Probe().Generation()
	if err := a.openFind(ctx); err != nil {
		t.Fatal(err)
	}
	if got := a.Page().Probe().Generation() - genBefore; got > 2 {
		t.Fatalf("openFind(empty) used %d generations, want <= 2", got)
	}

	// Pressing Ctrl+F again while already open & focused with empty query: 0 redraws.
	genBefore = a.Page().Probe().Generation()
	if err := a.openFind(ctx); err != nil {
		t.Fatal(err)
	}
	if got := a.Page().Probe().Generation() - genBefore; got != 0 {
		t.Fatalf("repeat openFind(empty) used %d generations, want 0", got)
	}

	// Close when already closed: 0 redraws.
	if err := a.closeFind(ctx); err != nil {
		t.Fatal(err)
	}
	genBefore = a.Page().Probe().Generation()
	if err := a.closeFind(ctx); err != nil {
		t.Fatal(err)
	}
	if got := a.Page().Probe().Generation() - genBefore; got != 0 {
		t.Fatalf("repeat closeFind used %d generations, want 0", got)
	}

	// Editing mode replaceOne and replaceAllInFile: exactly 1 generation each.
	a.toggleEdit()
	openReplaceBar(t, ctx, a, "README.md", "Beacon", "Signal")

	genBefore = a.Page().Probe().Generation()
	redrawsBefore := a.Page().Probe().Stats().Redraws
	if err := a.replaceOne(ctx); err != nil {
		t.Fatal(err)
	}
	if got := a.Page().Probe().Generation() - genBefore; got != 1 {
		t.Fatalf("replaceOne(edit) used %d generations, want 1", got)
	}
	if got := a.Page().Probe().Stats().Redraws - redrawsBefore; got != 1 {
		t.Fatalf("replaceOne(edit) did %d redraws, want 1", got)
	}

	genBefore = a.Page().Probe().Generation()
	redrawsBefore = a.Page().Probe().Stats().Redraws
	if err := a.replaceAllInFile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := a.Page().Probe().Generation() - genBefore; got != 1 {
		t.Fatalf("replaceAllInFile(edit) used %d generations, want 1", got)
	}
	if got := a.Page().Probe().Stats().Redraws - redrawsBefore; got != 1 {
		t.Fatalf("replaceAllInFile(edit) did %d redraws, want 1", got)
	}
}

func TestOverlayContextMenuEditActionSingleRedraw(t *testing.T) {
	ownframe.UseMemory(true)
	defer ownframe.UseMemory(false)

	a := newTestApp(t)
	defer a.Close()
	a.openFile("README.md")
	a.toggleEdit()
	ctx := context.Background()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	// Select first 4 characters and open context menu.
	a.editAnchor = 0
	a.editCaret = 4
	rows := a.contextMenuForPage("code-body")
	if !a.presentMenu(40, 50, rows) {
		t.Fatal("presentMenu failed")
	}

	// Cut via menu item must run exactly 1 redraw (not double redraw).
	genBefore := a.Page().Probe().Generation()
	redrawsBefore := a.Page().Probe().Stats().Redraws
	if err := a.runMenuItem(ctx, "cut"); err != nil {
		t.Fatal(err)
	}
	if a.menuOpen || a.View().MenuOpen {
		t.Fatal("menu stayed open after cut")
	}
	if got := a.Page().Probe().Generation() - genBefore; got != 1 {
		t.Fatalf("runMenuItem(cut) used %d generations, want 1", got)
	}
	if got := a.Page().Probe().Stats().Redraws - redrawsBefore; got != 1 {
		t.Fatalf("runMenuItem(cut) did %d redraws, want 1", got)
	}

	// Undo via menu item must run exactly 1 redraw.
	if !a.presentMenu(40, 50, a.contextMenuForPage("code-body")) {
		t.Fatal("presentMenu failed")
	}
	genBefore = a.Page().Probe().Generation()
	redrawsBefore = a.Page().Probe().Stats().Redraws
	if err := a.runMenuItem(ctx, "undo"); err != nil {
		t.Fatal(err)
	}
	if a.menuOpen || a.View().MenuOpen {
		t.Fatal("menu stayed open after undo")
	}
	if got := a.Page().Probe().Generation() - genBefore; got != 1 {
		t.Fatalf("runMenuItem(undo) used %d generations, want 1", got)
	}
	if got := a.Page().Probe().Stats().Redraws - redrawsBefore; got != 1 {
		t.Fatalf("runMenuItem(undo) did %d redraws, want 1", got)
	}

	// No-op cut (no selection) must still close the menu in 1 redraw.
	a.editAnchor = 0
	a.editCaret = 0
	if !a.presentMenu(40, 50, a.contextMenuForPage("code-body")) {
		t.Fatal("presentMenu failed")
	}
	genBefore = a.Page().Probe().Generation()
	if err := a.runMenuItem(ctx, "cut"); err != nil {
		t.Fatal(err)
	}
	if a.menuOpen || a.View().MenuOpen {
		t.Fatal("menu stayed open after no-op cut")
	}
	if got := a.Page().Probe().Generation() - genBefore; got != 1 {
		t.Fatalf("runMenuItem(no-op cut) used %d generations, want 1", got)
	}
}

func TestOverlayTerminalToggleAndScrollGenerationCounts(t *testing.T) {
	a := newTerminalTestApp(t)
	defer a.Close()
	ctx := context.Background()
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	// Focus a form control first so toggleTerminal must blur focus.
	if err := a.Page().Form().Focus(ctx, "filter"); err != nil {
		t.Fatal(err)
	}
	if a.Page().Form().FocusID() != "filter" {
		t.Fatalf("focus = %q, want filter", a.Page().Form().FocusID())
	}

	// Ctrl+` toggles terminal open: must use 1 layout/generation, not 2.
	genBefore := a.Page().Probe().Generation()
	fullBefore := a.Page().Probe().Stats().FullLayouts
	if err := a.onKeyDown(ctx, "control"); err != nil {
		t.Fatal(err)
	}
	if err := a.onKeyDown(ctx, "`"); err != nil {
		t.Fatal(err)
	}
	if err := a.onKeyUp(ctx, "control"); err != nil {
		t.Fatal(err)
	}
	if !a.termOpen || !a.View().Terminal.Open {
		t.Fatal("terminal did not open")
	}
	if got := a.Page().Probe().Generation() - genBefore; got != 1 {
		t.Fatalf("Ctrl+` open used %d generations, want 1", got)
	}
	if got := a.Page().Probe().Stats().FullLayouts - fullBefore; got != 1 {
		t.Fatalf("Ctrl+` open did %d full layouts, want 1", got)
	}

	// Scrolling at boundary (Scroll==0, delta=-3) must be a 0-redraw no-op.
	genBefore = a.Page().Probe().Generation()
	if err := a.scrollTerminalPatched(ctx, -3); err != nil {
		t.Fatal(err)
	}
	if got := a.Page().Probe().Generation() - genBefore; got != 0 {
		t.Fatalf("boundary scrollTerminalPatched used %d generations, want 0", got)
	}

	// With enough scrollback, scrolling while Scroll>0 and <MaxScroll
	// patches #term-body in place (0 full layouts, 0 parses).
	if !scrollPatchOn {
		return
	}
	sendTerminalCommand(t, a, ctx, "seq 1 120; printf 'scroll-marker-%s\\n' ok")
	waitTerminalContains(t, a, "scroll-marker-ok")
	if err := a.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if a.terminalMaxScroll() < 10 {
		t.Fatalf("expected >= 10 scrollback lines, got %d", a.terminalMaxScroll())
	}

	// Step 1: 0 -> 3 transitions #term-tail visibility -> falls back cleanly.
	if err := a.scrollTerminalPatched(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if a.termScroll != 3 {
		t.Fatalf("termScroll = %d, want 3", a.termScroll)
	}

	// Step 2: 3 -> 6 keeps #term-tail visible and scroll buttons enabled -> patches in place.
	beforeStats := a.Page().Probe().Stats()
	genBefore = a.Page().Probe().Generation()
	if err := a.scrollTerminalPatched(ctx, 3); err != nil {
		t.Fatal(err)
	}
	if a.termScroll != 6 {
		t.Fatalf("termScroll = %d, want 6", a.termScroll)
	}
	if got := a.Page().Probe().Generation() - genBefore; got != 1 {
		t.Fatalf("patched terminal scroll used %d generations, want 1", got)
	}
	afterStats := a.Page().Probe().Stats()
	if afterStats.Redraws != beforeStats.Redraws || afterStats.FullLayouts != beforeStats.FullLayouts || afterStats.Parses != beforeStats.Parses {
		t.Fatalf("patched terminal scroll caused full redraw: redraws %d->%d fullLayouts %d->%d parses %d->%d",
			beforeStats.Redraws, afterStats.Redraws, beforeStats.FullLayouts, afterStats.FullLayouts, beforeStats.Parses, afterStats.Parses)
	}
}
