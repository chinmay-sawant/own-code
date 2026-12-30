# Phase 2 — Local file history

[Master checklist](00-master-checklist.md) · High priority · v0.0.5

Reuse phase 1 file identity and private storage conventions. Keep history retention separate from crash drafts.

Recover a saved version in a directory with no Git repository, inspect the diff and restore into a dirty editor before writing.

## A. Define the version boundary

- [ ] 2.01 Trace `workspace_write.go`, `unsaved.go`, `edit_ops.go`, `format_save.go`, `replace_task.go`, `workspace_replace.go`, `explorer_ops.go` and `merge.go`. Inventory callers that bypass the standard writer, including accepted agent proposals.
- [ ] 2.02 Capture the exact pre-write bytes before the first overwrite, then record successful revisions with timestamp, sequence, source, path, encoding, EOL and digest. A failed write cannot appear as a successful save.
- [ ] 2.03 Cover manual save, autosave, formatting, replace, explicit delete, rename and merge result. Label external changes only when the prior version was observed. Document that edits between observations cannot be reconstructed.
- [ ] 2.04 Keep history independent of pending recovery and undo retention. Define behavior for disabled history, excluded paths, generated files, binary content, oversized files, secret-bearing files and remote roots before collecting bytes.

## B. Build bounded storage

- [ ] 2.05 Store immutable content and a per-root revision index outside the checkout. Keep identical content once within the retention scope. Preserve ordering when timestamps tie or the clock moves backward.
- [ ] 2.06 Use atomic index updates and validate content hashes on read. Test interrupted insert, interrupted pruning, missing content, invalid indexes and concurrent readers. Do not delete shared content until its final reference disappears.
- [ ] 2.07 Start with proposed limits of 50 revisions per file, 30 days and 256 MiB per workspace. Measure storage after repeated format-on-save. Expose usage, effective limits, per-file purge and workspace purge.
- [ ] 2.08 Coalesce consecutive identical saves. Keep distinct manual checkpoints. Bound autosave churn while preserving the last version before an editing burst and the latest committed state.
- [ ] 2.09 Associate renames with provenance. Recreating a deleted filename must not silently attach the old file's undo stack. Provide a deleted-files view even when no explorer entry remains.
- [ ] 2.10 Define a visible response to full storage. Never claim a checkpoint exists when the capture failed. Keep ordinary save available and require a clear choice before continuing a destructive restore without a checkpoint.

## C. Browse, compare and restore

- [ ] 2.11 Add a file context action and palette command. List newest first with event source, local time, size and relative path. Support empty, loading, unavailable, expired and corrupt states.
- [ ] 2.12 Compare revision to disk, revision to current unsaved text and two revisions using `compare_palette.go` and the diff renderer. Make the left and right versions explicit. Cancel stale reads when selection changes.
- [ ] 2.13 Restore through one editor transaction with undo support. Preserve existing unsaved work by offering comparison or a separate copy first. Never write through the preview action.
- [ ] 2.14 Recheck the current file generation on confirmation. For deleted files require an explicit destination, reject collisions and resolve writes through the owning workspace. Preserve exact bytes when exporting an old revision.
- [ ] 2.15 Allow keyboard navigation, focus return and cancellation while loading. Check narrow panes, long paths, light and dark themes, and multi-byte text.

## Worked history

Start with a Latin-1 CRLF file containing café. Save B, autosave C twice, rename the file and delete it. Open history without Git, compare A with C and export A.

- [ ] 2.16 Verify the export matches the initial bytes, repeated C has no duplicate content, and rename and delete remain understandable. Restore B over an unsaved D only after preserving D. Undo once to D.
- [ ] 2.17 Simulate quota eviction while another file shares A, reopen after restart, then purge one file. Verify no orphaned index entries and no impact on phase 1 drafts.
- [ ] 2.18 Record before and after storage sizes and save latency. Document actual retention, recovery of deleted files and the difference between local history and a backup.

## Focused proof

```sh
xvfb-run -a go test -p 1 -count=1 ./internal/app -run 'LocalHistory|WorkspaceWrite|WorkspaceReplace|Save|Merge'
```

---

[Previous phase](01-crash-recovery.md) · [Master checklist](00-master-checklist.md) · [Next phase](03-persistent-undo.md)
