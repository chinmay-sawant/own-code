# own-code v0.0.2 — Master Phase-Wise Checklist

> **Created:** 2026-11-30, from the sizing done after v0.0.1 phases A and B.
> **Status:** Phase 1 (1.1–1.8) is implemented and verified with focused tests
> added for this work. Phase 2 (2.1–2.9) is implemented on branch `feat/v0.0.2`
> with focused tests; the full suite and the real-window/Windows checks are left to
> the release gates. Phases 3–4 remain open.
> **Canonical ledger for v0.0.2:** this file only (do not fork status docs).
> **Earlier work:** [`plans/v0.0.1/`](../v0.0.1/). The small items and the release
> are in `plans/v0.0.1/24-next-phase.md` and come first.
> **Order:** phases run from the quickest, least invasive work to the most
> architectural. The sizes are estimates from reading the code, not measurements.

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
5. **Keys.** Every new default chord is checked against the README Keys table
   and the `Tab`/`F12` accessibility contract, and is a rebindable catalog entry.
6. **README limits are load-bearing.** Changing a limit needs a README edit in
   the same change.
7. **Do not** remove the `replace` lines in `go.mod`, or merge dependency
   branches to `master`, unless asked.
8. **Windows and WSL.** Anything that reads or writes files goes through
   `internal/remote`; test it with the in-process host where possible, and mark
   what could only be checked on Linux.

## Carried over from v0.0.1

Known limits and loose ends that the items below are meant to close:

- Compare (changed-on-disk prompt) has no word-level highlight and no syntax
  colors.
- Display toggles and format-on-save via the server have no Settings-panel switch
  (that is `v0.0.1/24` F1).
- A document rewritten by a workspace replace has no tab record until it is
  reopened, so the whitespace view shows its tabs as dots.
- ~~Undo history is one app-level stack, not per file.~~ Done in 2.9.
- The session has a `version` field but no migration steps yet (only version 1).

## Phase 1 — Small features (about a few hours each)

- [x] 1.1. **List-style recent-file switcher** uses the persisted `a.recent` list
  instead of the old last-two-file toggle on `Ctrl+Tab`. Evidence:
  `TestRecentFileSwitcherFiltersCyclesAndSelects`.
- [x] 1.2. **Compare polish:** word-level highlight inside changed lines, and
  syntax colors in the rows (`external_compare.go`, the `.em-a` / `.em-d` classes
  already exist for diffs). Evidence:
  `TestPhase1ExternalCompareHighlightsWordsAndSyntax`.
- [x] 1.3. **Inline blame** at the end of the line (gutter blame exists).
  Evidence: `TestInlineBlameUsesExistingToggleAndCache`,
  `TestInlineBlameFollowsWrappedLineEndAndHorizontalScroll`; reviewed
  `phase1-inline-blame.png` from the focused headless run.
- [x] 1.4. **Palette diff of two files and of HEAD vs the working tree** (two
  refs already work as `>compare a b`). Evidence:
  `TestPhase1PaletteCompareFilesAndHeadWorkingTree`.
- [x] 1.5. **Toast history** with progress and cancel for long tasks (indexing,
  search, replace). Plan 18, Foundations. Evidence:
  `TestNotificationCenterHistoryAndTaskProgress`,
  `TestWorkspaceIndexScanProgressCanCancel`,
  `TestWorkspaceSearchProgressCanCancel`,
  `TestWorkspaceReplaceApplyCancellationStopsBetweenAtomicFiles`.
- [x] 1.6. **Keymap import** from VS Code `keybindings.json`. Plan 18.
  Evidence: `TestVSCodeKeymapImportParsesAndAppliesSupportedCommands`.
- [x] 1.7. **Tab drag** to reorder, and between groups. The tab context menu
  already has pin, close variants and Copy Path. Evidence:
  `TestTabDragReordersAndMovesBetweenGroups`.
- [x] 1.8. **Breadcrumb segments** in the editor with sibling dropdowns,
  replacing the single file-path crumb. Evidence:
  `TestBreadcrumbSegmentsOpenSiblingMenu`.

## Phase 2 — Features that touch several areas (about a day each)

