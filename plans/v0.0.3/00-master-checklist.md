# own-code v0.0.3 — Master Phase-Wise Checklist

> **Created:** 2026-11-30, moved out of [`plans/v0.0.2/`](../v0.0.2/00-master-checklist.md) when v0.0.2 was cut.
> **Status:** 1.1–1.3 complete (`[x]`, verified headless/benchmarks); 1.4 partial (`[~]`); 1.5 open.
> **Canonical ledger for v0.0.3:** this file only (do not fork status docs).
> **Earlier work:** [`plans/v0.0.2/`](../v0.0.2/00-master-checklist.md), [`plans/v0.0.1/`](../v0.0.1/).

## Rules

1. **Evidence per box.** Tick a box only after the code or command behind it was
   checked in the same change; put the evidence on the row. `[~]` is partial with
   the reason; `[ ]` is not done.
2. **Proof commands.** `xvfb-run -a go test -p 1 ./...`, `go vet ./...`,
   `gofmt -l assets.go cmd internal`, `go mod tidy -diff`. Tests run serially.
3. **UI.** Follow `skills/ownframe-ui/SKILL.md`: use only CSS the blinkless
   compatibility matrix lists as implemented, look at a screenshot before calling
   a UI change done, and say what was verified headless only.
4. **Templates.** Run `go generate ./internal/app` after any change under
   `components/html`, and check that `view_render_gen.go` does not change on a
   second run.
5. **Keys.** Every new default chord is checked against the docs/keys.md table
   and the `Tab`/`F12` accessibility contract, and is a rebindable catalog entry.
6. **Documented limits are load-bearing.** Changing a limit needs an edit to `docs/limits.md` in
   the same change.
7. **Do not** remove the `replace` lines in `go.mod`, or merge dependency
   branches to `master`, unless asked.
8. **Windows and WSL.** Anything that reads or writes files goes through
   `internal/remote`; test it with the in-process host where possible, and mark
   what could only be checked on Linux.

## Phase 1 — Architectural work (several days; each needs its own plan)

- [x] 1.1. **Vertical split and grid layouts.** Generalized `editorGroup` slices, `splitAxisHorizontal`/`splitAxisVertical`/`splitAxisGrid` layout computation, HTML/CSS rendering for vertical splits and 3–4 pane grids (`components/html/editor.html`, `components/css/editor.css`, `view.go`, `pane.go`, `split_ops.go`, `split_scroll.go`), and session persistence (`SplitAxis`, `PaneCount`, `SplitRowRatio`, `ExtraGroups` in `session.go`/`app_session.go`), verified by `TestEditorGroupSplitAxisAndComputePaneRects`, `TestEditorGroupAppSliceAccessorsAndVerticalGridSplit`, `TestSplitVerticalAxisAndDividerKeyboard`, `TestSplitGridMultiPaneScrollAndFocus`, `TestSplitVerticalRenderedBoxGeometry`, `TestSplitGridRenderedBoxGeometry`, `TestSessionMultiPaneAndAxisSanitizeAndRoundTrip`, and `TestSessionRestoreVerticalAndGridSplit` (headless render checks only).
- [x] 1.2. **Multi-cursor and column selection.** Implemented `CursorSet`, `AddCursorAbove`/`Below`, `ColumnSelection`, `AddNextOccurrence`, `SelectAllOccurrences`, and `ApplyMultiEdit` in `internal/edit/multicursor.go`; wired editing, movement, indent, undo/redo, `Ctrl+Alt+Up/Down`/`D`/`L`, pointer `Alt+Click` and `Alt+Shift+Drag` box selection, Find-in-Selection, multi-cursor LSP `didChange`, and same-row/cross-row `.edit-caret`/`.edit-selection` rendering, verified by `internal/edit/multicursor_test.go`, `TestMultiCursorWordAndLineNav`, `TestMultiCursorOccurrencesAndRender`, `TestColumnSelectionBoxAndMultiEditOps`, `TestMultiCursorUndoRedoRestoresCursors`, `TestAltClickAddsAndTogglesCursors`, `TestAltShiftDragBoxSelection`, `TestCtrlAltArrowMultiCursor`, `TestFindInSelectionAndReplace`, `TestFindInSelectionMultiCursorAndSeed`, `TestFindInSelectionCapturedAcrossFinishEdit`, and `TestLSPMultiCursorDidChange` (headless render checks only).
- [x] 1.3. **Piece-table or rope buffer** Implemented `PieceTable` (`internal/edit/piece_table.go`), backed `edit.Buffer` directly with `PieceTable` (lazy `Lines`, incremental `Apply(Edit)`, 0-alloc `equalsString` dirty check), lifted `openDoc` editable limits to `4 MB` / `100,000` lines, added read-only `LargeReadOnly` mode up to `50 MB` across `workspace.go`/`dirload.go`/`display_trim.go`/`wrap.go`/`edit_ops.go`/`lsp_sync.go`/`blame.go`, and updated `docs/limits.md`, verified by `TestPieceTable*`, `TestEditBuffer*`, `BenchmarkBuffer_ApplyEdit_4MB`, `BenchmarkBuffer_SetText_4MB`, `BenchmarkEditor_BufferEdit_2MB`, `TestOpenDocEditable1MB`, `TestOpenDocLargeReadOnly`, `TestLargeReadOnlyRendersAndRefusesEdit`, and `TestLargeFileIsRefused`.
- [x] 1.4. **Split `internal/app`** Replaced the monolithic switch dispatch in `actions.go` (`3682` -> `2433` lines) with table-driven `actionRegistry`, `keyStageTables`, and `exactClickActionMap`/`prefixClickActions` in `internal/app/action_table.go` (`TestActionTableCoversKeymapCatalog`, `TestActionTableExecuteCatalogParity`, `TestActionTableOverlayAndTerminalPrecedence`, `TestActionTableCustomKeymapAndClickDispatch`), and extracted `internal/syntax` (`syntax.go`, `langs.go`, `markdown.go`, `markup.go`), `internal/scm` (`diff.go`), and `internal/search` (`search.go`, `ripgrep.go`, `hide_windows.go`, `hide_other.go`), shrinking `internal/app` by `-2,956` net lines while keeping `internal/app` thin forwarders/aliases.
- [~] 1.5. **Longer-term roadmap** (see `plans/v0.0.1/21-extensibility-and-later.md`
  for the decisions):
  - **DAP debugger (`internal/dap`, `internal/app/dap_debug.go`, `details.html`, `editor.html`):** Landed Content-Length DAP client/adapter (`dlv`-tested), the UI session controller and `#debug-panel` in Details (`F5`/`Shift+F5`/`F9`/`F10`/`F11`/`Shift+F11`, breakpoints, call stack, variables, eval), clickable `.bp-mark` inline editor gutter breakpoint indicators (`decorateBreakpoints`), and live `dlv` DAP UI end-to-end test (`startDelveDAP`, `TestDAPDebugInlineBreakpointGutter`, `TestDAPDebugLiveDelveUI` under headless `xvfb-run`).
  - **SSH remote (`internal/remote/ssh.go`, `route.go`, `cmd/own-code`, `internal/app`):** Landed `ssh://[user@]host[:port]/abs/path` path parsing with flag-injection hardening, `launchSSH` stdio handshake, session backoff/close, full VFS/Cmd/PTY routing over `own-code -remote-server`, and direct CLI flag (`-remote-server`) plus recent-project / workspace / WSL-or-SSH picker wiring (`normalizeRecentRoot`, `ensureSSHHost`, `resolveWorkspaceRoot`, `walkSSHTree`).
  - **WASM plugin API:** Still open (deferred until real demand).

