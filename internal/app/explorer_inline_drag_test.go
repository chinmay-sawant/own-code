package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func explorerDragApp(t *testing.T) (string, *App) {
	t.Helper()

	dir := t.TempDir()
	writeFile(t, dir, "a.txt", "alpha\n")
	writeFile(t, dir, "sub/b.txt", "beta\n")
	writeFile(t, dir, "sub/deep/c.txt", "gamma\n")

	app, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}

	openFolder(t, app, "sub")

	return dir, app
}

// openFolder expands a folder and redraws until its row exists, since lazy
// directories load in the background.
func openFolder(t *testing.T, app *App, path string) {
	t.Helper()

	app.folders[path] = true

	for range 100 {
		app.receiveDirLoads(context.Background())
		app.refresh()

		if err := app.Page().Redraw(context.Background()); err != nil {
			t.Fatal(err)
		}

		if _, ok := boxByID(app.Page().Boxes(), "tree-"+path); ok {
			return
		}

		time.Sleep(20 * time.Millisecond)
	}

	t.Fatalf("row %s never appeared", path)
}

func dragRow(t *testing.T, app *App, from, to string, ctrl bool) {
	t.Helper()

	ctx := context.Background()
	src, ok := boxByID(app.Page().Boxes(), "tree-"+from)
	if !ok {
		t.Fatalf("missing row %s", from)
	}

	dst, ok := boxByID(app.Page().Boxes(), "tree-"+to)
	if !ok {
		t.Fatalf("missing row %s", to)
	}

	if claimed, err := app.Page().Testing().BeginDrag(ctx, src.X+src.W/2, src.Y+src.H/2); err != nil || !claimed {
		t.Fatalf("begin drag: claimed=%v err=%v", claimed, err)
	}

	if err := app.Page().Testing().MoveDrag(ctx, dst.X+dst.W/2, dst.Y+dst.H/2); err != nil {
		t.Fatal(err)
	}

	app.ctrl = ctrl

	if err := app.Page().Testing().EndDrag(ctx); err != nil {
		t.Fatal(err)
	}

	app.ctrl = false
}

func TestExplorerDragMovesAndCopies(t *testing.T) {
	dir, app := explorerDragApp(t)

	dragRow(t, app, "a.txt", "sub", false)

	if _, err := os.Stat(filepath.Join(dir, "sub", "a.txt")); err != nil {
		t.Fatalf("dropped file missing: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("drag must move, source still there: %v", err)
	}

	// Ctrl copies and keeps the source.
	app.refresh()

	if err := app.Page().Redraw(context.Background()); err != nil {
		t.Fatal(err)
	}

	openFolder(t, app, "sub/deep")
	dragRow(t, app, "sub/b.txt", "sub/deep", true)

	for _, p := range []string{"sub/b.txt", "sub/deep/b.txt"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(p))); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
}

func TestExplorerDragRefusesFolderIntoItself(t *testing.T) {
	dir, app := explorerDragApp(t)
	openFolder(t, app, "sub/deep")
	dragRow(t, app, "sub", "sub/deep", false)

	if _, err := os.Stat(filepath.Join(dir, "sub", "b.txt")); err != nil {
		t.Fatalf("folder moved into itself: %v", err)
	}
}

func TestExplorerDragKeepsClipboard(t *testing.T) {
	_, app := explorerDragApp(t)

	app.stageExplorerCopies([]string{"sub/b.txt"}, false)
	dragRow(t, app, "a.txt", "sub", false)

	staged := stagedCopy()
	if staged == nil || len(staged.SrcPaths) != 1 || staged.SrcPaths[0] != "sub/b.txt" || staged.IsCut {
		t.Fatalf("staged copy after drag = %+v", staged)
	}
}

func TestInlineRenameAndNewRowsRenderInTree(t *testing.T) {
	dir, app := explorerDragApp(t)
	ctx := context.Background()

	if err := app.beginExplorerInput(ctx, explorerInputRename, "", "a.txt"); err != nil {
		t.Fatal(err)
	}

	editing := 0

	for _, row := range app.View().Tree {
		if row.Editing {
			editing++

			if row.Path != "a.txt" {
				t.Fatalf("editing row = %q", row.Path)
			}
		}
	}

	if editing != 1 || app.View().ExplorerInputPrompt {
		t.Fatalf("editing rows = %d, prompt = %v; want the row itself, no boxed prompt", editing, app.View().ExplorerInputPrompt)
	}

	app.explorerInput.Value = "renamed.txt"

	if err := app.commitExplorerInput(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dir, "renamed.txt")); err != nil {
		t.Fatalf("rename: %v", err)
	}

	if err := app.beginExplorerInput(ctx, explorerInputNewFile, "sub", ""); err != nil {
		t.Fatal(err)
	}

	newRows := 0

	for _, row := range app.View().Tree {
		if row.EditNew {
			newRows++
		}
	}

	if newRows != 1 {
		t.Fatalf("new-item rows = %d", newRows)
	}

	app.explorerInput.Value = "fresh.txt"

	if err := app.commitExplorerInput(ctx); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dir, "sub", "fresh.txt")); err != nil {
		t.Fatalf("new file: %v", err)
	}

	// With the filter on the tree is flat, so the boxed prompt returns.
	app.filter = "txt"

	if err := app.beginExplorerInput(ctx, explorerInputNewFile, "", ""); err != nil {
		t.Fatal(err)
	}

	if !app.View().ExplorerInputPrompt {
		t.Fatal("filtered tree must keep the boxed prompt")
	}
}
