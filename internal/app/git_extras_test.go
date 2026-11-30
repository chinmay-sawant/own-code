package app

import (
	"context"
	"strings"
	"testing"
)

func extrasRepo(t *testing.T) (string, *App) {
	t.Helper()
	requireGit(t)

	dir := t.TempDir()
	runGit(t, dir, "init", "-q", "-b", "main")
	runGit(t, dir, "config", "user.name", "Code View Test")
	runGit(t, dir, "config", "user.email", "code-view@example.com")
	writeFile(t, dir, "a.txt", "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n")
	runGit(t, dir, "add", "-A")
	runGit(t, dir, "commit", "-q", "-m", "base")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	return dir, app
}

func TestAmendReplacesLastCommit(t *testing.T) {
	dir, app := extrasRepo(t)
	ctx := context.Background()

	writeFile(t, dir, "b.txt", "new\n")
	runGit(t, dir, "add", "-A")
	app.ReloadChanges(ctx, false)

	if err := app.openAmendDialog(ctx); err != nil {
		t.Fatal(err)
	}

	if !app.commitDialogAmend || app.commitDialogMsg != "base" {
		t.Fatalf("amend=%v msg=%q, want prefilled last message", app.commitDialogAmend, app.commitDialogMsg)
	}

	app.commitDialogMsg = "base reworded\n\nwith a body"

	if err := app.submitCommitDialog(ctx); err != nil {
		t.Fatal(err)
	}

	if got := strings.TrimSpace(runGit(t, dir, "rev-list", "--count", "HEAD")); got != "1" {
		t.Fatalf("commit count = %s, amend must not add a commit", got)
	}

	if subject := strings.TrimSpace(runGit(t, dir, "log", "-1", "--format=%s")); subject != "base reworded" {
		t.Fatalf("subject = %q", subject)
	}

	if files := runGit(t, dir, "show", "--name-only", "--format=", "HEAD"); !strings.Contains(files, "b.txt") {
		t.Fatalf("amended commit files = %q, want b.txt folded in", files)
	}

	if app.commitDialogAmend || app.commitDialogOpen {
		t.Fatal("dialog must close and leave amend mode")
	}
}

func TestAmendCancelRestoresDraft(t *testing.T) {
	_, app := extrasRepo(t)
	ctx := context.Background()

	app.commitDialogMsg = "my draft"

	if err := app.openAmendDialog(ctx); err != nil {
		t.Fatal(err)
	}

	app.closeCommitDialog()

	if app.commitDialogMsg != "my draft" || app.commitDialogAmend {
		t.Fatalf("msg=%q amend=%v, want the draft back", app.commitDialogMsg, app.commitDialogAmend)
	}
}

func TestBranchCreateAndDelete(t *testing.T) {
	dir, app := extrasRepo(t)
	ctx := context.Background()

	if verb, arg, ok := parseBranchQuery("Git: Create Branch feat/x"); !ok || verb != "create" || arg != "feat/x" {
		t.Fatalf("parse = %q %q %v", verb, arg, ok)
	}

	if _, _, ok := parseBranchQuery("create branch"); !ok {
		t.Fatal("bare create branch should parse (empty arg)")
	}

	if rows := app.branchExtraRows("create branch --bad"); len(rows) != 0 {
		t.Fatalf("dash name offered: %+v", rows)
	}

	app.createBranch(ctx, "feat/x")

	if head := strings.TrimSpace(runGit(t, dir, "symbolic-ref", "--short", "HEAD")); head != "feat/x" {
		t.Fatalf("HEAD = %q", head)
	}

	app.createBranch(ctx, "bad name")

	if app.toast.Kind != "error" {
		t.Fatalf("toast = %+v, want error for a bad name", app.toast)
	}

	rows := app.branchExtraRows("delete branch ")
	if len(rows) != 1 || rows[0].Cmd != paletteCmdBranchDeletePfx+"main" {
		t.Fatalf("delete rows = %+v, want only the non-checked-out main", rows)
	}

	app.requestDeleteBranch("main")

	if !app.confirmOpen || app.confirmKind != confirmBranchDelete {
		t.Fatal("delete must ask first")
	}

	if err := app.confirmOK(ctx); err != nil {
		t.Fatal(err)
	}

	if out := runGit(t, dir, "branch", "--list", "main"); strings.TrimSpace(out) != "" {
		t.Fatalf("main still exists: %q", out)
	}
}

