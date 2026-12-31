# Features

own-code is a reader and reviewer first. Each page covers one area.

- [Explorer, tabs and split editor](features/explorer-and-tabs.md): The file tree, tab strip, second editor group, sidebar sections, minimap and breadcrumbs.
- [Editing](features/editing.md): In-place editing, undo, formatting, wrap, display toggles and the syntax highlighting languages.
- [Diffs and Source Control](features/diff-and-git.md): Change marks, unified and split diffs, history and branches.
- [Search and navigation](features/search-and-navigation.md): Quick open, find, replace and workspace search.
- [Markdown preview and images](features/markdown-and-images.md): Preview rendering and the image viewer.
- [Test explorer](features/test-explorer.md) and [code coverage](features/coverage.md): run Go tests, see what ran and jump to missed blocks.
- [Language servers](features/language-servers.md): Optional LSP support, defaults and configuration.
- [Command palette, git commands and settings](features/command-palette.md): Palette commands, tasks, compare, encodings and Settings.
- [Details drawer, sessions and activity](features/workbench.md): Status bar, persisted sessions, file watcher, blame and the Activity center.
- [Embedded terminal](terminal.md): session tabs, a resizable bottom panel and a shell picker.
- [Merge conflict resolver](merge-conflicts.md): conflict badges, Current/Incoming/Both/Compare actions and explicit staging.
- [OpenCode Console agent](opencode-agent.md): the agent panel, permissions and proposals review.

## Persistent undo

Undo and redo survive a restart, including caret and selections. Stacks are stored privately on this machine. Limits and privacy: [limits](limits.md#persistent-undo).

## Local file history

own-code keeps earlier saved versions of files on this machine, with or without Git. Choose **Local History…** from a tab or Explorer file, compare a version with the editor, the saved file or another version, then restore it into the editor or export it. Deleted files stay listed under **Deleted Files**. Limits and privacy: [limits](limits.md#local-file-history).

## Multi-root workspaces

Open several folders together from the palette (`Workspace: Open`, `Add Folder`, `Remove Folder`, `Save Workspace As`, `Reopen Recent`) or with `-root name.own-workspace.json`. Tabs with the same name show their folder. Search, Problems and symbols can be filtered by folder; Git, language servers, terminals, tasks and debugging run in the folder that owns the file.
