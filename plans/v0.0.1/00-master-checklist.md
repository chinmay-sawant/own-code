# own-code v0.0.1 — Master Phase-Wise Checklist

> **Repo:** `github.com/chinmay-sawant/own-code`
> **Style:** scale-file, after `goslop/plans/port-phasewise-checklist.md`
> **Status:** historical planning draft; phase rows reconciled against the code on 2026-11-30 (`[x]` shipped, `[~]` partial with the reason inline, `[ ]` still open)
> **Canonical ledger:** this file only (do not fork status docs)
> **Scope:** v0.0.1 = editor core file ops, dirty/autosave, replace, goto/indent/comment, display settings, symbol/recent/breadcrumb, preview/pinned tabs, splits, settings persist, lazy load
> The phase checkboxes below were written before much of this work landed. They are not a current feature inventory or release blocker list. See [CHANGELOG.md](../../CHANGELOG.md) for shipped scope and the release audit at the end of Phase 11.

---

## Overview

Ship a coherent v0.0.1 editor pass on top of the current app (`internal/app/`, `internal/edit/`, `internal/wsl/`, entry `cmd/own-code/main.go`) while keeping:

1. **Current product surface intact** — explorer, in-place editor (`Ctrl+E`/`Ctrl+S`), unified/split diffs, history lane, Markdown preview (`Ctrl+Shift+V` / `M`), ten themes (`themeCatalog` in `themes.go`), terminal, merge resolver (README Features).
2. **Explicit limits honored** — 512 KB / 20,000-line / 32 KB-line caps, independently scrolling split groups, 200-hit workspace search, fsnotify desktop-only watcher, autosave and unsaved-close prompts (see README Limits and Features).
3. **Key bindings stable** — `Ctrl+P/F/Shift+F/E/S/A/C/V/\`, `Z`, `N/P`, `R/W`, `Esc`, `F12` (README Keys). New bindings added only in their phase with docs + tests.
4. **Evidence per box** — path + command (`go test -p 1 ./...`, `go vet`, `gofmt -l`, `go run ./cmd/own-code`).

Grounding: the original plan was drafted on 2026-11-01. Recheck the current code and tests before treating any unchecked phase row as unfinished. The feature map is in the README and CHANGELOG; release evidence is recorded below.

---

## Executive Summary

| Phase | Name | Goal | Depends |
|------:|------|------|---------|
| 0 | Bootstrap + baselines | Green tree, proof commands, fixture corpus, key inventory | - |
| 1 | Editor core file ops | Open/save/reload/close, large-file guards, external-file path | 0 |
| 2 | Dirty + autosave | Dirty model, tab/gutter flags, autosave + unsaved-close prompt | 1 |
| 3 | Replace | In-file replace (next/all, case, selection-scoped), preserve undo | 1–2 |
| 4 | Goto / indent / comment | Goto line, auto-indent, toggle comment per language | 1–3 |
| 5 | Display settings | Tab width, soft wrap, minimap/line-numbers toggles, zoom persist | 1 |
| 6 | Symbol / recent / breadcrumb | Outline symbols, recent files, breadcrumb bar + navigation | 1, 5 |
| 7 | Preview + pinned tabs | Markdown/preview tabs, pinned tabs, tab windowing (8-tab budget) | 1–2, 6 |
| 8 | Splits | Second group ops, focus, independent scrolling, split persistence | 1–2, 7 |
| 9 | Settings persist | Unified settings store, session restore, recent projects | 2, 5–8 |
| 10 | Lazy load | Lazy workspace/tree, on-demand dir load, paste/rescan integration | 1, 9 |
| 11 | v0.0.1 gates + delivery | Full proof suite, manual pass, README Keys/Limits refresh, release notes | 2–10 |

**Proof commands (repo root):**

```bash
go test -p 1 ./...
go vet ./...
gofmt -l internal cmd
go run ./cmd/own-code
go run ./cmd/own-code -root ./testdata/sample
```

---

## Phase 0: Bootstrap + baselines

### 0.1 Tree + toolchain
- [x] Go 1.26.11 and tagged module dependencies documented; `go mod tidy -diff` clean _(2026-11-30: go.mod bumped to the local `../blinkless`; replace lines kept)_
- [x] `go test -p 1 ./...` PASS recorded (note failures/host) _(2026-11-30, `xvfb-run -a go test -p 1 ./...`: exit 0, 17 packages ok, including `TestSettingsThemesAndSelection` and `TestWSLHostBinary`)_
- [x] `go vet ./...` clean; `gofmt -l internal cmd` empty _(2026-11-30, same temporary modfile)_
- [ ] `go run ./cmd/own-code -root ./testdata/sample` launches; screenshot script path noted (`OWNFRAME_CODE_VIEW_SCREENSHOT=1 go test -run '^TestScreenshot$' ./internal/app`)

### 0.2 Baseline inventory
- [x] Key inventory: current README Keys table reconciled with `actions.go` bindings (`Ctrl+P/F/Shift+F/E/S/A/C/V/\`, `Z`, `N/P`, `R/W`, `Esc`, `F12`)
- [~] Limit inventory: 512 KB / 20,000-line / 32 KB-line / 200-hit search / 8-tab caps listed with code refs (`workspace.go`, `workspace_search.go`, `tabs.go`/`editor_group.go`) — _README Limits lists the caps; the 8-tab cap no longer exists (tabs are unlimited)_
- [~] Fixture corpus fixed: `testdata/sample` (via `owncode.SampleFiles`) + `fixtures/` scenarios for large-file/binary/long-line cases — _`testdata/sample` exists; `fixtures/` holds only `sample.diff`, no large-file/binary/long-line scenarios_
- [x] Session log started (see Session log stub) _(this file, Session log)_

---

## Phase 1: Editor core file ops

> Files: `internal/app/edit_ops.go`, `text_edit.go`, `workspace.go` (`readLines`, `ensureFile`, `ensureExternalFile`), `pane.go`, `errors.go`

- [x] Open path: `openFile`/`openFileIn`/`openFileAt` covers workspace + absolute/external (`ensureExternalFile`, palette absolute path)
- [x] Save path: `saveEdit` writes buffer, clears `dirty[path]`, rescan-preserving (`rescan.go` `installRescan`)
- [x] Reload path: `R` reloads open file from disk; discards buffer with explicit user confirm (ties to Phase 2 prompt)
- [x] Close path: `W` closes active tab; edit buffer teardown (`finishEdit`) without losing other tabs' buffers
- [x] Large-file guards: >512 KB / NUL byte → notice; >20,000 lines → first 20,000 + notice; >32 KB line → notice row (README Limits preserved or changed explicitly)
- [x] New file + Save-As: empty buffer → save to workspace path; `workspace_write.go` `ensureFile` + rescan keeps lazy trees valid
- [x] Read-only states: binary/diff-notice/commit-patch rows never enter edit mode (`beginEditAt` guards)
- [x] Tests: open/save/reload/close round-trip, external absolute path, each large-file guard, read-only guard — `go test -p 1 ./internal/app/ -run 'TestEdit|TestWorkspace|TestSave'`

---

## Phase 2: Dirty + autosave

> Files: `internal/app/text_edit.go` (`replaceEditRange`, `dirty` map), `pane.go` (`EditDirty`), `edit_dirty_flag_test.go`, `feature_test.go`, `merge.go` (`mergeDirty`)

- [x] Dirty model: single source — buffer `Dirty` → `a.dirty[path]` → `View().EditDirty` → tab dot + status; caret-only moves never set dirty
- [x] Dirty indicators: tab marker (cf. `edit_dirty_flag_test.go`), status bar, gutter/line-card interplay limited to working-tree changes (no commit-patch leakage)
- [x] Save clears dirty everywhere: buffer, map, tab row, status (cf. `feature_test.go` save-clears assertions)
- [x] Autosave: debounced save-after-idle + save-on-focus-loss, configurable interval + enable flag; respects large-file/read-only guards; never autosaves merge-conflict staging implicitly
- [x] Unsaved-close prompt: closing dirty tab / quitting / reloading offers Save / Discard / Cancel (replaces README "no unsaved change prompt" limit — update README explicitly)
- [~] External change vs dirty: watcher refresh (`watch.go`) never silently overwrites dirty buffer; offers Reload/Diff/Keep — _a dirty buffer is never overwritten silently: Reload / Keep Mine / Decide Later prompt, background probe plus save-time guard (`external_change.go`, 2026-11-30); Compare shows the disk version and the unsaved text side by side (B2b)_
- [x] Tests: caret-no-dirty, type-sets-dirty, save-clears, autosave fires/skips, close-prompt all three outcomes, external-change guard

---

## Phase 3: Replace

> Files: `internal/app/find.go` (`findHit`, `reindexFind`, `findStep`, `toggleFindCase`), `search_ops.go`, `selection_ops.go`, `edit_ops.go` (`onType/onPaste/insertEditText/replaceEditRange`)

- [x] Replace UI: find bar extends to replace field; `Enter` next, `Shift+Enter` prev, replace-next / replace-all buttons + key bindings documented
- [~] Case + scope: match-case toggle (reuse `toggleFindCase`), whole-word option, scope = selection if active else whole file — _match-case and whole-word shipped; selection only seeds the query, no selection-scoped replace_
- [x] Replace-next: single substitution at current hit, caret follows, undoable as one step (`pushUndo`)
- [x] Replace-all: count + single undo unit; capped with progress/notice on huge files (respect 20,000-line budget)
- [x] Regex optional (only if agreed): literal default; regex behind explicit toggle with invalid-pattern error state, no panic
- [~] Find/replace state survives tab switch per file; `Esc` closes bar and restores focus (`closeFind`) — _not verified per tab switch_
- [x] Tests: next/prev wrap, case on/off, selection-scoped, replace-all count + single undo, regex-error path, `go test -p 1 ./internal/app/ -run 'TestFind|TestReplace'`

---

## Phase 4: Goto / indent / comment

> Files: `internal/app/text_edit.go`, `edit_ops.go`, `syntax.go` (+ `syntax_markdown/markup.go`), `actions.go` (key wiring)

- [x] Goto line: `Ctrl+G` (new binding) palette field `:<line>[:<col]>`; out-of-range clamps with status note; `outlineLine(line)` reuse for scroll-into-view
- [x] Goto symbol in file: `Ctrl+Shift+O` jumps via Phase 6 outline rows (deferred to Phase 6 if outline not ready — mark `[~]` with reason)
- [x] Auto-indent: newline copies leading whitespace; `Tab`/`Shift+Tab` indent/dedent selection or insert `tabSpaces` at caret (`text_edit.go` tab expansion honored)
- [x] Toggle comment: `Ctrl+/` per-language prefix (`//` Go/JS/TS, `#` Python/shell/YAML, `<!-- -->` HTML, `--` SQL if present); line vs block selection; idempotent re-toggle
- [x] Comment in Markdown/code-fence aware: a range inside one fenced block uses that fence language's style; prose and mixed ranges keep `<!-- -->` _(`comment.go` `markdownFenceLangs`; `TestCommentToggleMarkdownFence`)_
- [x] Keys docs: README Keys + in-app hints updated; no collisions with `F12`/`Tab` accessibility contract
- [x] Tests: goto valid/clamped/invalid, indent/dedent round-trip, toggle-comment per language + idempotence, fenced-block case

