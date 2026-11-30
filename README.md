# own-code

own-code is a desktop app for reading code and reviewing diffs: explorer, in-place editor, unified and split diffs, git history, Markdown preview, and ten color themes.

![own-code demo](docs/demo.webp)

A quick tour: explorer, editor, Source Control diff, and history.

## Run

The entry point is `cmd/own-code/main.go`. App code lives in `internal/app/` (app core), `internal/edit/` (text buffer + selection model), and `internal/wsl/` (WSL path/handoff helpers). The embedded `components/`, `fixtures/`, and `testdata/` trees live at the repo root and are served via the root `owncode` package (`assets.go`). `go.mod`, `docs/`, `install.sh`, `install-local.sh`, and this file stay at the root. Dependencies, including `ownframe`, resolve through the Go module proxy; `vendor/` is local-only and never committed.

You need Go 1.26 or newer. Dependencies download automatically.

```sh
cd /home/chinmay/ChinmayPersonalProjects/own-code
go mod tidy
go run ./cmd/own-code
```

Point it at another directory:

```sh
go run ./cmd/own-code -root /path/to/repo
go run ./cmd/own-code -root /path/to/monorepo -files 25000
```

Useful flags:

```sh
go run ./cmd/own-code -web
go run ./cmd/own-code -web -addr 127.0.0.1:8145
go run ./cmd/own-code -dev
go run ./cmd/own-code -perf=false
go run ./cmd/own-code -window-control=false
```

Launch the desktop window without holding the terminal:

```sh
own-code -d
```

`-d` (or `-detach`) re-execs the GUI in its own session, so closing the
terminal leaves it running. Its warnings and fatal errors append to
`own-code.log` in the OS cache directory (`~/.cache/own-code/own-code.log`
on Linux). At 1 MiB the next detached launch moves it to `own-code.log.1`
and starts a fresh log; only that one previous file is kept.

The viewer reopens the last opened project when `-root` is omitted and reads the working tree diff at startup. Pass `-root` explicitly to open somewhere else. The default window is 1500x900 with a minimum of 840x700. `F12` opens the developer dock. The scan stops at 10,000 files unless `-files` raises the budget, and the status bar reports when the limit hits. `testdata/sample` (embedded via root `owncode.SampleFiles`) is the deterministic fixture the tests use. `-web` serves the same tick, key, wheel, click, and live frame loop in a browser. It does not start the file watcher.

On Windows, a workspace under a WSL network path (`\\wsl$\...`) hands off into WSL through `wsl.exe` with a translated path, so scanning, git, and watching run on Linux. The folder browser detects WSL too: with WSL installed it offers Browse WSL files (distro list, then `\\wsl$\<distro>\...`) alongside This PC, and picking a WSL folder there, or typing a `\\wsl$\...` path, relaunches the companion inside WSL2 and closes the Windows window. `-wsl=false` forces the native Windows build. The WSL detect, path, and re-exec helpers live in `internal/wsl/` and are wired from `cmd/own-code/main.go` (startup) and the folder browser actions (runtime).

## Install

One command installs the matching prebuilt binary (Linux, WSL2, Ubuntu, or
macOS; amd64 or arm64, detected automatically) to
`$HOME/.local/bin/own-code`:

```sh
curl -fsSL https://raw.githubusercontent.com/chinmay-sawant/own-code/master/install.sh | sh
```

The installer downloads the latest GitHub Release asset and verifies its
SHA-256 against the release's `SHA256SUMS`. Set `OWN_CODE_VERSION=v0.0.1` to
pin a version. To choose another
prefix (the binary goes to `$PREFIX/bin`):

```sh
PREFIX=/usr/local curl -fsSL https://raw.githubusercontent.com/chinmay-sawant/own-code/master/install.sh | sh
```

Prefer `wget`? `wget -qO- <url> | sh` works the same.

### From this checkout

If you already have the repo, build the working tree (including uncommitted
changes) and install it without downloading a release:

```sh
./install-local.sh                      # -> ~/.local/bin/own-code
PREFIX=/usr/local ./install-local.sh    # -> /usr/local/bin/own-code
make install                            # same as the first command
```

It needs Go 1.26+. To
install an already-built binary instead of compiling:

```sh
./install-local.sh --binary ./own-code-linux-amd64
```

Manual alternative: grab your OS/arch file from the
[latest release](https://github.com/chinmay-sawant/own-code/releases/latest),
save it as `own-code` somewhere on your `PATH`, and `chmod +x` it.

Build from source instead:

```sh
git clone https://github.com/chinmay-sawant/own-code.git
cd own-code
./install-local.sh
```

### Windows

One command installs the matching prebuilt binary from the latest GitHub Release
(amd64 or arm64, detected automatically, checksum verified) into
`%USERPROFILE%\.local\bin` and adds it to your user `PATH`, so `own-code`
runs from anywhere. From CMD:

```cmd
curl -fSL -o "%TEMP%\own-code-install.bat" https://raw.githubusercontent.com/chinmay-sawant/own-code/master/install.bat && "%TEMP%\own-code-install.bat"
```

Prefer a manual download instead? Grab your architecture's exe from the
[latest release](https://github.com/chinmay-sawant/own-code/releases/latest), save it as `own-code.exe` somewhere on
your `PATH`, and run `own-code`.

## Features

- Explorer tree with filter, language badges, change letters, and sticky folders. Right click gives Copy Path, Copy File, Paste, and Reveal in Finder, Explorer, or the Linux file manager.
- Unlimited tabs plus a split second editor group with independent scroll, click or `Ctrl+1`/`Ctrl+2` focus, a draggable divider, and close-one-side that merges tabs into the survivor. Drag tabs to reorder them or move them between groups. In the Explorer, drag a file or folder (or the whole Ctrl+click selection) onto a folder to move it, hold `Ctrl` while dropping to copy; rename (`F2`) and new file/folder edit in the tree row itself. Single-click previews at the back of the strip (italic); double-click, `Enter`, `Ctrl+K`, or editing pins the tab. Under the Explorer tree, collapsible Outline (symbols of the active file) and Timeline (commits that touched it; click one to see its diff) sections start collapsed. An optional minimap (`View: Toggle Minimap`, off by default) draws an overview strip from cached line density; click it to jump. File paths are segmented breadcrumbs, followed by the symbol(s) the view is in; click a folder to open its sibling menu.
- Click to edit in place with syntax colors, `Ctrl+S` saves. `Ctrl+A` select all, `Ctrl+C` copy, undo and redo (operation-based: each step stores a small edit, not a copy of the file). Each file keeps its own history across tab switches (up to 24 files; a history is dropped when the file changed on disk in between, and is not kept across restarts).
- Gutter marks on changed lines with line cards, plus a bottom bar to step through changed files.
- Unified and split diffs with word emphasis, hunk stepping (`N`/`P`), and per-block revert. Changed-on-disk comparisons also highlight changed words and syntax.
- Source Control: working tree plus a history lane graph that loads in pages. Branch picker without changing checkout.
- Quick open (`Ctrl+P`), a list-style recent-file switcher (`Ctrl+Tab`), in-file find (`Ctrl+F`) and replace (`Ctrl+H`), workspace content search (`Ctrl+Shift+F`) and replace (`Ctrl+Shift+H`).
- Go to definition (`Ctrl+D`, or `Ctrl+Click`) also works from the read-only token view: `Ctrl+D` resolves the identifier under the mouse pointer. Format on save runs `gofmt` for `.go` and `prettier` (when on `PATH`) for web files; configure or disable it with the `format` block in `settings.json` (`{"format": {"onSave": false, "formatters": {".py": {"command": "black", "args": ["-q", "-"]}}}}`). Missing tools are skipped. To have save ask the language server first, set `"lsp": true` in the `format` block or run `LSP: Toggle Format on Save via Language Server` in the palette: save then waits at most about two seconds for the server, and if it cannot format, errors, or does not answer, the external formatter runs as before (a server that answers "already formatted" is trusted). The editor draws indent guides and highlights the bracket pair at the caret.
- Go to line (`Ctrl+G` with `:<line>[:<col>]`), go to symbol in the active file (`Ctrl+Shift+O`), bracket jump and select (`Ctrl+M`, `Ctrl+Shift+M`).
- `View: Swap Editor Groups` (command palette, or right-click a pane and choose Swap Editors) exchanges the left and right editors of a split, with their tabs, pins, scroll positions and widths; focus follows the content, and unsaved edits are kept.
- Soft wrap (`Z`) is a global setting. `View: Toggle Wrap for This File` gives the active file its own setting (the Wrap button shows `Wrap ·`), and `Z` then flips that file's setting; `View: Use Global Wrap for This File` drops it. Overrides are remembered per workspace and apply to file views, not diffs.
- Display toggles in the command palette (`Ctrl+P`, then `>`): `View: Toggle Line Numbers` hides the digits and gives their room back to the code (the column shrinks to a slim stub that keeps the fold chevron; carets, clicks, hover and wrapping all follow) and `View: Toggle Whitespace` draws spaces as dim dots and a tab as an arrow plus blank cells (`→   `), so the two cannot be confused; a file rewritten by a workspace replace shows tabs as dots until it is reopened. Both apply to the file views in either editor group, not to diffs, and are remembered per workspace.
- Editing helpers: auto-indent on `Enter`, toggle line comment (`Ctrl+/`; inside a fenced code block of a Markdown file it uses that language's comment style), indent and outdent (`Tab`, `Shift+Tab`).
- Markdown preview (`Ctrl+Shift+V`) with tables and Mermaid flowcharts, in fixed rows.
- Image viewer for PNG, JPEG, GIF, and SVG files, scaled to fit the editor pane in both split groups.
- Highlighting for Go, Python, JavaScript/TypeScript, Markdown, CSS, JSON, HTML, YAML, shell, Rust, C/C++, Java, C#, Ruby, PHP, SQL, TOML, Dockerfile, Makefile, and Lua (one small table-driven lexer each, with Outline and toggle-comment support).
- Details drawer with outline, status bar, persisted sessions, soft wrap (`Z`), desktop file watcher, and inline blame after source text on its final visual row. The Activity center keeps recent notifications and shows progress/cancel controls for indexing, workspace search, and replace. A damaged session file is kept beside the original as `<name>.corrupt` and the app starts fresh; a session saved by a newer own-code is left untouched.
- Language servers (optional, from `PATH`): diagnostics with squiggles, a workspace Problems panel, hover cards, and Go to Definition / Declaration / Type Definition (with automatic fallback to the local symbol index when no server responds), plus completion (`Ctrl+Space` and server trigger characters such as `.`; `Tab`/`Enter` accepts, typing filters), Find References (`Shift+F12`, shown in the workspace search panel), Rename Symbol (`F2`, `prepareRename` first when supported, previewed in a confirm dialog), signature help (on `(` and `,`), code actions (`Ctrl+.`), document and selection formatting (`LSP: Format Document` and `LSP: Format Selection` in the command palette: one undo step, nothing is written until you save, and it is separate from the format-on-save hook above), snippet tab stops (`Tab` cycles placeholders; commit characters accept completions), document symbols for the outline and `Ctrl+Shift+O`, workspace symbols (`Ctrl+T`, local index fallback), and server progress in the status bar (for example `gopls: Indexing 42%`). Each is also a `LSP:` palette command. Rest the pointer on an identifier for about 400 ms to see the server's hover text as Markdown; moving off the token, scrolling, editing, switching tabs, or `Esc` closes it. Defaults: `gopls`, `typescript-language-server` (`.ts .tsx .js .jsx .mjs .cjs`), `pyright-langserver`, `rust-analyzer`, `clangd`, `vscode-html-language-server` (`.html .htm`), `vscode-css-language-server` (`.css .scss .less`), `vscode-json-language-server` (`.json .jsonc`), `marksman` (`.md .markdown`), and `yaml-language-server` (`.yaml .yml`). For the web servers: `npm i -g typescript-language-server vscode-langservers-extracted yaml-language-server`. `typescript-language-server` also needs TypeScript 5 or 6 in the project (`npm i -D typescript` in the workspace) or an `initializationOptions.tsserver.path`; a global TypeScript 7 has no `tsserver.js` and the server fails to start. Override a server, or add one, in the `lsp` block of `settings.json` (`command`, `args`, `extensions`, `languages`, `initializationOptions`, `disabled`). A missing binary shows one install hint, never an error loop. Server processes cost memory beyond the own-code process.
- Command palette (`Ctrl+P`, then `>`): fuzzy match with highlighted characters, right-aligned keybindings (they follow your rebinds), and recently used commands pinned on top. `Task: Run Task…` lists Makefile targets, `package.json` scripts (npm/pnpm/yarn by lockfile), `go test/build/vet ./...` and cargo tasks, and types the chosen one into the integrated terminal; only names matching `[A-Za-z0-9_.:@-]` are offered, so a hostile Makefile cannot inject shell text. Git commands include `Stage Hunk at Cursor`, `Unstage Hunk at Cursor`, `Amend Last Commit` (reopens the commit dialog on the last message), `Create Branch…`, `Delete Branch…` (safe delete, asks first), `Stash Changes`, `Apply Stash…`, and compare commands: `>compare main feature/x`, `>compare file "left path" "right path"`, or `>compare worktree [path]`. Files keep their encoding (UTF-8, UTF-8 BOM, UTF-16 LE/BE, Latin-1) and line ending (LF, CRLF, CR) on save; both show in the status bar, and `Encoding: Convert to …` / `End of Line: Convert to …` change them. Workspace replace skips files that are not UTF-8. Language servers also drive semantic-token colors and server folding ranges (both on by default; `"lsp": {"semanticTokens": false, "foldingRanges": false}` turns them off), and opt-in inlay hints (`LSP: Toggle Inlay Hints`, or `"lsp": {"inlayHints": true}`), drawn at the end of the line and hidden while inline blame is on. Settings has a Language servers tab and imports supported VS Code shortcuts from `keybindings.json` in the Keyboard tab.
- Embedded terminal with session tabs, a resizable bottom panel, and an installed-shell picker. See [docs/terminal.md](docs/terminal.md).
- Git merge conflict resolver with conflict badges, Current/Incoming/Both/Compare actions, conflict navigation, and explicit staging. See [docs/merge-conflicts.md](docs/merge-conflicts.md).

## OpenCode Console agent

The OpenCode panel talks to the OpenCode Console directly. It does not start `opencode serve` or use OpenCode Server session routes.

- **Key setup.** In Settings, open the OpenCode section, enter a workspace-bound Console API key (or set `OPENCODE_API_KEY`), and connect. own-code loads the model catalog from `GET https://opencode.ai/console/api/v1/models`; choose a tool-capable chat model that advertises one of the supported API families (`chat-completions`, `responses`, `messages`, or `generate-content`) with a `base_url`. Catalog membership does not guarantee inference access, so an HTTP 403 is reported as an access error.
- **Where the key lives.** In a single `0600` file named `opencode-console-api-key` under `ownframe/code-view` in the user config directory. It is not written to `settings.json`, the SQLite history, session files, or the workspace, and stored tool input, output, and error text has bearer and API-key patterns redacted. "Clear" in Settings deletes the file.
- **Local session history.** Sessions, messages, tool calls, approval outcomes, and turn status are stored in `agent-workbench/sessions.sqlite` beside `settings.json` (a private `0700` directory, guarded by a profile lock so one app process owns it). Saved sessions stay readable offline. Unfinished turns are marked interrupted on the next start, and calls whose outcome is uncertain are marked unknown and are never replayed automatically.
- **Direct inference.** Each turn rebuilds the request from local history and posts to the endpoint the model advertises. A stable local session ID is sent in `x-opencode-session` for routing and cache consistency only. Stop cancels the request and the stream.
- **Tool permissions.** Read, list, and search tools are limited to the session worktree and run without a prompt. `run_shell`, `write_file`, `edit_file`, `delete_file`, and `move_file` always ask. Shell approval shows the exact command, working directory, and time limit, and states that the command runs with your user's filesystem and network access: the working directory does not sandbox it. Dismissal, timeout, and cancellation count as denial, and each approval is bound to one session, turn, tool call, worktree, and argument set. Output is bounded and truncation is marked.
- **Proposals review.** An approved `write_file`, `edit_file`, `delete_file`, or `move_file` call only creates a proposal; it does not touch your checkout. Proposal bytes and review metadata are kept in private per-session directories; pending proposals and hunk decisions restore after restart. Accept rechecks the baseline, paths, symlinks, dirty buffers, and staged Git state. Deletes and renames are one whole-file Accept or Reject unit; renames also recheck both source and destination.
- **Chat panel.** The agent panel is docked on the right of the editor and resizes by dragging its grip (the width is remembered). A history dropdown switches, renames, and archives local sessions; the composer's model menu lists eligible catalog models grouped by provider and is stored per session. Inference backends sit behind a provider registry (`agent.ProviderRegistry`); OpenCode Console is the only backend registered today.
- **Context and `@` mentions.** Nothing is sent that you did not attach. Type `@` in the composer to attach the active file, the current selection, the working-tree diff, Problems, or a file by fuzzy name; each source becomes a chip you can remove, and the exact context block is previewed before send. Context actions (Explain Selection, Explain Problem, Review Changes) only fill the composer and chips. `.env`, key and credential files, ignored files, and `.git` are excluded and reported as excluded. Chips go stale when the file changes and block send until refreshed.
- **Inline edit.** From the command palette, ask for an edit of the selection (or the caret). The model runs with no tools, streams into a card, and never touches the buffer until you accept. Accept is one undoable operation and is refused if the buffer changed since the request snapshot.
- **Per-hunk review.** Agent proposals open in the existing unified and split diff views. Accept or reject each hunk, and revert an accepted one; only agent-owned lines are applied, so your own unsaved or staged changes are kept. Hunk actions never run git. Create, binary, and oversized files are handled explicitly. The agent can propose deleting (`delete_file`) or moving (`move_file`) a file; each is reviewed as one whole-file unit (Accept or Reject, no hunks), staged away from your checkout, and refused if the file changed, has unsaved or staged edits, or the rename destination exists.
- **Known limits.** Models without tool support or a supported API family are unavailable. Exactly-once side effects across crashes are not claimed.

## Versus VS Code

VS Code is a general IDE and plugin host on Electron. own-code is a single-purpose reader and review tool.

| | VS Code | own-code |
|---|---|---|
| **Runtime** | Electron shell with 15+ helper processes | One Go executable, no separate runtime to install |
| **Idle memory** | ~1,166–1,440 MB RSS across those processes | ~200 MB RSS, one process |
| **Startup work** | Background indexing over seconds | One scan up to the file budget, then it idles |
| **Account and extensions** | Account, settings sync, extension host | None. No login, no plugins |
| **Scope** | Authoring, debugging, extensions | Reading, review, diff, Markdown preview |

The VS Code figures are px0's published head-to-head measurements, included for scale. own-code's ~200 MB idle RSS was measured on this machine under Xvfb on a small workspace. The shipped binary is ~43 MB.

### Same-kernel cost: ownframe vs px0

own-code runs on ownframe, so the engine numbers below apply to it directly. Measured on one kernel with PSS on both sides, px0 v0.1.20 serving and Chrome open on its tab, sampled 40 seconds each.

| Component | ownframe | px0 v0.1.20 |
|---|---|---|
| **Window or tab renderer** | 231–257 MB whole process | 145–164 MB tab renderer |
| **px0 server** | In-process | 41–44 MB |
| **Browser process** | 0 | 142 MB |
| **GPU process** | 0 | 205 MB |
| **Zygotes and utilities** | 0 | 84 MB |
| **Total local PSS** | 231–257 MB | 621–660 MB |
| **Summed RSS, for reference** | Same as PSS | 1,071–1,104 MB, double counts shared pages |
| **Process count** | 1 | 11 |

Chrome's browser and GPU processes alone, 347 MB PSS, are larger than the entire ownframe app. For total local memory, ownframe wins by about 2.6x. For a remote or headless host, px0 is slightly ahead: its server was 24 MB idle and 41–44 MB while navigating, against 52 MB for ownframe's `-web` server on the same workspace. For the tab alone, px0's renderer is lighter, but the browser takes that back once its processes are counted. About 89 MB of the ownframe figure is WSL2 graphics driver code, so on a host with a hardware driver the gap grows, not shrinks.

## Keys

| Key | Action |
|---|---|
| **`Ctrl+P`** | Quick open |
| **`Ctrl+G`** | Go to line (`:<line>[:<col>]`) |
| **`Ctrl+Shift+O`** | Go to symbol in the active file |
| **`Ctrl+M`** | Jump to the matching bracket (`Ctrl+Shift+M` selects to it) |
| **`Ctrl+/`** | Toggle line comment while editing |
| **`Ctrl+Shift+Up` `Ctrl+Shift+Down`** | Move the line or selected lines up or down while editing |
| **`Ctrl+Shift+D`** | Duplicate the line or selected lines |
| **`Ctrl+Shift+[` `Ctrl+Shift+]`** | Fold or unfold the indent region at the caret while editing (also palette: Fold: Fold All / Unfold All; gutter chevrons toggle with a click) |
| **`Ctrl+Shift+K`** | Delete the line or selected lines |
| **`Ctrl+J`** | Join the line with the next (or the selected lines) |
| **`Tab` `Shift+Tab`** | Indent or outdent while editing |
| **`Ctrl+Left` `Ctrl+Right`** | Move the caret by word while editing (add `Shift` to select) |
| **`Ctrl+Backspace` `Ctrl+Delete`** | Delete the word before or after the caret |
| **`Ctrl+F`** | Find in the active file |
| **`Ctrl+H`** | Find and replace in the active file (`Enter` replaces next, `Ctrl+Enter` replaces all) |
| **`Ctrl+Shift+F`** | Search workspace contents |
| **`Ctrl+Shift+H`** | Search and replace across the workspace (per-file checkboxes, `Ctrl+Enter` confirms) |
| **`Alt+C` / `Alt+R` / `Alt+W`** | Match case, regular expression, whole word in the find or search bar |
| *Pointer rests ~400 ms on an identifier* | Hover card from the language server (`Esc`, scrolling, or moving away closes it; not rebindable) |
| **`Ctrl+E`** | Edit the active file |
| **`Ctrl+S`** | Save while editing |
| **`Ctrl+A`** | Select all in the edit buffer |
| **`Ctrl+C`** | Copy the edit selection |
| **`Ctrl+V`** | Paste a staged copy or clipboard file into the explorer folder |
| **`Ctrl+\`** | Split or close the second editor |
| **`Ctrl+Shift+\`** | Swap the left and right editors of a split |
| **`Ctrl+Shift+N`** | Show or hide line numbers |
| **`Ctrl+Shift+B`** | Show or hide whitespace dots |
| **`Ctrl+1` `Ctrl+2`** | Focus the left or right editor |
| **`F6`** | Cycle the focused editor pane while split |
| **`Ctrl+Tab`** | Open the recent-file switcher; repeat to cycle and release Ctrl to switch |
| **`M` or `Ctrl+Shift+V`** | Markdown preview |
| **`Z`** | Toggle soft wrap in files and diffs |
| **`Enter` `Space`** | Activate the focused control |
| **`1`** | Explorer |
| **`2`** | Source control |
| **`3`** | Details |
| **`F`** | Focus the sidebar file filter |
| **`Up` `Down`** | Scroll a row group |
| **`Page Up` `Page Down`** | Scroll a page |
| **`Home` `End`** | First or last row |
| **`R`** | Reload the open file, or refresh the diff |
| **`W`** | Close the focused pane's active tab, or the Working tree tab in Source Control |
| **`S` `U`** | Split or unified diff |
| **`N` `P`** | Next or previous hunk |
| **`Esc`** | Close Details, the toast, search, or the edit buffer |

`F12` and `Ctrl+Shift+I` belong to the window and toggle the developer dock. `Tab` moves through id bearing controls. While the palette, content search, or branch picker is open, background controls get `tabindex="-1"`, so Tab stays inside the overlay.

## Limits

- The two editor groups scroll vertically and horizontally on their own offsets, rails, and per-tab memory; click a pane or press `Ctrl+1`/`Ctrl+2` to focus it. The divider drags (arrow keys + `Home` when focused), and closing one side merges its tabs into the survivor unless dropped. The page spacer follows the taller pane.
- The split layout (open panes, focused side, divider ratio) persists per workspace in the session file; per-tab scroll offsets do not survive a restart.
- Text files over 512 KB and files with a NUL byte show a notice. A text file over 20,000 lines keeps the first 20,000. A line over 32 KB shows a notice instead of opening. Images preview up to 32 MB and 16 megapixels.
- A diff over 512 KB, 20,000 lines, or one line over 32 KB renders one notice row. A commit patch that hits its 512 KB read cap shows the same notice.
- The scan skips `.git`, `node_modules`, `vendor`, build output, and unsupported binary extensions. PNG, JPEG, GIF, and SVG files are scanned and open in the image viewer.
- Files and diff cells soft wrap by default, so there is nothing to scroll sideways. `Z` turns wrap off; the editor and diff then scroll horizontally (wheel or keyboard, per editor group, clamped to the longest line) and diff cells can also clip with an ellipsis.
- The History pane loads 20 commits, then grows the page as the rail crosses half the loaded rows, up to 500. Patches load on a background worker.
- This app targets desktop. There is no phone layout or mobile path.
- The fsnotify watcher is desktop only. `-web` keeps the manual Refresh and `R` path.
- Quick open searches file names. Paste an absolute path to open that file, even outside the workspace. `Ctrl+Shift+F` searches file contents.
- In-file replace (`Ctrl+H`) and workspace replace (`Ctrl+Shift+H`) share one matcher: literal, `Aa` case, `.*` regex (Go RE2, `$1`/`$name` in the replacement), and whole-word toggles. Invalid patterns show an inline error and disable Replace. In-file replace-all is one undo step; workspace replace-all confirms first (`Replace N in K files?`), skips binary, oversized, ignored, dirty, and unreadable files, preserves CRLF, refuses past 2000 matches, and offers one explicit Undo replace (not `Ctrl+Z`).
- The Markdown preview uses fixed rows. It is an approximation, not a browser DOM. Mermaid covers basic flowcharts and sequence diagrams, not subgraphs.
- Gutter marks and line cards cover working tree changes only. A commit patch keeps its unified or split diff view.
- Editing is a simple buffer. It has no multi cursor. Language-server support covers diagnostics, hover, and go to definition / declaration / type definition so far plus completion, references, rename, and symbols (no gutter lightbulb or `completionItem/resolve` yet); hover works in token view and edit mode in either editor group, but not in Markdown preview, diffs, or the merge view, and a token split across a soft-wrap boundary anchors the card at its row start. Dirty tabs and explorer rows carry a dot; closing one asks Save / Don't Save / Cancel. If another program changes a file you have unsaved edits in (a formatter, git, or a Windows tool writing into a WSL distro), own-code notices within about two seconds, or at save time, and asks Reload / Keep Mine / Decide Later instead of overwriting it (Compare shows the disk version and your unsaved text side by side with word and syntax highlighting, scrollable with the wheel, arrow keys and PgUp/PgDn); a touched file whose bytes are unchanged is ignored, and an unreachable WSL host never raises the prompt. Auto-save (Settings: Off, After delay with a 250–5000 ms debounce, On focus change) persists per workspace. It never writes merge results or the sample workspace, and the delay skips large files.
- Git ignored paths stay in the explorer as muted gray rows with an `IGNORED` badge. A skipped ignored directory gets one placeholder row. Expanding an ignored folder loads real children with a spinner; empty stays a placeholder with no spin loop.
- Settings (gear icon) roam in `settings.json` beside the per-workspace sessions: theme, base font (8–24px), interface zoom (50–300%), per-view editor/terminal overrides, keymap diffs, scan/search exclude globs, and desktop frame rate (`maxFps`: 60/120/144/240, -1/0 uncapped default). Precedence is session > settings > builtin for theme/zoom/font, and CLI `--fps` > settings > default (uncapped) for frame rate: a restored session overrides only the fields it stored, and every gesture writes both files. The status chip (`110% · 12px`) opens Appearance. Frame-rate changes apply on restart; the Frame tab shows FPS (presents, the FE number), TPS (hotter app rate at cap+20 when capped), MaxFPS, Present FPS, and Presents.
- `-files N` sets the scan budget (default 10000): an explicit N runs a full walk, otherwise startup opens lazily. `-fps N` sets the desktop present cap (60/120/144/240, -1/0 uncapped default; Updates run at cap+20 when capped, idle still parks, no VSync). Lazy never sets a scan budget; per-operation caps apply instead: 2000 children per folder (+ "N more…" row), Quick Open 8 rows / 750 ms disk timeout, content search 200 hits / 8 per file / 512 KB, all cancellable with Busy + Note and stale-drop. Scan excludes (`**/coverage/**`, `*.log`, trailing `/` for folders) hide files from the tree and search at walk time; search excludes plus ignored files (unless toggled) skip content search with an "N files skipped" note. Invalid globs are rejected in red and never abort a scan. Overbroad edits (over half, or all, files hidden) need a confirm.
- Keyboard shortcuts are rebindable in Settings → Keyboard (diffs only; Reset restores defaults). `F12`/`Ctrl+Shift+I` stay fixed for the developer dock. Terminal-owned chords (`Ctrl+C/V/X/Z/Y`) and single letters need a confirm; conflicts offer Swap/Replace/Cancel.

### How VS Code handles the same limits

own-code reads the root directory at startup and tokenizes only opened files (up to 512 KB / 20,000 lines / 32 KB per line), so its caps are explicit. VS Code instead defers the work.

| Area | own-code | VS Code |
|---|---|---|
| **Explorer tree** | Lazy by default: ReadDir(root) only at startup; folders load async on expand with spinner/retry, 2000 per-dir cap + "more…" row | Lazy reads: folders load only when expanded, no full tree walk at startup |
| **Quick open and search** | Streaming ripgrep from disk (respects ignores, no --no-ignore) covering unexpanded folders; caps 200 hits / 8 per file / 512 KB; loaded-only fallback notes scope | Out-of-process ripgrep streaming from disk, respecting ignores and excludes |
| **File watching** | Watches root + loaded/expanded dirs + git metadata (well under 2,000); targeted dir reloads, lazy-preserving rescan | Native recursive watchers, skipping `node_modules` and `.git/objects` |
| **Large files** | Skips files over 512 KB or 20,000 lines with a notice row | Piece Tree buffer; above roughly 20–50 MB it drops tokenization, minimap, and language features and shows plain text |

## Tests

```sh
cd /home/chinmay/ChinmayPersonalProjects/own-code
go test -p 1 ./...
```

Capture review frames:

```sh
OWNFRAME_CODE_VIEW_SCREENSHOT=1 go test -run '^TestScreenshot$' ./internal/app
```

PNGs land in `/tmp/opencode/code-view-shots/`: `explorer`, `preview`, `palette`, `changes`, `split`, `details`, `edit`, `inline-card`, `split-editor`, `commit-tip`, `search`, `scrolled`, `scrollrails`, `ignored`, and `welcome`. Nothing is added to this repo.

Made with ownframe.
