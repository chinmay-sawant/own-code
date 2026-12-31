package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func historyAction(t *testing.T, a *App, id string) {
	t.Helper()
	if err := a.runPaletteCommand(context.Background(), historyPrefix+id); err != nil {
		t.Fatal(err)
	}
}
func historyShot(t *testing.T, a *App, name string) {
	t.Helper()
	if os.Getenv("OWNFRAME_CODE_VIEW_SCREENSHOT") == "1" {
		a.refresh()
		if err := a.page.Redraw(context.Background()); err != nil {
			t.Fatal(err)
		}
		writeShot(t, a, name)
	}
}

func TestLocalHistoryRestoreUndo(t *testing.T) {
	dir := recoveryRoot(t)
	ctx := context.Background()
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", "package saved\n")
	if !a.savePath("a.go") {
		t.Fatal(a.toast)
	}
	a.applyEditText("package unsaved\n")
	if !a.flushDrafts() {
		t.Fatal(a.toast)
	}
	if err := a.MenuAction(ctx, historyMenu+"a.go"); err != nil {
		t.Fatal(err)
	}
	if len(a.revisions.versions) != 2 {
		t.Fatal(a.toast, a.revisions)
	}
	historyShot(t, a, "history-list")
	r := a.revisions.versions[1]
	historyAction(t, a, strconv.FormatInt(r.ID, 10))
	historyShot(t, a, "history-actions")
	historyAction(t, a, "editor")
	if !a.confirmOpen || !a.confirmViewState().Compare {
		t.Fatal(a.toast)
	}
	historyShot(t, a, "history-compare")
	if err := a.onKeyDown(ctx, "enter"); err != nil {
		t.Fatal(err)
	}
	if a.edit.Text() != "package main\n" || !a.isDirty("a.go") || diskText(t, dir, "a.go") != "package saved\n" {
		t.Fatal("restore failed", a.edit.Text(), a.toast)
	}
	if err := a.onUndo(ctx); err != nil || a.edit.Text() != "package unsaved\n" {
		t.Fatal("lost previous edit", err, a.edit.Text())
	}
	historyAction(t, a, "browse")
	historyAction(t, a, "clear")
	if err := a.confirmOK(ctx); err != nil {
		t.Fatal(err)
	}
	if !a.flushDrafts() || a.recovery.files["a.go"] == nil {
		t.Fatal("purge destroyed draft")
	}
	if rows, _, err := a.ws.history.store.List("a.go"); err != nil || len(rows) > 0 {
		t.Fatal("purge failed", err)
	}
}

func TestLocalHistoryDeletedExport(t *testing.T) {
	dir := recoveryRoot(t)
	const original = "caf\xe9\r\n"
	writeFile(t, dir, "old.txt", original)
	a := recoveryApp(t, dir)
	editDraft(t, a, "old.txt", "café B\n")
	if !a.savePath("old.txt") {
		t.Fatal(a.toast)
	}
	a.applyEditText("café C\n")
	for range 2 {
		if !a.savePathSilent("old.txt") {
			t.Fatal("autosave failed")
		}
	}
	a.finishEdit()
	if err := a.ws.renamePath("old.txt", "new.txt"); err != nil {
		t.Fatal(err)
	}
	if err := a.ws.removePath("new.txt"); err != nil {
		t.Fatal(err)
	}
	b := recoveryApp(t, dir)
	historyAction(t, b, "deleted")
	if len(b.revisions.versions) != 1 {
		t.Fatal(b.toast, b.revisions)
	}
	historyAction(t, b, strconv.FormatInt(b.revisions.versions[0].ID, 10))
	rows := b.revisions.versions
	if len(rows) != 5 || rows[0].Source != "deleted" || rows[1].Source != "renamed from old.txt" || rows[2].Source != "autosave" {
		t.Fatal(rows)
	}
	historyAction(t, b, strconv.FormatInt(rows[4].ID, 10))
	historyAction(t, b, "other")
	historyAction(t, b, strconv.FormatInt(rows[2].ID, 10))
	if !b.confirmViewState().Compare || b.extCompare.differs == 0 || b.revisions.restore {
		t.Fatal("comparison missing")
	}
	b.closeConfirm()
	if err := b.browseHistory(context.Background(), "new.txt"); err != nil {
		t.Fatal(err)
	}
	historyAction(t, b, strconv.FormatInt(rows[4].ID, 10))
	historyAction(t, b, "export")
	b.paletteQuery = "a.go"
	historyAction(t, b, "create")
	if diskText(t, dir, "a.go") != "package main\n" {
		t.Fatal("overwrote existing file")
	}
	b.paletteQuery = "restored.txt"
	historyAction(t, b, "create")
	if diskText(t, dir, "restored.txt") != original {
		t.Fatal("not byte exact")
	}
}

