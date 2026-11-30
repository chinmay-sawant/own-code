# 23 — Next steps (phase-wise)

> **Created:** 2026-11-30, from the reconciliation of `00-master-checklist.md`.
> **Rule:** a box is ticked only after the code or command behind it was checked
> in the same change. Evidence goes on the row. `[~]` means partial, with the
> reason; `[ ]` means not done.
> **Order:** quickest and smallest first. Do the phases in order unless a later
> row is blocked by an earlier one.

## Phase A — Quick wins (done together, one commit each when asked)

- [x] A1. Bump the `go.mod` pin so plain `go test` runs again. The local
  `../blinkless` checkout was ahead of the pinned version. Evidence:
  `go mod tidy -diff` clean, `go build ./...` ok, `replace` lines untouched,
  `cmd/own-code` `TestWSLHostBinary` passes (2026-11-30).
- [x] A2. Remove the stray build output from the repo root: `own-code`,
  `app.test` and `tmp/` (all git-ignored; `dist/` kept because it holds the
  Windows builds). Evidence: `ls` of the root, `git status` clean.
- [x] A3. Fix `TestSettingsThemesAndSelection`. Cause: the test clicked theme
  buttons below the fold of the settings panel (the panel clips and scrolls by
  a Go-owned offset), so the click hit the backdrop and closed settings. The
  product is fine. The test now wheels each button into view
  (`scrollSettingsInto` in `internal/app/themes_test.go`). Evidence:
  `go test -p 1 -run 'TestSettingsThemesAndSelection|TestThemeSessionRoundTrip' ./internal/app`.
- [x] A4. Comment toggle inside Markdown fenced blocks. A range inside one
  fence uses that fence language's style; prose and mixed ranges keep
  `<!-- -->`; a fence with no known language toasts. Evidence:
  `internal/app/comment.go` (`markdownFenceLangs`, `markdownSelectionStyle`),
  tests `TestMarkdownFenceLangs`, `TestMarkdownSelectionStyle`,
  `TestCommentToggleMarkdownFence`.
- [x] A5. `Ctrl+Tab` switches to the previously used file (press again to
  toggle). Catalog action `previous-file`, so it is rebindable. Evidence:
  `internal/app/app.go` (`previousFile`, `switchToPreviousFile`),
  `recent_switch_test.go`, README Keys row. This is the toggle form only; a
  list-style switcher is still open (see master checklist 6, Recent).
- [x] A6. Reconcile the other stale plan files (`17`, `18`, `19`) against the
  code. Evidence: this change; each edited row names what was verified.
- [x] A7. Final proof, 2026-11-30: `xvfb-run -a go test -p 1 ./...` exit 0 with
  17 packages ok; `go vet ./...` and `gofmt -l assets.go cmd internal` empty.

## Phase B — Small (one feature, a few files each)

- [x] B1. Add Copy Path and Reveal to the tab context menu. Evidence:
  `internal/app/context_menu.go` (two rows reusing `copyTreePath` and
  `revealExplorerPath`), tests `TestContextMenuTabCopyPath`,
  `TestContextMenuTabRevealRow`; row-count assertions updated 7 to 9.
  A tab whose file is outside the workspace toasts "not in the workspace".
- [x] B2. Reload / Keep prompt when a file changes on disk while its buffer is
  dirty. Before, the rescan skipped dirty buffers but a later save overwrote
  the newer file silently. Now: a baseline (stamp + content hash) is taken when
  a buffer starts; a 2 s background probe and a synchronous check at save time
  compare against it; a changed or deleted file opens a dialog with Decide
  Later / Reload / Keep Mine (Enter keeps mine, R reloads, Esc decides later).
  A stamp-only difference (same bytes) never prompts, an unreadable disk never
  prompts, and each disk version prompts once. Evidence:
  `internal/app/external_change.go`, `external_change_test.go` (12 tests),
  `components/html/confirm.html` (+ regenerated `view_render_gen.go`).
  **WSL/Windows:** all disk access goes through `internal/remote`, the layer
  `writeFile`/`readFile`/merge already use for UNC roots; the poll is
  independent of the watcher (which is polling-only on WSL roots).
  `TestStatStampIsExactAndStableOverTheHost` checks the stamp over the host
  protocol. **Not run end to end on Windows** (this session ran on Linux).
  The "Diff" in the original plan was first a summary line (line counts and
  first differing line); the side-by-side view followed as B2b.
