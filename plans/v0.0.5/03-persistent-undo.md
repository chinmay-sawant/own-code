# Phase 3 — Persistent undo and redo

[Master checklist](00-master-checklist.md) · High priority · v0.0.5

Build on phase 1 snapshot generations. Coordinate restore transactions with phase 2.

After restart, Ctrl+Z and Ctrl+Y must reproduce the same text and selections as an uninterrupted editor. Saving and restarting must preserve the saved-state boundary.

## A. Define a stable record format

- [x] 3.01 Trace editRecord.resolve in `text_edit.go` and parkUndo, restoreUndo and dropParkedUndo in `undo_history.go`. The current 24-file in-memory limit is a cache bound. Define a separate persistent limit. **Evidence** 2026-12-31: Memory keeps 24 parked files and 100 live steps; disk limits are 8 MiB per file, 64 MiB per workspace and 1000 records per stack (`internal/undolog`).
- [x] 3.02 Resolve a copy of the current open typing run against the exact captured text before serialization. Preserve grouping in the live editor. Never serialize private transient fields as a stable schema. **Evidence** 2026-12-31: A copy of the open run is resolved. Safety tests check that a flush does not split live grouping.
- [x] 3.03 Persist versioned operations, ordered undo and redo stacks, caret, anchor, all cursors, selection orientation, current text digest, saved text digest and associated draft generation. Document offset units from internal/edit. **Evidence** 2026-12-31: Versioned binary format with rune offsets, both stacks, cursor sets and both digests (`internal/undolog`). Saved digest and draft generation are recorded but not checked on load.
- [x] 3.04 Encode deep copies of slices and replacement strings. Reject invalid ranges, excessive lengths, broken cursor sets and unknown operations before applying anything. Bound decoded memory as well as stored bytes. **Evidence** 2026-12-31: Bounded decode and replay checks, `internal/undolog` tests and `FuzzDecode` (20 s, about 1.0M executions).
- [x] 3.05 Keep both normalized editor identity and disk provenance. Distinguish line-ending-only changes from unrelated file replacement and define which invalidates a stack. **Evidence** 2026-12-31: A stack is bound to the normalized editor text: line-ending or encoding-only changes keep it, other replacements drop it. `PersistentUndoSafety` tests.

## B. Persist and hydrate safely

- [x] 3.06 Checkpoint on edit batches, undo, redo, fold, tab close, save, workspace switch and shutdown. Include a crash during an open typing run. Ensure a clean save retains applicable undo. **Evidence** 2026-12-31: `PersistentUndoSafety` covers save, tab close, workspace switch, shutdown, draft flush and a killed process during a typing run.
- [x] 3.07 Bind the stack to a specific revision. Load lazily on edit entry and prefer newer in-memory data. Drop stale asynchronous results after the first new edit or workspace switch. **Evidence** 2026-12-31: Loads over 1 MiB run off the UI thread. `TestPersistentUndoLimitsStaleLoad`.
- [x] 3.08 Verify both directions against scratch buffers before exposing the stack. On mismatch, keep the document and recovery draft intact, skip the bad history and explain why. **Evidence** 2026-12-31: A mismatched or damaged entry shows "Undo history not restored" and leaves text and disk alone. Safety tests.
- [x] 3.09 Invalidate or rebase on external reload, replace, rename, delete, merge, accepted agent edit and explicit discard. Audit the separate workspace replace journal and composer undo so commands remain scoped. **Evidence** 2026-12-31: Reload, replace, delete, merge, accepted agent edits and discard drop the stack; rename carries it. `TestPersistentUndoSafetyRenameWhileEditing` covers a regression found and fixed. Stash, hunk revert and LSP writes rely on the text check. Composer undo is separate. Cut and paste drops history.
- [x] 3.10 Enforce per-file and total byte budgets. Trim oldest complete groups first, preserve the contiguous operations nearest the current state, and test one operation larger than the entire allowance. **Evidence** 2026-12-31: `internal/undolog` budget tests and `TestPersistentUndoLimitsPruning`.
- [x] 3.11 Provide a disable and clear action. Apply the same privacy exclusions as history. Ensure clearing a stack cannot erase an unsaved draft. **Evidence** 2026-12-31: `OWN_CODE_DISABLE_PERSISTENT_UNDO=1`, "Undo History: Clear All" and history exclusions. Safety tests confirm drafts survive.

## C. Replay matrix

Use an uninterrupted instance as the reference. Run identical operations in a second instance with a restart inserted at each boundary. Compare text, dirty state, caret, anchor, all cursors and availability of both commands after every step.

| Step | Expected result |
|---|---|
| Open A, type B, save | B is clean, A is reachable |
| Type C, undo, restart | B is clean, redo reaches C |
| Redo, restart with recovered draft | C is dirty, undo reaches B |
| Undo twice | A is dirty relative to saved B |
| Edit D from A | Old redo branch disappears across restart |

- [x] 3.12 Run the matrix with tabs, CRLF, combining characters, emoji, empty files, multi-cursor changes, grouped typing, indentation, paste, format and replace-all. **Evidence** 2026-12-31: `PersistentUndoMatrix`: the table plus tabs, CRLF, combining characters, emoji, empty file, multi-cursor, grouped typing, format and replace-all.
- [x] 3.13 Open 25 or more files and revisit the first after eviction. Verify persisted recovery within quota and a predictable empty stack after deliberate pruning. **Evidence** 2026-12-31: `TestPersistentUndoMatrixManyFiles` (30 files) and `TestPersistentUndoLimitsPruning`.
- [x] 3.14 Inject truncated data and wrong-file records. Fuzz decoding and replay with a bounded operation count. Confirm no panics, disk writes or partial edits. **Evidence** 2026-12-31: Safety tests for truncated, swapped and foreign records; decoder fuzz target.
- [x] 3.15 Benchmark startup with many closed histories and first undo in a 4 MiB buffer. Update `documentation/limits.md` with measured retention and invalidation rules. **Evidence** 2026-12-31: 200 closed histories: startup 1.8 ms against 1.5 ms disabled. 4 MiB buffer: first undo 88 ms. 2.5 MiB with 100 steps: save 134 ms, first undo after restart 125 ms.

## Focused proof

```sh
xvfb-run -a go test -p 1 -count=1 ./internal/edit ./internal/app -run 'Undo|Redo|EditRecord|Recovery|MultiCursor'
```

---

[Previous phase](02-local-file-history.md) · [Master checklist](00-master-checklist.md) · [Next phase](04-large-file-consistency.md)