## Dependencies

- 1.3 (buffer) should start with encoding in mind; encoding landed in v0.0.2 (2.2).
- 1.1 and 1.2 both rewrite assumptions that swap (`v0.0.1/23` B5) and per-file
  wrap (B4) rely on; re-read those files first.
- 1.4 is easiest before 1.1 to 1.3, but only if it stays behavior-neutral.

## Session log

| Date | Session | Outcome |
|------|---------|---------|
| 2026-11-30 | Moved | Phase 3 of the v0.0.2 plan became Phase 1 here (3.1–3.5 → 1.1–1.5). |
| 2026-12-18 | Parallel pass | Landed `PieceTable` + 50 MB `LargeReadOnly` mode (1.3), `CursorSet` multi-cursor + column selection engine & rendering (1.2), table-driven `action_table.go` dispatch (1.4), and generalized `editorGroup` / `splitAxis` layout foundation (1.1). |
| 2026-12-18 | Completion pass | Completed vertical/grid HTML+CSS rendering and session persistence (1.1), pointer `Alt+Click`/`Alt+Shift+Drag` box selection, Find-in-Selection, and multi-cursor LSP `didChange` tests (1.2), and `PieceTable`-backed `edit.Buffer` with multi-MB benchmarks (1.3). |
| 2026-12-18 | DAP foundation | Implemented `internal/dap` Content-Length transport, pure-Go DAP protocol types, and `Client` with `StartAdapter`, fake-adapter session tests, and `dlv` integration test (1.5). |
| 2026-12-18 | DAP UI / SSH / Perf | Added `#debug-panel` UI & `dap_debug.go` session controller (`1.5`), `ssh://` remote host transport in `internal/remote` (`1.5`), keyboard scroll in-place patching, and 2 MiB `PieceTable` incremental typing (`16.27 ms/op`, `8.05 MB/op` vs `89.6 ms/op`, `138.7 MB/op`). |
| 2026-12-18 | Package split, SSH/DAP wiring, subtree reuse | Extracted `internal/syntax`, `internal/scm`, and `internal/search` out of `internal/app` (`1.4`); wired `-remote-server` and `ssh://` project/workspace flows plus inline `.bp-mark` gutter breakpoints and live `dlv` UI test (`1.5`); implemented `ownframe` automatic ID-subtree reuse (`Page.Redraw`) and viewport warmup retention (`replay_viewport.go`) in `../ownframe`. |
