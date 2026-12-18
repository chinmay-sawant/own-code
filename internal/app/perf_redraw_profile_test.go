package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/chinmay-sawant/ownframe"
)

func newPerfTempApp(tb testing.TB, filename, content string) *App {
	tb.Helper()

	dir := tb.TempDir()
	// Create 00_init.txt so openInitial() lands on it, keeping filename cold
	// until the caller invokes app.openFile(filename).
	if err := os.WriteFile(filepath.Join(dir, "00_init.txt"), []byte("init\n"), 0o600); err != nil {
		tb.Fatal(err)
	}
	path := filepath.Join(dir, filename)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		tb.Fatal(err)
	}

	app, err := New(dir)
	if err != nil {
		tb.Fatalf("New(%s): %v", dir, err)
	}
	tb.Cleanup(app.Close)

	return app
}

func makeGoFixture(lines int) string {
	// Include distinct function symbols every ~64 lines and ~36-byte lines so
	// 10,800 lines weighs ~390 KB (matching the Windows benchmark fixture).
	base := generateGoLines(lines)
	for i := 0; i < len(base); i += 64 {
		base[i] = fmt.Sprintf("func WorkerDispatchStep%04d(ctx context.Context, n int) int {", i/64)
	}
	for i := range base {
		if len(base[i]) > 0 && len(base[i]) < 36 {
			base[i] = base[i] + " // worker pipeline step"
		}
	}
	return strings.Join(base, "\n") + "\n"
}

func makeGoFixtureBytes(targetBytes int) string {
	// Keep line count <= maxFileLines (20,000) so doc.CanEdit() stays true
	// even at ~2 MB, using realistic ~140-byte Go statements.
	var b strings.Builder
	b.Grow(targetBytes + 256)
	b.WriteString("package worker\n\nimport \"context\"\n\n")
	line := 0
	for b.Len() < targetBytes {
		switch line % 64 {
		case 0:
			fmt.Fprintf(&b, "func ProcessBatchSegment%04d(ctx context.Context, payload []byte, retries int, timeoutMS int) (int, error) {\n", line/64)
		case 63:
			b.WriteString("}\n")
		default:
			fmt.Fprintf(&b, "\tacc%04d := len(payload) + retries*17 + timeoutMS*3 // padded realistic statement for 2MB piece-table benchmark\n", line)
		}
		line++
	}
	return b.String()
}

func statsDelta(before, after ownframe.Stats) ownframe.Stats {
	return ownframe.Stats{
		FullLayouts:    after.FullLayouts - before.FullLayouts,
		HoverPatches:   after.HoverPatches - before.HoverPatches,
		HoverFallbacks: after.HoverFallbacks - before.HoverFallbacks,
		Redraws:        after.Redraws - before.Redraws,
		Parses:         after.Parses - before.Parses,
		Cascades:       after.Cascades - before.Cascades,
		Layouts:        after.Layouts - before.Layouts,
		Repaints:       after.Repaints - before.Repaints,
		Boxes:          after.Boxes,
		Ops:            after.Ops,
		LastRedraw:     after.LastRedraw,
		DirtyOps:       after.DirtyOps,
		DirtyRegions:   after.DirtyRegions,
		DirtyArea:      after.DirtyArea,
		ChangedOps:     after.ChangedOps,
	}
}

func measureHeapAlloc(fn func()) (elapsed time.Duration, allocBytes uint64, allocObjs uint64) {
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	start := time.Now()
	fn()
	elapsed = time.Since(start)
	runtime.ReadMemStats(&m1)
	if m1.TotalAlloc >= m0.TotalAlloc {
		allocBytes = m1.TotalAlloc - m0.TotalAlloc
	}
	if m1.Mallocs >= m0.Mallocs {
		allocObjs = m1.Mallocs - m0.Mallocs
	}
	return elapsed, allocBytes, allocObjs
}

