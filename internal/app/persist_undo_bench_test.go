package app

import (
	"context"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// These are one-off measurements, not thresholds. Run with -v to read them.

func undoMeasureRoot(t *testing.T) string {
	t.Helper()
	dir := recoveryRoot(t)
	// Keep the other stores out of the numbers.
	t.Setenv("OWN_CODE_DISABLE_LOCAL_HISTORY", "1")
	t.Setenv("OWN_CODE_DISABLE_PERSISTENT_UNDO", "")
	return dir
}

// undoMeasureEdit pastes once into path, saves it and returns the old text.
func undoMeasureEdit(t *testing.T, a *App, path string) string {
	t.Helper()
	ctx := context.Background()
	a.openFileIn(0, path)
	a.toggleEdit()
	if a.edit == nil || a.edit.Path != path {
		t.Fatal("could not start editing", path, a.toast)
	}
	before := a.edit.Text()
	a.setSingleCursor(len(before)/2, len(before)/2)
	if err := a.onPaste(ctx, "x"); err != nil {
		t.Fatal(err)
	}
	if !a.savePath(path) {
		t.Fatal(a.toast)
	}
	return before
}

func median(d []time.Duration) time.Duration {
	slices.Sort(d)
	return d[len(d)/2]
}

// undoMeasureStored reports the files under the persistent undo directory.
func undoMeasureStored(a *App) (files int, bytes int64) {
	_ = filepath.WalkDir(a.sessionPath+".undo", func(_ string, e fs.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			if info, err := e.Info(); err == nil {
				files++
				bytes += info.Size()
			}
		}
		return nil
	})
	return files, bytes
}

func TestPersistentUndoMeasureStartup(t *testing.T) {
	const histories, runs = 200, 9
	for _, disabled := range []string{"", "1"} {
		t.Run("disabled="+disabled, func(t *testing.T) {
			dir := undoMeasureRoot(t)
			t.Setenv("OWN_CODE_DISABLE_PERSISTENT_UNDO", disabled)
			for i := range histories {
				writeFile(t, dir, fmt.Sprintf("f%03d.go", i), "package x\n")
			}
			a := recoveryApp(t, dir)
			start := time.Now()
			for i := range histories {
				undoMeasureEdit(t, a, fmt.Sprintf("f%03d.go", i))
				a.closeTab(a.active)
			}
			setup := time.Since(start)
			a.Close()
			files, size := undoMeasureStored(a)
			if (disabled == "") != (files > 0) {
				t.Fatalf("stored %d files with disabled=%q", files, disabled)
			}

			var took []time.Duration
			for range runs {
				start = time.Now()
				b, err := New(dir)
				if err != nil {
					t.Fatal(err)
				}
				b.EnableSession()
				took = append(took, time.Since(start))
				b.Close()
			}
			t.Logf("startup median of %d with %d closed files: %v; stored %d files, %d bytes; edit+save+close %v per file",
				runs, histories, median(took), files, size, setup/histories)
		})
	}
}

func TestPersistentUndoMeasureFirstUndo(t *testing.T) {
	const runs = 5
	ctx := context.Background()
	line := "// " + strings.Repeat("a", 76) + "\n"
	// Just under the 4 MiB editable limit, leaving room for the paste.
	text := strings.Repeat(line, (4<<20-len(line))/len(line))
	for _, disabled := range []string{"", "1"} {
		t.Run("disabled="+disabled, func(t *testing.T) {
			dir := undoMeasureRoot(t)
			t.Setenv("OWN_CODE_DISABLE_PERSISTENT_UNDO", disabled)
			writeFile(t, dir, "big.go", text)

			var open, load, undo, shut []time.Duration
			var a *App
			var before string
			for range runs {
				a = recoveryApp(t, dir)
				before = undoMeasureEdit(t, a, "big.go")
				if disabled == "" {
					// Restart, so the undo below comes from disk.
					start := time.Now()
					a.Close()
					shut = append(shut, time.Since(start))
					a = recoveryApp(t, dir)
					a.openFileIn(0, "big.go")
					start = time.Now()
					a.toggleEdit()
					open = append(open, time.Since(start))
					// Large buffers load in the background; wait as the UI would.
					for a.undoLoad != nil && time.Since(start) < 10*time.Second {
						a.pollPersistUndo()
						time.Sleep(100 * time.Microsecond)
					}
					load = append(load, time.Since(start))
				}
				start := time.Now()
				if err := a.onUndo(ctx); err != nil {
					t.Fatal(err)
				}
				undo = append(undo, time.Since(start))
				if a.edit == nil || a.edit.Text() != before {
					t.Fatal("first undo did not restore the text", a.toast)
				}
				if !a.savePath("big.go") {
					t.Fatal(a.toast)
				}
				a.Close()
			}
			files, size := undoMeasureStored(a)
			t.Logf("%d byte buffer, median of %d: first undo %v; stored %d files, %d bytes",
				len(text), runs, median(undo), files, size)
			if disabled == "" {
				t.Logf("after restart: enter edit returns in %v, history ready after %v; close before restart %v", median(open), median(load), median(shut))
			}
		})
	}

	// The same restart without persistence, for the cost of entering edit mode.
	t.Run("restart-disabled", func(t *testing.T) {
		dir := undoMeasureRoot(t)
		t.Setenv("OWN_CODE_DISABLE_PERSISTENT_UNDO", "1")
		writeFile(t, dir, "big.go", text)
		var open []time.Duration
		for range runs {
			a := recoveryApp(t, dir)
			a.openFileIn(0, "big.go")
			start := time.Now()
			a.toggleEdit()
			open = append(open, time.Since(start))
			a.Close()
		}
		t.Logf("enter edit after restart, persistence disabled: %v", median(open))
	})
}