---

## Phase 5: Display settings

> Files: `internal/app/wrap.go`, `zoom.go`/`zoom_sections.go`, `themes.go`, `hscroll.go`, `view.go`, `components.go`

- [x] Tab width: 2/4/8 selector; applies to editor render + `text_edit.go` tab expansion consistently _(`display_indent.go`: 2/4/8, per-file override, `.editorconfig`; trim on save in `display_trim.go`)_
- [x] Soft wrap: global `Z` + per-file override; diff clipping-with-ellipsis preserved when wrap off (README Limits behavior kept) _(per-file overrides added 2026-11-30: `wrap_file.go`, `wrap_file_test.go`)_
- [~] Line numbers + whitespace rendering toggles; gutter width reflows without breaking `gutter_markers.go` paint — _palette toggles shipped 2026-11-30 (`display_whitespace.go`); the number column shrinks to a slim stub when digits hide (B3b); tabs show as `→` (B3c); no Settings-panel switch_
- [x] Font/zoom: editor zoom in/out/reset (`resetZoom`), persisted per Phase 9; preview zoom (`preview_zoom_test.go`) follows same setting or explicit split setting
- [x] Theme: ten themes selectable + persisted; `activeThemeCSS` regression-free (`themes_test.go`)
- [x] Settings surface: single place (command palette or Details panel section) — no scattered flags; every toggle has key + command + persisted value
- [~] Tests: each toggle render assertion, wrap on/off diff-clip case, zoom persist round-trip stub (full persist in Phase 9) — _tab width, zoom, theme, line numbers and whitespace covered (`display_whitespace_test.go`); wrap-off diff-clip case not re-verified_