// TestPerfRedraw_FirstScrollVsSubsequent measures open+first-redraw, first
// scroll (with and without scroll patch, wrap on/off, minimap on/off), and
// subsequent scrolls on a ~390 KB (~10k-line) Go file.
func TestPerfRedraw_FirstScrollVsSubsequent(t *testing.T) {
	ctx := context.Background()
	src390 := makeGoFixture(10800)
	t.Logf("fixture size: %d bytes (%d lines)", len(src390), strings.Count(src390, "\n"))

	runCase := func(name string, patchOn, minimapOn, wrap bool) {
		t.Run(name, func(t *testing.T) {
			origPatch := scrollPatchOn
			scrollPatchOn = patchOn
			defer func() { scrollPatchOn = origPatch }()

			app := newPerfTempApp(t, "large.go", src390)
			app.wrap = wrap
			app.minimapOn = minimapOn

			// Initial shell render before opening file.
			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}

			// Step 1: openFile + initial Redraw of the ~390 KB file (split to see cold open vs first Redraw).
			s0 := app.Page().Probe().Stats()
			g0 := app.Page().Probe().Generation()
			openOnlyDur, openOnlyBytes, openOnlyObjs := measureHeapAlloc(func() {
				app.openFile("large.go")
			})
			redraw0Dur, redraw0Bytes, redraw0Objs := measureHeapAlloc(func() {
				if err := app.Page().Redraw(ctx); err != nil {
					t.Fatal(err)
				}
			})
			openDur := openOnlyDur + redraw0Dur
			openBytes := openOnlyBytes + redraw0Bytes
			openObjs := openOnlyObjs + redraw0Objs
			sOpen := app.Page().Probe().Stats()
			gOpen := app.Page().Probe().Generation()
			doc := app.activeDoc()
			if doc == nil {
				t.Fatal("missing active doc")
			}
			wrapPtrAfterOpen := doc.Wrap
			mmPtrAfterOpen := doc.mm

			dOpen := statsDelta(s0, sOpen)
			t.Logf("[%s] openFile=%s (%dKB,%d objs) + firstRedraw=%s (%dKB,%d objs) [total=%s,%dKB,%d objs] gen=+%d redraws=%d fullLayouts=%d parses=%d layouts=%d boxes=%d ops=%d wrapBuilt=%v mmBuilt=%v",
				name, openOnlyDur, openOnlyBytes/1024, openOnlyObjs, redraw0Dur, redraw0Bytes/1024, redraw0Objs,
				openDur, openBytes/1024, openObjs, gOpen-g0, dOpen.Redraws, dOpen.FullLayouts, dOpen.Parses, dOpen.Layouts, dOpen.Boxes, dOpen.Ops,
				wrapPtrAfterOpen != nil, len(mmPtrAfterOpen) > 0)

			// Step 2: first scroll (48 px = 1 wheel notch) right after open.
			stepPx := app.zx(48)
			app.scrollPending = false
			app.Page().Scroll().SetScrollOffset(0, stepPx)
			s1 := app.Page().Probe().Stats()
			g1 := app.Page().Probe().Generation()
			scroll1Dur, scroll1Bytes, scroll1Objs := measureHeapAlloc(func() {
				if app.onScroll(stepPx, app.viewportH) {
					if err := app.Page().Redraw(ctx); err != nil {
						t.Fatal(err)
					}
				}
			})
			sAfter1 := app.Page().Probe().Stats()
			gAfter1 := app.Page().Probe().Generation()
			d1 := statsDelta(s1, sAfter1)

			if patchOn {
				if d1.Redraws != 0 || d1.FullLayouts != 0 || d1.Parses != 0 {
					t.Fatalf("%s first scroll did not patch cleanly: redraws=%d fullLayouts=%d parses=%d",
						name, d1.Redraws, d1.FullLayouts, d1.Parses)
				}
				if gAfter1-g1 != 1 {
					t.Fatalf("%s first scroll gen delta = %d, want 1", name, gAfter1-g1)
				}
			}

			t.Logf("[%s] scroll#1 (0->%dpx): %s alloc=%dKB (%d objs) gen=+%d redraws=%d fullLayouts=%d parses=%d layouts=%d wrapReused=%v mmReused=%v",
				name, stepPx, scroll1Dur, scroll1Bytes/1024, scroll1Objs, gAfter1-g1, d1.Redraws, d1.FullLayouts, d1.Parses, d1.Layouts,
				doc.Wrap == wrapPtrAfterOpen, len(doc.mm) == len(mmPtrAfterOpen))

			// Step 3: subsequent scrolls (#2..#6), including crossing a sticky boundary (~64 lines * 20px).
			var sumDur time.Duration
			var maxDur time.Duration
			var sumBytes uint64
			const steps = 5
			for i := 2; i <= steps+1; i++ {
				off := i * stepPx
				app.Page().Scroll().SetScrollOffset(0, off)
				sb := app.Page().Probe().Stats()
				dur, bytes, _ := measureHeapAlloc(func() {
					if app.onScroll(off, app.viewportH) {
						if err := app.Page().Redraw(ctx); err != nil {
							t.Fatal(err)
						}
					}
				})
				sa := app.Page().Probe().Stats()
				_ = statsDelta(sb, sa)
				sumDur += dur
				sumBytes += bytes
				if dur > maxDur {
					maxDur = dur
				}
			}
			avgDur := sumDur / steps
			avgBytes := sumBytes / steps
			t.Logf("[%s] scroll#2..6 avg: %s max=%s alloc=%dKB/step wrapReused=%v",
				name, avgDur, maxDur, avgBytes/1024, doc.Wrap == wrapPtrAfterOpen)

			// Step 4: jump across a sticky boundary (line 70 = 1400px) via StepScrollWindow
			// (matching ownframe's window update loop) to measure sticky+crumb change.
			jumpOff := 70 * app.zx(rowH)
			app.Page().Scroll().SetScrollOffset(0, jumpOff)
			sJump0 := app.Page().Probe().Stats()
			gJump0 := app.Page().Probe().Generation()
			jumpDur, jumpBytes, jumpObjs := measureHeapAlloc(func() {
				if app.Page().Testing().StepScrollWindow() {
					if err := app.Page().Redraw(ctx); err != nil {
						t.Fatal(err)
					}
				}
			})
			sJump1 := app.Page().Probe().Stats()
			gJump1 := app.Page().Probe().Generation()
			dJump := statsDelta(sJump0, sJump1)
			t.Logf("[%s] scroll@stickyBoundary (%dpx): %s alloc=%dKB (%d objs) gen=+%d redraws=%d fullLayouts=%d parses=%d layouts=%d stickyRows=%d",
				name, jumpOff, jumpDur, jumpBytes/1024, jumpObjs, gJump1-gJump0, dJump.Redraws, dJump.FullLayouts, dJump.Parses, dJump.Layouts, len(app.View().Sticky))

			// Step 5: first Probe().PNG() (cold software rasterizer) vs second Probe().PNG()
			// after scroll (measured in patch-on-wrap-on to keep the test suite < 1s).
			if name == "patch-on-wrap-on" {
				png1Dur, png1Bytes, _ := measureHeapAlloc(func() {
					if b := app.Page().Probe().PNG(); len(b) == 0 {
						t.Fatal("empty PNG 1")
					}
				})
				off2 := jumpOff + stepPx
				app.Page().Scroll().SetScrollOffset(0, off2)
				if app.onScroll(off2, app.viewportH) {
					if err := app.Page().Redraw(ctx); err != nil {
						t.Fatal(err)
					}
				}
				png2Dur, png2Bytes, _ := measureHeapAlloc(func() {
					if b := app.Page().Probe().PNG(); len(b) == 0 {
						t.Fatal("empty PNG 2")
					}
				})
				t.Logf("[%s] Probe.PNG cold=%s (%dKB) vs post-scroll=%s (%dKB)",
					name, png1Dur, png1Bytes/1024, png2Dur, png2Bytes/1024)
			}
		})
	}

	runCase("patch-on-wrap-on", true, false, true)
	runCase("patch-off-wrap-on", false, false, true)
	runCase("patch-on-wrap-off", true, false, false)
	runCase("patch-on-minimap-on", true, true, true)
}

