package app

import (
	"context"
	"os"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

func lbHeapMiB() float64 {
	runtime.GC()
	debug.FreeOSMemory()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)

	return float64(m.HeapAlloc) / lbMiB
}

// lbResetPeak restarts VmHWM so fixture generation is not counted.
func lbResetPeak() {
	runtime.GC()
	debug.FreeOSMemory()
	_ = os.WriteFile("/proc/self/clear_refs", []byte("5"), 0o200)
}

// lbPeakMiB is the process high-water resident size (Linux only).
func lbPeakMiB() float64 {
	raw, _ := os.ReadFile("/proc/self/status")
	for _, line := range strings.Split(string(raw), "\n") {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "VmHWM:" {
			kb, _ := strconv.ParseFloat(f[1], 64)

			return kb / 1024
		}
	}

	return 0
}

func lbMeasure(fn func()) (time.Duration, float64, uint64) {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	fn()
	took := time.Since(start)
	runtime.ReadMemStats(&after)

	return took, float64(after.TotalAlloc-before.TotalAlloc) / lbMiB, after.Mallocs - before.Mallocs
}

// TestLargeBoundaryPerf measures one size per process, so the peak belongs to
// that size: LARGE_BOUNDARY_PERF=512k|4m|50m.
func TestLargeBoundaryPerf(t *testing.T) {
	var size, width int
	which := os.Getenv("LARGE_BOUNDARY_PERF")
	switch which {
	case "512k":
		size, width = 512*lbKiB, 64
	case "4m":
		size, width = 4*lbMiB, 64
	case "50m":
		size, width = 50*lbMiB, 1024
	default:
		t.Skip("set LARGE_BOUNDARY_PERF=512k, 4m or 50m")
	}
	ctx := context.Background()
	dir := t.TempDir()
	lbWrite(t, dir, "z.go", lbContent(size, width))
	lbWrite(t, dir, "small.go", "package p\n")
	app := lbApp(t, dir)
	app.openFile("small.go")
	redraw := func() {
		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
	}
	redraw()
	// New may have opened the big file already; measure a cold open.
	for i := len(app.tabs) - 1; i >= 0; i-- {
		if app.tabs[i] == "z.go" {
			app.closeTab(i)
		}
	}
	delete(app.docs, "z.go")
	app.openFile("small.go")
	redraw()
	lbResetPeak()
	t.Logf("PERF %s base heap=%.1fMiB peakRSS=%.0fMiB", which, lbHeapMiB(), lbPeakMiB())

	took, alloc, n := lbMeasure(func() { app.openFile("z.go"); redraw() })
	t.Logf("PERF %s open-to-first-frame %s alloc=%.1fMiB mallocs=%d heapAfter=%.1fMiB", which, took, alloc, n, lbHeapMiB())

	for _, q := range []struct{ name, query string }{{"scan-nomatch", "nosuchtokenanywhere"}, {"scan-lasttoken", lbToken}} {
		var d time.Duration
		_, alloc, n = lbMeasure(func() { d = lbSearch(t, app, q.query) })
		t.Logf("PERF %s %s %s hits=%d alloc=%.1fMiB mallocs=%d note=%q", which, q.name, d, len(app.searchHits), alloc, n, app.searchNote)
	}

	// Cancellation: from the cancel call until the scan goroutine replies.
	app.searchQuery = "nosuchtokenanywhere"
	app.runWorkspaceSearch(ctx)
	start := time.Now()
	app.cancelSearch()
	select {
	case <-app.searchResult:
		t.Logf("PERF %s cancel %s", which, time.Since(start))
	case <-time.After(10 * time.Second):
		t.Errorf("cancelled search never returned")
	}
	app.searchBusy = false

	if err := app.openFind(ctx); err != nil {
		t.Fatal(err)
	}
	took, alloc, _ = lbMeasure(func() { app.findQuery = "nosuchtokenanywhere"; app.research(); redraw() })
	t.Logf("PERF %s find-bar-nomatch %s alloc=%.1fMiB", which, took, alloc)
	if err := app.closeFind(ctx); err != nil {
		t.Fatal(err)
	}

	if doc := app.docs["z.go"]; lbState(doc) == "editable" {
		took, alloc, _ = lbMeasure(func() { app.beginEditAtLine(1); redraw() })
		t.Logf("PERF %s enter-edit %s alloc=%.1fMiB", which, took, alloc)
		var times []time.Duration
		_, alloc, n = lbMeasure(func() {
			for range 20 {
				start := time.Now()
				if err := app.onType(ctx, "a"); err != nil {
					t.Fatal(err)
				}
				redraw()
				times = append(times, time.Since(start))
			}
		})
		sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
		t.Logf("PERF %s typing median=%s p95=%s alloc/key=%.2fMiB mallocs/key=%d", which, times[10], times[18], alloc/20, n/20)
		for range 20 {
			if err := app.onUndo(ctx); err != nil {
				t.Fatal(err)
			}
		}
		app.finishEdit()
	}

	// Repeated open/close: retained heap must stop growing.
	var heaps []float64
	held := false
	rounds := 9
	if which == "50m" {
		rounds = 4
	}
	for i := range rounds {
		app.openFile("z.go")
		redraw()
		app.closeTab(app.active)
		if i == 0 {
			_, held = app.docs["z.go"]
		}
		// Closed documents stay cached; drop it so each round reads the file.
		delete(app.docs, "z.go")
		app.openFile("small.go")
		redraw()
		if i%max(rounds/4, 1) == 0 || i == rounds-1 {
			heaps = append(heaps, lbHeapMiB())
		}
	}
	t.Logf("PERF %s open/close rounds=%d heap(MiB)=%.1f docCachedAfterClose=%v peakRSS=%.0fMiB goroutines=%d", which, rounds, heaps, held, lbPeakMiB(), runtime.NumGoroutine())
	if len(heaps) > 2 && heaps[len(heaps)-1] > heaps[1]*1.15+4 {
		t.Errorf("idle heap keeps growing: %.1f", heaps)
	}
}

// TestLargeBoundaryPerfDiff times a one-line and a full rewrite patch:
// LARGE_BOUNDARY_PERF=diff-512k|diff-4m.
func TestLargeBoundaryPerfDiff(t *testing.T) {
	which := os.Getenv("LARGE_BOUNDARY_PERF")
	size := map[string]int{"diff-512k": 500 * lbKiB, "diff-4m": 4 * lbMiB}[which]
	if size == 0 {
		t.Skip("set LARGE_BOUNDARY_PERF=diff-512k or diff-4m")
	}
	ctx := context.Background()
	big := lbContent(size, 64)
	for _, e := range []struct{ name, next string }{
		{"last-line", strings.Replace(big, lbToken, "changed", 1)},
		{"rewrite", lbRewrite(big)},
	} {
		dir := lbRepo(t, map[string]string{"f.go": big})
		lbWrite(t, dir, "f.go", e.next)
		app := lbApp(t, dir)
		lbResetPeak()
		took, alloc, n := lbMeasure(func() {
			app.ReloadChanges(ctx, false)
			app.setMode(ctx, "changes")
			app.selectDiff("f.go")
			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}
		})
		t.Logf("PERF %s %s first-frame %s alloc=%.1fMiB mallocs=%d rows=%d heap=%.1fMiB peakRSS=%.0fMiB",
			which, e.name, took, alloc, n, len(app.view.Diff.Rows), lbHeapMiB(), lbPeakMiB())
	}
}