- [x] B2b. Side-by-side compare of the disk version and the unsaved buffer from
  the changed-on-disk prompt. A Compare button switches the same confirm panel
  to a wider two-column view (disk left, unsaved text right) built from a small
  line diff (`external_compare.go`: common head/tail trimmed, LCS over the
  middle, a hard cap of 4M table cells beyond which the middle shows as one
  replaced block, 2 lines of context, long unchanged runs collapsed to a
  separator). Rows reuse the diff view's `.drow.split`/`.dcell`/`.dnum`
  markup; scrolling is Go-owned (wheel, arrows, PgUp/PgDn, Home/End) per the
  ownframe-ui skill, no `overflow:auto`. Esc goes back to the prompt (a second
  Esc decides later); Enter keeps mine and R reloads, as in the prompt.
  Evidence: `external_compare_test.go` (diff matrix with a mutation check,
  large-input fallback, buttons rendered and clicked, scrolling by key and
  wheel, key semantics, deleted file); template regenerated with
  `go generate ./internal/app`; screenshots of the prompt and the comparison
  checked. Not done: syntax colors in the rows, and word-level highlights
  inside a changed line.
- [x] B3. Line-number toggle and whitespace-rendering toggle. Palette commands
  `View: Toggle Line Numbers` and `View: Toggle Whitespace`, saved per workspace
  in the session (like sticky scroll). Evidence: `display_whitespace.go`,
  `display_whitespace_test.go` (7 tests: segment splitter, cache immutability,
  both panes wrapped and unwrapped, gutter box unchanged when digits hide,
  palette commands, session round trip), template/CSS changes in
  `components/html/editor.html` and `editor.css`; screenshots checked for
  dots, blank gutter, unchanged text origin, and intact fold chevron.
  Limits at the time: hiding numbers kept the 44 px column (fixed by B3b below), tabs were dot runs because
  they are expanded at load (fixed by B3c below), diffs and Markdown preview are unaffected, and
  there is no Settings-panel switch yet (palette only, like sticky scroll).
- [x] B3b. Reclaim the gutter width when line numbers are hidden. The number
  column shrinks from 44 px to a 14 px stub (`.ln.slim`) that keeps the fold
  chevron (`.fold-mark.slim`); one helper, `editTextLeftPx`, replaces the
  `editTextLeft` constant at the four hit-test/anchor sites (selection, hover,
  completion, goto), `codeColsFor` gives wrap the extra columns, and the
  click-to-edit surfaces move with a `noln` class on `#code-body` and
  `#code-body-2` (also with blame on), with matching zoom overrides in
  `zoom_sections.go`. Templates regenerated with `go generate ./internal/app`.
  Evidence: `display_whitespace_test.go` (column width, the rendered column end
  equals the Go origin, edit surface position, a click lands on its column,
  more wrap columns, zoom 1x/1.5x/2x Go side and 1.25x/1.5x rendered CSS side);
  screenshot of a split with numbers off checked.
- [x] B3c. Distinguish tabs from spaces when whitespace is shown. Each document
  now keeps `Tabs` (source line to the display columns where its tabs began),
  filled at load (`readLines`) and when an edit buffer is committed; lines
  without a tab cost nothing. The whitespace view draws a tab as `→` plus three
  blank cells (still four cells wide) and a space as a dot, and handles a
  wrapped row that starts inside a tab. Evidence: `tab_cells.go`,
  `display_whitespace.go`, tests in `display_whitespace_test.go` (tab matrix,
  `tabStartsOf`, real tab files, editing keeps the record current); screenshot
  checked on `probe.go`. A document rewritten by a workspace replace has no tab
  record until reopened, so it falls back to dots.
- [x] B4. Per-file wrap override on top of the global `Z` toggle. `wrapByFile`
  holds an explicit true/false per path (absent follows the global setting);
  `View: Toggle Wrap for This File` and `View: Use Global Wrap for This File`
  manage it, and `Z` flips whichever the active file uses, so it behaves as
  before for anyone who never makes an override. Every file-view read of the
  global flag (rows, hscroll, caret and selection math, hover, completion, goto,
  fold plans, the second pane) now asks `wrapForGroup`/`wrapForPath`; diffs and
  merge keep the global setting. The Wrap button reads `Wrap ·` for an
  overridden file; the second pane has its own `Second.Wrap`. Saved in the
  session (bounded, cleaned, restored only for files still in the workspace).
  Evidence: `wrap_file.go`, `wrap_file_test.go` (8 tests), template change
  regenerated with `go generate ./internal/app`; screenshot checked.
  Found on the way: a first run in a new workspace restored an empty session
  over the defaults and turned soft wrap off (README says it is on); fixed in
  its own commit with `session_first_run_test.go`.
- [x] B5. Swap-groups action for splits: `View: Swap Editor Groups` in the palette
  and a Swap Editors row in the pane context menu. Everything per group moves:
  tabs, active tab, tab-strip window, vertical/horizontal/wheel offsets,
  per-tab scroll memory, pins, preview slot. Focus follows the content and the
  ratio flips so each side keeps its width; the page scroll is re-pointed at the
  new left group. The edit buffer lives in the left pane, so a swap folds it
  like a focus change (unsaved text stays in its document, nothing written).
  Evidence: `split_ops.go` (`swapSplitGroups`), `context_menu.go`,
  `split_swap_test.go` (7 tests incl. swap-twice-restores and the persisted
  session snapshot); screenshots checked before and after.
  Not done: a keyboard shortcut (palette and menu only, so no key collision).