// TestPerfRedraw_ToggleLineNumbers re-measures Ctrl+Shift+N with focus in the
// editor (not in the terminal shell), asserting single-redraw behavior.
func TestPerfRedraw_ToggleLineNumbers(t *testing.T) {
	ctx := context.Background()
	src390 := makeGoFixture(10800)
	app := newPerfTempApp(t, "large.go", src390)
	app.openFile("large.go")
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	if app.terminalOwnsKeys() {
		t.Fatal("terminal unexpectedly owns keys")
	}
	if focus := app.Page().Form().FocusID(); focus != "" && focus != "code-body" {
		t.Fatalf("unexpected initial focus %q", focus)
	}

	beforeLineNumbers := app.lineNumbersOff
	s0 := app.Page().Probe().Stats()
	g0 := app.Page().Probe().Generation()
	dur, bytes, objs := measureHeapAlloc(func() {
		if err := app.onKeyDown(ctx, "control"); err != nil {
			t.Fatal(err)
		}
		if err := app.onKeyDown(ctx, "shift"); err != nil {
			t.Fatal(err)
		}
		if err := app.onKeyDown(ctx, "n"); err != nil {
			t.Fatal(err)
		}
		if err := app.onKeyUp(ctx, "n"); err != nil {
			t.Fatal(err)
		}
		if err := app.onKeyUp(ctx, "shift"); err != nil {
			t.Fatal(err)
		}
		if err := app.onKeyUp(ctx, "control"); err != nil {
			t.Fatal(err)
		}
	})
	s1 := app.Page().Probe().Stats()
	g1 := app.Page().Probe().Generation()

	if app.lineNumbersOff == beforeLineNumbers {
		t.Fatal("Ctrl+Shift+N did not reach editor / toggle line numbers")
	}

	d := statsDelta(s0, s1)
	if g1-g0 != 1 || d.Redraws != 1 || d.FullLayouts != 1 {
		t.Fatalf("Ctrl+Shift+N gen=+%d redraws=%d fullLayouts=%d, want 1/1/1", g1-g0, d.Redraws, d.FullLayouts)
	}
	t.Logf("Ctrl+Shift+N (390KB, focus=editor): %s alloc=%dKB (%d objs) gen=+%d redraws=%d fullLayouts=%d parses=%d layouts=%d",
		dur, bytes/1024, objs, g1-g0, d.Redraws, d.FullLayouts, d.Parses, d.Layouts)
}