func TestLocalHistoryExclusionsAndFailedWrite(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	for _, path := range []string{".env", "config/credentials.json", "../outside", "dist/file.js", "private.pem", "foo.min.js"} {
		if a.ws.historyEligible(path) {
			t.Fatal("eligible", path)
		}
	}
	editDraft(t, a, "a.go", "package 世界\n")
	a.ws.ByPath["a.go"].Encoding = encLatin1
	if a.savePath("a.go") {
		t.Fatal("expected save failure")
	}
	rows, _, err := a.ws.history.store.List("a.go")
	if err != nil || len(rows) != 1 || rows[0].Source != "before" {
		t.Fatal("false save", rows, err)
	}
	t.Setenv("OWN_CODE_DISABLE_LOCAL_HISTORY", "1")
	if b := recoveryApp(t, dir); b.ws.history != nil {
		t.Fatal("disabled history opened")
	}
}

func TestLocalHistoryStalePreview(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	editDraft(t, a, "a.go", "first")
	if !a.savePath("a.go") {
		t.Fatal(a.toast)
	}
	historyAction(t, a, "browse")
	historyAction(t, a, strconv.FormatInt(a.revisions.versions[1].ID, 10))
	historyAction(t, a, "editor")
	writeFile(t, dir, "a.go", "external\n")
	if err := a.confirmOK(context.Background()); err != nil {
		t.Fatal(err)
	}
	if a.edit.Text() != "first\n" || diskText(t, dir, "a.go") != "external\n" {
		t.Fatal("applied stale revision")
	}
}

func TestLocalHistoryRepeatedSave(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	path, _ := defaultSessionPath(a.ws.Root)
	db := filepath.Join(path+".history", "versions.sqlite")
	start := time.Now()
	for range 20 {
		if err := a.saveEditorRevision("a.go", []byte("package formatted\n"), "format"); err != nil {
			t.Fatal(err)
		}
	}
	elapsed := time.Since(start)
	info, err := os.Stat(db)
	if err != nil {
		t.Fatal(err)
	}
	rows, size, err := a.ws.history.store.List("a.go")
	if err != nil || len(rows) != 2 {
		t.Fatal(rows, err)
	}
	t.Logf("20 repeated format writes: mean %v, payload %d B, database from 0 to %d B", elapsed/20, size, info.Size())
}

func TestLocalHistoryKeyboard(t *testing.T) {
	dir := recoveryRoot(t)
	ctx := context.Background()
	a := recoveryApp(t, dir)
	a.page.SetSize(minWidth, minHeight)
	if err := a.chooseTheme("light"); err != nil {
		t.Fatal(err)
	}
	editDraft(t, a, "a.go", "package changed")
	if !a.savePath("a.go") {
		t.Fatal(a.toast)
	}
	a.applyEditText("package unsaved")
	if err := a.openPalette(ctx); err != nil {
		t.Fatal(err)
	}
	a.paletteQuery = ">local history"
	a.refresh()
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	submit := func() {
		t.Helper()
		if err := a.onSubmit(ctx); err != nil {
			t.Fatal(err)
		}
		if a.edit.Text() != "package unsaved\n" {
			t.Fatal("palette changed the buffer", a.edit.Text())
		}
	}
	found := false
	for i, row := range a.paletteRows() {
		if row.Cmd == historyPrefix+"browse" {
			a.paletteIndex = i
			found = true
			break
		}
	}
	if !found {
		t.Fatal("no local history command")
	}
	submit()
	if a.paletteMode != historyMode || len(a.revisions.versions) != 2 {
		t.Fatal("missing history", a.paletteMode, a.toast)
	}
	historyShot(t, a, "history-light")
	a.movePalette(1)
	submit()
	if a.revisions.stage != "actions" {
		t.Fatal(a.revisions.stage)
	}
	submit()
	if !a.confirmOpen || a.confirmKind != historyCompare {
		t.Fatal("no comparison")
	}
	historyShot(t, a, "history-light-compare")
	if err := a.onKeyDown(ctx, "escape"); err != nil || a.confirmOpen || a.edit.Text() != "package unsaved\n" {
		t.Fatal("escape", err)
	}
}

