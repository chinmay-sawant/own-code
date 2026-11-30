package app

import (
	"context"
	"testing"
)

func TestPhase1PaletteCompareFilesAndHeadWorkingTree(t *testing.T) {
	dir := twoHunkRepo(t)
	writeFile(t, dir, "space dir/left.go", "package compare\nfunc value() int { return 41 }\n")
	writeFile(t, dir, "space dir/right.go", "package compare\nfunc value() int { return 42 }\n")
	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	app.ReloadChanges(ctx, false)
	app.selectDiff("notes.txt")

	query := `compare file "space dir/left.go" "space dir/right.go"`
	left, right, ok := parseCompareFileQuery(query)
	if !ok || left != "space dir/left.go" || right != "space dir/right.go" {
		t.Fatalf("parseCompareFileQuery = %q %q %v", left, right, ok)
	}
	if _, _, ok := parseCompareFileQuery("compare file ../outside.go right.go"); ok {
		t.Fatal("path traversal was accepted")
	}

	var fileRow *paletteRow
	for _, row := range app.dynamicCommandRows(query) {
		if row.Cmd == compareFileCommandID(left, right) {
			copy := row
			fileRow = &copy
		}
	}
	if fileRow == nil {
		t.Fatal("palette omitted the file comparison command")
	}
	app.paletteOpen = true
	app.paletteMode = paletteModeFiles
	app.paletteQuery = ">" + query
	app.refresh()
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	var visible bool
	for _, row := range app.paletteRows() {
		visible = visible || row.Cmd == fileRow.Cmd
	}
	if !visible {
		t.Fatal("file comparison command is not selectable from the palette query")
	}
	writeShot(t, app, "phase1-palette-file-compare")
	app.paletteOpen = false
	app.paletteQuery = ""

	if err := app.runPaletteCommand(ctx, fileRow.Cmd); err != nil {
		t.Fatal(err)
	}
	if app.diffSource != "branch" || len(app.branchChanges.Files) != 1 || app.branchPath != right {
		t.Fatalf("file comparison view: sample=%v source=%q files=%d path=%q toast=%+v", app.ws.Sample, app.diffSource, len(app.branchChanges.Files), app.branchPath, app.toast)
	}
	if len(app.diffRows) == 0 {
		t.Fatal("file comparison did not produce diff rows")
	}
	if app.view.Diff.BranchTitle != "File comparison" {
		t.Fatalf("comparison tab title = %q", app.view.Diff.BranchTitle)
	}
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}
	writeShot(t, app, "phase1-file-compare")

	worktree, ok := parseCompareWorktreeQuery("compare worktree notes.txt")
	if !ok || worktree != "notes.txt" {
		t.Fatalf("parseCompareWorktreeQuery = %q %v", worktree, ok)
	}
	worktreeID := compareWorktreeCommandID(worktree)
	var worktreeRow bool
	for _, row := range app.dynamicCommandRows("compare worktree notes.txt") {
		worktreeRow = worktreeRow || row.Cmd == worktreeID
	}
	if !worktreeRow {
		t.Fatal("palette omitted the per-file HEAD comparison command")
	}
	if err := app.runPaletteCommand(ctx, worktreeID); err != nil {
		t.Fatal(err)
	}
	if app.diffSource != "working" || app.mode != "changes" || app.diffPath != worktree {
		t.Fatalf("worktree comparison: source=%q mode=%q path=%q", app.diffSource, app.mode, app.diffPath)
	}

	if _, ok := parseCompareWorktreeQuery("compare worktree"); !ok {
		t.Fatal("whole working-tree comparison query was rejected")
	}
	var wholeWorktreeRow bool
	for _, row := range app.dynamicCommandRows("compare worktree") {
		wholeWorktreeRow = wholeWorktreeRow || row.Cmd == paletteCmdCompareWorktree
	}
	if !wholeWorktreeRow {
		t.Fatal("palette omitted the whole-working-tree command")
	}
	if err := app.runPaletteCommand(ctx, paletteCmdCompareWorktree); err != nil {
		t.Fatal(err)
	}
	if app.diffSource != "working" || app.mode != "changes" || len(app.changes.Files) == 0 {
		t.Fatalf("whole worktree comparison: source=%q mode=%q files=%d", app.diffSource, app.mode, len(app.changes.Files))
	}
}