// TestPerfRedraw_PageDown re-measures single PageDown with focus in the editor
// across wrap ON/OFF and scrollPatchOn ON/OFF.
func TestPerfRedraw_PageDown(t *testing.T) {
	ctx := context.Background()
	src390 := makeGoFixture(10800)
	app := newPerfTempApp(t, "large.go", src390)
	app.openFile("large.go")
	if err := app.Page().Redraw(ctx); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name    string
		wrap    bool
		patchOn bool
	}{
		{"wrap-on-patch-on", true, true},
		{"wrap-off-patch-on", false, true},
		{"wrap-on-patch-off", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origPatch := scrollPatchOn
			scrollPatchOn = tc.patchOn
			defer func() { scrollPatchOn = origPatch }()

			app.wrap = tc.wrap
			app.scrollTo(0)
			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}

			if app.terminalOwnsKeys() {
				t.Fatal("terminal unexpectedly owns keys")
			}

			s0 := app.Page().Probe().Stats()
			g0 := app.Page().Probe().Generation()
			y0 := app.scrollY
			dur, bytes, objs := measureHeapAlloc(func() {
				if err := app.onKeyDown(ctx, "pagedown"); err != nil {
					t.Fatal(err)
				}
			})
			s1 := app.Page().Probe().Stats()
			g1 := app.Page().Probe().Generation()

			if app.scrollY <= y0 {
				t.Fatalf("PageDown did not scroll editor: scrollY %d -> %d", y0, app.scrollY)
			}

			d := statsDelta(s0, s1)
			var wantRedraws uint64
			if !tc.patchOn {
				wantRedraws = 1
			}
			if g1-g0 != 1 || d.Redraws != wantRedraws || d.FullLayouts != wantRedraws {
				t.Fatalf("PageDown gen=+%d redraws=%d fullLayouts=%d, want 1/%d/%d",
					g1-g0, d.Redraws, d.FullLayouts, wantRedraws, wantRedraws)
			}
			t.Logf("[%s] single PageDown (scrollY %d->%d): %s alloc=%dKB (%d objs) gen=+%d redraws=%d fullLayouts=%d parses=%d layouts=%d",
				tc.name, y0, app.scrollY, dur, bytes/1024, objs, g1-g0, d.Redraws, d.FullLayouts, d.Parses, d.Layouts)
		})
	}
}

