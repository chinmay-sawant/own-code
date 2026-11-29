package app

import (
	"context"
	"strings"
	"testing"
	"time"
)

// bufText is the buffer without the trailing newline the editor keeps.
func bufText(app *App) string { return strings.TrimSuffix(app.edit.Text(), "\n") }

// typeRunes types s one rune at a time through the real edit path.
func typeRunes(t *testing.T, app *App, s string) {
	t.Helper()

	for _, r := range s {
		if err := app.onType(context.Background(), string(r)); err != nil {
			t.Fatal(err)
		}
	}
}

func coalesceApp(t *testing.T) (*App, *time.Time) {
	t.Helper()

	app := newTestApp(t)
	enterEditAtFirstLine(t, app)
	app.edit.SetText("")
	app.editCaret, app.editAnchor = 0, 0
	app.commitEditBuffer()
	app.editUndo, app.editRedo = nil, nil
	app.resetEditRun()

	now := time.Unix(1_000_000, 0)
	prev := editClock
	editClock = func() time.Time { return now }

	t.Cleanup(func() { editClock = prev })

	return app, &now
}

func TestTypingUndoesByWord(t *testing.T) {
	app, _ := coalesceApp(t)
	ctx := context.Background()

	typeRunes(t, app, "hello world")

	if got := bufText(app); got != "hello world" {
		t.Fatalf("typed %q", got)
	}

	if n := len(app.editUndo); n != 2 {
		t.Fatalf("undo records = %d, want 2 (one per word)", n)
	}

	for _, want := range []string{"hello", ""} {
		if err := app.onUndo(ctx); err != nil {
			t.Fatal(err)
		}

		if got := bufText(app); got != want {
			t.Fatalf("after undo: %q, want %q", got, want)
		}
	}

	for _, want := range []string{"hello", "hello world"} {
		if err := app.onRedo(ctx); err != nil {
			t.Fatal(err)
		}

		if got := bufText(app); got != want {
			t.Fatalf("after redo: %q, want %q", got, want)
		}
	}
}

func TestPauseEndsTypingRun(t *testing.T) {
	app, now := coalesceApp(t)

	typeRunes(t, app, "abc")

	*now = now.Add(editCoalesceGap + time.Millisecond)

	typeRunes(t, app, "def")

	if n := len(app.editUndo); n != 2 {
		t.Fatalf("undo records = %d, want 2 (a pause splits the run)", n)
	}

	if err := app.onUndo(context.Background()); err != nil || bufText(app) != "abc" {
		t.Fatalf("undo gave %q, want abc", bufText(app))
	}
}

func TestPasteIsOneStepAndEndsRun(t *testing.T) {
	app, _ := coalesceApp(t)
	ctx := context.Background()

	typeRunes(t, app, "ab")

	if err := app.onPaste(ctx, "PASTED TEXT\nover lines"); err != nil {
		t.Fatal(err)
	}

	typeRunes(t, app, "cd")

	want := "abPASTED TEXT\nover linescd"
	if got := bufText(app); got != want {
		t.Fatalf("buffer %q, want %q", got, want)
	}

	// typing "cd" | the paste | typing "ab"
	for _, step := range []string{"abPASTED TEXT\nover lines", "ab", ""} {
		if err := app.onUndo(ctx); err != nil {
			t.Fatal(err)
		}

		if got := bufText(app); got != step {
			t.Fatalf("undo gave %q, want %q", got, step)
		}
	}
}

func TestBackspacesUndoTogether(t *testing.T) {
	app, now := coalesceApp(t)
	ctx := context.Background()

	typeRunes(t, app, "abcdef")

	*now = now.Add(editCoalesceGap + time.Millisecond)

	for range 4 {
		if err := app.onBackspace(ctx); err != nil {
			t.Fatal(err)
		}
	}

	if got := bufText(app); got != "ab" {
		t.Fatalf("after backspaces %q", got)
	}

	if err := app.onUndo(ctx); err != nil || bufText(app) != "abcdef" {
		t.Fatalf("one undo should restore all four deletes, got %q", bufText(app))
	}
}

func TestCaretJumpEndsRun(t *testing.T) {
	app, _ := coalesceApp(t)

	typeRunes(t, app, "abc")

	app.editCaret, app.editAnchor = 0, 0

	typeRunes(t, app, "x")

	if got := bufText(app); got != "xabc" {
		t.Fatalf("buffer %q", got)
	}

	if err := app.onUndo(context.Background()); err != nil || bufText(app) != "abc" {
		t.Fatalf("undo gave %q, want abc (the jump started a new step)", bufText(app))
	}
}

func TestTypingAfterClearedHistoryIsStillUndoable(t *testing.T) {
	app, _ := coalesceApp(t)

	typeRunes(t, app, "abc")

	app.editUndo, app.editRedo = nil, nil

	typeRunes(t, app, "d")

	if len(app.editUndo) == 0 {
		t.Fatal("an edit after history was cleared left nothing to undo")
	}
}
