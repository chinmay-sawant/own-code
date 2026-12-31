# Changelog

All notable changes are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added
- Test explorer for Go: discover tests without running them, run a test, package, folder, module or workspace, follow failures and rerun only what failed.
- Code coverage: gutter markers for covered, missed and partly covered lines, statement totals per package, next and previous missed block (`F7`, `Shift+F7`).
- Crash recovery: unsaved editor text is kept in private drafts and restored after a crash. Set `OWN_CODE_DISABLE_RECOVERY=1` to disable it.
- Multi-root workspaces: several folders in one window.
- Search, replace, diff, language services and blame now cover every editable file (4 MiB, 100,000 lines).
- Local file history: private per-workspace saved versions with compare, restore (text, encoding and line ending), byte-exact export and recovery of deleted files.
- Persistent undo and redo: history, caret and selections survive restarts, stored privately per workspace with size limits, an `Undo History: Clear All` command and `OWN_CODE_DISABLE_PERSISTENT_UNDO=1`.

## [0.0.3] - 2026-12-25

### Added
- Pure-Go `PieceTable` buffer (`internal/edit/piece_table.go`) backing `edit.Buffer` for multi-megabyte files with lazy line slices, incremental `Apply(Edit)`, property tests, and benchmarks, lifting editable file limits to 4 MB / 100,000 lines and adding read-only Large File Mode up to 50 MB.
- Debug Adapter Protocol (DAP) client and framing foundation (`internal/dap`) plus UI session controller and `#debug-panel` inside Details (`F5`/`Shift+F5`/`F9`/`F10`/`F11`/`Shift+F11`, breakpoints, call stack, variables, eval).
- SSH remote host transport in `internal/remote` (`ssh://[user@]host[:port]/abs/path` VFS, command execution, and PTY sessions over `own-code -remote-server`), `-remote-server` CLI flag in `cmd/own-code`, and direct `ssh://` project-picker / workspace open flows.
- Inline clickable `.bp-mark` editor gutter breakpoint indicators (`decorateBreakpoints`) and live `dlv` DAP end-to-end UI test (`TestDAPDebugLiveDelveUI`).
- Pure feature packages `internal/syntax`, `internal/scm`, and `internal/search` extracted from `internal/app` (`-2,956` net lines in `internal/app` with thin aliases and forwarders).
- Redraw profiling suite (`internal/app/perf_redraw_profile_test.go`) and updated measurements in `plans/v0.0.3/perf-redraw-cost.md`.
- Multi-cursor and column/box selection (`internal/edit/multicursor.go`, `Ctrl+Alt+Up/Down`, `Ctrl+Alt+D`, `Ctrl+Alt+L`, pointer `Alt+Click` and `Alt+Shift+Drag`, Find-in-Selection `Alt+L`, multi-caret rendering, movement, indent, and per-cursor undo/redo).
- Table-driven action/key/click dispatcher (`internal/app/action_table.go`), vertical and 3–4 pane grid HTML/CSS rendering (`splitAxisVertical`, `splitAxisGrid`), and multi-pane session persistence.
- Lazy `completionItem/resolve` support on completion selection and navigation when advertised by the language server.
- Minimap drag scrubbing on the strip and thumb for both primary and split editor panes, plus dedicated symbol breadcrumb unit tests.
- Font-size (`--fs-*`) and padding (`--pad-*`) CSS tokens across component stylesheets and light-theme file-icon contrast tests.

