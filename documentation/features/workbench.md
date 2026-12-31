# Details drawer, sessions and activity

Status bar, activity bar, persisted sessions, debugging, file watcher, blame, and the Activity center.

- **Activity bar and drawers.** Switch between Explorer (`1`), Source Control (`2`), Details (`3`, with file outline), **Tests** (Go test explorer and coverage), **Problems**, **Terminal**, **AI Agent**, **Settings**, and **DevTools**.
- **Sessions, recovery, and undo.** Per-workspace sessions remember open tabs, split layout, wrap, zoom, and theme. Unsaved buffers and undo stacks also persist across restarts ([History and crash recovery](history-and-recovery.md)). A damaged session file is preserved beside the original as `<name>.corrupt` and the app starts fresh; a session written by a newer own-code is left untouched.
- **Status bar and inline blame.** The status bar displays encoding, line ending, zoom/font chip (opens Appearance), LSP progress, and multi-root workspace context. Inline blame (`B`) renders after source text on its final visual row, grouping contiguous lines from one commit under a single label at the top of the run while keeping per-line hover titles and click-to-open commit diffs.
- **Debugging (DAP) and Activity center.** Start or continue debugging with `F5` (`Shift+F5` stops), toggle breakpoints with `F9`, and step with `F10`/`F11`/`Shift+F11` (scoped to the active file's folder in multi-root workspaces). The desktop file watcher updates Explorer and git status automatically, and the Activity center lists recent notifications with progress and cancel controls for indexing, workspace search, and replace.

[Back to the features](../features.md)