// TestPerfRedraw_TypingEditMode measures single-character typing latency in
// edit mode on a normal (~10 KB) file and a ~2 MB PieceTable-backed buffer.
func TestPerfRedraw_TypingEditMode(t *testing.T) {
	ctx := context.Background()

	for _, tc := range []struct {
		name string
		src  string
	}{
		{"10KB", makeGoFixture(290)},
		{"2MB", makeGoFixtureBytes(2 << 20)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newPerfTempApp(t, "edit.go", tc.src)
			app.openFile("edit.go")
			doc := app.activeDoc()
			if doc == nil || !doc.CanEdit() {
				t.Fatalf("%s: expected editable doc (lines=%d bytes=%d largeReadOnly=%v truncated=%v)",
					tc.name, len(doc.Lines), doc.ByteSize, doc.LargeReadOnly, doc.Truncated)
			}
			app.toggleEdit()
			if !app.editing || app.edit == nil {
				t.Fatalf("%s: failed to enter edit mode", tc.name)
			}
			if err := app.Page().Redraw(ctx); err != nil {
				t.Fatal(err)
			}

			// Measure single-character typing latency directly after entering edit mode.
			s0 := app.Page().Probe().Stats()
			g0 := app.Page().Probe().Generation()
			dur, bytes, objs := measureHeapAlloc(func() {
				if err := app.onType(ctx, "b"); err != nil {
					t.Fatal(err)
				}
			})
			s1 := app.Page().Probe().Stats()
			g1 := app.Page().Probe().Generation()
			d := statsDelta(s0, s1)

			if !app.View().EditDirty {
				t.Fatal("expected dirty edit buffer")
			}
			if g1-g0 != 1 || d.Redraws != 1 || d.FullLayouts != 1 {
				t.Fatalf("%s onType gen=+%d redraws=%d fullLayouts=%d, want 1/1/1", tc.name, g1-g0, d.Redraws, d.FullLayouts)
			}
			t.Logf("[%s len=%dB lines=%d] onType(1 char): %s alloc=%dKB (%d objs) gen=+%d redraws=%d fullLayouts=%d parses=%d layouts=%d",
				tc.name, len(tc.src), len(doc.Lines), dur, bytes/1024, objs, g1-g0, d.Redraws, d.FullLayouts, d.Parses, d.Layouts)
		})
	}
}

// TestPerfRedraw_AnimationTick measures Page.Testing().Tick and App.tickWatch
// overhead when idle (read mode) vs active (edit mode with infinite edit-blink
// CSS animation).
func TestPerfRedraw_AnimationTick(t *testing.T) {
	ctx := context.Background()
	src := makeGoFixture(290)

	t.Run("idle-read-mode", func(t *testing.T) {
		app := newPerfTempApp(t, "main.go", src)
		app.openFile("main.go")
		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		// Drain initial motion/ticks.
		for range 5 {
			if err := app.Page().Testing().Tick(ctx); err != nil {
				t.Fatal(err)
			}
		}
		app.Page().Probe().TakeDirtyRects()

		s0 := app.Page().Probe().Stats()
		g0 := app.Page().Probe().Generation()
		const ticks = 120
		dur, bytes, objs := measureHeapAlloc(func() {
			for range ticks {
				if err := app.Page().Testing().Tick(ctx); err != nil {
					t.Fatal(err)
				}
			}
		})
		s1 := app.Page().Probe().Stats()
		g1 := app.Page().Probe().Generation()
		d := statsDelta(s0, s1)

		if g1 != g0 || d.Redraws != 0 {
			t.Fatalf("idle ticks triggered redraws: gen %d->%d redraws=%d", g0, g1, d.Redraws)
		}
		t.Logf("[idle] %d ticks: total=%s perTick=%s alloc=%d B/tick (%.1f objs/tick) motion=%+v",
			ticks, dur, dur/ticks, bytes/ticks, float64(objs)/ticks, app.Page().Probe().Motion())
	})

	t.Run("active-edit-blink", func(t *testing.T) {
		app := newPerfTempApp(t, "main.go", src)
		app.openFile("main.go")
		app.toggleEdit()
		if err := app.Page().Redraw(ctx); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			if err := app.Page().Testing().Tick(ctx); err != nil {
				t.Fatal(err)
			}
		}

		s0 := app.Page().Probe().Stats()
		g0 := app.Page().Probe().Generation()
		const ticks = 120
		dur, bytes, objs := measureHeapAlloc(func() {
			for range ticks {
				if err := app.Page().Testing().Tick(ctx); err != nil {
					t.Fatal(err)
				}
			}
		})
		s1 := app.Page().Probe().Stats()
		g1 := app.Page().Probe().Generation()
		d := statsDelta(s0, s1)

		if g1 != g0 || d.Redraws != 0 {
			t.Fatalf("edit-blink ticks triggered full redraws: gen %d->%d redraws=%d", g0, g1, d.Redraws)
		}
		t.Logf("[active-edit-blink] %d ticks: total=%s perTick=%s alloc=%d B/tick (%.1f objs/tick) repaints=+%d motion=%+v",
			ticks, dur, dur/ticks, bytes/ticks, float64(objs)/ticks, d.Repaints, app.Page().Probe().Motion())
	})
}

