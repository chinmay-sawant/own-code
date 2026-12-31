package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/own-code/internal/filelimit"
)

// largeSearchPreview runs the replace preview to its confirm dialog.
func largeSearchPreview(t *testing.T, a *App) {
	t.Helper()

	if err := a.startReplaceScan(context.Background()); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); !a.receiveReplaceScan(context.Background()); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("scan did not finish")
		}
	}
}

func largeSearchApply(t *testing.T, a *App) {
	t.Helper()

	a.closeConfirm()
	if err := a.startReplaceApply(context.Background()); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(30 * time.Second); !a.receiveReplaceApply(context.Background()); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("apply did not finish")
		}
	}
}

func largeSearchWrite(t *testing.T, a *App, name, text string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(a.ws.Root, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestLargeSearchReplacePreviewMatchesApply: the preview drops what the apply
// would refuse, a max-size file stays undoable, and a file changed on disk
// after the preview, or after the apply, is left alone and reported.
func TestLargeSearchReplacePreviewMatchesApply(t *testing.T) {
	big, _ := largeSearchText(filelimit.EditBytes)
	utf16, err := encodeText("zebra_token42\n", encUTF16LEBOM, eolLF)
	if err != nil {
		t.Fatal(err)
	}
	a := replaceTestApp(t, map[string]string{
		"big.txt": big, "changed.txt": "zebra_token42\n", "u16.txt": string(utf16),
		"cr.txt": "a\rzebra_token42\r", "undo.txt": "zebra_token42\n",
	})
	a.searchQuery, a.searchReplace = "zebra_token42", "zebra_token43"

	largeSearchPreview(t, a)
	if !a.confirmOpen || len(a.confirmPaths) != 4 || a.replacePlan.ScanSkipped.Binary != 1 {
		t.Fatalf("preview = %v %+v %q", a.confirmPaths, a.replacePlan.ScanSkipped, a.confirmMsg)
	}
	largeSearchWrite(t, a, "changed.txt", "zebra_token42 edited elsewhere\n")
	largeSearchApply(t, a)

	if got := readDisk(t, a, "changed.txt"); got != "zebra_token42 edited elsewhere\n" {
		t.Fatalf("changed file overwritten: %q", got)
	}
	if a.replaceSkipped.Changed != 1 || a.replaceSkipped.Binary != 1 || !a.replaceJournalOK || len(a.replaceJournal) != 3 {
		t.Fatalf("skipped = %+v journal = %v/%d", a.replaceSkipped, a.replaceJournalOK, len(a.replaceJournal))
	}
	if got := readDisk(t, a, "cr.txt"); got != "a\rzebra_token43\r" {
		t.Fatalf("CR file = %q", got)
	}

	largeSearchWrite(t, a, "undo.txt", "written after the replace\n")
	if err := a.undoWorkspaceReplace(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := readDisk(t, a, "undo.txt"); got != "written after the replace\n" {
		t.Fatalf("undo overwrote a later change: %q", got)
	}
	if got := readDisk(t, a, "big.txt"); got != big {
		t.Fatal("big.txt not restored")
	}
}

// TestLargeSearchReplaceWarnsBeforeUndoOverflow: the confirm dialog says undo
// is unavailable before anything is written, and cancel writes nothing.
func TestLargeSearchReplaceWarnsBeforeUndoOverflow(t *testing.T) {
	big, _ := largeSearchText(filelimit.EditBytes)
	a := replaceTestApp(t, map[string]string{"a.txt": big, "b.txt": big, "c.txt": big})
	a.searchQuery, a.searchReplace = "zebra_token42", "thread"

	largeSearchPreview(t, a)
	if !a.confirmOpen || !strings.Contains(a.confirmMsg, "Undo unavailable: the change is over 16 MB.") {
		t.Fatalf("confirm = %q", a.confirmMsg)
	}
	if readDisk(t, a, "a.txt") != big {
		t.Fatal("preview wrote a file")
	}
	largeSearchApply(t, a)
	if a.replaceJournalOK || len(a.replaceJournal) != 0 || a.replaceJournalMsg == "" || !strings.Contains(readDisk(t, a, "c.txt"), "thread") {
		t.Fatalf("journal ok=%v n=%d msg=%q", a.replaceJournalOK, len(a.replaceJournal), a.replaceJournalMsg)
	}
}

// TestLargeSearchReplaceRefusesGrowthAndDirty: a replacement never pushes a
// file out of the editable range, and unsaved files block the apply.
func TestLargeSearchReplaceRefusesGrowthAndDirty(t *testing.T) {
	big, _ := largeSearchText(filelimit.EditBytes)
	a := replaceTestApp(t, map[string]string{"big.txt": big, "a.txt": "zebra_token42\n"})
	a.searchQuery, a.searchReplace = "zebra_token42", "zebra_token42_longer"

	largeSearchPreview(t, a)
	a.dirty["a.txt"] = true
	a.closeConfirm()
	if err := a.startReplaceApply(context.Background()); err != nil || a.replaceApplying {
		t.Fatalf("apply started over unsaved edits: %v", err)
	}
	if readDisk(t, a, "big.txt") != big || readDisk(t, a, "a.txt") != "zebra_token42\n" {
		t.Fatal("dirty file did not block the apply")
	}

	delete(a.dirty, "a.txt")
	largeSearchPreview(t, a)
	largeSearchApply(t, a)
	if readDisk(t, a, "big.txt") != big || a.replaceSkipped.Large != 1 || readDisk(t, a, "a.txt") != "zebra_token42_longer\n" {
		t.Fatalf("skipped = %+v", a.replaceSkipped)
	}
}