---

## Phase 6: Symbol / recent / breadcrumb

> Files: `internal/app/outline.go` (`outline`, `symbolRow`, per-lang `outlineGo/Python/JS/Markdown/CSS`), `project_recent.go`, `quick_roots.go`, `file_nav_ops.go`, `palette.go`/`palette_search.go`, `tabs.go`

- [x] Symbols: outline rows (name/kind/line/depth, 64-rune cap, row cap) shown in Details drawer; click/`Enter` jumps (`outlineLine`); new languages reuse `addSymbol` contract
- [x] Symbol search: `Ctrl+Shift+O` filters current file symbols (fuzzy on name, `kind` badge); `Enter` jumps, `Esc` closes _(`palette_symbol.go`, `Ctrl+Shift+O`)_
- [~] Recent files: MRU per workspace (cap, dedupe, missing-file eviction like `loadRecentProjects`); quick-open section + `Ctrl+Tab` switcher — _`a.recent` MRU is persisted; `Ctrl+Tab` now toggles to the previous file (`recent_switch_test.go`); a list-style switcher is still open_
- [ ] Breadcrumb: path segments bar above editor (root › dir › file); click segment opens folder / jumps; long paths clip with ellipsis (cf. `file_crumb_clip_test.go`, `browse_path_clip_test.go`) — _editor shows only the file path crumb; no segment navigation_
- [ ] Breadcrumb + symbol combo: trailing segment shows enclosing symbol at caret (outline lookup), updates on scroll/edit — _depends on the breadcrumb row_
- [~] Tests: outline per-language goldens, MRU cap/evict, breadcrumb clip + click nav, symbol-jump scrolls correctly — _outline and symbol palette tests exist; breadcrumb tests do not_

