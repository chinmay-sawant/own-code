package app

import (
	"context"
	"testing"
)

// Every catalog default must be unique, or one chord would run two actions.
func TestKeymapDefaultChordsAreUnique(t *testing.T) {
	t.Parallel()

	seen := map[string]string{}

	for _, e := range keymapCatalog() {
		norm, ok := normalizeChord(e.Default)
		if !ok {
			t.Fatalf("%s: default %q does not parse", e.Action, e.Default)
		}

		if other, dup := seen[norm]; dup {
			t.Fatalf("%s and %s share the default chord %s", e.Action, other, norm)
		}

		seen[norm] = e.Action
	}
}

func TestSwapAndDisplayChords(t *testing.T) {
	app := swapApp(t)
	ctx := context.Background()

	press := func(key string) {
		t.Helper()

		app.ctrl, app.shift = true, true
		defer func() { app.ctrl, app.shift = false, false }()

		if err := app.onKeyDown(ctx, key); err != nil {
			t.Fatal(err)
		}
	}

	left, right := app.tabs[0], app.tabs2[0]

	press("backslash")

	if app.tabs[0] != right || app.tabs2[0] != left {
		t.Fatalf("Ctrl+Shift+\\ did not swap: %v | %v", app.tabs, app.tabs2)
	}

	if !app.split {
		t.Fatal("Ctrl+Shift+\\ must not close the split")
	}

	off := app.lineNumbersOff
	press("n")

	if app.lineNumbersOff == off {
		t.Fatal("Ctrl+Shift+N did not toggle line numbers")
	}

	ws := app.whitespaceOn
	press("b")

	if app.whitespaceOn == ws {
		t.Fatal("Ctrl+Shift+B did not toggle whitespace")
	}

	// Rebinding kills the default and the new chord takes over.
	app.settings.Keymap = map[string]string{actionToggleWhitespace: "Ctrl+Shift+U"}
	ws = app.whitespaceOn
	press("b")

	if app.whitespaceOn != ws {
		t.Fatal("old chord still fires after a rebind")
	}

	press("u")

	if app.whitespaceOn == ws {
		t.Fatal("rebound chord did not fire")
	}
}
