package app

import (
	"context"
	"testing"
)

// The Settings panel has a switch for each toggle that used to live only in
// the command palette. Each click must flip the same state the palette does.
func TestSettingsPanelDisplaySwitches(t *testing.T) {
	a := newTestApp(t)
	ctx := context.Background()
	a.page.SetSize(minWidth, minHeight)
	a.openFile("README.md")

	clickID(t, a, "act-settings")

	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	panel, ok := boxByID(a.page.Boxes(), "settings-panel")
	if !ok {
		t.Fatal("settings panel missing")
	}

	press := func(id string) {
		t.Helper()
		scrollSettingsInto(t, a, id, panel)
		clickID(t, a, id)

		if err := a.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}

	lineNumbers, whitespace := a.lineNumbersOff, a.whitespaceOn
	wrap := a.wrapForPath("README.md")

	press("settings-toggle-linenumbers")
	press("settings-toggle-whitespace")
	press("settings-toggle-wrapfile")

	if a.lineNumbersOff == lineNumbers || a.whitespaceOn == whitespace || a.wrapForPath("README.md") == wrap {
		t.Fatalf("switches did not flip: off=%v ws=%v wrap=%v", a.lineNumbersOff, a.whitespaceOn, a.wrapForPath("README.md"))
	}

	if got := a.View().WhitespaceOn; got != a.whitespaceOn {
		t.Fatalf("view WhitespaceOn = %v, state = %v", got, a.whitespaceOn)
	}

	writeShot(t, a, "settings-display-switches")

	clickID(t, a, "settings-tab-lsp")

	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	before := a.settings.Format != nil && a.settings.Format.LSP

	press("lsp-format-save")

	if after := a.settings.Format != nil && a.settings.Format.LSP; after == before {
		t.Fatal("format on save switch did not flip")
	}

	if a.View().LSPFormatOnSave == before {
		t.Fatal("view does not show the new format on save state")
	}
}
