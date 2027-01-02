# Changelog

All notable changes are listed here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added
- Editor right-click menu that follows what was clicked: test, symbol, import, selection, diagnostic or empty space.
- Run tests for Python (pytest, unittest), JavaScript/TypeScript (vitest, jest, mocha, `node --test`) and Rust (`cargo test`).
- Line-number menu, run marker beside tests, quick-fix lightbulb and line history.
- Peek Definition, call hierarchy, find implementations, code graph and Go package graph.
- Explorer rows: Open in Integrated Terminal and Run Tests in File or Folder.
- Four color themes: Mono and Mono Light (quiet, minimal) and Tide and Tide Light (deep sea teal).
- `own-code mcp` has a `review_changes` tool: it picks the staged or uncommitted diff and hands it to the calling agent with review instructions.

### Changed
- "Copy Path" is now "Copy Relative Path" and "Go to Package" is now "Go to Import".

### Fixed
- The edit caret blinks from a timer instead of an endless animation.
- On Windows, workspaces open with the folder spelling stored on disk, which `gopls` requires.

## [0.0.5] - 2027-01-01

### Added
- Test explorer for Go: discover tests without running them, run a test, package, folder, module or workspace, follow failures and rerun only what failed.
- Code coverage: gutter markers for covered, missed and partly covered lines, statement totals per package, next and previous missed block (`F7`, `Shift+F7`).
- Crash recovery: unsaved editor text is kept in private drafts and restored after a crash. Set `OWN_CODE_DISABLE_RECOVERY=1` to disable it.
- Multi-root workspaces: several folders in one window.
- Search, replace, diff, language services and blame now cover every editable file (4 MiB, 100,000 lines).
- Local file history: private per-workspace saved versions with compare, restore (text, encoding and line ending), byte-exact export and recovery of deleted files.
- Persistent undo and redo: history, caret and selections survive restarts, stored privately per workspace with size limits, an `Undo History: Clear All` command and `OWN_CODE_DISABLE_PERSISTENT_UNDO=1`.

## [0.0.4] - 2026-12-31

own-code can now use **OpenAI Codex, Claude Code and Antigravity** alongside OpenCode Console.
Choose one model to lead a conversation and another to handle delegated tasks. For example,
a Claude Code parent can ask a DeepSeek model available through OpenCode to trace a call path
while a Codex subagent prepares a proposed change. You can review the proposal before it
reaches your working tree.

### Getting started

1. Open **Settings → AI & Agents**. Existing OpenCode Console users can keep their current
   connection. To use a CLI provider, install its executable separately, make it available
   on the desktop app's `PATH` and sign in with that CLI.
2. Choose **Detect CLI providers** to repeat the startup checks after installing or signing
   in. Each provider shows its own connection status and can be connected independently.
3. Select a **Parent model** for the conversation. Choose a **Subagent model** for delegated
   work and optionally a separate **Explore subagent model** for read-only investigations.
   Leave Explore on its inherited setting to share the regular subagent selection.
4. Open the right-hand chat panel to change models during a session. To keep work in the
   parent conversation, choose **Off** for subagents. To investigate a line of code, open
   its inline card and choose **Explain**.

### Added

#### Provider connections and model discovery

| Provider | How own-code finds the available models and runs requests |
|---|---|
| OpenCode Console | Keeps the existing API-key connection and adds its catalog to the shared model picker. |
| OpenAI Codex | Checks `codex login status`, queries `codex app-server --stdio` for visible models and uses `codex exec` with a read-only sandbox and output schema. |
| Claude Code | Checks `claude auth status`, offers a curated catalog including Sonnet, Opus and Haiku, and runs structured requests with Claude's built-in tools disabled. |
| Antigravity | Looks for `agy` or `antigravity`, checks login status and parses the CLI model list with a curated fallback when needed. |

- Connected providers contribute to one deduplicated, scrollable catalog. Model choices
  retain their provider identity so a request reaches the selected backend. Availability
  depends on the installed CLI version, the signed-in account and the provider's catalog.
- Automatic selection prefers `deepseek-v4-flash` when available, then other eligible
  DeepSeek models. A model explicitly requested for a subagent must resolve to an eligible
  catalog entry. Invalid explicit selections return an error.
- CLI adapters request structured responses. own-code validates tool requests and routes
  them through its own tool registry, approval settings and proposal review. Undeclared
  tools are rejected. CLI targets use a separate dispatch path from HTTP requests.
