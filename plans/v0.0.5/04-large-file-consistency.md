# Phase 4 — Large-file consistency

[Master checklist](00-master-checklist.md) · High priority · v0.0.5

Check phases 1–3 against the full editable range. Can be developed independently once the boundary fixtures exist.

A file accepted for editing should remain searchable, diffable and eligible for language services through 4 MiB and 100,000 lines. Keep read-only viewing through 50 MiB and communicate operation-specific limits.

## A. Establish a single policy

- [x] 4.01 Inventory maxFileBytes, maxFileLines, maxEditableBytes, maxEditableLines, maxLineBytes, Big, Large, Truncated and LargeReadOnly in `workspace.go`, `dirload.go` and downstream consumers. Record actual decisions per operation before changing them. **Evidence** 2026-12-31: Decisions before and after: open unchanged (4 MiB and 100,000 lines editable, 50 MiB read-only, 32 KiB line refused); search and replace 512 KiB to 4 MiB; Quick Open disk list 512 KiB to 50 MiB; replace journal 5 MiB to 16 MiB; diff 512 KiB to 8 MiB; LSP and blame 512 KiB to 4 MiB.
- [x] 4.02 Separate file eligibility from per-request budgets for results, previews, diff pairing, IPC payloads and undo. Share the eligibility policy across app, search and SCM without introducing import cycles. **Evidence** 2026-12-31: `internal/filelimit`, used by app, search and SCM.
- [x] 4.03 Define byte accounting for on-disk, decoded and protocol sizes. Test UTF-16 and BOM inputs, LF versus CRLF, final newline counting, binary detection and the existing 32 KiB single-line guard. **Evidence** 2026-12-31: `TestLargeSearchPolicyEdges`, `TestLargeSearchEligibilityMatchesOpen`, boundary encoding tests, `TestLargeLSPEscapedAndUTF16`. Byte limits count disk bytes; line limits count decoded text.
- [x] 4.04 Audit commitEditBuffer, commitEditLine and `find.go`. Editing line 20,001 must not flip an editable document into a truncated state. Recompute metadata after save, rescan, undo and growth past the boundary. **Evidence** 2026-12-31: `TestLargeEditLine20001StaysEditable`, `TestLargeEditGrowthPastLimit`.
- [x] 4.05 Keep unrelated task scanning, AI proposal limits and symbol counts independently bounded. Record each intentional exception and its visible fallback. **Evidence** 2026-12-31: Exceptions listed in the `filelimit` package comment; `TestLargeSearchIndependentLimits`; cut task lists now show a row.

## B. Search, replacement and disk safety

- [x] 4.06 Align `internal/search/search.go`, `ripgrep.go`, app/`search_ripgrep.go`, `palette_search.go` and `workspace_search.go`. Verify lazy unopened files, loaded fallback, ignored files, cancellation and the actual rg arguments. **Evidence** 2026-12-31: `TestLargeSearchRipgrep`, `TestLargeSearchRipgrepLatin1AndExcludes`, `TestLargeSearchQuickOpenListsViewableFiles`. Ripgrep still skips UTF-16 without a byte order mark, documented.
- [x] 4.07 Put the only match at the end of a 4 MiB file. Verify exact location and navigation for literal, whole-word and regex searches with rg present and absent. Preserve result caps and distinguish truncated results from skipped files. **Evidence** 2026-12-31: `TestLargeSearchLastLineOfMaxFile`.
- [x] 4.08 Align preview and execution in `replace_task.go` and `workspace_replace.go`. Preflight undo bytes, dirty files and changed disk hashes. Avoid partial unreported writes when the journal would overflow. **Evidence** 2026-12-31: `TestLargeSearchReplace*` tests.
- [x] 4.09 Audit `external_change.go` capped reads and `autosave.go` Big checks. Hash the complete eligible file. Prove that an external change after byte 524,288 is detected before overwrite. **Evidence** 2026-12-31: `TestLargeEditExternalChangeAfter512K`. Delayed autosave still skips files over 512 KiB, a documented exception.

