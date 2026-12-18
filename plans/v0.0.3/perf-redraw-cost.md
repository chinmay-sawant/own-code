# Redraw cost: where to fix

Measured originally on Windows (DirectX 11, 1706x1019) with ownframe `feature/v0.0.13-kage-gpu-shaders`
(local `replace`). Raw Windows data: `Downloads\owncode-bench\` (`bench2-results.txt`,
`similar-results.txt`, `cpu-file-scroll.pprof`).

Headless follow-up measurements and CPU profiles added in
`internal/app/perf_redraw_profile_test.go` (Linux amd64, i7-13700HX, 1280x820 default viewport,
381 KB / 10,800-line Go file and 2.0 MiB / 18,950-line editable `PieceTable` Go file).

## Finding

The GPU batcher is not the bottleneck. Drawing (`internal/replay`) is 0.6% of CPU while
scrolling. The cost is `Page.Redraw` (blinkless style resolution and layout), about 8-15 ms per
call, 5-7 MB allocated per frame. Batcher on or off gives the same frame time (about 4 ms avg,
p95 18-23 ms) in the file, diff and terminal scenes.

Why scrolling redraws: `onScroll` (`internal/app/app.go:1265`) returns true on every offset
change in file mode, so ownframe re-lays out the whole page (`syncScrollWindow`,
`ownframe/internal/window/scrollbar.go:330`). Diff mode and plain file mode now patch in place
via `PatchElements`; `sameRowScroll` also skips sub-row steps.

## Measured redraw cost per action (file open)

### Original Windows trace (plus headless re-measurements)

| Action | Redraws | Last redraw | Status / Headless re-check (381 KB file) |
|---|---|---|---|
| Single wheel notch (patched) | **0** (1 gen) | — | **7.3 ms** (`3.4 MB`) cold scroll#1; **6.3–7.0 ms** (`4.7 MB`) warm |
| Single wheel notch (patch off) | **1** | 13.9 ms | **8.9 ms** (`5.3 MB`) scroll#1; **9.8–10.3 ms** (`4.8 MB`) warm |
| Terminal toggle (`Ctrl+\``) | **1** | 15.5 ms | Fixed to **1 gen / 1 full layout** (`TestOverlayTerminalToggleAndScrollGenerationCounts`) |
| Context menu action (`cut`/`undo`) | **1** | 12.3 ms | Fixed to **1 redraw** (`TestOverlayContextMenuEditActionSingleRedraw`) |
| Palette move / same-count query | **0** (1 gen) | — | **1.12 ms/op** (`1.05 MB/op`) in-place `#palette-list` patch |
| Palette open/close | 3.2 -> **1** | 8.4 ms | Structural toggle still full-layouts; repeat open is a 0-redraw no-op |
| Find bar query / step / toggles | **0** (1 gen) | — | **10.8 ms/op** (`5.56 MB/op`) in-place `#findbar` + `#code-rows` patch |
| Find bar open/close | 5.2 -> **<=2** | — | `openFind(empty)` <= 2 gens; repeat open/close is **0** gens |
| Sidebar 1/2/3 switch (3 keys) | **3** (0 on no-op) | 2.2 ms | **10.9 ms/op** avg (`4.69 MB/op`); `1` in explorer is **0** redraws |
| Wrap toggle (`z`) | 2 | 0.5 ms | Unchanged |
| Line numbers toggle (`Ctrl+Shift+N`, editor focus) | **1** | **11.1 ms** | **18.2 ms/op** bench (`4.71 MB/op`, 1 full layout, 1 parse) |
| Single `PageDown` (editor focus, wrap on) | **0** (1 gen) | — | **8.15 ms** (`4.13 MB`) / **7.07 ms/op** bench (`5.06 MB/op`, 0 full layouts, 0 parses; was **13.2 ms** / **20.1 ms/op**, 1 redraw) |
| Single `PageDown` (editor focus, wrap off) | **0** (1 gen) | — | **6.64 ms** (`2.97 MB`) / **7.13 ms/op** bench (`5.04 MB/op`, 0 full layouts, 0 parses; was **14.7 ms** / **10.1 ms/op**, 1 redraw) |

### Newly measured: typing in edit mode & animation tick

