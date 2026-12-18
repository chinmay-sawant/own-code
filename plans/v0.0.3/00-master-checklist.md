# own-code v0.0.3 — Master Phase-Wise Checklist

> **Created:** 2026-11-30, moved out of [`plans/v0.0.2/`](../v0.0.2/00-master-checklist.md) when v0.0.2 was cut.
> **Status:** 1.1–1.4 partial (`[~]`) with foundational implementations landed; 1.5 open.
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

- [~] 1.1. **Vertical split and grid layouts.** Generalized `editorGroup` slices (`groupState`, `groupLayout`, `splitAxisHorizontal`/`splitAxisVertical`/`splitAxisGrid`, `computePaneRects`, `computeTreeRects`), `split_ops.go` (`setSplitAxis`, `toggleSplitAxis`, `cycleSplitAxis`, `setPaneCount`, `cycleFocusGroup`), and `split_scroll.go` (`N`-pane hit testing and heights) with `TestEditorGroupSplitAxisAndComputePaneRects`, `TestEditorGroupAppSliceAccessorsAndVerticalGridSplit`, `TestSplitVerticalAxisAndDividerKeyboard`, and `TestSplitGridMultiPaneScrollAndFocus`. Follow-up needed: HTML/CSS template rendering beyond the two panes (`tabs`/`Second`) and persisting multi-pane/axis state in the session file.
- [~] 1.2. **Multi-cursor and column selection.** Implemented `CursorSet`, `AddCursorAbove`/`Below`, `ColumnSelection`, `AddNextOccurrence`, `SelectAllOccurrences`, and `ApplyMultiEdit` in `internal/edit/multicursor.go`, wired editing, movement, indent, undo/redo, `Ctrl+Alt+Up/Down`/`D`/`L` shortcuts, and same-row/cross-row `.edit-caret`/`.edit-selection` rendering in `internal/app`, verified by `internal/edit/multicursor_test.go`, `TestMultiCursorWordAndLineNav`, `TestMultiCursorOccurrencesAndRender`, `TestColumnSelectionBoxAndMultiEditOps`, and `TestMultiCursorUndoRedoRestoresCursors`. Follow-up needed: pointer `Alt+Click` and `Alt+Shift+Drag` box-selection UI triggers and multi-cursor LSP/find-in-selection integration.
- [~] 1.3. **Piece-table or rope buffer** Implemented `PieceTable` in `internal/edit/piece_table.go` with property tests and benchmarks (`internal/edit/piece_table_test.go`), lifted `openDoc` editable limits to `4 MB` / `100,000` lines, added read-only `LargeReadOnly` mode up to `50 MB` across `workspace.go`/`dirload.go`/`display_trim.go`/`wrap.go`/`edit_ops.go`/`lsp_sync.go`/`blame.go`, and updated `docs/limits.md` (`TestPieceTable*`, `TestOpenDocEditable1MB`, `TestOpenDocLargeReadOnly`, `TestLargeReadOnlyRendersAndRefusesEdit`, `TestLargeFileIsRefused`). Follow-up needed: switching `edit.Buffer` internals for multi-megabyte editable files directly onto `PieceTable` (currently `Buffer` keeps `[]string` lines).
- [~] 1.4. **Split `internal/app`** Replaced the monolithic switch dispatch in `actions.go` (`3682` -> `2433` lines) with table-driven `actionRegistry`, `keyStageTables`, and `exactClickActionMap`/`prefixClickActions` in `internal/app/action_table.go` (`TestActionTableCoversKeymapCatalog`, `TestActionTableExecuteCatalogParity`, `TestActionTableOverlayAndTerminalPrecedence`, `TestActionTableCustomKeymapAndClickDispatch`). Follow-up needed: splitting `internal/app` into separate feature packages (`search`, `scm`, `explorer`, ...).
- [ ] 1.5. **Longer-term roadmap** (see `plans/v0.0.1/21-extensibility-and-later.md`
  for the decisions): debugger (DAP, reusing `internal/lsp/transport.go`), SSH
  remote (a headless own-code on the far side; `-web` is a head start), and a
  plugin API (WASM, only if there is real demand).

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
