package app

import (
	"context"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

// openFields puts each text field a person can reach while a file is being
// edited on screen. The find bar and the branch filter are not drawn then,
// and the settings fields are covered by settingsOpen. The id is the field that then takes focus.
func openFields() []struct {
	name, id string
	open     func(*testing.T, *App)
} {
	ctx := context.Background()
	palette := func(mode string) func(*testing.T, *App) {
		return func(_ *testing.T, app *App) {
			app.showPalette(mode)
			app.refresh()
		}
	}

	return []struct {
		name, id string
		open     func(*testing.T, *App)
	}{
		{"filter", "filter", func(*testing.T, *App) {}},
		{"go to line", "palette", palette(paletteModeGoto)},
		{"symbol", "palette", palette(paletteModeSymbols)},
		{"quick open", "palette", palette(paletteModeFiles)},
		{"recent", "palette", palette(paletteModeRecent)},
		{"search", "workspace-search", func(_ *testing.T, app *App) { _ = app.openWorkspaceSearch(ctx) }},
		{"commit message", "commit-message", func(_ *testing.T, app *App) { app.commitDialogOpen = true; app.refresh() }},
		{"agent prompt", "opencode-prompt", func(_ *testing.T, app *App) {
			app.openCode.panelOpen, app.openCode.connected = true, true
			app.refresh()
		}},
		{"workspace replace", "workspace-replace", func(_ *testing.T, app *App) { _ = app.openWorkspaceReplace(ctx) }},
		{"new file name", "explorer-input", func(_ *testing.T, app *App) { _ = app.beginExplorerInput(ctx, "new-file", "", "") }},
		{"folder filter", "browse-filter", func(_ *testing.T, app *App) { app.fileMenu, app.browseOpen = true, true; app.refresh() }},
		{"project path", "project-path", func(_ *testing.T, app *App) { app.fileMenu, app.browseOpen = true, true; app.refresh() }},
		{"debug eval", "debug-eval-input", func(_ *testing.T, app *App) { app.details = true; app.refresh() }},
	}
}

func editorState(app *App) string {
	if app.edit == nil {
		return "edit mode ended"
	}

	return fmt.Sprintf("text %x, carets %v %d/%d, undo %d redo %d, editing %v",
		sha256.Sum256([]byte(app.edit.Text())), app.cursorSet().Selections, app.editAnchor, app.editCaret,
		len(app.editUndo), len(app.editRedo), app.editing)
}

func TestFieldsKeepTheirKeysWhileEditing(t *testing.T) {
	ctx := context.Background()

	for _, field := range openFields() {
		t.Run(field.name, func(t *testing.T) {
			app := openLongGoFile(t)
			app.toggleEdit()
			page := app.Page().Edit()
			form := app.Page().Form()

			// Leave something to undo and a selection to lose.
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(page.Type(ctx, "z"))
			app.setSingleCursor(0, 3)

			field.open(t, app)
			must(app.Page().Redraw(ctx))
			must(form.Focus(ctx, field.id))

			if got := form.FocusID(); got != field.id {
				t.Fatalf("focus = %q, want %q", got, field.id)
			}

			before := editorState(app)
			check := func(event string) {
				t.Helper()
				if got := editorState(app); got != before {
					t.Fatalf("%s changed the editor:\n%s\nwant:\n%s", event, got, before)
				}
			}

			// Releasing Ctrl in the recent switcher opens the pick.
			release := func(mod string) {
				if field.name != "recent" {
					must(page.KeyUp(ctx, mod))
				}
			}

			must(page.Type(ctx, "a"))
			must(page.Type(ctx, "b"))
			must(page.Type(ctx, "c"))
			must(page.Backspace(ctx))
			check("typing")

			if got := form.FormValue(field.id); !strings.Contains(got, "ab") {
				t.Fatalf("field = %q, want the typed text", got)
			}

			must(page.DeleteWord(ctx))
			must(page.Paste(ctx, "paste"))
			check("paste")
			must(page.SelectAll(ctx))
			check("select all")
			_, _, err := page.Cut(ctx)
			must(err)
			check("cut")
			must(page.Undo(ctx))
			must(page.Redo(ctx))
			check("undo")

			for _, key := range []string{"delete", "arrowleft", "shift+arrowdown", "ctrl+end", "tab"} {
				must(page.KeyDown(ctx, key))
				check(key)
				// The modifiers come up as their own events.
				release("shift")
				release("control")
			}

			for _, key := range []string{"v", "z", "y", "x", "a", "d", "slash"} {
				must(page.KeyDown(ctx, "control"))
				must(page.KeyDown(ctx, key))
				release("control")
				check("ctrl+" + key)
			}

			// One Enter is a key press and then a Submit. A jump may move the
			// caret, but the text and the history stay.
			text, undo := app.edit.Text(), len(app.editUndo)
			must(page.KeyDown(ctx, "enter"))
			must(page.Submit(ctx))
			if app.edit != nil && (app.edit.Text() != text || len(app.editUndo) != undo) {
				t.Fatalf("enter changed the text")
			}
		})
	}
}

// Escape closes the overlay and leaves the editor as it was.
func TestEscapeClosesTheOverlayAndKeepsEditing(t *testing.T) {
	ctx := context.Background()

	for _, field := range openFields() {
		if field.id != "palette" && field.id != "workspace-search" && field.id != "commit-message" {
			continue
		}

		t.Run(field.name, func(t *testing.T) {
			app := openLongGoFile(t)
			app.toggleEdit()
			field.open(t, app)
			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}

			// The window clears field focus before the app sees Escape.
			if err := app.Page().Form().Focus(ctx, ""); err != nil {
				t.Fatal(err)
			}
			if err := app.Page().Edit().KeyDown(ctx, "escape"); err != nil {
				t.Fatal(err)
			}

			if app.paletteOpen || app.searchOpen || app.commitDialogOpen || !app.editing {
				t.Fatalf("palette %v search %v commit %v editing %v",
					app.paletteOpen, app.searchOpen, app.commitDialogOpen, app.editing)
			}
		})
	}
}