| Action | Redraws | Latency (single / bench) | Alloc / op |
|---|---|---|---|
| Type 1 char (`onType`, 10 KB / 290 lines) | **1** | **11.5 ms** / **9.27 ms/op** (was **11.6 ms** / **10.5 ms/op**) | **5.4–6.3 MB** (`14.3k` allocs) |
| Type 1 char (`onType`, 2 MiB / 18,950 lines, `PieceTable`) | **1** | **15.35 ms** / **16.30 ms/op** (was **123.0 ms** / **89.6 ms/op**) | **8.04–9.41 MB** (`13.8k` allocs; was **113–138 MB**, `51k` allocs) |
| Animation tick (`Testing().Tick`, idle read mode) | **0** | **521 ns** / **465.7 ns/op** | **0 B/tick** (`0` allocs) |
| Animation tick (`Testing().Tick`, active `edit-blink`) | **0** | **2.09 µs** / **894.8 ns/op** | **96 B/tick** (`1` alloc) |

### Root-cause trace: the ~130–145 ms first-scroll p99 spikes

Ruled out:
- **2 s git poll:** 20 s idle showed no long frames (p99 1.3 ms).
- **`own-code` `onScroll` / lazy caches (`wrapPlan`, `minimapDensity`):** On a cold 381 KB / 10,800-line open (`openFile` = **26.4–27.8 ms**, **34.0 MB** wrap on; **16.9 ms**, **15.6 MB** wrap off), `doc.Wrap` and `doc.mm` are already built eagerly in `openFile` -> `refresh()` -> `buildView()` before the first scroll arrives. Right after `openFile` + `firstRedraw` (**9.7–15.3 ms**, **5.7–8.6 MB**), `scroll#1` takes **7.3 ms** (`3.4 MB`, `0` redraws) patched and **8.9 ms** (`5.3 MB`, `1` redraw) full, vs **6.3–7.0 ms** / **9.8–10.3 ms** warm. Crossing a sticky-header boundary (`1400 px`) takes **6.5–9.8 ms** patched. There is no 130 ms spike inside `onScroll`, `PatchElements`, or `Page.Redraw`.

Why the live Windows window still saw p95 (17–42 ms) and p99 (~145 ms) with `OWNCODE_SCROLL_PATCH` both on and off:
1. **Viewport buffer + prewarm on first overscan exit (`ownframe/internal/window/replay_viewport.go`):** Virtualized editor pages exceed `maxGridViewports * viewH`, so `ownframe` takes `drawViewport`. On the first scroll stepping outside the `256 px` overscan, `moveViewport` allocates a second unmanaged offscreen render target (`v.spare = ebiten.NewImageWithOptions`, ~`1706x1531` on Windows) and repaints exposed strips, while `prewarmViewport` allocates `w.scratch` (`1706x128`) and sweeps `DrawVisibleUnfixedZBackground`.
2. **Cold glyph/text-run rasterization (`skialess/ebiten/replay/text_cache.go`):** Newly scrolled code rows trigger lazy `textFace` / `cachedTextRun` (`bakeTextRun`) shaping and GPU glyph-atlas uploads (for scale, a single cold CPU raster via `Probe().PNG()` takes **55.3 ms** / `9.8 MB`).
3. **GC bursts from per-scroll allocations:** `openFile` (**34 MB**) + `firstRedraw` (**8.2 MB**) + per-scroll `RelayoutElements` (`relayoutSpliceOne` / `matchedRules`, **4.66 MB/op**, `7.4k` allocs even when patched) keep **`runtime.gcBgMarkWorker` at 38.6% CPU** during `BenchmarkPerf_ScrollWarm_390KB`. Over `ownframe`'s 120-frame `perfRing`, 1–2 cold DX11/glyph-atlas/GC frames appear as the ~130–145 ms p99 spike.

### Root-cause trace: 2 MiB typing latency (89.6–123 ms, 113–138 MB/char)