func BenchmarkPerf_FirstScroll_390KB(b *testing.B) {
	ctx := context.Background()
	src390 := makeGoFixture(10800)
	dir := b.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "00_init.txt"), []byte("init\n"), 0o600); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "large.go"), []byte(src390), 0o600); err != nil {
		b.Fatal(err)
	}

	b.Run("patched", func(b *testing.B) {
		origPatch := scrollPatchOn
		scrollPatchOn = true
		defer func() { scrollPatchOn = origPatch }()

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			app, err := New(dir)
			if err != nil {
				b.Fatal(err)
			}
			app.openFile("large.go")
			if err := app.Page().Redraw(ctx); err != nil {
				b.Fatal(err)
			}
			app.scrollPending = false
			step := app.zx(48)
			app.Page().Scroll().SetScrollOffset(0, step)
			b.StartTimer()

			if app.onScroll(step, app.viewportH) {
				if err := app.Page().Redraw(ctx); err != nil {
					b.Fatal(err)
				}
			}

			b.StopTimer()
			app.Close()
		}
	})

	b.Run("full-redraw", func(b *testing.B) {
		origPatch := scrollPatchOn
		scrollPatchOn = false
		defer func() { scrollPatchOn = origPatch }()

		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			b.StopTimer()
			app, err := New(dir)
			if err != nil {
				b.Fatal(err)
			}
			app.openFile("large.go")
			if err := app.Page().Redraw(ctx); err != nil {
				b.Fatal(err)
			}
			app.scrollPending = false
			step := app.zx(48)
			app.Page().Scroll().SetScrollOffset(0, step)
			b.StartTimer()

			if app.onScroll(step, app.viewportH) {
				if err := app.Page().Redraw(ctx); err != nil {
					b.Fatal(err)
				}
			}

			b.StopTimer()
			app.Close()
		}
	})
}

