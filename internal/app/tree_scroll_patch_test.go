package app

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// An explorer scroll patches only the list, and must look the same as a full
// redraw, including when the pinned folder rows come and go.
func TestTreeScrollPatchMatchesFullRedraw(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	for d := range 3 {
		sub := filepath.Join(dir, fmt.Sprintf("pkg%d", d), "inner")
		if err := os.MkdirAll(sub, 0o755); err != nil {
			t.Fatal(err)
		}
		for i := range 30 {
			if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("f%02d.go", i)), []byte("package p\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	a, err := New(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(a.Close)
	redraw := func() {
		if err := a.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}
	redraw()
	for _, id := range []string{"tree-pkg1", "tree-pkg1/inner", "tree-pkg0", "tree-pkg0/inner"} {
		row, ok := a.page.BoxByID(id)
		if !ok {
			t.Fatal("no folder row", id)
		}
		if err := a.Page().Click(ctx, row.X+20, row.Y+row.H/2); err != nil {
			t.Fatal(err)
		}
		for range 20 {
			_ = a.Page().Testing().Tick(ctx)
			time.Sleep(5 * time.Millisecond)
		}
		redraw()
	}
	pane, ok := a.page.BoxByID("tree-pane")
	if !ok {
		t.Fatal("no tree")
	}
	// Down past two pinned folder changes, then back to the top.
	for i, dy := range []float64{-1, -1, -8, -3, -1, 2, 8, 20} {
		if _, err := a.onWheel(ctx, pane.X+pane.W/2, pane.Y+pane.H/2, 0, dy); err != nil {
			t.Fatal(err)
		}
		patched := a.Page().Testing().PNGWithContext(ctx)
		a.refresh()
		redraw()
		if full := a.Page().Testing().PNGWithContext(ctx); !bytes.Equal(patched, full) {
			_ = os.WriteFile(fmt.Sprintf("/tmp/claude-1000/s/347300735821/scratchpad/step%d-patched.png", i), patched, 0o644)
			_ = os.WriteFile(fmt.Sprintf("/tmp/claude-1000/s/347300735821/scratchpad/step%d-full.png", i), full, 0o644)
			t.Errorf("step %d (wheel %v, offset %d): patched picture differs from a full redraw", i, dy, a.treeOffset)
		}
	}
}

// Scrolling past the end must stop there. The pinned folders change how many
// rows fit, which used to make the last row come and go.
func TestTreeScrollStopsAtTheEnd(t *testing.T) {
	ctx := context.Background()
	// With about 25 rows on screen, these sizes put the end of the list inside
	// the open folder or just past it, where the pinned rows change.
	for files := 15; files <= 28; files++ {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "a_dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		for i := range 8 {
			if err := os.WriteFile(filepath.Join(dir, "a_dir", fmt.Sprintf("in%02d.go", i)), []byte("package p\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		for i := range files {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%02d.go", i)), []byte("package p\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		a, err := New(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(a.Close)
		if err := a.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		row, ok := a.page.BoxByID("tree-a_dir")
		if !ok {
			t.Fatal("no folder row")
		}
		if err := a.Page().Click(ctx, row.X+20, row.Y+row.H/2); err != nil {
			t.Fatal(err)
		}
		for range 20 {
			_ = a.Page().Testing().Tick(ctx)
			time.Sleep(5 * time.Millisecond)
		}
		if err := a.page.Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		pane, _ := a.page.BoxByID("tree-pane")
		last := fmt.Sprintf("f%02d.go", files-1)

		// One row per step, as a touchpad scrolls.
		ended := -1
		for range 60 {
			if _, err := a.onWheel(ctx, pane.X+pane.W/2, pane.Y+40, 0, -0.34); err != nil {
				t.Fatal(err)
			}
			rows := a.view.Tree
			if len(rows) == 0 {
				t.Fatal("no rows")
			}
			if ended >= 0 && a.treeOffset != ended {
				t.Errorf("%d files: offset moved from the end %d to %d", files, ended, a.treeOffset)
				break
			}
			if rows[len(rows)-1].Path == last {
				ended = a.treeOffset
			}
		}
		if ended < 0 && a.view.TreeTotal > a.treeCapacity() {
			t.Errorf("%d files: never reached the last file", files)
		}
	}
}