`BenchmarkPerf_Typing_2MB` CPU profile (`pprof`) shows why one keystroke allocates **138 MB** and spends **40.0% CPU in `runtime.gcBgMarkWorker`**:
- `replaceEditRange` (`internal/app/text_edit.go:677`) converts the full 2 MiB buffer via `runes := []rune(text)` (**10.9% CPU** in `runtime.stringtoslicerune`) and calls `a.edit.SetText(string(next))` instead of mutating `PieceTable` directly via `Apply`.
- `commitEditBuffer` (`internal/app/edit_ops.go:193`) serializes `a.edit.Text()`, calls `LinesSlice()`, expands tabs, builds `tabMapOf`, tokenizes, re-outlines all 18,950 lines, and sets `doc.Wrap = nil`.
- `ensureEditCaretVisible` + `buildView` -> `fillCode` immediately rebuild `wrapPlan` (`wrapLine` **10.6% CPU**) across all 18,950 lines, and `buildView` (`internal/app/app.go:1580`) copies `v.EditText = a.edit.Text()`.

## Where to fix (status & next steps)

1. **File-mode scroll** (`onScroll`, `windowSliceReserve` in `sticky_scroll.go`, `retained_patch_code.go`).
   - **Done:** `sameRowScroll` skips sub-row steps, and `patchCodeScroll` / `patchDiffScroll` patch `#code-rows` (plus `#code-sticky`, `#crumbs`, `#code-inlays`, `#minimap-view`, `#editor-scroll-thumb`, `#file-nav`) via `PatchElements` (`0` full redraws, `0` parses, `0` full layouts).
   - **Windows A/B (same exe, 2 passes each, 390 KB file):**

     | Scroll | Redraws, patch off | Redraws, patch on | Avg frame off | Avg frame on |
     |---|---|---|---|---|
     | Wheel down, 10 s | 90-95 | 28-30 | 5.0-5.5 ms | 4.0-4.1 ms |
     | Wheel up, 5 s | 48 | 14-15 | 4.3-4.4 ms | 3.0-3.3 ms |
     | Fine (12 px steps), 8 s | 54-57 | 7 | 3.9-4.3 ms | 2.6-2.8 ms |

   - **Done (keyboard scroll):** `arrowdown`, `arrowup`, `pagedown`, `pageup`, `home`, and `end` in `action_table.go` (`keyStagePlain`) now route through `scrollFocusedGroupPatched` / `scrollFocusedGroupToPatched` / `scrollFocusedGroupToEndPatched` -> `scrollToPatched`, taking `sameRowScroll` + `patchCodeScroll` / `patchDiffScroll` when eligible (**0** full redraws, **0** full layouts, **0** parses; `PageDown` bench **7.07 ms/op** wrap on, **7.13 ms/op** wrap off; repeat boundary keys at top/bottom are **0-gen** no-ops; split/unrendered views fall back to `refresh()` + `Page.Redraw(ctx)`). Also fixed `viewRenderStamp` in `publishView`/`treeShowsView` so skipped unchanged `Redraw` calls do not leave `viewUnrendered` stuck true.
2. **Overlays that re-lay out the whole page** (`retained_patch_overlays.go`, `retained_patch_palette.go`, `retained_patch.go`).
   - **Mostly done** (tested in `retained_patch_overlays_test.go` and `retained_patch_palette_test.go`):
     - Patched in place (`0` full layouts / `0` parses): `movePalettePatched` (**1.12 ms/op**), same-row-count `patchPaletteList`, `patchFindQuery` (**10.8 ms/op** on 381 KB), `patchFindStep`, `toggleMatchKeys` (unless `#find-error` toggles), `patchTerminalBody`, and `scrollTerminalPatched`.
     - Structural open/close/resize still runs 1 full layout (`toggleTerminal` = 1 gen, `runMenuItem` = 1 redraw, `openFind` <= 2 gens, repeat no-ops = 0 gens).
3. **Sidebar switches** (`action_table.go:435-460`, `retained_patch_palette_test.go`).
   - **Done:** Pressing `1` while already in explorer is a **0-redraw** no-op (`TestSidebarModeSwitchSkipsNoOpRedraw`), and `2` -> `3` -> `1` uses **1 redraw per transition** (**10.9 ms/op** avg, `4.69 MB/op`) instead of 8 redraws for 3 keys.