- [~] 2.1. **Git extras.** Each is its own commit; they change the repository, so
  test against a throwaway repo. All four pieces pass focused tests on a throwaway
  repo; the amend dialog and the new menu rows have not been looked at in a
  screenshot yet, and the full suite has not been run (left to the user).
  - [x] 2.1a. Amend the last commit. Evidence: `TestAmendReplacesLastCommit`, `TestAmendCancelRestoresDraft`.
  - [x] 2.1b. Branch create and delete (palette). Evidence: `TestBranchCreateAndDelete`.
  - [x] 2.1c. Discard confirmation for every discard path (hunk and line revert were the unconfirmed ones). Evidence: `TestRevertHunkAsksBeforeDiscarding`, updated revert click tests.
  - [x] 2.1d. Line-level stage and unstage (hunk-level exists), from the diff line context menu. Evidence: `TestLineLevelStageAndUnstage`.
- [~] 2.2. **Encoding and EOL.** Implemented in `encoding.go`; evidence: `TestDecodeEncodeRoundTrip`, `TestSavePreservesEncodingAndEOL`, `TestStatusBarShowsEncodingAndEOL`, `TestConvertEncodingAndEOLOnSave`. Not yet checked by screenshot; Windows/WSL path untested. Detect UTF-8 BOM, UTF-16 and Latin-1, show it in
  the status bar, convert, and preserve the original EOL on save. Touches load,
  save, replace, the status bar and the LSP text sync.
- [~] 2.3. **Explorer operations.** F2 rename, the new-item name entry and Ctrl+click/Shift+click multi-select already existed; added in-row editing (`explorer_inline.go`) and drag and drop move/copy (`explorer_drag.go`). Evidence: `TestExplorerDragMovesAndCopies`, `TestExplorerDragRefusesFolderIntoItself`, `TestExplorerDragKeepsClipboard`, `TestInlineRenameAndNewRowsRenderInTree`; screenshots reviewed from a real xvfb window (rename row, new-file row, drop-target highlight, drop moved the file). Not checked on Windows/WSL. Inline rename (F2), new-file/folder inline
  row, drag and drop move/copy, multi-select.
- [x] 2.4. **More syntax languages** (`syntax_langs.go`; evidence: `TestExtraLanguageHarness`, `TestExtraLanguageMultilineBlockComment`, `TestExtraLanguageOutlines`, `TestExtraLanguageCommentAndPaths`; Makefile moved off the shell lexer), table-driven (Rust, C/C++, Java, C#, Ruby,
  PHP, SQL, TOML, Dockerfile, Makefile, Lua), one small lexer each under a shared
  test harness. Plan 19, Highlighting.
- [~] 2.5. **LSP leftovers** (`internal/lsp/polish.go`, `internal/app/lsp_polish.go`; tests `TestLSPSemanticTokensRecolorTokens`, `TestLSPFoldingRangesReplaceIndentRegions`, `TestLSPInlayHintsOptInAndDraw`, `TestLSPPolishSkipsUnsupportedServers`, `TestOverlaySemanticKeepsKeywordsAndUTF16`, client tests in `internal/lsp/polish_test.go`; fake server only, no real gopls run; inlay hints draw at line end rather than inline; semantic tokens skip lines containing tabs): semantic tokens, inlay hints (opt-in), and
  server-provided folding ranges. Plan 17, Phase 4.
- [x] 2.6. **Sidebar sections** (`side_sections.go`; tests `TestSideSectionsOutlineAndToggle`, `TestSideSectionsTimelineLoadsCommits`, `TestParseTimelineSkipsMalformed`; screenshot reviewed in a real xvfb window, both sections open; Timeline row opens `commit^..commit` in Source Control): Outline and Timeline (file history). Plan 18.
- [~] 2.7. **Editor surface** (`minimap.go`, `breadcrumb_symbols.go`; tests `TestMinimapOffByDefaultAndToggles`, `TestMinimapDensityIsCachedAndBucketed`, `TestMinimapBandJumpsAndMarksView`; screenshots reviewed in a real xvfb window. The minimap overlays the right edge of the text instead of narrowing it, no drag on the strip (click bands only), and the symbol crumb has no dedicated test beyond the screenshot): minimap (off by default, rendered from cached line
  density), and breadcrumb-aware symbol segment. Plan 18.
