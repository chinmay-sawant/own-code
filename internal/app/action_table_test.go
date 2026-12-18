package app

import (
	"context"
	"testing"

	"github.com/chinmay-sawant/ownframe"
)

func TestActionTableCoversKeymapCatalog(t *testing.T) {
	t.Parallel()

	catalog := keymapCatalog()
	if len(catalog) == 0 {
		t.Fatal("keymapCatalog is empty")
	}

	for _, entry := range catalog {
		spec, ok := lookupActionSpec(entry.Action)
		if !ok {
			t.Fatalf("keymapCatalog action %q is missing from actionRegistry", entry.Action)
		}
		if spec.ID != entry.Action {
			t.Fatalf("actionRegistry[%q].ID = %q", entry.Action, spec.ID)
		}
		if spec.Handler == nil {
			t.Fatalf("actionRegistry[%q] has nil Handler", entry.Action)
		}
	}

	if ids := registeredActionIDs(); len(ids) < len(catalog) {
		t.Fatalf("registeredActionIDs = %d, want >= %d", len(ids), len(catalog))
	}

	app := newTestApp(t)
	if handled, err := app.executeCatalogAction(context.Background(), "nonexistent-action"); handled || err != nil {
		t.Fatalf("unknown action = (%v, %v), want (false, nil)", handled, err)
	}
}

func TestActionTableExecuteCatalogParity(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	actions := []string{
		"mode-changes",
		"mode-explorer",
		"toggle-details",
		"toggle-wrap",
		"toggle-blame",
		"toggle-sticky",
		"toggle-split",
		actionSwapEditors,
		actionToggleLineNumbers,
		actionToggleWhitespace,
		"focus-left",
		"focus-right",
		"cycle-pane",
		"quick-open",
		"find-in-file",
		"workspace-search",
	}

	for _, id := range actions {
		a1 := newTestApp(t)
		a2 := newTestApp(t)

		a1.toggleSplit()
		a2.toggleSplit()

		if err := a1.runKeymapAction(ctx, id); err != nil {
			t.Fatalf("runKeymapAction(%q): %v", id, err)
		}
		handled, err := a2.executeCatalogAction(ctx, id)
		if err != nil || !handled {
			t.Fatalf("executeCatalogAction(%q) = (%v, %v)", id, handled, err)
		}

		v1, v2 := a1.View(), a2.View()
		if v1.Mode != v2.Mode || v1.Details != v2.Details || v1.Wrap != v2.Wrap ||
			v1.BlameOn != v2.BlameOn || v1.Split != v2.Split ||
			v1.FocusedPane != v2.FocusedPane || v1.LineNumbers != v2.LineNumbers ||
			v1.Palette.Open != v2.Palette.Open || v1.FindOpen != v2.FindOpen ||
			v1.Search.Open != v2.Search.Open || v1.DevOn != v2.DevOn {
			t.Fatalf("action %q state mismatch:\n  runKeymapAction: %+v\n  executeCatalog:  %+v", id,
				[]any{v1.Mode, v1.Details, v1.Wrap, v1.BlameOn, v1.Split, v1.FocusedPane, v1.LineNumbers, v1.Palette.Open, v1.FindOpen, v1.Search.Open, v1.DevOn},
				[]any{v2.Mode, v2.Details, v2.Wrap, v2.BlameOn, v2.Split, v2.FocusedPane, v2.LineNumbers, v2.Palette.Open, v2.FindOpen, v2.Search.Open, v2.DevOn})
		}
	}

	// Fixed devtools actions match click-dispatch behavior.
	for _, id := range []string{"devtools", "devtools-alt"} {
		a1 := newTestApp(t)
		a2 := newTestApp(t)
		if err := a1.onClick(ctx, ownframe.Box{Action: "devtools"}); err != nil {
			t.Fatalf("onClick(devtools): %v", err)
		}
		if handled, err := a2.executeCatalogAction(ctx, id); err != nil || !handled {
			t.Fatalf("executeCatalogAction(%q) = (%v, %v)", id, handled, err)
		}
		if a1.devOn != a2.devOn || a1.View().DevOn != a2.View().DevOn {
			t.Fatalf("%q DevOn = (%v, %v), want (%v, %v)", id, a2.devOn, a2.View().DevOn, a1.devOn, a1.View().DevOn)
		}
	}
}

