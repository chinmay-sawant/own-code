# Phase 3 — Persistent undo and redo

[Master checklist](00-master-checklist.md) · High priority · v0.0.5

Build on phase 1 snapshot generations. Coordinate restore transactions with phase 2.

After restart, Ctrl+Z and Ctrl+Y must reproduce the same text and selections as an uninterrupted editor. Saving and restarting must preserve the saved-state boundary.

## A. Define a stable record format

- [ ] 3.01 Trace editRecord.resolve in `text_edit.go` and parkUndo, restoreUndo and dropParkedUndo in `undo_history.go`. The current 24-file in-memory limit is a cache bound. Define a separate persistent limit.
- [ ] 3.02 Resolve a copy of the current open typing run against the exact captured text before serialization. Preserve grouping in the live editor. Never serialize private transient fields as a stable schema.
- [ ] 3.03 Persist versioned operations, ordered undo and redo stacks, caret, anchor, all cursors, selection orientation, current text digest, saved text digest and associated draft generation. Document offset units from internal/edit.
- [ ] 3.04 Encode deep copies of slices and replacement strings. Reject invalid ranges, excessive lengths, broken cursor sets and unknown operations before applying anything. Bound decoded memory as well as stored bytes.
- [ ] 3.05 Keep both normalized editor identity and disk provenance. Distinguish line-ending-only changes from unrelated file replacement and define which invalidates a stack.

## B. Persist and hydrate safely

- [ ] 3.06 Checkpoint on edit batches, undo, redo, fold, tab close, save, workspace switch and shutdown. Include a crash during an open typing run. Ensure a clean save retains applicable undo.
- [ ] 3.07 Bind the stack to a specific revision. Load lazily on edit entry and prefer newer in-memory data. Drop stale asynchronous results after the first new edit or workspace switch.
- [ ] 3.08 Verify both directions against scratch buffers before exposing the stack. On mismatch, keep the document and recovery draft intact, skip the bad history and explain why.
- [ ] 3.09 Invalidate or rebase on external reload, replace, rename, delete, merge, accepted agent edit and explicit discard. Audit the separate workspace replace journal and composer undo so commands remain scoped.
- [ ] 3.10 Enforce per-file and total byte budgets. Trim oldest complete groups first, preserve the contiguous operations nearest the current state, and test one operation larger than the entire allowance.
- [ ] 3.11 Provide a disable and clear action. Apply the same privacy exclusions as history. Ensure clearing a stack cannot erase an unsaved draft.

## C. Replay matrix

Use an uninterrupted instance as the reference. Run identical operations in a second instance with a restart inserted at each boundary. Compare text, dirty state, caret, anchor, all cursors and availability of both commands after every step.

| Step | Expected result |
|---|---|
| Open A, type B, save | B is clean, A is reachable |
| Type C, undo, restart | B is clean, redo reaches C |
| Redo, restart with recovered draft | C is dirty, undo reaches B |
| Undo twice | A is dirty relative to saved B |
| Edit D from A | Old redo branch disappears across restart |

- [ ] 3.12 Run the matrix with tabs, CRLF, combining characters, emoji, empty files, multi-cursor changes, grouped typing, indentation, paste, format and replace-all.
- [ ] 3.13 Open 25 or more files and revisit the first after eviction. Verify persisted recovery within quota and a predictable empty stack after deliberate pruning.
- [ ] 3.14 Inject truncated data and wrong-file records. Fuzz decoding and replay with a bounded operation count. Confirm no panics, disk writes or partial edits.
- [ ] 3.15 Benchmark startup with many closed histories and first undo in a 4 MiB buffer. Update `documentation/limits.md` with measured retention and invalidation rules.

## Focused proof

```sh
xvfb-run -a go test -p 1 -count=1 ./internal/edit ./internal/app -run 'Undo|Redo|EditRecord|Recovery|MultiCursor'
```

---

[Previous phase](02-local-file-history.md) · [Master checklist](00-master-checklist.md) · [Next phase](04-large-file-consistency.md)
