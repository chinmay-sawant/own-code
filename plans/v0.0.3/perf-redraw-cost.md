# Redraw cost: where to fix

Measured on Windows (DirectX 11, 1706x1019) with ownframe `feature/v0.0.13-kage-gpu-shaders`
(local `replace`). Raw data: `Downloads\owncode-bench\` (`bench2-results.txt`,
`similar-results.txt`, `cpu-file-scroll.pprof`).

## Finding

The GPU batcher is not the bottleneck. Drawing (`internal/replay`) is 0.6% of CPU while
scrolling. The cost is `Page.Redraw` (blinkless style resolution and layout), about 8-15 ms per
call, 5-7 MB allocated per frame. Batcher on or off gives the same frame time (about 4 ms avg,
p95 18-23 ms) in the file, diff and terminal scenes.

Why scrolling redraws: `onScroll` (`internal/app/app.go:1242`) returns true on every offset
change in file mode, so ownframe re-lays out the whole page (`syncScrollWindow`,
`ownframe/internal/window/scrollbar.go:276`). Only diff mode has a same-row shortcut. The row
window has no overscan, so `StepScrollWindow` never gets to say "no change".

## Measured redraw cost per action (file open)

| Action | Redraws | Last redraw |
|---|---|---|
| Single wheel notch | 1 | 13.9 ms |
| Terminal toggle | 1.4 | 15.5 ms |
| Context menu open/close | 2 | 12.3 ms |
| Palette open/close | 3.2 | 8.4 ms |
| Palette, one typed char | 4 | 9.5 ms |
| Sidebar 1/2/3 switch (3 keys) | 8 | 2.2 ms |
| Find bar open/close | 5.2 | not captured |
| Wrap toggle (`z`) | 2 | 0.5 ms |

Not trusted: "line numbers toggle" and "single PageDown". The terminal toggle left focus in the
shell, so those keys did not reach the editor. Re-measure before using them.

Ruled out: the 2 s git poll. 20 s idle showed no long frames (p99 1.3 ms). The 130-145 ms p99
spikes seen in the file scene are unexplained; they look like first-scroll warm-up, not yet
traced.

## Where to fix (in order)

1. **File-mode scroll** (`onScroll`, `windowSliceReserve` in `sticky_scroll.go`).
   - **Done (branch `fix/v002-fixes`):** `sameRowScroll` returns false for steps inside the same
     row, in file and diff modes. Windows A/B with 12 px steps (trackpad-like): redraws over
     10 s fell from 105-113 to 63-68 (about -40%), average frame 4.9-5.2 ms to 4.3-4.7 ms.
   - **Limit:** a mouse wheel notch is 48 px (`scrollStep` in ownframe `window/update.go`), more
     than 2 rows (`rowH` = 20), so notches always change the row window. With this shortcut alone,
     wheel scrolling measured the same before and after (72 redraws per 8 s); the row patch below
     is what helps the wheel.
   - **Done (branch `fix/v002-fixes`): in-place row patch.** A pure scroll step in the plain
     file view now patches `#code-rows` (and the scrollbar thumb and changed-files navigator)
     through `PatchElements` instead of `SetData` plus a full `Redraw` (`retained_patch_code.go`).
     The row markup is a shared `{{define "code-rows"}}` template, so the patch and the page
     cannot differ. It falls back to the full path for anything else: pinned-header change,
     blame or inlay overlay, minimap, find bar, modal, resize, split, an unrendered view.
     `OWNCODE_SCROLL_PATCH=0` turns it off for A/B.
   - **Windows A/B (same exe, 2 passes each, 390 KB file):**

     | Scroll | Redraws, patch off | Redraws, patch on | Avg frame off | Avg frame on |
     |---|---|---|---|---|
     | Wheel down, 10 s | 90-95 | 28-30 | 5.0-5.5 ms | 4.0-4.1 ms |
     | Wheel up, 5 s | 48 | 14-15 | 4.3-4.4 ms | 3.0-3.3 ms |
     | Fine (12 px steps), 8 s | 54-57 | 7 | 3.9-4.3 ms | 2.6-2.8 ms |

     About 70% fewer redraws for wheel scrolling and 87% for fine scrolling. The remaining
     redraws are probably steps that cross a pinned-header change (not measured).
   - **Not fixed:** p95 (17-42 ms) and p99 (about 145 ms) frame spikes are the same with the
     patch on or off, so they are not scroll redraws. Still untraced.
   - **Safety:** tests compare patched frames with full redraws over 154 scroll steps
     (`TestOnScrollPatchMatchesFullRedrawAcrossScroll`) and check the fallback rules and the
     stale-tree guard. A first version patched a tree that had not yet rendered a pending
     change (split or blame toggle lost); `publishView` / `treeShowsView` now prevent that.
2. **Overlays that re-lay out the whole page** (palette, context menu, terminal toggle, find
   bar). They cost 8-15 ms because the full page is re-laid out for a small overlay. Try
   keeping the overlay out of the main layout flow, or patching in place, before touching
   ownframe.
3. **Sidebar switches**: 8 redraws for 3 key presses. Look for several `Redraw` calls per
   action and merge them into one.
4. **ownframe (only if 1-3 are not enough)**: reuse unchanged subtrees during Redraw. This is
   a larger change in blinkless; do it last.
5. **Do not spend time** on the batcher or on `internal/replay` for own-code's current screens.

## Open

- Trace the 130 ms p99 spikes (first scroll after opening a file).
- Re-measure the two untrusted actions with focus returned to the editor.
- Typing in the editor and animations are still unmeasured.