- Codex subprocesses omit `OPENAI_API_KEY` and Claude Code subprocesses omit
  `ANTHROPIC_API_KEY` so these integrations use their CLI login. Provider and model
  preferences are stored separately from the OpenCode Console credential.

#### Delegated tasks

The parent can start a task, inspect its status, list outstanding work, wait for results
or cancel a task. Delegation is one level deep. A child cannot spawn more subagents.

| Role | Available work | Example |
|---|---|---|
| Explore | Read files, list directories and search code | Find every caller of a method and report the paths. |
| Plan | Read and search the project to prepare an implementation plan | Identify files, edge cases and tests for a change. |
| General | Inspect code and stage proposed file writes, edits, moves or deletions | Prepare a patch for review. |

- Read-only tasks can run in parallel. General tasks share a single writer lock so two
  implementation subagents cannot stage competing changes at the same time. The built-in
  child roles have no shell tool.
- A turn defaults to **four concurrent subagents**, adjustable from **one to eight**.
  Additional work waits in a bounded queue. Canceling the parent propagates to its children.
- The orchestration tools are `spawn_subagent`, `subagent_status`, `subagent_list`,
  `subagent_wait` and `subagent_cancel`. They are available to the parent when delegation
  is enabled. Subagents can return a partial report when they reach their step limit.

#### Chat and inline editing

- The chat sidebar now places a subagent selector beside the parent selector. Both use
  the connected provider catalog. The subagent menu includes automatic DeepSeek selection
  and an option to turn delegation off.
- The floating line card has **Parent** and **Sub** selectors, a provider-aware picker
  and a one-click **Explain** action. Inline requests use the selected provider.
- Settings expose provider detection, model choices, delegation, concurrency and separate
  parent and child step controls in one place. The app remembers these preferences.

### Changed

#### Longer agent turns

The previous 12-step parent default could interrupt a multi-stage request before the
model reached testing. The new defaults allow longer tasks, with independent limits for
the parent and each child.

| Setting | Default | Available controls |
|---|---|---|
| Parent max steps | 1,000 per turn | 50, 100, 200, 300, 500, 1,000, 2,000, 5,000 or Unlimited |
| Subagent max steps | 1,000 per child | Same presets, configured independently |
| Max concurrent subagents | 4 per turn | 1 through 8 |

In the `settings.json` agent settings, `maxSteps` and `subagentMaxSteps` accept a positive
custom count. Zero selects the default and `-1` selects Unlimited. The subagent manager
has no default wall-clock deadline. Explicit timeouts, provider limits and cancellation
can still end work. Step limits apply individually, so multiple children can collectively
use more steps than the parent limit. Choose smaller limits for shorter runs.

#### Desktop and website

- Desktop windows now start with audio disabled, avoiding audio initialization for the editor.
- Written guides moved from `docs/` to [documentation/](documentation/README.md).
  Update saved links to the [installation guide](documentation/install.md),
  [keyboard shortcuts](documentation/keys.md) and [limits](documentation/limits.md).
  README, contributor instructions, the PR template and UI skill references follow the move.
- The repository's `docs/` directory now contains the generated GitHub Pages site.
  From `frontend/`, `npm run build` type-checks the frontend and writes the site with
  the `/own-code/` project base and a `.nojekyll` marker. Development and preview servers
  bind to `127.0.0.1`. Edit the frontend sources before rebuilding generated assets.

### Fixed

- **Editor selection** — A stationary pointer press could be handled once on press and
  again on release. The editor now tracks whether the gesture was already handled,
  replacing a 40 ms timing heuristic. A single click positions the caret, a double click
  selects a word and a triple click selects a line.
- **Settings close button** — The close target is now 32 × 32 at base zoom and scales with
  interface zoom, making the button easier to hit.
- **Website navigation** — The site's Docs link now opens the written guides in
  `documentation/`. The published frontend assets were rebuilt with the corrected link.

### Changes since v0.0.3

- [#25](https://github.com/chinmay-sawant/own-code/pull/25) recorded the v0.0.3 release
  heading after that tag was cut.
- [#26](https://github.com/chinmay-sawant/own-code/pull/26) moved the guides and configured
  the GitHub Pages build.
- [#27](https://github.com/chinmay-sawant/own-code/pull/27) corrected the website Docs link.
- [#28](https://github.com/chinmay-sawant/own-code/pull/28) added CLI providers, delegated
  tasks, model and step controls, desktop audio configuration and the editor interaction fixes.

[Full comparison from v0.0.3 to v0.0.4](https://github.com/chinmay-sawant/own-code/compare/v0.0.3...v0.0.4)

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
