# own-code v0.0.5 — Master phase-wise checklist

Created 2026-12-31 · Phase 1 in progress · [Previous plan](../v0.0.4/00-master-checklist.md)

Start with crash recovery. The first acceptance test is a real process interruption with two dirty tabs, one externally modified file and zero unintended disk writes. The final scenario combines all seven features across three repositories.

## Progress

The detailed files own their checklist rows. This table rolls up those rows. Cross-phase checks below are counted separately. See each phase for test evidence and remaining verification.

| Phase | Checklist | Priority | Verified | Partial | Open |
|---|---|---|---:|---:|---:|
| 1 | [Crash recovery](01-crash-recovery.md) | Critical | 19 | 0 | 0 |
| 2 | [Local file history](02-local-file-history.md) | High | 18 | 0 | 0 |
| 3 | [Persistent undo and redo](03-persistent-undo.md) | High | 15 | 0 | 0 |
| 4 | [Large-file consistency](04-large-file-consistency.md) | High | 17 | 0 | 0 |
| 5 | [Multi-root workspaces](05-multi-root-workspaces.md) | High | 17 | 0 | 0 |
| 6 | [Integrated test explorer](06-test-explorer.md) | High | 0 | 0 | 19 |
| 7 | [Code coverage visualization](07-coverage.md) | Medium | 0 | 0 | 18 |
| | **Feature total** | | **86** | **0** | **37** |
| | Cross-phase checks | | 0 | 0 | 10 |
| | **Overall** | | **86** | **0** | **47** |

## Sequence and decisions

1. Establish file identity, snapshot ordering and save safety in phase 1. Keep the recovery store independent of ordinary session restoration so a damaged session cannot take unsaved work with it.
2. Add saved revisions in phase 2 and editing operations in phase 3. Reuse identity, storage primitives and privacy controls. Give each data set its own lifecycle.
3. Build the size fixtures early. Apply phase 4 to all three persistence features before treating the full editable range as covered.
4. Prove that two roots can open, edit and save the same relative path independently before routing every command in phase 5. Preserve single-folder behavior throughout migration.
5. Implement discovery and execution before coverage. Use Go as the first detailed adapter because the repository already exposes Go tasks. Keep runner-specific parsing outside the explorer model.

Proposed timings, quotas, data structures, menu names and test names are starting points for implementation. Record measured adjustments and reasons in the relevant phase. The focused commands are suggested test filters. Check that they actually select tests, and include any new packages in the proof.

| User action | Crash draft | Local history | Undo and redo |
|---|---|---|---|
| Type without saving | Latest completed snapshot | No new saved revision | Add or extend an edit group |
| Save successfully | Retire only the saved generation | Retain previous bytes and successful version | Keep stack and advance saved boundary |
| Save fails | Keep draft | No successful save event | Keep stack and dirty state |
| Discard explicitly | Remove selected draft | Preserve saved versions | Drop discarded branch |
| Restore an old version | Protect restored text as dirty | Keep source revision | One reversible transaction |
| External change | Preserve both and compare | Keep observed versions | Validate against exact text before replay |

## Evidence rules

Use `[ ]` for open work, `[~]` for partial work with the missing proof and `[x]` for verified work. Keep IDs stable. Append evidence to the owning row and update counts together. A test name alone is insufficient. Include the revision, actual command, observed result and relevant artifact or remaining platform gap. For a failed check record the failing assertion and reproduction.

Use repository-relative source paths. Bare Go filenames in the phase notes refer to `internal/app/` unless another package is named. Use isolated temporary workspaces, private config homes and disposable Git repositories for mutation tests. Never use personal edits as crash fixtures.

## Cross-phase acceptance