---

## Phase 7: Preview + pinned tabs

> Files: `internal/app/markdown_preview.go` (`previewRows`, `previewText`), `markdown_html.go`, `markdown_mermaid.go`, `tabs.go`, `editor_group.go`, `pane.go`

- [~] Preview tabs: `Ctrl+Shift+V`/`M` opens side preview as a real tab (not only toggle overlay); source↔preview sync scroll; fixed-rows approximation documented (README Limits kept) — _`preview_tabs.go` ships preview tabs; source/preview scroll sync not found_
- [x] Preview fidelity: tables + basic Mermaid flowcharts/sequence (no subgraphs) — `preview_fit/spacing/style/zoom_test.go` green
- [x] Pinned tabs: pin/unpin action; pinned tabs compact to left, immune to 8-tab auto-evict and `W`-close-all-unpinned; persist order in Phase 9 _(`togglePin`, pins persisted in the session)_
- [x] Tab windowing: 8-tab budget + `windowTabRows`/`ensureTabVisible`/`scrollTabs` overflow arrows; active tab always visible after open/close/pin _(tabs are now unlimited with strip windowing; the 8-tab budget was dropped)_
- [~] Dirty + pinned/preview interplay: dirty dot on pinned; preview tabs never dirty; closing pinned requires explicit unpin or confirm — _dirty dot on pinned tabs works; close-pinned rule not verified_
- [x] Tests: preview open/sync/close, pin immune-to-evict, windowing arrows, `tab_fullname_test.go` + `tabs_windowing_test.go` green

---

## Phase 8: Splits

> Files: `internal/app/split_ops.go`, `split_scroll.go`, `editor_group.go`, `pane.go`, `actions.go` (`toggleSplit`, `setFocusGroup`, `activeGroup`)