## C. Diff and language services

- [x] 4.10 Update `internal/scm/diff.go`, `diff_limit.go`, `compare_palette.go` and `commits.go` together. A full rewrite can produce two editable inputs plus headers. Distinguish a single-file comparison from the aggregate patch budget. **Evidence** 2026-12-31: `TestLargeDiffCompareTwoEditableFiles`, `TestLargeDiffCommitPatchIsNotTruncated`.
- [x] 4.11 Render large hunks incrementally. Bound word pairing on pathological replacements, retain correct line numbers and stage targets, and offer a clear reduced-detail mode when necessary. **Evidence** 2026-12-31: `TestLargeDiffViewRendersWindowOfFullRewrite`, `TestLargeDiffViewScrollAndStageLastLine`, `TestLargeDiffWordPairingBounds`.
- [x] 4.12 Audit `lsp_sync.go` disk and live paths plus `lsp_request.go`, `lsp_definition.go` and `lsp_refs.go`. Keep didOpen, didChange, requests and didClose consistent across size transitions. **Evidence** 2026-12-31: `TestLargeLSPEligibilityEdges`, `TestLargeLSPSizeTransitions`, `TestLargeLSPFlushKeepsIncrementalBase`.
- [x] 4.13 Exercise an instrumented server with delayed replies, escaped JSON expansion, UTF-16 columns, cancellation and unsupported capabilities. Retire stale diagnostics and explain a server-side limit without disabling editing. **Evidence** 2026-12-31: `TestLargeLSPEscapedAndUTF16`, `TestLargeLSPServerLimitExplained`, with existing cancellation, stale-reply and unsupported-method tests. Instrumented server only, no real language server.
- [x] 4.14 Measure blame, outline and formatting separately. Record supported ranges in `documentation/limits.md` and remove misleading size messages. **Evidence** 2026-12-31: Blame 68-250 ms, outline under 75 ms, gofmt 100-190 ms at the limits; limits documented and messages corrected.

## Boundary fixtures and proof

Generate files in temporary directories. Vary one dimension at a time with short regular lines and a unique last token. Keep the other dimensions safely inside their caps.

| Dimension | Exercise |
|---|---|
| Bytes | 512 KiB, 4 MiB and 50 MiB, each minus one, exact and plus one |
| Lines | 20,000 and 100,000, each minus one, exact and plus one |
| Longest line | 32 KiB minus one, exact and plus one |
| Patch | Identical, single last-line change, complete rewrite, deletion and many files |

- [x] 4.15 Assert policy decisions at every edge and record screenshots for editable, reduced diff, read-only and rejected cases. Test crossing back below a limit without reopening. **Evidence** 2026-12-31: `TestLargeBoundary*`, with screenshots. Found and fixed: wrapped read-only rows painted the last line, and the reduced-diff note opened off screen.
- [x] 4.16 Compare peak memory, time to first result, typing latency, cancellation and allocations on the same machine before and after. Include a no-match scan and repeated open/close. Check that idle memory stabilizes. **Evidence** 2026-12-31: Headless, one sample per size: open time and typing latency unchanged; a 4 MiB rewrite diff now renders at 455 ms and 487 MiB peak where it was skipped. Heap is flat over repeated open and close; a closed document stays cached.
- [x] 4.17 Re-run phase 1 recovery and phase 3 replay at the largest accepted size. Record any intentionally unsupported combinations with a visible reason. **Evidence** 2026-12-31: `TestLargeEditRecoveryAndUndoAtMaxSize`, `TestLargeEditOverUndoCapSaysWhy`.

```sh
xvfb-run -a go test -p 1 -count=1 ./internal/search ./internal/scm ./internal/lsp ./internal/app -run 'Large|Limit|Diff|Search|Replace|LSP|ExternalChange'
```

---

[Previous phase](03-persistent-undo.md) · [Master checklist](00-master-checklist.md) · [Next phase](05-multi-root-workspaces.md)