// Clicking back in the text gives typing back to the editor.
func TestClickingTheEditorTakesTheKeysBack(t *testing.T) {
	ctx := context.Background()
	app := openLongGoFile(t)
	app.toggleEdit()

	if err := app.Page().Form().Focus(ctx, "filter"); err != nil {
		t.Fatal(err)
	}

	body, ok := boxByID(app.Page().Boxes(), "code-body")
	if !ok {
		t.Fatal("no code body")
	}

	if _, err := app.onPress(ctx, body, float64(body.X)+200, float64(body.Y)+50); err != nil {
		t.Fatal(err)
	}

	before := app.edit.Text()
	if err := app.Page().Edit().Type(ctx, "q"); err != nil {
		t.Fatal(err)
	}

	if app.edit.Text() == before {
		t.Fatal("typing did not reach the editor")
	}
}

// The window sends one Enter as a key press and then a Submit, even when the
// press has already closed what it was for.
func TestOneEnterNeverAlsoAddsANewline(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name, typed string
		open        func(*testing.T, *App)
	}{
		{"go to line", "3", func(_ *testing.T, app *App) { _ = app.openGotoPalette(ctx) }},
		{"symbol", "long", func(_ *testing.T, app *App) { _ = app.openSymbolPalette(ctx) }},
		{"completion", "", func(_ *testing.T, app *App) {
			app.showPopup(popupSpec{AnchorBottom: 10, Items: demoItems(3), OnSelect: func(popupItem, int) {}})
		}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			app := openLongGoFile(t)
			app.toggleEdit()
			before := app.edit.Text()
			c.open(t, app)
			page := app.Page().Edit()

			if c.typed != "" {
				if err := page.Type(ctx, c.typed); err != nil {
					t.Fatal(err)
				}
			}

			if err := page.KeyDown(ctx, "enter"); err != nil {
				t.Fatal(err)
			}
			if err := page.Submit(ctx); err != nil {
				t.Fatal(err)
			}

			if app.paletteOpen || app.popup.open || !app.editing {
				t.Fatalf("palette %v popup %v editing %v", app.paletteOpen, app.popup.open, app.editing)
			}
			if app.edit.Text() != before {
				t.Fatal("Enter also changed the text")
			}

			// The next Enter is the editor's again.
			if err := page.KeyDown(ctx, "enter"); err != nil {
				t.Fatal(err)
			}
			if err := page.Submit(ctx); err != nil {
				t.Fatal(err)
			}
			if app.edit.Text() == before {
				t.Fatal("the next Enter added no newline")
			}
		})
	}
}