### Changed
- Route keyboard scrolling (`ArrowUp`/`ArrowDown`/`PageUp`/`PageDown`/`Home`/`End`) through `patchCodeScroll` (`0` full redraws when eligible) and eliminate multi-megabyte buffer copies/scans in `onType` / `applyEditRange` / `commitEditLine` (~5x faster typing latency and ~17x fewer allocs on 2 MiB files).
- Patch file rows, scrollbar thumb, changed-files navigator, sticky headers, breadcrumbs, minimap, diff scroll, and command palette updates in place instead of triggering full-page redraws on eligible scroll and palette moves (PR #20).
- *(Local sibling `ownframe` checkout, pre-bump)* Automatic ID-subtree HTML reuse inside `ownframe` `Page.Redraw` (`internal/page/patch_redraw_reuse.go`) and viewport warmup `w.scratch` / `v.spare` retention (`internal/window/replay_viewport.go`).
- Patch open find-bar updates and terminal scrollback in place and cut duplicate redraws across find/replace, context-menu actions, and terminal toggle.
- Narrow the editor text and sticky-header area when the minimap is enabled so wrapped and unwrapped lines stop before the minimap strip.
- Split documentation out of `README.md` into focused guides under `docs/` (PR #19), and audited `docs/keys.md` and `docs/limits.md` against the codebase.
- Pin `ownframe` (`v0.0.17-0.20261217095610-69199b9e99e8`), `blinkless` (`v0.2.1-0.20261217070910-efcbd426a788`), and `skialess` (`v0.1.0`) locally for Go `1.26.12`.

### Fixed
- Restore status-bar button clicks by giving each status-bar button a transparent paint operation so OwnFrame resolves clicks on icons and labels to the button (PR #20).
- Map LSP semantic token UTF-16 columns across tab-expanded lines instead of skipping lines containing tabs.
- Preserve raw `\t` indentation, EOL style, and per-file undo/redo history when switching tabs while dirty.
- Kill the PTY session process group on Unix (`internal/terminal/pty_unix.go`) so child processes holding the slave PTY open do not cause `Manager.CloseAll` timeouts.
- Convert `TestThemeRowHoverKeepsLabel` into a deterministic regression test asserting `Midnight` row label visibility on hover/leave in the Glass theme without writing scratch screenshots.

## [0.0.2] - 2026-11-30

### Added
- Recent-file switcher on `Ctrl+Tab`, draggable tabs across editor groups, and
  path breadcrumbs with sibling menus.
- Word-level and syntax highlighting in changed-on-disk comparisons, plus
  palette commands for comparing two files or HEAD with the working tree.
- Inline blame annotations after source text on its final visual row.
- Activity history with progress and cancellation for indexing, workspace
  search, and workspace replace tasks.
- Import of supported VS Code `keybindings.json` shortcuts from Keyboard
  Settings.
- Git: amend the last commit, create and delete branches from the palette,
  stage or unstage a single diff line, and a confirm dialog before reverting a
  hunk or line.

- Encoding and line-ending detection (UTF-8 BOM, UTF-16, Latin-1; LF, CRLF, CR)
  with status bar display, palette conversion, and format-preserving saves.

- Explorer: drag and drop to move or copy (Ctrl copies), and rename or new
  file/folder edited in the tree row instead of a box above it.

- Syntax highlighting, Outline and comment toggling for Rust, C/C++, Java, C#,
  Ruby, PHP, SQL, TOML, Dockerfile, Makefile and Lua.

- Language-server polish: semantic-token highlighting, server folding ranges,
  and opt-in inlay hints.

- Explorer sidebar sections: Outline and Timeline (file history).

- Optional minimap (off by default) and the enclosing symbol in the breadcrumb.

- Visual polish: a consistent file-type icon set (lockfiles, licenses, logs,
  archives and more get their own badge in every theme), shared spacing and
  radius tokens in the stylesheets, and a documented animation budget with
  tests for the limits and for idle CPU.

- Undo and redo history is kept per file across tab switches.

### Fixed
- Keep the editor body at full width while the blame gutter is visible.

## [0.0.1] - 2026-11-27

First release of own-code. The release checklist records the checks run for
this cut and any remaining manual checks; the older phase plan is retained as
a historical planning draft, not as a list of release blockers.

### Added
- LSP support: diagnostics, hover, completion, definition/declaration/type
  definition, references, rename, document and workspace symbols, formatting on request,
  signature help, code actions, snippets, and progress reporting.
- Diff hunk context menu: Unstage Hunk. Welcome card lists six core
  shortcuts.
- Command palette: fuzzy matching with highlighted characters, right-aligned
  keybindings, recently used commands pinned first, `Task: Run Task…`
  (Makefile, package.json, go, cargo) running in the integrated terminal.
- Git review commands: unstage hunk, stash push and apply, and a two-ref
  diff from the palette.
- Settings: Language servers tab with a master switch, per-server toggles
  and live status; the `lsp` block now survives settings saves.
- Explorer with lazy directory loading, filterable project browser, recent
  projects, and WSL distro handoff.
- In-place editor: save, dirty markers, unsaved-close prompt, auto-save,
  find and replace (in file and workspace), goto line, indent, comment
  toggle, sticky scroll headers, go to definition via a workspace symbol
  index, and an outline in the Details drawer.
- Tabs with single-click preview and double-click pin, plus a split second
  editor group with independent scroll.
- Unified and split diffs, git history with commit graph, async blame gutter,
  per-hunk stage and commit dialog, and a three-way merge conflict resolver.
- Markdown preview with tables and basic Mermaid diagrams; image preview.
- Embedded terminal with themed colors and clickable file:line links.
- Ten color themes, including Liquid Glass (dark and light) and Ember (dark
  and light).
- Settings: theme, font, zoom, keymap, exclude globs, desktop frame rate cap.
- Reveal-in-file-manager, detached launch (`-d`), local install script.
- CI (`ci.yml`) and a tag-triggered release workflow that publishes binaries
  and `SHA256SUMS` as GitHub Release assets.
- `CONTRIBUTING.md` and `docs/architecture.md`.
- The MIT license.
- `Ctrl+Tab` switches to the previously used file.
- Tab context menu: Copy Path and Reveal in File Manager.
- Language-server formatting: `LSP: Format Document` and `LSP: Format
  Selection` (the caret line when nothing is selected). The server's edits
  apply to the open buffer as one undo step and nothing is written until you
  save. Format on save uses the external `gofmt`/`prettier` hook by default;
  `"format": {"lsp": true}` (or `LSP: Toggle Format on Save via Language
  Server`) makes save ask the language server first, waiting at most about
  two seconds and falling back to the external formatter. The prompt has a Compare button
  that shows the disk version and the unsaved text side by side.
- Per-file soft wrap: `View: Toggle Wrap for This File` and `View: Use Global
  Wrap for This File`. `Z` flips whichever setting the active file uses.
- Swap the two editor groups of a split: `View: Swap Editor Groups`, or
  Swap Editors in the pane's right-click menu.
- `View: Toggle Line Numbers` and `View: Toggle Whitespace` palette commands,
  remembered per workspace. Hiding line numbers gives the column's room back to
  the code. The whitespace view draws tabs as `→` and spaces as dots.
- Changed-on-disk guard for unsaved edits: when another program changes (or
  deletes) a file you are editing, own-code asks Reload / Keep Mine / Decide
  Later, in the background and again at save time, so a save can no longer
  silently overwrite the newer file. It goes through the same path layer as
  file reads and writes, so it covers Windows paths into a WSL distro.
- Word-wise editing: `Ctrl+Left`/`Ctrl+Right` move (with `Shift`, select) and
  `Ctrl+Delete` deletes forward; `Ctrl+Backspace` now also works right after
  punctuation, where it used to delete nothing.
- Session files carry a schema version; one saved by a newer own-code is left
  untouched.
- Toggle comment inside a fenced code block of a Markdown file uses that
  language's comment style instead of `<!-- -->`.

### Fixed
- A first run in a new workspace no longer turns soft wrap (and other
  defaults) off: an empty saved state was being restored over the defaults.
- A damaged session file no longer stops the session and `settings.json` from
  saving for the rest of the run: the file is kept as `.corrupt` and the app
  starts fresh with a notice.

### Changed
- Upgrade `ownframe` to `v0.0.8`, which pins Blinkless `v0.1.10`.
- Install scripts download release assets, verify `SHA256SUMS`, and replace
  the installed binary only after verification succeeds.
- Source builds use tagged Go modules and no longer need sibling checkouts.
- README: corrected the horizontal-scroll limit (scrolling works when wrap is
  off).

### Known limitations
- Release binaries target Linux, macOS, and Windows on amd64 and arm64; 32-bit
  builds are not published. Older binaries remain in Git history.
- Language-server features require the corresponding server to be installed
  and available on `PATH`.
