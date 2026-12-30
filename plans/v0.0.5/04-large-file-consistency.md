# Phase 4 — Large-file consistency

[Master checklist](00-master-checklist.md) · High priority · v0.0.5

Check phases 1–3 against the full editable range. Can be developed independently once the boundary fixtures exist.

A file accepted for editing should remain searchable, diffable and eligible for language services through 4 MiB and 100,000 lines. Keep read-only viewing through 50 MiB and communicate operation-specific limits.

## A. Establish a single policy

- [ ] 4.01 Inventory maxFileBytes, maxFileLines, maxEditableBytes, maxEditableLines, maxLineBytes, Big, Large, Truncated and LargeReadOnly in `workspace.go`, `dirload.go` and downstream consumers. Record actual decisions per operation before changing them.
- [ ] 4.02 Separate file eligibility from per-request budgets for results, previews, diff pairing, IPC payloads and undo. Share the eligibility policy across app, search and SCM without introducing import cycles.
- [ ] 4.03 Define byte accounting for on-disk, decoded and protocol sizes. Test UTF-16 and BOM inputs, LF versus CRLF, final newline counting, binary detection and the existing 32 KiB single-line guard.
- [ ] 4.04 Audit commitEditBuffer, commitEditLine and `find.go`. Editing line 20,001 must not flip an editable document into a truncated state. Recompute metadata after save, rescan, undo and growth past the boundary.
- [ ] 4.05 Keep unrelated task scanning, AI proposal limits and symbol counts independently bounded. Record each intentional exception and its visible fallback.

## B. Search, replacement and disk safety

- [ ] 4.06 Align `internal/search/search.go`, `ripgrep.go`, app/`search_ripgrep.go`, `palette_search.go` and `workspace_search.go`. Verify lazy unopened files, loaded fallback, ignored files, cancellation and the actual rg arguments.
- [ ] 4.07 Put the only match at the end of a 4 MiB file. Verify exact location and navigation for literal, whole-word and regex searches with rg present and absent. Preserve result caps and distinguish truncated results from skipped files.
- [ ] 4.08 Align preview and execution in `replace_task.go` and `workspace_replace.go`. Preflight undo bytes, dirty files and changed disk hashes. Avoid partial unreported writes when the journal would overflow.
- [ ] 4.09 Audit `external_change.go` capped reads and `autosave.go` Big checks. Hash the complete eligible file. Prove that an external change after byte 524,288 is detected before overwrite.

## C. Diff and language services

- [ ] 4.10 Update `internal/scm/diff.go`, `diff_limit.go`, `compare_palette.go` and `commits.go` together. A full rewrite can produce two editable inputs plus headers. Distinguish a single-file comparison from the aggregate patch budget.
- [ ] 4.11 Render large hunks incrementally. Bound word pairing on pathological replacements, retain correct line numbers and stage targets, and offer a clear reduced-detail mode when necessary.
- [ ] 4.12 Audit `lsp_sync.go` disk and live paths plus `lsp_request.go`, `lsp_definition.go` and `lsp_refs.go`. Keep didOpen, didChange, requests and didClose consistent across size transitions.
- [ ] 4.13 Exercise an instrumented server with delayed replies, escaped JSON expansion, UTF-16 columns, cancellation and unsupported capabilities. Retire stale diagnostics and explain a server-side limit without disabling editing.
- [ ] 4.14 Measure blame, outline and formatting separately. Record supported ranges in `documentation/limits.md` and remove misleading size messages.

## Boundary fixtures and proof

Generate files in temporary directories. Vary one dimension at a time with short regular lines and a unique last token. Keep the other dimensions safely inside their caps.

| Dimension | Exercise |
|---|---|
| Bytes | 512 KiB, 4 MiB and 50 MiB, each minus one, exact and plus one |
| Lines | 20,000 and 100,000, each minus one, exact and plus one |
| Longest line | 32 KiB minus one, exact and plus one |
| Patch | Identical, single last-line change, complete rewrite, deletion and many files |

- [ ] 4.15 Assert policy decisions at every edge and record screenshots for editable, reduced diff, read-only and rejected cases. Test crossing back below a limit without reopening.
- [ ] 4.16 Compare peak memory, time to first result, typing latency, cancellation and allocations on the same machine before and after. Include a no-match scan and repeated open/close. Check that idle memory stabilizes.
- [ ] 4.17 Re-run phase 1 recovery and phase 3 replay at the largest accepted size. Record any intentionally unsupported combinations with a visible reason.

```sh
xvfb-run -a go test -p 1 -count=1 ./internal/search ./internal/scm ./internal/lsp ./internal/app -run 'Large|Limit|Diff|Search|Replace|LSP|ExternalChange'
```

---

[Previous phase](03-persistent-undo.md) · [Master checklist](00-master-checklist.md) · [Next phase](05-multi-root-workspaces.md)
