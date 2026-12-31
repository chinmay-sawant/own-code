# Phase 5 — Multi-root workspaces

[Master checklist](00-master-checklist.md) · High priority · v0.0.5

Apply phase 1 identity consistently to all existing state. Establish the root routing used by phases 6 and 7.

Open own-code, OwnFrame and Blinkless together. Keep three go.mod tabs distinct, run commands against the intended checkout and reopen the same layout after restart.

## A. Identity and persistence

- [x] 5.01 Inventory every single-root assumption in `workspace.go`, `project_switch.go`, `app_session.go`, `session.go`, `watch.go`, `editor_group.go` and consumers of a.ws, docs, dirty and diskBase. Classify state as window, workspace, root, file or pane specific. **Evidence** 2026-12-31: Inventory table in `documentation/architecture.md`, "Multi-root workspaces".
- [x] 5.02 Define a versioned workspace manifest with stable root IDs, ordered folders, display names and paths relative to the manifest where portable. Separate shared folder definitions from private sessions, credentials, history and machine settings. **Evidence** 2026-12-31: `internal/multiroot` tests; `TestMultiRootAddReorderSaveAsKeepsTabs`, `TestMultiRootMissingAndNewerPreserved`.
- [x] 5.03 Resolve canonical roots through the owning filesystem. Include host identity, normalize separators and respect case sensitivity. Detect duplicate aliases, symlinks and nested roots. Use longest matching root for absolute paths and an explicit root for writes. **Evidence** 2026-12-31: `internal/multiroot/multiroot_test.go` (symlinks, separators, SSH identity, duplicates, nesting, longest match). Windows and macOS case folding untested.
- [x] 5.04 Preserve the single-folder launch path and old session format. Migrate existing drafts, history and undo without copying private data into the project. Preserve unknown newer versions and handle missing roots independently. **Evidence** 2026-12-31: `TestMultiRootPrivateStoresFollowFolder`, `TestMultiRootMissingAndNewerPreserved`. Remote folders have no undo or history.

Suggested Go shape for review

```go
type RootID string
type FileRef struct {
    Root RootID
    Path string // validated slash-relative path within Root
}
```

Use a comparable FileRef as a map key. Resolve it through the root registry at the I/O boundary. Keep the display label out of persistence keys.

## B. Lifecycle and navigation

- [x] 5.05 Add Open Workspace, Add Folder, Remove Folder, Save Workspace As and Reopen Recent. Preserve existing tabs on add and reorder. Removing a folder changes membership only. **Evidence** 2026-12-31: `TestMultiRootAddReorderSaveAsKeepsTabs`. Palette only.
- [x] 5.06 Guard removal with Save, Discard and Cancel for affected dirty documents. A failed save keeps the root attached. Cancel pending workers and detach watchers only after the decision succeeds. **Evidence** 2026-12-31: `TestMultiRootRemoveGuard`. Running terminals in a removed folder are not stopped.
- [x] 5.07 Show expandable root sections, root-qualified duplicate names, breadcrumbs, quick-open results and recent entries. Persist expansion, active root, split panes, focus and per-root settings. **Evidence** 2026-12-31: `TestMultiRootExplorerLabels`, `TestMultiRootAcceptCrash` (expansion), `TestMultiRootAcceptPanesAndRemote`, screenshots. Active root follows the focused file; `.editorconfig` is the only per-folder setting.
- [x] 5.08 Route tab close, navigation history, explorer rename, copy, drag, delete and external absolute paths through FileRef. Define cross-root copy and move failure handling before enabling destructive operations. **Evidence** 2026-12-31: `TestMultiRootExplorerOps`, `TestMultiRootCrossRootMove`, `TestMultiRootIdentityTabsAndHistory`, pane-three rename in `TestMultiRootAcceptPanesAndRemote`.
- [x] 5.09 Scope watchers, lazy loaders, generation checks and caches per root. An unavailable WSL or SSH host must allow access to local folders. Retry reconnect without duplicating tabs or listeners. **Evidence** 2026-12-31: `TestMultiRootUnavailableRetry`, `TestMultiRootWatchAndRescan`, unreachable SSH folder in `TestMultiRootAcceptPanesAndRemote`. A slow host delays opening; no real remote host tested.

## C. Route every command

- [x] 5.10 Aggregate search, symbols and Problems with root filters, fair result limits and deterministic ordering. Qualify replace previews and undo journals by root. Verify one unavailable root produces an explicit partial result. **Evidence** 2026-12-31: `TestMultiRootSearchNarrowReplaceUndo`, `TestMultiRootSearchFairShare`, `TestMultiRootQuickOpenAndSymbols`.
- [x] 5.11 Bind Git status, branch, stage, commit, history, blame and merge to repository identity. Show the destination before mutations. Cover nested repositories and worktrees sharing a Git directory. **Evidence** 2026-12-31: `TestMultiRootScm*` (8 tests, including nested repository and worktree).
- [x] 5.12 Route LSP by server capabilities and root. Exercise workspaceFolders changes and independent servers. Keep diagnostics, edits and definition navigation mapped to the original URI owner. **Evidence** 2026-12-31: `TestMultiRootLSPIndependentServers`, `TestMultiRootLSPSharedServerFolders`. Fake servers only.
- [x] 5.13 Bind terminal, tasks, DAP, tests and coverage to an explicit working directory. A focus change during execution must not redirect a running command or its output. **Evidence** 2026-12-31: `TestMultiRootTerminalAndTasksStayInTheirFolder`, `TestMultiRootDebugBindsProgramFolder`. Tests and coverage views arrive in phases 6 and 7.
- [x] 5.14 Preserve agent approvals and worktree restrictions per root. Adding a folder must not silently grant tools access to it. Verify proposal paths and dirty-file guards with duplicate relative names. **Evidence** 2026-12-31: `TestMultiRootAgentNeedsFolderGrant`, `TestMultiRootAgentProposalsAndDirtyGuards`. A grant includes folders nested inside it; no real agent run.

## Three-repository acceptance

Use disposable fixtures named own-code, ownframe and blinkless, each with go.mod and the same relative test filename. Include a fourth nested module and a disconnected remote fixture.

- [x] 5.15 Edit all three go.mod files, save one and crash. Recover only the other two. Rename one root label, reorder folders and verify stacks, histories and focus still follow the original files. **Evidence** 2026-12-31: `TestMultiRootAcceptCrash` (killed process, relabel and reorder), `TestMultiRootPrivateStoresFollowFolder` (history).
- [x] 5.16 Search across roots, narrow to one, replace there and undo. Stage one change and inspect all three Git indexes. Remove a dirty root, cancel once, then complete removal and reconnect. **Evidence** 2026-12-31: `TestMultiRootSearchNarrowReplaceUndo`, `TestMultiRootScmStageOneInspectAllIndexes`, `TestMultiRootRemoveGuard` (cancel, remove, reconnect).
- [x] 5.17 Inspect duplicate-tab and disconnected-root screenshots. Measure startup and watcher counts before and after ten add/remove cycles. Document manifest portability, root precedence and remote limitations. **Evidence** 2026-12-31: Screenshots inspected; ten remove/re-add cycles kept 4 watches and 6 goroutines, startup 6.8 to 8.2 ms on a tiny fixture. Limits documented.

```sh
xvfb-run -a go test -p 1 -count=1 ./internal/app ./internal/remote -run 'MultiRoot|Workspace|ProjectSwitch|Session|Watch|Remote'
```

---

[Previous phase](04-large-file-consistency.md) · [Master checklist](00-master-checklist.md) · [Next phase](06-test-explorer.md)
