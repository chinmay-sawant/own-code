# Phase 2 — Local file history

[Master checklist](00-master-checklist.md) · High priority · v0.0.5

Reuse phase 1 file identity and private storage conventions. Keep history retention separate from crash drafts.

Recover a saved version in a directory with no Git repository, inspect the diff and restore into a dirty editor before writing.

## A. Define the version boundary

- [x] 2.01 Trace `workspace_write.go`, `unsaved.go`, `edit_ops.go`, `format_save.go`, `replace_task.go`, `workspace_replace.go`, `explorer_ops.go` and `merge.go`. Inventory callers that bypass the standard writer, including accepted agent proposals. **Evidence** Captured: manual save, autosave, format-on-save, replace and replace undo, merge, agent hunk and proposals, LSP rename and code-action edits, delete, rename, cut/paste, discard, hunk revert with its undo and redo, stash push and apply. New, duplicated and pasted files have no earlier bytes and are recorded from their first save. External tools and the terminal are not observed.
- [x] 2.02 Capture the exact pre-write bytes before the first overwrite, then record successful revisions with timestamp, sequence, source, path, encoding, EOL and digest. A failed write cannot appear as a successful save. Evidence 2026-12-31: `TestLocalHistoryExclusionsAndFailedWrite`, `TestLocalHistoryRestoreUndo`.
- [x] 2.03 Cover manual save, autosave, formatting, replace, explicit delete, rename and merge result. Label external changes only when the prior version was observed. Document that edits between observations cannot be reconstructed. **Evidence** `TestLocalHistoryReplaceFormatMergeCapture`, `TestLocalHistoryFolderCapture`, `TestLocalHistoryStashApply`, `TestLocalHistoryDeletedExport`.
- [x] 2.04 Keep history independent of pending recovery and undo retention. Define behavior for disabled history, excluded paths, generated files, binary content, oversized files, secret-bearing files and remote roots before collecting bytes. **Evidence** `TestLocalHistoryExclusionsAndFailedWrite`, `TestLocalHistoryContentExclusions` (generated, binary, oversized), `TestRecoveryDisconnectedRemote` (no remote history).

## B. Build bounded storage

- [x] 2.05 Store immutable content and a per-root revision index outside the checkout. Keep identical content once within the retention scope. Preserve ordering when timestamps tie or the clock moves backward. Evidence 2026-12-31: `internal/localhistory` retention and lifecycle tests.
- [x] 2.06 Use atomic index updates and validate content hashes on read. Test interrupted insert, interrupted pruning, missing content, invalid indexes and concurrent readers. Do not delete shared content until its final reference disappears. **Evidence** `TestRollbackAndCorruption`, `TestReaders`, `TestDamagedStore` (replaced and missing content, abandoned insert, invalid database).
- [x] 2.07 Start with proposed limits of 50 revisions per file, 30 days and 256 MiB per workspace. Measure storage after repeated format-on-save. Expose usage, effective limits, per-file purge and workspace purge. Evidence 2026-12-31: Limits, usage and both purges are wired. 20 repeated format writes: 31 B of content, 32 KiB database.
- [x] 2.08 Coalesce consecutive identical saves. Keep distinct manual checkpoints. Bound autosave churn while preserving the last version before an editing burst and the latest committed state. Evidence 2026-12-31: `TestLifecycle`, `TestRetentionOfRepeats`.
- [x] 2.09 Associate renames with provenance. Recreating a deleted filename must not silently attach the old file's undo stack. Provide a deleted-files view even when no explorer entry remains. Evidence 2026-12-31: Deletion ends a file lifetime; rename moves the current one. `TestLifecycle`, `TestLocalHistoryDeletedExport`, `TestLocalHistoryFolderCapture`.
- [x] 2.10 Define a visible response to full storage. Never claim a checkpoint exists when the capture failed. Keep ordinary save available and require a clear choice before continuing a destructive restore without a checkpoint. **Evidence** Failed capture shows a toast and save continues. A restore first records the current text; if that fails it asks before continuing. `TestLocalHistoryRestoreWithoutCheckpoint`.

## C. Browse, compare and restore

- [x] 2.11 Add a file context action and palette command. List newest first with event source, local time, size and relative path. Support empty, loading, unavailable, expired and corrupt states. **Evidence** Tab menu, explorer menu and palette; empty, unavailable, expired and damaged messages. Adjustment: no loading state, because a 50-revision list opened in 24 ms.
- [x] 2.12 Compare revision to disk, revision to current unsaved text and two revisions using `compare_palette.go` and the diff renderer. Make the left and right versions explicit. Cancel stale reads when selection changes. **Evidence** Editor, disk and two-revision comparisons with labelled sides. `TestLocalHistoryWorkedScenario`. Adjustment: reads are synchronous, so there is no stale read to cancel.
- [x] 2.13 Restore through one editor transaction with undo support. Preserve existing unsaved work by offering comparison or a separate copy first. Never write through the preview action. Evidence 2026-12-31: Comparison first, one undo step covering text, encoding and line ending. `TestLocalHistoryRestoreUndo`, `TestLocalHistoryFormatCancelAndFocus`.
- [x] 2.14 Recheck the current file generation on confirmation. For deleted files require an explicit destination, reject collisions and resolve writes through the owning workspace. Preserve exact bytes when exporting an old revision. Evidence 2026-12-31: `TestLocalHistoryStalePreview`, `TestLocalHistoryDeletedExport`.
- [x] 2.15 Allow keyboard navigation, focus return and cancellation while loading. Check narrow panes, long paths, light and dark themes, and multi-byte text. **Evidence** Keyboard and cancel return tested. Headless screenshots at minimum size: light and dark, long path, multi-byte text (`TestLocalHistoryKeyboard`, `TestLocalHistoryViews`). No loading cancel (see 2.11). No native window check.

## Worked history

Start with a Latin-1 CRLF file containing café. Save B, autosave C twice, rename the file and delete it. Open history without Git, compare A with C and export A.

- [x] 2.16 Verify the export matches the initial bytes, repeated C has no duplicate content, and rename and delete remain understandable. Restore B over an unsaved D only after preserving D. Undo once to D. **Evidence** `TestLocalHistoryWorkedScenario` with `TestLocalHistoryDeletedExport`.
- [x] 2.17 Simulate quota eviction while another file shares A, reopen after restart, then purge one file. Verify no orphaned index entries and no impact on phase 1 drafts. **Evidence** `TestLocalHistoryEvictionAndDrafts`.
- [x] 2.18 Record before and after storage sizes and save latency. Document actual retention, recovery of deleted files and the difference between local history and a backup. Evidence 2026-12-31: Format write mean 1.2 ms. Folder operations first took 2.9 s (rename) and 1.2 s (delete) for 500 files; one commit per group brought them to 0.23 s and 0.08 s, against under 5 ms without history. Limits documented.

## Focused proof

```sh
xvfb-run -a go test -p 1 -count=1 ./internal/app -run 'LocalHistory|WorkspaceWrite|WorkspaceReplace|Save|Merge'
```

---

[Previous phase](01-crash-recovery.md) · [Master checklist](00-master-checklist.md) · [Next phase](03-persistent-undo.md)