func TestLocalHistoryCaptureUnavailable(t *testing.T) {
	dir := recoveryRoot(t)
	a := recoveryApp(t, dir)
	if err := os.WriteFile(a.sessionPath+".history", []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	editDraft(t, a, "a.go", "package saved")
	if !a.savePath("a.go") || diskText(t, dir, "a.go") != "package saved\n" {
		t.Fatal("save blocked")
	}
	a.pollFileHistory()
	if a.toast.Title != "Local history incomplete" {
		t.Fatal(a.toast)
	}
}

func TestLocalHistoryFolderCapture(t *testing.T) {
	dir := recoveryRoot(t)
	if err := os.MkdirAll(dir+"/pkg", 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, dir, "pkg/x.go", "package x\n")
	a := recoveryApp(t, dir)
	if err := a.ws.renamePath("pkg", "lib"); err != nil {
		t.Fatal(err)
	}
	if err := a.ws.removePath("lib"); err != nil {
		t.Fatal(err)
	}
	rows, _, err := a.ws.history.store.List("")
	if err != nil || len(rows) != 1 || rows[0].Path != "lib/x.go" {
		t.Fatal(rows, err)
	}
}

func TestLocalHistoryFormatCancelAndFocus(t *testing.T) {
	dir := recoveryRoot(t)
	ctx := context.Background()
	writeFile(t, dir, "w.txt", "one\r\n")
	a := recoveryApp(t, dir)
	editDraft(t, a, "w.txt", "one\n")
	a.setFileFormat(ctx, "", eolLF)
	if !a.savePath("w.txt") {
		t.Fatal(a.toast)
	}
	historyAction(t, a, "browse")
	old := a.revisions.versions[len(a.revisions.versions)-1]
	historyAction(t, a, strconv.FormatInt(old.ID, 10))
	historyAction(t, a, "editor")
	if err := a.onKeyDown(ctx, "escape"); err != nil || !a.paletteOpen || a.revisions.stage != "actions" {
		t.Fatal("escape did not go back", err, a.paletteOpen)
	}
	historyAction(t, a, "editor")
	if err := a.confirmOK(ctx); err != nil || a.ws.ByPath["w.txt"].EOL != eolCRLF || !a.isDirty("w.txt") {
		t.Fatal("format not restored", err, a.toast)
	}
	if err := a.onUndo(ctx); err != nil || a.ws.ByPath["w.txt"].EOL != eolLF {
		t.Fatal("undo kept format", err)
	}
	if err := a.onRedo(ctx); err != nil || a.ws.ByPath["w.txt"].EOL != eolCRLF {
		t.Fatal("redo lost format", err)
	}
	historyAction(t, a, "browse")
	historyAction(t, a, "clear")
	a.page.SetSize(1200, 800)
	if err := a.page.Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.page.Form().Focus(ctx, "confirm-cancel"); err != nil || a.page.Form().FocusID() != "confirm-cancel" {
		t.Fatal("cannot focus cancel", err)
	}
	if err := a.onKeyDown(ctx, "enter"); err != nil || a.confirmOpen {
		t.Fatal(err)
	}
	if rows, _, err := a.ws.history.store.List("w.txt"); err != nil || len(rows) == 0 {
		t.Fatal("Enter on Cancel purged", err)
	}
}

func TestLocalHistoryStashApply(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	runGit(t, dir, "config", "user.email", "t@example.com")
	runGit(t, dir, "config", "user.name", "t")
	writeFile(t, dir, "a.go", "package a\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-qm", "a")
	writeFile(t, dir, "a.go", "package stashed\n")
	writeFile(t, dir, "new.go", "package new\n")
	runGit(t, dir, "stash", "push", "-q", "--include-untracked")
	a := recoveryApp(t, dir)
	a.stashApply(context.Background(), 0)
	for _, path := range []string{"a.go", "new.go"} {
		rows, _, err := a.ws.history.store.List(path)
		if err != nil || len(rows) == 0 || rows[0].Source != "stash apply" {
			t.Fatal(path, rows, err, a.toast)
		}
	}
}