4. **ownframe / blinkless subtree reuse (`Page.Redraw` / `RelayoutElements`) — recommendation:**
   - **Completed `own-code` fixes (before blinkless subtree reuse):**
     1. **Done:** Routed `PageDown`/`PageUp`/`Home`/`End`/`ArrowUp`/`ArrowDown` through `patchCodeScroll`/`patchDiffScroll` (`PageDown` dropped from **20.1 ms/op** full redraw to **7.07 ms/op** patched with `0` parses / `0` full layouts).
     2. **Done (in `text_edit.go` & `edit_ops.go`):** Switched single-cursor `insertEditText` / `replaceEditRange` (`applyEditRange`) / `onBackspace` / `onCut` / `onCopy` / plain `delete` onto `PieceTable`-backed `edit.Buffer.Apply` with incremental undo (`invValid` on `editRecord`, avoiding `edit.Diff` / `Edit.Invert`), gated `autoPairType` on bracket/quote runes via `mayAutoPair`, replaced `[]rune(text)` and `strings.Split` in `offsetLineCol` / `displayLineColAt` / `displayColumn` / `lineTextAt` / `decorateEditRows` / `beginEditAt` with zero-alloc scans, binary-searched `caretVisualRow` (was 25.6% CPU scanning 25k wrapped rows), and added single-line `commitEditLine` with incremental `doc.Lines`, `doc.Tabs`, `doc.Syntax`/`doc.Tokens`, `doc.mm`, and `patchWrapPlanLines` (preserving `doc.Wrap`). `BenchmarkPerf_Typing_2MB` dropped from **89.6 ms/op** (**123.0 ms** single, **113–138 MB/op**, `51k` allocs) to **16.30 ms/op** (**15.35 ms** single, **8.04–9.41 MB/op**, `13.8k` allocs). Remaining ~8 MB/op is `pt.Text()` once per frame (`2 MB`, for `buildView`'s `v.EditText` in `app.go`) plus `ownframe.Page.Redraw` (`~6 MB`).
   - **Completed `ownframe` improvements (in sibling repo `../ownframe`):**
     3. **Done (`internal/page/patch_redraw_reuse.go`):** Added automatic ID-subtree HTML diff -> `PatchElements` (`RelayoutElements`) reuse inside `Page.Redraw` (`tryPrepareSubtreeReuse`, `diffIDSubtrees`, `buildSubtreePatches`, `commitSubtreeRedrawDisplay`), falling back cleanly to full parse/layout on `<style>`, structural sibling diffs, risky CSS selectors (`+`, `~`, `:has(`, `:empty`), SVG internals, duplicate IDs, or refused reflow. `BenchmarkRedrawSubtreeReuse1000Rows` drops from **11.41 ms/op** (`1.000` full layout, `1.000` parse, **3.06 MB/op**, `24,963` allocs) to **3.93 ms/op** (`0` full layouts, `0` parses, **801.8 KB/op**, `22,898` allocs).
     4. **Done (`internal/window/replay_viewport.go`):** Retained `w.scratch` across completed warmup sweeps (releasing only in `disposeViewport`) and pre-allocated `v.spare` during `prewarmViewport` (`ensureViewportSpare`) so the first overscan scroll does not allocate cold viewport surfaces (`TestViewportWarmupRetainsScratchAndPreallocatesSpare`).
   - **Integration note:** `ownframe` changes sit in the local `../ownframe` checkout (not yet tagged into `own-code/go.mod`). Remaining `own-code` cold DX11 image/glyph-atlas warmup work is tracked separately if needed on Windows.
5. **Do not spend time** on the batcher or on `internal/replay` draw calls for own-code's current screens (note: `AnimationTick` is already **466 ns** idle / **895 ns, 96 B** with `edit-blink`).

## Verification

- `gofmt -w internal/app/action_table.go internal/app/split_scroll.go internal/app/retained_patch_code.go internal/app/retained_patch_code_test.go internal/app/text_edit.go internal/app/edit_ops.go internal/app/perf_redraw_profile_test.go`
- `xvfb-run -a go test -v -p 1 ./internal/app -run "TestPerfRedraw|TestOnScrollPatch|TestRetainedPatch|TestEdit|TestWordNav|TestUndo|TestActionTable|TestKeyboardScrollPatchesInPlace"` (PASS)
- `xvfb-run -a go test -run=^$ -bench="BenchmarkPerf_PageDown|BenchmarkPerf_Typing" -benchmem ./internal/app` (PASS)
