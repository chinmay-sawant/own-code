package app

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"
)

func bigUndoText() string { return strings.Repeat("0123456789abcdef0123456789abcde\n", 80<<10) }

func pasteAt(t *testing.T, a *App, text string) {
	t.Helper()
	a.setSingleCursor(0, 0)
	if err := a.onPaste(context.Background(), text); err != nil {
		t.Fatal(err)
	}
}

func reopenEditing(t *testing.T, dir, path string) *App {
	t.Helper()
	a := recoveryApp(t, dir)
	a.openFileIn(0, path)
	if a.edit == nil || a.edit.Path != path {
		a.toggleEdit()
	}
	return a
}

// A history that finishes loading after the first new edit is dropped.
func TestPersistentUndoLimitsStaleLoad(t *testing.T) {
	dir := recoveryRoot(t)
	writeFile(t, dir, "big.txt", bigUndoText())
	a := reopenEditing(t, dir, "big.txt")
	pasteAt(t, a, "old edit ")
	if !a.savePath("big.txt") {
		t.Fatal(a.toast)
	}
	a.Close()

	b := reopenEditing(t, dir, "big.txt")
	if b.undoLoad == nil {
		t.Fatal("expected a background load")
	}
	saved := b.edit.Text()
	pasteAt(t, b, "new edit ")
	b.waitUndoLoad()
	if len(b.editUndo) != 1 {
		t.Fatal("stale history installed", len(b.editUndo))
	}
	if err := b.onUndo(context.Background()); err != nil || b.edit.Text() != saved {
		t.Fatal("undo after stale load", err)
	}
}

// Over quota the oldest steps go first; an entry that cannot fit leaves an
// empty stack and the file as it was.
func TestPersistentUndoLimitsPruning(t *testing.T) {
	ctx := context.Background()
	dir := recoveryRoot(t)
	a := reopenEditing(t, dir, "a.go")
	a.persistUndo().store.MaxFileBytes = 1500
	var texts []string
	for i := range 8 {
		texts = append(texts, a.edit.Text())
		// Replacing everything makes each undo step carry the old text.
		if err := a.onSelectAll(ctx); err != nil {
			t.Fatal(err)
		}
		if err := a.onPaste(ctx, strconv.Itoa(i)+strings.Repeat("x", 300)); err != nil {
			t.Fatal(err)
		}
	}
	if !a.savePath("a.go") {
		t.Fatal(a.toast)
	}
	saved := a.edit.Text()
	a.Close()

	b := reopenEditing(t, dir, "a.go")
	kept := len(b.editUndo)
	if kept == 0 || kept >= 8 {
		t.Fatal("kept", kept)
	}
	for i := range kept {
		if err := b.onUndo(ctx); err != nil || b.edit.Text() != texts[7-i] {
			t.Fatal("newest steps not preserved", i, err)
		}
	}
	for range kept {
		if err := b.onRedo(ctx); err != nil {
			t.Fatal(err)
		}
	}
	b.persistUndo().store.MaxTotalBytes = 1
	if !b.savePath("a.go") {
		t.Fatal(b.toast)
	}
	b.Close()

	c := reopenEditing(t, dir, "a.go")
	if len(c.editUndo)+len(c.editRedo) != 0 || c.edit.Text() != saved {
		t.Fatal("expected an empty stack and unchanged text")
	}
}

func TestPersistentUndoMeasureLargeHistory(t *testing.T) {
	dir := recoveryRoot(t)
	writeFile(t, dir, "big.txt", bigUndoText())
	a := reopenEditing(t, dir, "big.txt")
	for i := range 100 {
		pasteAt(t, a, "step "+strconv.Itoa(i)+" ")
	}
	start := time.Now()
	if !a.savePath("big.txt") {
		t.Fatal(a.toast)
	}
	save := time.Since(start)
	a.Close()
	b := reopenEditing(t, dir, "big.txt")
	start = time.Now()
	if err := b.onUndo(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Logf("2.5 MiB, 100 steps: save %v, first undo after restart %v, kept %d", save, time.Since(start), len(b.editUndo)+len(b.editRedo))
	if len(b.editUndo) != 99 {
		t.Fatal("history not restored", len(b.editUndo))
	}
}
