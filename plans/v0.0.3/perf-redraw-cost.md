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
| Single `PageDown` (editor focus, wrap on) | **1** | **13.2 ms** | **20.1 ms/op** bench (`4.79 MB/op`, bypasses `patchCodeScroll`) |
| Single `PageDown` (editor focus, wrap off) | **1** | **14.7 ms** | **10.1 ms/op** bench (`4.78 MB/op`, bypasses `patchCodeScroll`) |

### Newly measured: typing in edit mode & animation tick

| Action | Redraws | Latency (single / bench) | Alloc / op |
|---|---|---|---|
| Type 1 char (`onType`, 10 KB / 290 lines) | **1** | **11.6 ms** / **10.5 ms/op** | **6.1–6.7 MB** (`14.8k` allocs) |
| Type 1 char (`onType`, 2 MiB / 18,950 lines, `PieceTable`) | **1** | **123.0 ms** / **89.6 ms/op** | **113–138 MB** (`51k` allocs) |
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

   - **Remaining gap:** Keyboard scroll actions (`PageDown`, `PageUp`, `Home`, `End`, `ArrowUp`, `ArrowDown` in `action_table.go:461-496`) call `scrollFocusedGroup` -> `scrollTo` -> `refresh()` -> `Page.Redraw(ctx)` instead of `PatchElements`, so `PageDown` still costs **13.2–20.1 ms** and triggers a full layout + parse.
2. **Overlays that re-lay out the whole page** (`retained_patch_overlays.go`, `retained_patch_palette.go`, `retained_patch.go`).
   - **Mostly done** (tested in `retained_patch_overlays_test.go` and `retained_patch_palette_test.go`):
     - Patched in place (`0` full layouts / `0` parses): `movePalettePatched` (**1.12 ms/op**), same-row-count `patchPaletteList`, `patchFindQuery` (**10.8 ms/op** on 381 KB), `patchFindStep`, `toggleMatchKeys` (unless `#find-error` toggles), `patchTerminalBody`, and `scrollTerminalPatched`.
     - Structural open/close/resize still runs 1 full layout (`toggleTerminal` = 1 gen, `runMenuItem` = 1 redraw, `openFind` <= 2 gens, repeat no-ops = 0 gens).
3. **Sidebar switches** (`action_table.go:435-460`, `retained_patch_palette_test.go`).
   - **Done:** Pressing `1` while already in explorer is a **0-redraw** no-op (`TestSidebarModeSwitchSkipsNoOpRedraw`), and `2` -> `3` -> `1` uses **1 redraw per transition** (**10.9 ms/op** avg, `4.69 MB/op`) instead of 8 redraws for 3 keys.
4. **ownframe / blinkless subtree reuse (`Page.Redraw` / `RelayoutElements`) — recommendation:**
   - **Defer blinkless subtree reuse until after two higher-ROI fixes in `own-code`:**
     1. Route `PageDown`/`PageUp`/`Home`/`End`/`ArrowUp`/`ArrowDown` through `patchCodeScroll` (cuts `PageDown` from ~20 ms full redraw to ~7 ms patched with 0 parses).
     2. Stop whole-buffer rewrites on keystrokes in `replaceEditRange` / `commitEditBuffer` / `buildView` (use `edit.Buffer.Apply` incrementally, keep `wrapPlan` incremental instead of `doc.Wrap = nil`, avoid `v.EditText = a.edit.Text()` on every keystroke). That removes the **90–123 ms / 113–138 MB** typing cost before layout even runs.
   - **Where blinkless subtree reuse *is* warranted later:** Remaining single-redraw actions (`ToggleLineNumbers`, structural overlay toggles, sidebar switches, typing `Redraw`) all spend **~9–20 ms / 4.7–6.1 MB** in `DisplayListOptions` -> `resolveStylesCtxCount` (`~29%` CPU in `PageDown`), and `PatchElements` (`RelayoutElements` -> `relayoutSpliceOne` -> `matchedRules`) still allocates **3.4–4.7 MB** per scroll step (`38.6%` GC CPU). Once (1) and (2) are fixed in `own-code`, blinkless subtree reuse + lighter `RelayoutElements` splicing is the right next step if sub-5 ms frame budgets are needed across typing and structural UI toggles.
5. **Do not spend time** on the batcher or on `internal/replay` draw calls for own-code's current screens (note: `AnimationTick` is already **466 ns** idle / **895 ns, 96 B** with `edit-blink`).

## Verification

- `gofmt -w internal/app/perf_redraw_profile_test.go`
- `xvfb-run -a go test -v -p 1 ./internal/app -run TestPerfRedraw` (PASS, ~1.2 s)
- `xvfb-run -a go test -run=^$ -bench=BenchmarkPerf_ -benchmem ./internal/app` (PASS, ~45 s)
