package app

import (
	"context"
	"testing"
)

// The window names a caret key held with a modifier "shift+arrowright", and
// may report it before the modifier itself. The editor must act on it.
func TestEditorTakesCombinedCaretKeyNames(t *testing.T) {
	const text = "one two\nthree\nfour\n"

	cases := []struct {
		key           string
		start         int
		anchor, caret int
		text          string
	}{
		{"shift+arrowright", 0, 0, 1, text},
		{"shift+end", 0, 0, 7, text},
		{"shift+home", 5, 5, 0, text},
		{"shift+arrowdown", 0, 0, 8, text},
		{"ctrl+arrowright", 0, 3, 3, text},
		{"ctrl+shift+arrowright", 0, 0, 3, text},
		{"ctrl+shift+arrowdown", 0, 6, 6, "three\none two\nfour\n"},
	}

	for _, c := range cases {
		t.Run(c.key, func(t *testing.T) {
			app := newTestApp(t)
			enterEditAtFirstLine(t, app)
			app.edit.SetText(text)
			app.setSingleCursor(c.start, c.start)

			if err := app.onKeyDown(context.Background(), c.key); err != nil {
				t.Fatal(err)
			}

			if got := app.edit.Text(); got != c.text {
				t.Fatalf("text = %q, want %q", got, c.text)
			}

			if app.editAnchor != c.anchor || app.editCaret != c.caret {
				t.Fatalf("anchor %d caret %d, want %d and %d", app.editAnchor, app.editCaret, c.anchor, c.caret)
			}
		})
	}
}

func TestPlainCaretKeyLeavesOtherNamesAlone(t *testing.T) {
	for _, key := range []string{"a", "enter", "ctrl+enter", "alt+c", "alt+arrowleft", "arrowup", "+"} {
		app := &App{}
		if got := app.plainCaretKey(key); got != key || app.ctrl || app.shift {
			t.Errorf("plainCaretKey(%q) = %q, ctrl %v, shift %v", key, got, app.ctrl, app.shift)
		}
	}
}