- [x] B6. Corrupt session file recovery and a version field. Found while
  checking: a damaged file left `sessionReady` false, so neither the session
  nor `settings.json` saved again for the whole run. Now the file is renamed to
  `<name>.corrupt`, an error toast shows, and saving resumes; a read error that
  is not corruption keeps saving off; `version` is written (`sessionVersion` =
  1) and a newer version is left untouched. Evidence: `app_session.go`
  (`recoverSession`), `session.go`, `session_recover_test.go` (4 tests). No
  migration steps exist yet because there is only one version.
- [x] B7. Word-wise movement and deletion. Found: `Ctrl+Backspace` existed but
  deleted nothing right after punctuation, and `Ctrl+Left/Right/Delete` did
  nothing in edit mode. Now one boundary rule (identifier run, symbol run,
  spaces skipped, newline its own step) drives all four, with `Shift` to
  select. Evidence: `internal/app/word_nav.go`, `text_edit.go`,
  `word_nav_test.go` (boundary matrix, progress check, 9 key-path cases).
- [x] B8. LSP `textDocument/formatting` and `rangeFormatting`: palette commands
  `LSP: Format Document` and `LSP: Format Selection` (caret line when nothing is
  selected). The server's edits go through `lsp.ApplyEdits`, then land in the
  edit buffer as one minimal replacement (`edit.Diff`), so it is one undo step
  and the caret is mapped through the change. A reply for text that changed
  meanwhile is dropped, overlapping edits are refused, a server without the
  capability gets no request, and the file is never written. The client now
  advertises `formatting`/`rangeFormatting`. The CHANGELOG line that listed
  "formatting" was untrue when I checked; it is accurate now ("formatting on
  request"), with a bullet saying format on save is still the external hook.
  Evidence: `internal/lsp/format.go`, `internal/app/lsp_format.go`, 14 tests
  (`format_test.go`, `lsp_format_test.go`). No keyboard shortcut (palette only).
- [x] B8b. Format on save through the language server (opt-in). Save was
  already synchronous with the external formatter (5 s timeout), so the same
  shape works here: `formatEditViaLSP` sends the request from a goroutine that
  writes into a buffered channel and the save waits up to
  `lspSaveFormatTimeout` (2 s); a late answer is dropped without blocking.
  Opt in with `"format": {"lsp": true}` or the palette command `LSP: Toggle
  Format on Save via Language Server`. Fallback order: server edits, else the
  external formatter (no capability, error, bad edits, timeout), else the
  unformatted text; a server that answers "already formatted" is trusted and
  the external formatter does not overrule it; `onSave: false` skips both. The
  install step is shared with the external path (`installFormatted`), so the
  caret handling is identical. Evidence: `format_save_lsp_test.go` (10 tests,
  incl. a hung server and a mutation check that a timeout falls back instead
  of saving unformatted), the existing format-on-save tests still pass.
  Not done: a switch in the Settings panel (palette and settings.json only).

## Phases C, D and E — moved

These were never started here. They were re-sized on 2026-11-30 and now live in
two places, so each item has exactly one home:

| Old row | Now | Where |
|---|---|---|
| C9 recent-file switcher | 1.1 | `plans/v0.0.2/00-master-checklist.md` |
| C4 inline blame | 1.3 | `plans/v0.0.2/00-master-checklist.md` |
| C6 palette diff of two files / HEAD | 1.4 | `plans/v0.0.2/00-master-checklist.md` |
| C1 tab drag | 1.7 | `plans/v0.0.2/00-master-checklist.md` |
| C3 breadcrumb segments | 1.8 | `plans/v0.0.2/00-master-checklist.md` |
| C5 Git extras | 2.1a to 2.1d | `plans/v0.0.2/00-master-checklist.md` |
| C7 encoding and EOL | 2.2 | `plans/v0.0.2/00-master-checklist.md` |
| C2 explorer operations | 2.3 | `plans/v0.0.2/00-master-checklist.md` |
| C8 more syntax languages | 2.4 | `plans/v0.0.2/00-master-checklist.md` |
| E3 vertical split and grid | 3.1 | `plans/v0.0.2/00-master-checklist.md` |
| E2 multi-cursor and column selection | 3.2 | `plans/v0.0.2/00-master-checklist.md` |
| E1 piece-table or rope buffer | 3.3 | `plans/v0.0.2/00-master-checklist.md` |
| E4 split `internal/app` | 3.4 | `plans/v0.0.2/00-master-checklist.md` |
| E5 DAP, SSH, plugins | 3.5 | `plans/v0.0.2/00-master-checklist.md` |
| D1 to D3 tag and release checks | G1 to G3 | `plans/v0.0.1/24-next-phase.md` |
| D4 manual smoke and screenshots | H3, H4 | `plans/v0.0.1/24-next-phase.md` |

The next work for v0.0.1 itself is `24-next-phase.md` (Tier 1).
