# Features

own-code is a reader, editor, and code reviewer. Each page covers one area.

- [Explorer, tabs and split editor](features/explorer-and-tabs.md): The file tree, tab strip, multi-pane splits, sidebar sections, minimap and breadcrumbs.
- [Editing](features/editing.md): In-place editing, multi-cursor, Large File Mode, undo, formatting, wrap, display toggles and syntax highlighting.
- [History and crash recovery](features/history-and-recovery.md): Crash recovery drafts, local file history revisions, and persistent undo across restarts.
- [Multi-root workspaces](features/multi-root-workspaces.md): Multiple folders in one window, `*.own-workspace.json` manifests, and folder-scoped tools.
- [Diffs and Source Control](features/diff-and-git.md): Change marks, unified and split diffs, diff search, history and branches.
- [Search and navigation](features/search-and-navigation.md): Quick open, find, replace, workspace search, and symbol navigation.
- [Context menus, gutter actions and tests](features/context-menus.md): the click-aware editor menu, line-number actions, and running Python, JavaScript/TypeScript and Rust tests.
- [Markdown preview and images](features/markdown-and-images.md): Preview rendering, Mermaid diagrams, and the image viewer.
- [Test explorer](features/test-explorer.md) and [code coverage](features/coverage.md): run Go tests, see what ran and jump to missed blocks.
- [Language servers](features/language-servers.md): Optional LSP support, defaults and configuration.
- [Command palette, git commands and settings](features/command-palette.md): Palette commands, tasks, compare, encodings and Settings.
- [Details drawer, sessions and activity](features/workbench.md): Status bar, persisted sessions, debugging, file watcher, blame and the Activity center.
- [Embedded terminal](terminal.md): session tabs, a resizable bottom panel and a shell picker.
- [Merge conflict resolver](merge-conflicts.md): conflict badges, Current/Incoming/Both/Compare actions and explicit staging.
- [AI providers and agents](opencode-agent.md): OpenCode Console, OpenAI Codex, Claude Code, Antigravity, subagent orchestration, permissions and proposals review.
- [MCP](mcp.md): Settings → MCP adds tool servers to the agent; `own-code mcp` serves read-only project tools to other clients.

## Crash recovery

When sessions are enabled, unsaved editor buffers are saved as private drafts and restored after a crash, with autosave paused on recovered tabs until you save or discard them. Set `OWN_CODE_DISABLE_RECOVERY=1` to disable it. See [History and crash recovery](features/history-and-recovery.md) and [limits](limits.md#crash-recovery).

## Persistent undo

Undo and redo survive a restart, including caret and selections. Stacks are stored privately on this machine. Clear them with `Undo History: Clear All` or disable with `OWN_CODE_DISABLE_PERSISTENT_UNDO=1`. See [History and crash recovery](features/history-and-recovery.md) and [limits](limits.md#persistent-undo).

## Local file history

own-code keeps earlier saved versions of files on this machine, with or without Git. Choose **Local History…** from a tab or Explorer file, compare a version with the editor, the saved file or another version, then restore it into the editor or export exact bytes. Deleted files stay listed under **Deleted Files**. See [History and crash recovery](features/history-and-recovery.md) and [limits](limits.md#local-file-history).

## Large files

Editable files, search, replace, diffs, language servers, and blame all cover up to **4 MiB** and **100,000 lines** (max **32 KiB** per line). Files from **4 MiB to 50 MiB** (or over 100,000 lines) open in read-only **Large File Mode** with plain lines and no truncation. See [Editing](features/editing.md) and [limits](limits.md).

## Multi-root workspaces

Open several folders together from the palette (`Workspace: Open Workspace…`, `Add Folder…`, `Remove Folder…`, `Move Folder Up…`, `Save Workspace As…`, `Reopen Recent…`) or with `-root name.own-workspace.json`. Tabs with the same name show their folder. Search, Problems and symbols can be filtered by folder; Git, language servers, terminals, tasks, debugging and agent access run in the folder that owns the file. See [Multi-root workspaces](features/multi-root-workspaces.md).
