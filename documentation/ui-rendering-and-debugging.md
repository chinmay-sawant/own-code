# UI rendering and debugging

Implementation notes behind the `ownframe-ui` skill
(`skills/ownframe-ui/SKILL.md`, with an identical copy at `.claude/skills/ownframe-ui/SKILL.md`). The skill is the how-to; this is how it works
and why.

## How a frame is made

1. `components/html/*.html` and `components/css/*.css` are embedded (`assets.go`). HTML
   templates are compiled into Go by `ownframegen` (`internal/app/view_render_gen.go`,
   regenerate with `go generate ./internal/app`).
2. **blinkless** resolves the CSS and lays the page out into a `layout.Display`: a flat list of
   paint ops (fill, stroke, line, text, image, grid, path) plus boxes. Only properties in the
   blinkless compatibility matrix have an effect.
3. **ownframe** paints the display list:
   - desktop window: GPU renderer in `internal/replay` (Ebiten);
   - `-web`, tests and `/debug/frame.png`: CPU painter in `internal/bitmap`.

Overflow clipping is decided in layout (`blinkless/internal/layout/overflow_clip.go`): a box
clips descendant ops to its padding box. Rectangles, lines, images and paths are shrunk to the
clip or removed. **Text cannot shrink**, so a line that crosses the clip edge needs a recorded
clip that the renderer applies as a pixel scissor.

## The transcript scroll

The OpenCode chat transcript is scrolled by the app, not by CSS: the engine has no input path
that moves an inner overflow box. `#opencode-transcript` is the clipped viewport,
`#opencode-transcript-inner` is shifted with `position:relative; top:-offset`
(`internal/app/opencode_transcript_scroll.go`). Geometry (`viewH`, `contentH`) is measured from
the laid-out boxes. The thumb size and position matched the measured geometry when checked.

## Debug server (ownframe, `ownframe_debug` builds)

`ownframe/internal/window/debug_server_tag.go`. Compiled out without the tag, loopback only, no
remote opt-in. Started by own-code when `-dev` and `-perf` are set (`cmd/own-code/main.go`,
`options.DebugAddr = *addr`).

| Route | Purpose |
|---|---|
| `/debug/state` | snapshot JSON: size, scroll, boxes, op counts, frame timing, and the dock Frame/Elements values (`window_info`, `rendering`, `pacing`, `devtools`) |
| `/debug/devtools` | dock state (tab, picker, pinned/hovered element, selected op) plus window, rendering and pacing numbers |
| `/debug/frame.png` | PNG of the current page |
| `/debug/ops` | filtered op list (`contains`, `y0`/`y1`), capped at 200 |
| `/debug/ops/all` | every op, optional `limit`, `noop=1`; returns `counts` and `total_ops` |
| `/debug/pprof/*` | profiles |

**Threading.** The window (game) thread publishes an immutable snapshot about every 500 ms
(`debug_snapshot.go`). The snapshot carries the display list pointer and the viewport rectangle.
HTTP handlers load it without a lock. The display list is replaced, never edited in place, and
`bitmap.Viewport` only reads it, so painting from the HTTP thread is safe. The cost: a capture is
up to one publish gap old (`X-Sample-Age-Ms`).

**What `/debug/frame.png` is not.** It is the page as ownframe draws it. It is not an OS screen
capture: no window chrome, and it is painted by the CPU painter, not the GPU renderer. That is
why the CPU painter had to learn the same overflow scissor as the GPU renderer.

**Op counts vs the dock.** The dock's "total" counts the painting kinds only. `/debug/ops/all`
lists every non-deactivated op (including ones that paint nothing, like links), so it can be
longer; its `counts` field is the dock's tally.

## Taking a screenshot of the running app from WSL

Start the Windows build with `-dev -perf` (the debug build, `-tags ownframe_debug`). The debug server
listens on `127.0.0.1:8145` unless `-addr` says otherwise; the app prints the address at startup.
WSL reaches it on the same loopback address:

```sh
curl -s -D- -o /tmp/shot.png http://127.0.0.1:8145/debug/frame.png   # PNG; X-Sample-Age-Ms = frame age
curl -s http://127.0.0.1:8145/debug/state                            # window/page size, boxes, op counts, dock values
curl -s http://127.0.0.1:8145/debug/devtools                         # dock tab, picked element, pacing, rendering
curl -s http://127.0.0.1:8145/debug/ops/all                          # full display list
```

Use the IP and port exactly as printed; a sandboxed agent shell may block the call, in which case run
it outside the sandbox with the user's approval. Read `/tmp/shot.png` before calling a UI change done.

## Git for WSL workspaces on Windows

A workspace root under `\\wsl$\<distro>\...` is read by the Windows binary over the share, but git
runs inside the distro (`wsl.exe -d <distro> --exec env ... git -C <posix path>`, `gitCommand` in
`internal/app/git.go`), as an editor's WSL mode does. Windows git on the share fails its ownership
check or is missing. When a WSL host (`-wsl`) owns the root, the host runs git instead.

## Case study: a text line painted outside its clip

Symptom: in the chat transcript the last visible line of a long tool result painted over the
"Ask the agent" box. Scroll maths were correct (thumb ratio 0.34 = 725/2072).

How it was found:

1. A `/debug/state` capture showed the viewport bottom at y=843.6 and the leaking line's box
   starting at y=847.2: outside the viewport, still painted.
2. A headless reproduction (`TestScreenshot...` pattern, same content and scroll offset) listed
   the text ops near the viewport bottom with their recorded clip. **None had a clip.**
3. Reading `clipTextOp` in blinkless showed text was removed only when wholly outside; a line
   crossing the edge was kept whole with no clip. The GPU renderer applied its scissor only to
   images and transformed ops, and the CPU painter never read the clip at all.

Fix (branch `fix/miscellaneous` in blinkless and ownframe):

- blinkless: a text line crossing the clip edge records the clip (`SetOverflowClip`); wholly
  outside is still removed. A small slack ratio avoids needless clips so translated-subtree
  layouts stay identical to a full layout (`TestRelayoutSubtreesAbsTranslate` guards that).
- ownframe: `drawOpAt` scissors text/bullet ops to the recorded clip; `bitmap.paintOp` does the
  same, and `Viewport` shifts and zooms the clip with the op.
- Tests: `TestOverflowClipRecordsStraddlingText` (blinkless),
  `TestDebugServerFramePNGHonorsOverflowClip`, `TestDebugServerServesOps`,
  `TestDebugServerServesAllOps` (ownframe).

## Dependency state

own-code `go.mod` pins the `fix/miscellaneous` pseudo-versions of ownframe and blinkless and keeps
`replace` lines to `../ownframe` and `../blinkless` for local development. ownframe's `go.mod`
does the same for blinkless. Nothing is merged to `master` in blinkless or ownframe. Remove the
`replace` lines (then `go mod tidy`) only after the fixes are released and the pins are bumped.

## Known gaps

- The GPU window itself is not captured by any route; `/debug/frame.png` is the CPU painter's view.
- `/debug/frame.png` draws at 1x, ignoring page zoom, and returns 503 in image-fallback mode.
- `z-index` on the chat panel regions blanked the panel (see the skill). The cause in the
  engine or host was not investigated.
- `TestSettingsThemesAndSelection` fails on this branch independently of this work.

## Tokens, icons and motion

- **Spacing and radius tokens** live at the top of `components/css/base.css` (`--sp-1` to
  `--sp-5`, `--radius-sm` to `--radius-pill`). New rules use them instead of raw pixel values.
  The v0.0.2 swap of the existing single-value `border-radius` and `gap` declarations was
  checked by dumping `/debug/ops/all` for three screens before and after: identical.
- **File icons** come from `iconFor(path, lang)` in `internal/app/fileicons.go`. Each key needs
  a `.lang-<key>` rule in `base.css` and a light-theme color in `lightIconColors`; tests fail
  when one is missing.
- **Motion** follows `documentation/animation-budget.md`, enforced by `TestAnimationBudget` and
  `TestIdleTickCPUStaysLow`.
- A segment button with its own `overflow:hidden` painted its text into a wrong clip box when
  a breadcrumb row held more than one segment; `.crumb-breadcrumbs .crumb-segment` therefore
  paints unclipped and the row clips.
