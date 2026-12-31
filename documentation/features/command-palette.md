# Command palette, git commands and settings

Palette commands, tasks, compare, encodings and Settings.

- **Command palette (`Ctrl+P`, then `>`).** Fuzzy match with highlighted characters, right-aligned keybindings that follow your rebinds, and recently used commands pinned on top.
- **Tasks.** `Task: Run Task…` lists Makefile targets, `package.json` scripts (npm, pnpm, or yarn by lockfile), `go test/build/vet ./...`, and Cargo tasks, then types the chosen command into the integrated terminal. In multi-root workspaces, hints show `Run in <dir>: <cmd>`. Only task names matching `[A-Za-z0-9_.:@-]` are offered, so a hostile Makefile cannot inject shell text.
- **Workspaces.** `Workspace: Open Workspace…`, `Workspace: Add Folder…`, `Workspace: Remove Folder…`, `Workspace: Move Folder Up…`, `Workspace: Save Workspace As…`, and `Workspace: Reopen Recent…`.
- **Tests and coverage.** `Test:` commands (`Show Test Explorer`, `Run All Tests`, `Run Test at Cursor`, `Run Package / Folder / Module / Workspace Folder of Current File`, `Rerun Failed Tests`, `Stop Test Run`, `Rediscover Tests`), `test tags <tags>` (`test tags none` clears them), and matching `Coverage:` commands (`Run … with Coverage`, `Rerun`, `Show Summary`, `Show or Hide Markers`, `Next/Previous Missed Block`, `Clear`).
- **History and undo.** `Local History: Show File Revisions`, `Local History: Deleted Files`, and `Undo History: Clear All`.
- **AI agents.** `OpenCode: Open Session Panel`, `OpenCode: New Blank Session`, and in multi-root workspaces `OpenCode: Use Folder — <name>`.
- **Git and compare.** `Stage Hunk at Cursor`, `Unstage Hunk at Cursor`, `Amend Last Commit` (reopens the commit dialog on the last message), `Create Branch…`, `Delete Branch…` (safe delete, asks first), `Stash Changes`, `Apply Stash…`, `Git: Use Repository <name>`, `Git: Follow the Focused File's Repository`, and compare commands: `>compare main feature/x`, `>compare file "left path" "right path"`, or `>compare worktree [path]`.
- **Encodings and line endings.** Files keep their encoding (UTF-8, UTF-8 BOM, UTF-16 LE/BE, Latin-1) and line ending (LF, CRLF, CR) on save; workspace replace preserves them too. Both show in the status bar, and `Encoding: Convert to …` / `End of Line: Convert to …` convert them.
- **Language server toggles.** Semantic-token colors and server folding ranges are on by default (`"lsp": {"semanticTokens": false, "foldingRanges": false}` turns them off). Inlay hints are opt-in (`LSP: Toggle Inlay Hints`, or `"lsp": {"inlayHints": true}`), drawn at the end of the line and hidden while inline blame is on.
- **Settings.** One fixed-size dialog (only tab content scrolls) with **Appearance**, **Keyboard**, **Files & Search**, **Language servers**, **AI & Agents**, **Help**, and **About** tabs. The **Keyboard** tab groups shortcuts by task and imports supported VS Code shortcuts from `keybindings.json`.

[Back to the features](../features.md)
