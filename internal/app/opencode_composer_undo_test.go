package app

import (
	"context"
	"testing"
	"time"
)

// composerTestApp returns an app whose chat composer is focused, with a fake
// clock, and a helper that feeds the composer one input event.
func composerTestApp(t *testing.T) (*App, *time.Time, func(string)) {
	t.Helper()

	app := newRunTestApp(t)
	app.openCode.panelOpen = true
	app.openCode.connected = true // the composer is disabled until connected
	app.refresh()

	ctx := context.Background()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	if err := app.Page().Form().Focus(ctx, "opencode-prompt"); err != nil {
		t.Fatalf("composer not focusable: %v", err)
	}

	now := time.Unix(2_000_000, 0)
	prev := editClock
	editClock = func() time.Time { return now }

	t.Cleanup(func() { editClock = prev })

	return app, &now, func(text string) { app.onOpenCodePromptChange(text) }
}

// typeInto feeds s into the composer one rune at a time, as typing does.
func typeInto(set func(string), cur *string, s string) {
	for _, r := range s {
		*cur += string(r)
		set(*cur)
	}
}

func TestComposerPasteUndoesInOneStep(t *testing.T) {
	app, _, set := composerTestApp(t)
	ctx := context.Background()

	cur := ""
	typeInto(set, &cur, "ab")

	cur += " a long pasted block\nof text over lines"
	set(cur)

	if err := app.onUndo(ctx); err != nil {
		t.Fatal(err)
	}

	if got := app.openCode.composer.text; got != "ab" {
		t.Fatalf("one undo should remove the whole paste, got %q", got)
	}

	if err := app.onRedo(ctx); err != nil {
		t.Fatal(err)
	}

	if got := app.openCode.composer.text; got != cur {
		t.Fatalf("redo should restore the paste, got %q", got)
	}
}

func TestComposerTypingUndoesByWord(t *testing.T) {
	app, _, set := composerTestApp(t)
	ctx := context.Background()

	cur := ""
	typeInto(set, &cur, "hello big world")

	for _, want := range []string{"hello big", "hello", ""} {
		if err := app.onUndo(ctx); err != nil {
			t.Fatal(err)
		}

		if got := app.openCode.composer.text; got != want {
			t.Fatalf("undo gave %q, want %q", got, want)
		}
	}

	// Nothing left: another undo is a no-op, never a hunk revert.
	if err := app.onUndo(ctx); err != nil || app.openCode.composer.text != "" {
		t.Fatalf("extra undo changed the composer: %q %v", app.openCode.composer.text, err)
	}
}

func TestComposerPauseAndBackspaces(t *testing.T) {
	app, now, set := composerTestApp(t)
	ctx := context.Background()

	cur := ""
	typeInto(set, &cur, "abcdef")

	*now = now.Add(editCoalesceGap + time.Millisecond)

	for range 3 {
		cur = cur[:len(cur)-1]
		set(cur)
	}

	if got := app.openCode.composer.text; got != "abc" {
		t.Fatalf("after deletes %q", got)
	}

	if err := app.onUndo(ctx); err != nil || app.openCode.composer.text != "abcdef" {
		t.Fatalf("one undo should restore all three deletes, got %q", app.openCode.composer.text)
	}
}

func TestComposerHistoryResetsWhenTextSetFromOutside(t *testing.T) {
	app, _, set := composerTestApp(t)

	cur := ""
	typeInto(set, &cur, "draft")

	// A send clears the composer without going through an input event.
	app.openCode.composer.text = ""

	cur = "n"
	set(cur)

	if err := app.onUndo(context.Background()); err != nil {
		t.Fatal(err)
	}

	if got := app.openCode.composer.text; got != "" {
		t.Fatalf("undo must not resurrect the sent draft, got %q", got)
	}
}

func TestUndoInOtherTextFieldNeverRevertsHunks(t *testing.T) {
	app, _, _ := composerTestApp(t)

	if err := app.Page().Form().Focus(context.Background(), "opencode-prompt"); err != nil {
		t.Fatal(err)
	}

	app.revertUndo = []revertUndoEntry{{}}
	app.diffSource = "working"

	if err := app.onUndo(context.Background()); err != nil {
		t.Fatal(err)
	}

	if len(app.revertUndo) != 1 {
		t.Fatal("Ctrl+Z in a text field reverted a diff hunk")
	}
}
