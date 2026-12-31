# Multi-root workspaces

Open several folders in one own-code window using a workspace manifest (`*.own-workspace.json`) or the command palette.

## Opening and managing folders

Launch a saved workspace from the command line:

```sh
own-code -root name.own-workspace.json
```

Or manage folders from the command palette (`Ctrl+P`, then `>`):

- `Workspace: Open Workspace…`
- `Workspace: Add Folder…`
- `Workspace: Remove Folder…` (does not delete files or stop running terminals or tasks)
- `Workspace: Move Folder Up…` (reorders folders in the Explorer and manifest)
- `Workspace: Save Workspace As…`
- `Workspace: Reopen Recent…`

The manifest (`version: 1`) stores folder IDs, names, and paths (relative to the manifest directory where portable, or `ssh://`). It holds no sessions, history, or credentials. Sessions are keyed by the manifest path, while crash drafts, local file history, and persistent undo stay in each folder's own private store. Converting a single folder into a multi-root workspace reopens it, restarts language servers, and cancels running agent turns.

## Explorer, tabs, and filters

- **Explorer and tabs.** Each folder appears as a root row in the Explorer tree. Tabs that share a filename display their owning folder name to tell them apart. Breadcrumbs and window titles include folder ownership.
- **Folder filter.** **Workspace Search**, **Workspace Symbols**, and the **Problems** panel each have a folder filter button that cycles `All folders` and each root in manifest order. Search, Quick Open, and Symbols divide result budgets across roots in manifest order.
- **Path ownership.** If folders are nested, the deepest folder owns a path. Duplicate folders show as unavailable.

## Per-folder tools and permissions

- **Git.** One repository is active at a time. It follows the focused file unless pinned with `Git: Use Repository <name>` (unpin with `Git: Follow the Focused File's Repository`). The pinned choice resets on restart.
- **Language servers, terminals, tasks, and debugging.** Each runs in the folder that owns the active file. Task palette entries show `Run in <dir>: <cmd>`.
- **AI agents.** In a multi-root workspace, the agent has no folder access until you grant one with `OpenCode: Use Folder — <name>`. Granting a folder includes nested workspace folders inside it. Stop any active turn before switching folders.

See [Limits](../limits.md#multi-root-workspaces) for remote-folder and search notes.

[Back to the features](../features.md)
