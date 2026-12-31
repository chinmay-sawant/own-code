# History and crash recovery

own-code keeps three separate local safeguards on this machine: crash recovery drafts for unsaved buffers, local file history for earlier saved versions, and persistent undo stacks across restarts. All three store data privately under `ownframe/code-view` in the OS user config directory.

## Crash recovery

When sessions are enabled, unsaved editor buffers are snapshotted to `<config>/ownframe/code-view/session-<hash>.json.drafts/` (`0700` dir, `0600` files). Reopening the workspace restores dirty tabs, including tabs missing from the last saved layout, and lists restored paths in a notice.

- **Autosave protection.** Autosave stays paused on each recovered file until you save or discard it. Saving a different tab does not clear that protection.
- **Timing and limits.** Snapshots run 500 ms after an edit pause and at most every 2 seconds while typing continuously. Switching projects waits up to 3 seconds to flush writes and stays in the current project if flushing fails. Each draft caps at 16 MiB of text and 256 KiB of metadata.
- **Disk conflicts.** If the file changed on disk or disappeared before recovery, review the prompt before saving:
  - **Compare** (`C`): side-by-side comparison of disk vs. unsaved text (scroll with wheel, arrow keys, or `PgUp`/`PgDn`).
  - **Recover as Copy** (`P`): writes a private UTF-8 copy named `recovered-*.txt` in the recovery directory.
  - **Discard** (`R`): drops the draft.
  - **Keep Mine** (`Enter`): keeps the draft at startup, or completes the save if triggered by manual save.
  - `Esc`: leaves comparison first, then dismisses the prompt without discarding.
- **Scope and disable.** Covers ordinary editable files and new files once they have a path; excludes the sample workspace and merge staging. External paths, remote roots, and duplicate drafts open as detached copies. Set `OWN_CODE_DISABLE_RECOVERY=1` before launch to disable capture and restore without deleting existing drafts.

## Local file history

Local file history records saved versions of workspace files in `<config>/ownframe/code-view/session-<hash>.json.history/versions.sqlite` (`0700` dir, `0600` file, `PRAGMA secure_delete=ON`), independent of Git.

- **Opening history.** Right-click a file tab or Explorer file and choose **Local History…**, or run `Local History: Show File Revisions` in the command palette (`>`). Run `Local History: Deleted Files` to browse and export files deleted through own-code.
- **Actions on a revision.**
  - **Compare with editor and restore…**: opens a comparison and replaces editor text in one undo step, restoring encoding and dominant EOL (mixed EOLs normalize). Current text is checkpointed first.
  - **Compare with saved file** or **Compare with another revision…**: side-by-side diff (up to 4 MiB and 100,000 lines per side).
  - **Export original bytes to a new file…**: writes exact bytes including BOM and mixed EOLs to a new workspace-relative filename without overwriting existing files.
- **List actions.** **Create checkpoint from disk** records disk bytes without touching unsaved edits. **Clear history for this file…** and **Clear workspace history…** require confirmation and leave crash drafts untouched.
- **Captured operations.** Saves, autosaves, checkpoints, restore-before-overwrite checkpoints, folder delete/rename, cut/paste, discard, hunk revert (and its undo/redo), stash push/apply, workspace replace, merge, and accepted agent proposals (up to 500 files per folder batch). External program edits are not captured.
- **Retention and disable.** Keeps up to **50 versions per path**, **30 days**, and **256 MiB** of unique content per workspace for text files up to **4 MiB**. Consecutive identical saves share a version; autosaves within 1 minute coalesce while keeping the version before the burst. Set `OWN_CODE_DISABLE_LOCAL_HISTORY=1` before launch to disable collection and browsing.

## Persistent undo and redo

Undo and redo stacks, carets, and multi-cursor selections survive tab switches, rescans, and restarts. Entries live in `<config>/ownframe/code-view/session-<hash>.json.undo/<sha256>.undo`.

- **Loading and writing.** Stacks hydrate lazily when you enter edit mode (buffers over 1 MiB load in the background; an early `Ctrl+Z` waits). Writes happen on leaving a file, save, undo, redo, project switch, quit, and alongside crash-recovery drafts.
- **Matching and invalidation.** A stack binds to the exact LF-normalized text, so encoding-only or EOL-only changes keep it. Discarding edits, reloads that change text, workspace replace (and its undo), merge, accepted agent edits, Git rewrites through own-code, and delete or cut-paste invalidate it. Renaming in Explorer carries it over.
- **Limits and controls.** Capped at **100 undo steps**, **8 MiB**, and **65,536 multi-cursor selections** per file, and **64 MiB** per workspace (LRU eviction). Text over **4 MiB** is not persisted. Run `Undo History: Clear All` in the palette to clear this workspace's stacks, or set `OWN_CODE_DISABLE_PERSISTENT_UNDO=1` before launch.

Full limits and privacy exclusions: [Limits](../limits.md#crash-recovery).

[Back to the features](../features.md)
