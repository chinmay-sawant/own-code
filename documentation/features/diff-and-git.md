# Diffs and Source Control

Change marks, unified and split diffs, diff search, history, branches, and merge conflicts.

- **Change marks and inline line cards.** Working-tree changes appear as gutter marks beside line numbers, with a bottom bar to step through changed files. Press `Ctrl+I` on a line to open its inline diff/blame card, attach lines to the AI chat, click **Explain**, or start a new chat about those lines.
- **Unified and split diffs.** Switch between split (`S`) and unified (`U`) diffs with word-level emphasis, hunk stepping (`N`/`P`), hunk staging (`Shift+S`), and per-block revert (undo/redo with `Ctrl+Z`/`Ctrl+Y` when not editing; reverts are also recorded in [local file history](history-and-recovery.md#local-file-history)). Press `Ctrl+F` to search inside a Source Control diff (`Enter` next, `Shift+Enter` previous). Changed-on-disk and history comparisons highlight both changed words and syntax.
- **Large diffs.** Single-file diffs cover up to **8 MiB** and **200,000 lines** (so two max-size editable files fit). Above **512 KiB** or **20,000 lines**, diffs switch to reduced detail (no word highlights, syntax colors on visible rows only). Cached commit patches cap at **32 MiB** total.
- **Source Control, history, and multi-root repos.** View the working tree alongside a paged commit history lane graph, switch or inspect branches without changing checkout, and resolve unmerged paths in the [merge conflict resolver](../merge-conflicts.md). Inline blame (`B`) groups contiguous runs from the same commit under one label at the top of the run. In multi-root workspaces, one repository is active at a time (following the focused file, or pinned via `Git: Use Repository <name>`).

[Back to the features](../features.md)