func BenchmarkPerf_ScrollWarm_390KB(b *testing.B) {
	ctx := context.Background()
	src390 := makeGoFixture(10800)

	for _, tc := range []struct {
		name    string
		patchOn bool
		wrap    bool
	}{
		{"patched-wrap-on", true, true},
		{"patched-wrap-off", true, false},
		{"full-wrap-on", false, true},
	} {
		b.Run(tc.name, func(b *testing.B) {
			origPatch := scrollPatchOn
			scrollPatchOn = tc.patchOn
			defer func() { scrollPatchOn = origPatch }()

			app := newPerfTempApp(b, "large.go", src390)
			app.wrap = tc.wrap
			app.openFile("large.go")
			if err := app.Page().Redraw(ctx); err != nil {
				b.Fatal(err)
			}
			app.scrollPending = false

			maxScroll := app.clampScroll(1 << 20)
			step := app.zx(48)
			offset := 0
			redraws := 0

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				offset += step
				if offset > maxScroll {
					offset = 0
				}
				app.Page().Scroll().SetScrollOffset(0, offset)
				if app.onScroll(offset, app.viewportH) {
					redraws++
					if err := app.Page().Redraw(ctx); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.ReportMetric(float64(redraws)/float64(b.N), "redraws/op")
		})
	}
}

func BenchmarkPerf_ToggleLineNumbers_390KB(b *testing.B) {
	ctx := context.Background()
	src390 := makeGoFixture(10800)
	app := newPerfTempApp(b, "large.go", src390)
	app.openFile("large.go")
	if err := app.Page().Redraw(ctx); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := app.onKeyDown(ctx, "control"); err != nil {
			b.Fatal(err)
		}
		if err := app.onKeyDown(ctx, "shift"); err != nil {
			b.Fatal(err)
		}
		if err := app.onKeyDown(ctx, "n"); err != nil {
			b.Fatal(err)
		}
		if err := app.onKeyUp(ctx, "n"); err != nil {
			b.Fatal(err)
		}
		if err := app.onKeyUp(ctx, "shift"); err != nil {
			b.Fatal(err)
		}
		if err := app.onKeyUp(ctx, "control"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkPerf_PageDown_390KB(b *testing.B) {
	ctx := context.Background()
	src390 := makeGoFixture(10800)

	for _, wrap := range []bool{true, false} {
		name := "wrap-off"
		if wrap {
			name = "wrap-on"
		}
		b.Run(name, func(b *testing.B) {
			app := newPerfTempApp(b, "large.go", src390)
			app.wrap = wrap
			app.openFile("large.go")
			if err := app.Page().Redraw(ctx); err != nil {
				b.Fatal(err)
			}

			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				key := "pagedown"
				if i%2 == 1 {
					key = "pageup"
				}
				if err := app.onKeyDown(ctx, key); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func BenchmarkPerf_Typing_10KB(b *testing.B) {
	benchmarkPerfTyping(b, makeGoFixture(290))
}

func BenchmarkPerf_Typing_2MB(b *testing.B) {
	benchmarkPerfTyping(b, makeGoFixtureBytes(2<<20))
}

func benchmarkPerfTyping(b *testing.B, src string) {
	b.Helper()
	ctx := context.Background()
	app := newPerfTempApp(b, "edit.go", src)
	app.openFile("edit.go")
	app.toggleEdit()
	if err := app.Page().Redraw(ctx); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%2 == 0 {
			if err := app.onType(ctx, "x"); err != nil {
				b.Fatal(err)
			}
		} else {
			if err := app.onBackspace(ctx); err != nil {
				b.Fatal(err)
			}
		}
	}
}

func BenchmarkPerf_AnimationTick(b *testing.B) {
	ctx := context.Background()
	src := makeGoFixture(290)

	b.Run("idle", func(b *testing.B) {
		app := newPerfTempApp(b, "main.go", src)
		app.openFile("main.go")
		if err := app.Page().Redraw(ctx); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := app.Page().Testing().Tick(ctx); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("active-edit-blink", func(b *testing.B) {
		app := newPerfTempApp(b, "main.go", src)
		app.openFile("main.go")
		app.toggleEdit()
		if err := app.Page().Redraw(ctx); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := app.Page().Testing().Tick(ctx); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func BenchmarkPerf_OverlaysAndSidebar(b *testing.B) {
	ctx := context.Background()
	src := makeGoFixture(10800)

	b.Run("palette-move-patched", func(b *testing.B) {
		app := newPerfTempApp(b, "large.go", src)
		app.openFile("large.go")
		if err := app.Page().Redraw(ctx); err != nil {
			b.Fatal(err)
		}
		if err := app.onClick(ctx, ownframe.Box{Action: "palette-open"}); err != nil {
			b.Fatal(err)
		}
		if err := app.Page().Redraw(ctx); err != nil {
			b.Fatal(err)
		}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			delta := 1
			if i%2 == 1 {
				delta = -1
			}
			if !app.movePalettePatched(ctx, delta) {
				if err := app.Page().Redraw(ctx); err != nil {
					b.Fatal(err)
				}
			}
		}
	})

	b.Run("find-query-patched", func(b *testing.B) {
		app := newPerfTempApp(b, "large.go", src)
		app.openFile("large.go")
		if err := app.Page().Redraw(ctx); err != nil {
			b.Fatal(err)
		}
		if err := app.openFind(ctx); err != nil {
			b.Fatal(err)
		}
		queries := []string{"Worker", "Dispatch"}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if !app.patchFindQuery(ctx, queries[i%2]) {
				if err := app.Page().Redraw(ctx); err != nil {
					b.Fatal(err)
				}
			}
		}
	})

	b.Run("sidebar-switch-1-2-3", func(b *testing.B) {
		app := newPerfTempApp(b, "large.go", src)
		app.openFile("large.go")
		if err := app.Page().Redraw(ctx); err != nil {
			b.Fatal(err)
		}
		keys := []string{"2", "3", "1"}
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			if err := app.onKeyDown(ctx, keys[i%len(keys)]); err != nil {
				b.Fatal(err)
			}
		}
	})
}
