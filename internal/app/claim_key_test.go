package app

import (
	"context"
	"strings"
	"testing"
)

// pressWindowKey does what the window does with one Tab, Shift+Tab or Escape:
// unless the page claims the press, Tab moves focus and Escape blurs first.
func pressWindowKey(t *testing.T, app *App, key string, shift bool) {
	t.Helper()

	ctx := context.Background()
	page, form := app.Page().Edit(), app.Page().Form()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	if shift {
		must(page.KeyDown(ctx, "shift"))
		defer func() { must(page.KeyUp(ctx, "shift")) }()
	}

	if !page.ClaimKey(key) {
		switch {
		case key == "tab":
			if shift {
				must(form.FocusPrev(ctx))
			} else {
				must(form.FocusNext(ctx))
			}

			if form.FocusID() != "" {
				return
			}
		case form.FocusID() != "":
			must(form.Focus(ctx, ""))
		}
	}

	must(page.KeyDown(ctx, key))
	must(page.KeyUp(ctx, key))
}

func TestTabIndentsWhileTheEditorOwnsTheKeys(t *testing.T) {
	ctx := context.Background()
	app := openLongGoFile(t)
	app.toggleEdit()
	app.setSingleCursor(0, 0)
	before := app.edit.Text()

	if err := app.Page().Edit().Type(ctx, "q"); err != nil {
		t.Fatal(err)
	}

	pressWindowKey(t, app, "tab", false)

	if err := app.Page().Edit().Type(ctx, "t"); err != nil {
		t.Fatal(err)
	}

	if got, want := app.edit.Text(), "q"+tabSpaces+"t"+before; got != want {
		t.Fatalf("text starts %q, want %q", got[:12], want[:12])
	}

	if focus := app.Page().Form().FocusID(); focus != "" {
		t.Fatalf("Tab moved focus to %q", focus)
	}

	pressWindowKey(t, app, "tab", true)

	if got := app.edit.Text(); !strings.HasPrefix(got, "q"+tabSpaces+"t") {
		t.Fatalf("Shift+Tab on an unindented line changed it: %q", got[:12])
	}

	// A selection over several lines indents and outdents all of them.
	text := app.edit.Text()
	second := strings.Index(text, "\n") + 1
	third := second + strings.Index(text[second:], "\n") + 1
	app.setSingleCursor(0, third+2)
	pressWindowKey(t, app, "tab", false)

	lines := strings.SplitN(app.edit.Text(), "\n", 4)
	if !strings.HasPrefix(lines[0], tabSpaces) || !strings.HasPrefix(lines[2], tabSpaces) {
		t.Fatalf("indented lines = %q", lines[:3])
	}

	pressWindowKey(t, app, "tab", true)

	if app.edit.Text() != text {
		t.Fatalf("Shift+Tab did not undo the indent: %q", app.edit.Text()[:24])
	}
}

func TestTabMovesFocusWhenTheEditorDoesNotOwnTheKeys(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name string
		open func(*testing.T, *App)
	}{
		{"not editing", func(*testing.T, *App) {}},
		{"a field", func(t *testing.T, app *App) {
			app.toggleEdit()
			if err := app.Page().Form().Focus(ctx, "filter"); err != nil {
				t.Fatal(err)
			}
		}},
		{"a control", func(t *testing.T, app *App) {
			app.toggleEdit()
			app.refresh()
			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}
			if err := app.Page().Form().FocusNext(ctx); err != nil {
				t.Fatal(err)
			}
		}},
		{"settings", func(_ *testing.T, app *App) {
			app.toggleEdit()
			app.settingsOpen = true
			app.refresh()
		}},
		{"a dialog", func(_ *testing.T, app *App) {
			app.toggleEdit()
			app.commitDialogOpen = true
			app.refresh()
		}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			app := openLongGoFile(t)
			c.open(t, app)
			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}

			focus := app.Page().Form().FocusID()
			text := ""
			if app.edit != nil {
				text = app.edit.Text()
			}

			pressWindowKey(t, app, "tab", false)

			if got := app.Page().Form().FocusID(); got == focus || got == "" {
				t.Fatalf("focus stayed %q", got)
			}
			if app.edit != nil && app.edit.Text() != text {
				t.Fatal("Tab changed the file")
			}
		})
	}
}

// The first Escape leaves the field, the second leaves edit mode.
func TestEscapeInAFieldKeepsEditing(t *testing.T) {
	ctx := context.Background()

	for _, field := range openFields() {
		t.Run(field.name, func(t *testing.T) {
			app := openLongGoFile(t)
			app.toggleEdit()
			field.open(t, app)
			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}
			if err := app.Page().Form().Focus(ctx, field.id); err != nil {
				t.Fatal(err)
			}
			text := app.edit.Text()

			pressWindowKey(t, app, "escape", false)

			if !app.editing || app.edit.Text() != text {
				t.Fatalf("editing %v after Escape in %s", app.editing, field.id)
			}
			if focus := app.Page().Form().FocusID(); focus == field.id {
				t.Fatalf("Escape left focus in %q", focus)
			}
		})
	}

	app := openLongGoFile(t)
	app.toggleEdit()
	if err := app.Page().Form().Focus(ctx, "filter"); err != nil {
		t.Fatal(err)
	}

	pressWindowKey(t, app, "escape", false)

	if focus := app.Page().Form().FocusID(); !app.editing || focus != "" {
		t.Fatalf("editing %v, focus %q", app.editing, focus)
	}

	pressWindowKey(t, app, "escape", false)

	if app.editing {
		t.Fatal("the second Escape kept edit mode")
	}
}

func TestTerminalKeepsTabAndEscape(t *testing.T) {
	app := newTerminalTestApp(t)
	defer app.Close()

	toggleTerminalForTest(t, app, context.Background())

	if !app.terminalOwnsKeys() {
		t.Fatal("the terminal does not own the keys")
	}

	if !app.Page().Edit().ClaimKey("tab") {
		t.Fatal("the window would take Tab from the terminal")
	}
}

func TestCtrlTabIsNotAFocusMove(t *testing.T) {
	ctx := context.Background()
	app := openLongGoFile(t)

	if err := app.Page().Edit().KeyDown(ctx, "control"); err != nil {
		t.Fatal(err)
	}

	pressWindowKey(t, app, "tab", false)

	if !app.paletteOpen || app.paletteMode != paletteModeRecent {
		t.Fatal("Ctrl+Tab did not open the recent switcher")
	}
}