func TestRevertHunkAsksBeforeDiscarding(t *testing.T) {
	dir := twoHunkRepo(t)
	app := newTwoHunkApp(t, dir)
	ctx := context.Background()

	if err := app.requestRevertHunk(ctx, 0); err != nil {
		t.Fatal(err)
	}

	if !app.confirmOpen || app.confirmKind != confirmRevertHunk {
		t.Fatal("hunk revert must open the confirm dialog")
	}

	if !strings.Contains(diskText(t, dir, "notes.txt"), "TWO") {
		t.Fatal("nothing may change before the user confirms")
	}

	app.closeConfirm()

	if !strings.Contains(diskText(t, dir, "notes.txt"), "TWO") {
		t.Fatal("cancel must keep the edit")
	}

	if err := app.requestRevertHunk(ctx, 0); err != nil {
		t.Fatal(err)
	}

	if err := app.confirmOK(ctx); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(diskText(t, dir, "notes.txt"), "TWO") {
		t.Fatal("confirm must revert the hunk")
	}
}

func TestLineLevelStageAndUnstage(t *testing.T) {
	dir, app := extrasRepo(t)
	ctx := context.Background()

	// One hunk that replaces lines 3-5 and deletes line 8.
	writeFile(t, dir, "a.txt", "1\n2\nX3\nX4\nX5\n6\n7\n9\n10\n")
	app.ReloadChanges(ctx, false)
	app.selectDiff("a.txt")

	// Stage only the added X4.
	if err := app.stageLines(ctx, lineTarget{NewNo: 4}, false); err != nil {
		t.Fatal(err)
	}

	staged := runGit(t, dir, "diff", "--cached", "--unified=0", "--", "a.txt")
	if !strings.Contains(staged, "+X4") || strings.Contains(staged, "+X3") || strings.Contains(staged, "+X5") {
		t.Fatalf("staged = %q, want only +X4", staged)
	}

	if strings.Contains(staged, "\n-3") || strings.Contains(staged, "\n-8") {
		t.Fatalf("staged = %q, deletes must stay unstaged", staged)
	}

	if !strings.Contains(diskText(t, dir, "a.txt"), "X3") {
		t.Fatal("worktree must keep every edit")
	}

	// Unstage it again.
	app.ReloadChanges(ctx, false)
	app.selectDiff("a.txt")

	if err := app.stageLines(ctx, lineTarget{NewNo: 4, AddText: "X4"}, true); err != nil {
		t.Fatal(err)
	}

	if staged := strings.TrimSpace(runGit(t, dir, "diff", "--cached", "--", "a.txt")); staged != "" {
		t.Fatalf("staged after unstage = %q", staged)
	}

	// Stage only the deletion of line 8.
	app.ReloadChanges(ctx, false)
	app.selectDiff("a.txt")

	if err := app.stageLines(ctx, lineTarget{OldNo: 8, DelText: "8"}, false); err != nil {
		t.Fatal(err)
	}

	staged = runGit(t, dir, "diff", "--cached", "--unified=0", "--", "a.txt")
	if !strings.Contains(staged, "-8") || strings.Contains(staged, "X3") || strings.Contains(staged, "-X") || strings.Contains(staged, "-3") {
		t.Fatalf("staged = %q, want only -8", staged)
	}

	if idx := runGit(t, dir, "show", ":a.txt"); strings.Contains(idx, "\n8\n") {
		t.Fatalf("index still has line 8: %q", idx)
	}
}