- [~] 2.8. **Visual polish** (`fileicons.go`, tokens in `base.css`, `docs/animation-budget.md`; tests `TestFileIconSet`, `TestEveryIconKeyHasAColor`, `TestLightThemesStyleEveryIconKey`, `TestAnimationBudget`, `TestIdleTickCPUStaysLow` (1.9% of a core idle); the token swap of 118 `border-radius` and 104 `gap` values changed no display-list op on three screens; icons reviewed in a dark-theme screenshot only, light themes not looked at; only radius and gap are tokenized, padding/margin/font sizes are not): a consistent file-type icon set, shared spacing and
  size tokens across `components/css/*.css`, and a documented animation budget
  with an idle-CPU check. Plan 18.
- [x] 2.9. **Undo history per file** (`undo_history.go`; tests `TestUndoHistorySurvivesTabSwitch`, `TestUndoHistoryIsPerFile`, `TestParkedUndoDroppedWhenTextChanged`, `TestParkedUndoIsBounded`; history is dropped for files containing tabs after a dirty round trip because the folded document stores tab-expanded text, and is not saved across restarts) that survives tab switches. Plan 19.

## Phase 3 — Architectural work (several days; each needs its own plan)

- [ ] 3.1. **Vertical split and grid layouts.** The code assumes exactly two
  groups (`tabs`/`tabs2`, the `[2]` arrays); this generalizes it. Start by
  writing down every per-group field, as was done for swap.
- [ ] 3.2. **Multi-cursor and column selection.** Touches the whole editing
  model (caret, selection, undo, LSP edits, find/replace). Plan 19.
- [ ] 3.3. **Piece-table or rope buffer** to lift the 512 KB / 20,000-line caps,
  with a read-only large-file mode above a new documented cap (about 50 MB). Gate
  on `perf_editor_bench_test.go`. Update the README Limits in the same change.
- [ ] 3.4. **Split `internal/app`** (120+ files; `app.go` 4.2k lines, `actions.go`
  3.3k) into packages (search, scm, explorer, ...), and turn the `actions.go`
  key dispatcher into per-feature handlers registered in a table (the keymap
  catalog already exists in `settings.go`). Do it in small, mechanical commits
  with no behavior change.
- [ ] 3.5. **Longer-term roadmap** (see `plans/v0.0.1/21-extensibility-and-later.md`
  for the decisions): debugger (DAP, reusing `internal/lsp/transport.go`), SSH
  remote (a headless own-code on the far side; `-web` is a head start), and a
  plugin API (WASM, only if there is real demand).

## Phase 4 — v0.0.2 gates

- [ ] 4.1. Full proof suite recorded on the final commit (commands above).
- [ ] 4.2. README Keys and Limits reviewed against the code; CHANGELOG entry for
  every shipped item.
- [ ] 4.3. Manual smoke pass and screenshot review on the real window, on
  Windows against a WSL distro as well as on Linux.
- [ ] 4.4. Release build and installer verification, as in `v0.0.1/24` phase G.

## Dependencies

- 1.1 builds on the recent-file list from `v0.0.1/23` A5.
- 1.2 reuses the diff row classes (`diff.css`) and the compare model.
- 2.2 should land before 3.3 so the new buffer starts with encoding in mind.
- 3.1 and 3.2 both rewrite assumptions that swap (`v0.0.1/23` B5) and per-file
  wrap (B4) rely on; re-read those files first.
- 3.4 is easiest before 3.1 to 3.3, but only if it stays behavior-neutral.

## Session log

| Date | Session | Outcome |
|------|---------|---------|
| 2026-11-30 | Draft | Created from the v0.0.1 sizing; all boxes open |
| 2026-11-30 | Phase 1 | Implemented 1.1–1.8; only the twelve newly added focused tests were run. UI screenshots were reviewed headless. Full suite and Windows/WSL manual checks remain release gates. |
| 2026-11-30 | Phase 2 | Implemented 2.1–2.9 in one working tree on `feat/v0.0.2` (no sub-branches, no commits yet). Focused tests only; UI items reviewed in a real xvfb window on Linux. `TestFileCrumbPathStaysOnOneLine` fails at HEAD as well (checked in a detached worktree). |