- [ ] V.01 Open three disposable roots with duplicate filenames. Edit in two panes, save one file, kill the process, restart and compare disk hashes. Recover only unsaved revisions, then undo and redo across another restart.
- [ ] V.02 Restore an old revision while an external program changes disk. Exercise autosave after delay and on focus change. Verify that comparison preserves both versions and an explicit save produces one new history entry.
- [ ] V.03 Search near EOF in an editable 4 MiB file, edit the match, request a definition, inspect the diff, recover after interruption and verify undo. Repeat over the limit and check the visible fallback.
- [ ] V.04 Run identically named tests in two roots. Navigate to the one failure, fix it, rerun failed with coverage, then modify the file. Check that the correct report becomes stale and unrelated results remain intact.
- [ ] V.05 Inject disk full, read-only config, corrupt records, interrupted writes, remote disconnect and canceled workers. Record expected and actual recovery, pending data and retry behavior. Confirm no accidental writes to another root.
- [ ] V.06 Compare cold startup, sustained typing, save latency, peak memory, storage growth, search cancellation and coverage scroll cost on the same fixtures and hardware. Record sample counts and before/after figures. Investigate regressions before closing.
- [ ] V.07 Follow [ownframe-ui](../../skills/ownframe-ui/SKILL.md) for UI work. Inspect actual screenshots at compact and normal sizes. Exercise keyboard focus, pointer targets, split panes and themes. Check for an existing app before launch. Distinguish headless, native Linux and Windows/WSL evidence.
- [ ] V.08 For HTML changes run `go generate ./internal/app` twice and verify stable generated output. Run focused tests, then the serial suite and static checks below. Report any TestSettingsThemesAndSelection failure explicitly, with its baseline and current result.
- [ ] V.09 Update [features](../../documentation/features.md), [limits](../../documentation/limits.md), [keys](../../documentation/keys.md), [architecture](../../documentation/architecture.md) and [changelog](../../CHANGELOG.md) for shipped behavior. Include storage location, retention, disable and purge, migrations, supported runners and platform limitations.
- [ ] V.10 Reconcile each checked item against production wiring and observed results. Verify upgrade from an older single-root session and preservation of newer unknown data. List unresolved issues and recalculate phase totals before marking the plan complete.

## Proposed final checks

Run from the repository root during implementation. Keep existing module replacements intact. Use Xvfb for headless runs.

```sh
gofmt -l assets.go cmd internal
go vet ./...
go mod tidy -diff
xvfb-run -a go test -p 1 -count=1 ./...
xvfb-run -a go test -p 1 -race -count=1 ./internal/app -run 'Recovery|LocalHistory|PersistentUndo|MultiRoot|TestExplorer|Coverage'
git diff --check
```

## Evidence log

| Date | Revision | Phase IDs | Environment and command | Result and artifacts | Remaining gaps |
|---|---|---|---|---|---|
| 2026-12-31 | Working tree on a3760c9 | 1.01–1.19 | Linux Xvfb, two focused batches in phase 1 | 16 recovery and 67 related top-level tests passed. Peak measured job RSS 1,011 and 703 MiB. | Full suite interrupted by machine crash. See partial rows for remaining checks. |
| 2026-12-31 | Working tree on 7f96192 | 1.01–1.19, 2.01–2.18 | Linux Xvfb, `go vet`, `internal/app` in 8 shards two at a time, other packages serial, `-race` on recovery and history tests | Two failures, both also on 7f96192: TestPanelGapsOfflineNoticeAndWorkspaceSwitchConfirmation and TestSelectionKeepsTextRunsAndCoversLineBreaks. TestShellCancelKillsProcessTree failed once in an earlier run and passed on rerun. This covers the interrupted phase 1 full run. | Partial rows in both phases. Headless only, no native window check. |
| 2026-12-31 | Working tree on 78e8d5b | 1.08, 1.14, 1.18, 2.01–2.17 | Linux Xvfb, new acceptance tests, `internal/app` in 8 shards two at a time, `-race` on recovery and history tests | Closes the partial rows; details in each row. | Headless only. No networked SSH host. |
| 2026-12-31 | Working tree on d887762 | 3.01–3.15 | Linux Xvfb, `go vet`, `internal/app` in shards two at a time, other packages serial, `-race` on undo safety, recovery and history tests | See rows. | Headless only. |
| 2026-12-31 | Tree 0f0dd4c0 plus working changes | 4.01–4.17 | Linux Xvfb, `go vet`, `internal/app` in shards two at a time, other packages serial, `-race` on persistence, LSP and search tests | See rows. | Headless only. |
| 2026-12-31 | Tree 3f6a43c1 plus working changes | 5.01–5.17 | Linux Xvfb, `go vet`, `internal/app` in shards two at a time, other packages serial, `-race` on multi-root tests | See rows. | Headless; fake language server and debugger; no real remote host. |
