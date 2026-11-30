package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRecentFileSwitcherFiltersCyclesAndSelects(t *testing.T) {
	a := newTestApp(t)
	ctx := context.Background()
	current := activePathOf(a)
	a.recent = []string{current, "Makefile", "backend/probe.go"}

	a.ctrl = true
	if err := a.onKeyDown(ctx, "tab"); err != nil {
		t.Fatal(err)
	}
	rows := a.View().Palette.Rows
	if len(rows) != 3 || rows[a.paletteIndex].Path != "Makefile" {
		t.Fatalf("recent rows = %+v, selected %d", rows, a.paletteIndex)
	}
	writeShot(t, a, "recent-file-switcher")

	a.paletteQuery = "probe"
	filtered := a.recentPaletteRows()
	if len(filtered) != 1 || filtered[0].Path != "backend/probe.go" {
		t.Fatalf("filtered recent rows = %+v", filtered)
	}
	a.paletteQuery = ""
	a.paletteIndex = 1

	if err := a.onKeyDown(ctx, "tab"); err != nil {
		t.Fatal(err)
	}
	if got := a.paletteRows()[a.paletteIndex].Path; got != "backend/probe.go" {
		t.Fatalf("cycled selection = %q, want backend/probe.go", got)
	}
	a.shift = true
	if err := a.onKeyDown(ctx, "tab"); err != nil {
		t.Fatal(err)
	}
	a.shift = false

	if err := a.onKeyUp(ctx, "control"); err != nil {
		t.Fatal(err)
	}
	if got := activePathOf(a); got != "Makefile" {
		t.Fatalf("active = %q after releasing Ctrl, want Makefile", got)
	}
	if a.View().Palette.Open {
		t.Fatal("recent-file switcher stayed open after selection")
	}
}

func TestVSCodeKeymapImportParsesAndAppliesSupportedCommands(t *testing.T) {
	a := newTestApp(t)
	a.settings.Keymap = map[string]string{"history-forward": "Ctrl+Shift+O"}

	path := filepath.Join(t.TempDir(), "keybindings.json")
	data := []byte(`[
  // VS Code allows comments and trailing commas.
  {"key":"ctrl+alt+f", "command":"editor.action.find"},
  {"key":"ctrl+shift+p", "command":"workbench.action.quickOpen"},
  {"key":"ctrl+shift+p", "command":"workbench.action.navigateBack"},
  {"key":"ctrl+k ctrl+c", "command":"editor.action.find"},
  {"key":"ctrl+q", "command":"editor.action.startFindReplaceAction", "when":"editorTextFocus"},
  {"key":"ctrl+x", "command":"custom.unknown", "note":"// remains text, comma too,"},
]`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}

	report, err := a.importVSCodeKeymapFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if report.Imported != 1 || report.Skipped != 5 || report.Conflicts != 2 {
		t.Fatalf("import report = %+v", report)
	}
	if got := a.keymapChord("find-in-file"); got != "Ctrl+Alt+F" {
		t.Fatalf("find-in-file chord = %q", got)
	}
	if got := a.keymapChord("quick-open"); got != "Ctrl+P" {
		t.Fatalf("conflicted quick-open chord = %q, want default Ctrl+P", got)
	}
	if got := a.keymapChord("history-forward"); got != "Ctrl+Shift+O" {
		t.Fatalf("unmentioned binding = %q, want existing override", got)
	}

	a.settingsOpen = true
	a.settingsTab = "keyboard"
	a.refresh()
	if err := a.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}
	writeShot(t, a, "keymap-import-settings")
}