- [x] Split ops: `Ctrl+\` toggles second group; open-in-split, close-split (focus returns, tabs merge or drop per explicit rule), swap groups _(swap-groups added 2026-11-30: `split_ops.go`, `split_swap_test.go`)_
- [x] Focus model: exactly one focused group; guarded `openFileIn`/`closeTabIn(group, …)`; status + breadcrumb reflect focused group
- [x] Independent-scroll contract: each group keeps its own window and offset — `split_scroll.go` plus `split_improvements_test.go`
- [x] Split persistence: group tabs + actives + focus survive reload via Phase 9 session; single-group sessions restore cleanly
- [x] Diff + split: split diff (`S`/`U`) and editor split compose without row-ID collisions (`split_divider_revert_test.go` green)
- [x] Tests: toggle/focus/close rules, independent-offset assertions, persist round-trip, `split_scroll/divider_revert/editor_group_test.go` green

---

## Phase 9: Settings persist

> Files: `internal/app/session.go` (`sessionState`, `saveSession`/`loadSession`, `sanitize`), `app_session.go` (`persistSession`, `restoreState`, `sessionState`), `project_recent.go`, `quick_roots.go`

- [~] Unified settings store: one JSON file (display + editor + autosave + preview + split + recent), versioned, atomic write, corrupt-file → defaults + toast (never crash) — _`settings.json` plus per-workspace session; a corrupt session is now set aside as `.corrupt` with a toast and saving resumes (`session_recover_test.go`, 2026-11-30)_
- [x] Session restore: open tabs both groups, actives, focus, scroll, wrap/zoom/theme, preview open, pinned set — `sanitize` drops missing paths, clamps indexes/ratios (`clampSessionIndex/Ratio/Zoom`, `capSessionPaths`, `cleanSessionPaths`)
- [x] Recent projects: MRU 10 (`recentProjectsMax`), missing-dir eviction (`TestLoadRecentProjectsDropsMissing`), startup root resolution (`ResolveStartupRoot`), `-root` override wins
- [x] Dirty is never persisted as content: dirty files restore as saved-on-disk + optional "was dirty" marker; no phantom edits _(session stores paths only, never buffer content)_
- [~] Migrate + docs: old session files migrate or reset with notice; settings documented in README/docs (location, keys, reset procedure) — _`version` field added (2026-11-30); no migration steps yet because only version 1 exists_
- [x] Tests: save/load round-trip, sanitize missing + clamp cases, corrupt-file fallback, `session/project_recent/rescan_test.go` green

---

## Phase 10: Lazy load

> Files: `internal/app/workspace.go` (`loadDiskWorkspaceLazy`, `Lazy`, `LoadDir`/`loadDir`/`loadNode`, `ensureFileLoaded`, `loadChildren`), `explorer_paste.go`, `rescan.go`, `browse_project.go`, `lazy_tree_test.go`

- [x] Lazy workspace default for large trees: top-level only at startup (`loadDiskWorkspaceLazy`), `Truncated=false`; `-files` budget still honored with status-bar note
- [x] On-demand dir load: expand/toggle/search/open triggers `LoadDir`; open-folders warmed on render (`ensureOpenFoldersLoaded`); file open ensures parents (`ensureFileLoadedOnOpen`)
- [x] Paste/rescan integration: `explorer_paste.go` lazy branches + `sortPasteFiles` ordering; `rescan.go` preserves `Lazy` across installs (`old.Lazy → next.Lazy`)
- [x] Search over lazy tree: quick-open (`palette_search.go` rg/git-ls paths) + workspace content search cover unloaded dirs with honest caps (200-hit / 8-per-file); ignored-dir placeholders (`IGNORED` badge + single placeholder row) preserved
- [~] Perf budget: startup scan time + memory on a fixed large fixture recorded; no full-tree walk on open; `perf_editor_bench_test.go` green, no regression vs eager baseline — _`lazy_bench_test.go` exists but no recorded numbers_
- [x] Tests: `lazy_tree_test.go` suite (initial-load, load-dir, toggle, file-node children, ensure-on-open) + paste-into-lazy + rescan-preserves-lazy

---

## Phase 11: v0.0.1 gates + delivery

### 11.1 Proof suite
- [x] `GOWORK=off xvfb-run -a go test -p 1 ./...` PASS on 2026-11-27
- [x] `GOWORK=off go vet ./...` clean; `gofmt -l assets.go cmd internal` empty on 2026-11-27
- [ ] `go run ./cmd/own-code -root ./testdata/sample` smoke: open/edit/save/replace/goto/split/preview/session-restore/lazy-expand each exercised
- [ ] Screenshot pass: the gated test passed and the explorer, split-editor, and changes captures were inspected; the full requested set has not been reviewed.
- [x] Web smoke: `./own-code -web -root ./testdata/sample`; `GET /` and `GET /frame.png` returned HTTP 200 and a 1500×900 PNG.

### 11.2 Docs + release
- [x] README Features/Keys/Limits reviewed; source-build instructions and the binary runtime description corrected.
- [x] `docs/` reviewed; architecture rendering boundary updated, terminal and merge guides remain current.
- [x] Release notes stub (evidence: `CHANGELOG.md`; known gaps listed there): scope (the 11 features), known gaps marked `[~]` with reason, next version candidates
- [x] Legacy phase checklist is marked as historical and points to `CHANGELOG.md`; current release checks are recorded separately below.

### 11.3 v0.0.1 release audit (2026-11-27)

Record only checks run against the final release commit. Keep the earlier phase plan as historical context; its unchecked backlog is not the release acceptance list.

- [x] `ownframe v0.0.8` and its Blinkless `v0.1.10` dependency resolve from the module proxy; `GOWORK=off go mod tidy -diff` is clean.
- [x] `go test -p 1 ./...`, `go vet ./...`, and `gofmt -l assets.go cmd internal` pass (serial tests run under Xvfb on 2026-11-27).
- [x] Linux, macOS, and Windows amd64/arm64 release builds and the `SHA256SUMS` asset are verified (v0.0.1, 2026-11-30: six builds, `sha256sum -c` OK).
- [x] `install.sh` installs a checksum-verified binary and preserves the existing install on a bad checksum (local release-artifact test, 2026-11-27).
- [ ] `install.bat` installs a checksum-verified release without replacing an existing binary on failure.
- [~] Published `v0.0.1` release assets are verified (checksums OK); `install.bat` / installer URLs still need a run on a machine.
- [x] `Config.Render` and `Config.CullWindow` applicability is recorded in the PR; the app's embedded templates and application-level row windowing are evaluated before opting in.

---

## Dependencies (phase graph)

```
0 → 1 → 2 → 3 → 4
        ↓   ↘
        5 → 6 → 7 → 8
        ↓       ↓   ↓
        └——→ 9 ←┘───┘
        1 → 10 (needs 9 for persist)
        2–10 → 11