func TestActionTableOverlayAndTerminalPrecedence(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	app := newTestApp(t)
	app.toggleSplit()
	app.setFocusGroup(0)

	// Pre-terminal global chords still focus panes even when terminal has focus.
	app.termOpen = true
	app.termFocus = true
	app.ctrl = true
	if err := app.onKeyDown(ctx, "2"); err != nil {
		t.Fatalf("ctrl+2 while terminal focused: %v", err)
	}
	app.ctrl = false
	if app.focusGroup != 1 {
		t.Fatalf("focusGroup = %d, want 1", app.focusGroup)
	}

	// Plain keys while terminal has focus do not switch mode.
	if err := app.onKeyDown(ctx, "2"); err != nil {
		t.Fatalf("plain 2 while terminal focused: %v", err)
	}
	if app.mode != "explorer" {
		t.Fatalf("mode = %q while terminal focused, want explorer", app.mode)
	}
	app.termFocus = false

	// select-all-files AllowFocus blocks text inputs, allows non-input focus in changes mode.
	app.setMode(ctx, "changes")
	if err := app.openWorkspaceSearch(ctx); err != nil {
		t.Fatalf("openWorkspaceSearch: %v", err)
	}
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatalf("redraw workspace search: %v", err)
	}
	if err := app.page.Form().Focus(ctx, "workspace-search"); err != nil {
		t.Fatalf("focus workspace-search: %v", err)
	}
	app.selected = map[string]bool{}
	handled, err := app.executeCatalogAction(ctx, "select-all-files")
	if err != nil || !handled {
		t.Fatalf("executeCatalogAction(select-all-files) = (%v, %v)", handled, err)
	}
	if len(app.selected) != 0 {
		t.Fatalf("select-all-files leaked into workspace-search input: %v", app.selected)
	}
	if err := app.closeWorkspaceSearch(ctx); err != nil {
		t.Fatalf("closeWorkspaceSearch: %v", err)
	}

	if err := app.page.Form().Focus(ctx, ""); err != nil {
		t.Fatalf("blur filter: %v", err)
	}
	handled, err = app.executeCatalogAction(ctx, "select-all-files")
	if err != nil || !handled {
		t.Fatalf("executeCatalogAction(select-all-files) = (%v, %v)", handled, err)
	}
	if len(app.selected) == 0 {
		t.Fatal("select-all-files did not select changes files")
	}
}

func TestActionTableCustomKeymapAndClickDispatch(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	app := newTestApp(t)

	// Rebind toggle-details from "3" to "Ctrl+Shift+U" and verify old chord is dead.
	app.applyKeymapChord("toggle-details", "Ctrl+Shift+U")

	if err := app.onKeyDown(ctx, "3"); err != nil {
		t.Fatalf("plain 3 after rebind: %v", err)
	}
	if app.details {
		t.Fatal("old chord '3' still toggled details after rebind")
	}

	app.ctrl = true
	app.shift = true
	if err := app.onKeyDown(ctx, "u"); err != nil {
		t.Fatalf("rebound Ctrl+Shift+U: %v", err)
	}
	app.ctrl = false
	app.shift = false
	if !app.details {
		t.Fatal("rebound Ctrl+Shift+U did not toggle details")
	}

	// Click table dispatches split axis actions and keeps focus semantics.
	if err := app.onClick(ctx, ownframe.Box{Action: "split-vertical"}); err != nil {
		t.Fatalf("click split-vertical: %v", err)
	}
	if app.SplitAxis() != splitAxisVertical {
		t.Fatalf("SplitAxis = %v, want vertical", app.SplitAxis())
	}

	if err := app.onClick(ctx, ownframe.Box{Action: "split-axis-cycle"}); err != nil {
		t.Fatalf("click split-axis-cycle: %v", err)
	}
	if app.SplitAxis() != splitAxisGrid {
		t.Fatalf("SplitAxis after cycle = %v, want grid", app.SplitAxis())
	}
}
