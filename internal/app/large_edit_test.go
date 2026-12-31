package app

import (
	"context"
	"strings"
	"testing"
)

// largeText is exactly maxEditableBytes long and maxEditableLines lines.
func largeText() string {
	const width = maxEditableBytes/maxEditableLines - 1
	const extra = maxEditableBytes % maxEditableLines
	long := strings.Repeat("a", width+1) + "\n"
	short := strings.Repeat("a", width) + "\n"
	return strings.Repeat(long, extra) + strings.Repeat(short, maxEditableLines-extra)
}

// replaceFirst overwrites the first rune, keeping the size.
func replaceFirst(t *testing.T, a *App, text string) {
	t.Helper()
	a.setSingleCursor(1, 0)
	if err := a.onPaste(context.Background(), text); err != nil {
		t.Fatal(err)
	}
}

func TestLargeEditLine20001StaysEditable(t *testing.T) {
	ctx := context.Background()
	dir := recoveryRoot(t)
	writeFile(t, dir, "lines.txt", strings.Repeat("x\n", maxFileLines))
	a := reopenEditing(t, dir, "lines.txt")
	check := func(step string) {
		t.Helper()
		doc := a.docs["lines.txt"]
		if doc.Truncated || !doc.CanEdit() {
			t.Fatalf("%s: truncated %v editable %v lines %d", step, doc.Truncated, doc.CanEdit(), len(doc.Lines))
		}
	}
	pasteAt(t, a, "new\n")
	a.commitEditBuffer()
	check("full commit")
	a.commitEditLine(a.docs["lines.txt"], 0, 0)
	check("line commit")
	if !a.savePath("lines.txt") {
		t.Fatal(a.toast)
	}
	check("save")
	if err := a.onUndo(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.onRedo(ctx); err != nil {
		t.Fatal(err)
	}
	a.finishEdit()
	check("finish")
}

// Past the editable limits the unsaved text stays editable; once saved it
// opens read-only, and undoing below the limit makes it editable again.
func TestLargeEditGrowthPastLimit(t *testing.T) {
	dir := recoveryRoot(t)
	writeFile(t, dir, "max.txt", largeText())
	a := reopenEditing(t, dir, "max.txt")
	a.waitUndoLoad()
	pasteAt(t, a, "one more\n")
	a.commitEditBuffer()
	if !a.docs["max.txt"].CanEdit() {
		t.Fatal("unsaved growth made the document read-only")
	}
	if !a.savePath("max.txt") {
		t.Fatal(a.toast)
	}
	if !a.docs["max.txt"].LargeReadOnly {
		t.Fatal("saved file over the limit is not marked read-only")
	}
	if err := a.onUndo(context.Background()); err != nil {
		t.Fatal(err)
	}
	a.finishEdit()
	if !a.docs["max.txt"].CanEdit() {
		t.Fatal("undone text below the limit is still read-only")
	}
}

func TestLargeEditExternalChangeAfter512K(t *testing.T) {
	dir := recoveryRoot(t)
	text := largeText()
	writeFile(t, dir, "max.txt", text)
	a := reopenEditing(t, dir, "max.txt")
	replaceFirst(t, a, "b")

	// Same size, only the last line differs.
	outside := text[:len(text)-2] + "z\n"
	externalWrite(t, dir, "max.txt", outside, 1)
	a.saveEdit()
	if got := diskText(t, dir, "max.txt"); got != outside {
		t.Fatal("save overwrote the outside change")
	}
	if !a.confirmOpen || a.confirmKind != confirmKindExternal {
		t.Fatal("no external-change prompt", a.toast)
	}
}

func TestLargeEditRecoveryAndUndoAtMaxSize(t *testing.T) {
	ctx := context.Background()
	dir := recoveryRoot(t)
	text := largeText()
	writeFile(t, dir, "max.txt", text)
	a := reopenEditing(t, dir, "max.txt")
	a.waitUndoLoad()
	replaceFirst(t, a, "b")
	if !a.savePath("max.txt") {
		t.Fatal(a.toast)
	}
	replaceFirst(t, a, "c") // unsaved
	a.Close()

	saved := "b" + text[1:]
	b := reopenEditing(t, dir, "max.txt")
	if !b.recovered("max.txt") {
		t.Fatal("draft not recovered", b.toast)
	}
	b.waitUndoLoad()
	if b.edit.Text() != "c"+text[1:] || !b.docs["max.txt"].CanEdit() {
		t.Fatal("recovered text differs or is read-only")
	}
	if diskText(t, dir, "max.txt") != saved {
		t.Fatal("recovery wrote the file")
	}
	for _, want := range []string{saved, text} {
		if err := b.onUndo(ctx); err != nil || b.edit.Text() != want {
			t.Fatal("undo replay after restart", err, b.toast)
		}
	}
	for _, want := range []string{saved, "c" + text[1:]} {
		if err := b.onRedo(ctx); err != nil || b.edit.Text() != want {
			t.Fatal("redo replay after restart", err)
		}
	}
}

// Text over 4 MB is still recovered, but its undo history is not stored and the
// user is told why.
func TestLargeEditOverUndoCapSaysWhy(t *testing.T) {
	dir := recoveryRoot(t)
	text := largeText()
	writeFile(t, dir, "max.txt", text)
	a := reopenEditing(t, dir, "max.txt")
	a.waitUndoLoad()
	pasteAt(t, a, "grown ")
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	if a.toast.Title != "Undo history not kept" {
		t.Fatalf("no visible reason: %+v", a.toast)
	}
	a.Close()

	b := reopenEditing(t, dir, "max.txt")
	b.waitUndoLoad()
	if !b.recovered("max.txt") || b.edit.Text() != "grown "+text {
		t.Fatal("draft not recovered", b.toast)
	}
	if len(b.editUndo)+len(b.editRedo) != 0 {
		t.Fatal("unexpected stored history")
	}
}