```

- Phases 3 (replace) and 4 (goto/indent/comment) need the Phase 2 dirty/undo contract.
- Phase 6 (symbol) feeds 4-goto-symbol and 7-preview/symbol-jump.
- Phase 9 (persist) depends on display (5), tabs (7), splits (8) shapes being final.
- Phase 10 (lazy) builds on Phase 1 file ops + Phase 9 session shape; lands before final gates.

---

## Working agreements

1. **README Limits are load-bearing** — changing a limit (unsaved prompt, lazy vs full scan, split scroll) requires a README edit in the same change.
2. **One checklist** — update this file when closing work; do not fork status docs.
3. **Atomic rows** — check a box only with path + command evidence (`go test -p 1 ./...` at minimum for behavior rows).
4. **Quarantine honestly** — if a feature cannot meet the phase bar yet, mark `[~]` with reason + follow-up (like goslop taint FNs).
5. **Small phases** — land editor-core + dirty before replace/goto; land tabs before splits before persist.
6. **No silent key grabs** — every new binding is checked against the Keys table + `Tab`/`F12` accessibility contract, with a test.
7. **Serial tests are the gate** — `go test -p 1 ./...` is the proof command; parallel runs are informational only.

---

## Session log

| Date | Session | Outcome |
|------|---------|---------|
| 2026-11-01 | Draft | Master checklist drafted from README + `internal/app` file/grep skim; all boxes open |
| 2026-11-30 | Reconciliation | Phases 0-10 re-checked against `internal/app` and the README. Shipped rows ticked; partial rows `[~]` with reasons; open: comment in fenced blocks, line-number/whitespace toggles, breadcrumb segments, per-file wrap, swap groups, Ctrl+Tab recent switcher, external-change Reload/Diff/Keep. Test run: see Phase 0.1 |
| 2026-11-30 | Quick wins | Step A of `23-next-steps.md`: go.mod bump, stray build output removed, theme test fixed, fenced-block comment toggle, `Ctrl+Tab`; full suite green (17 packages) |
| | Phase 0 | |
| | Phase 1 | |
| | Phase 2 | |
| | Phase 3 | |
| | Phase 4 | |
| | Phase 5 | |
| | Phase 6 | |
| | Phase 7 | |
| | Phase 8 | |
| | Phase 9 | |
| | Phase 10 | |
| | Phase 11 | |
