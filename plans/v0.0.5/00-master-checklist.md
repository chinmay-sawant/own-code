# own-code v0.0.5 — Master phase-wise checklist

Created 2026-12-31 · Phases 1–7 verified, two cross-phase checks partial · [Previous plan](../v0.0.4/00-master-checklist.md)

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
| 6 | [Integrated test explorer](06-test-explorer.md) | High | 19 | 0 | 0 |
| 7 | [Code coverage visualization](07-coverage.md) | Medium | 18 | 0 | 0 |
| | **Feature total** | | **123** | **0** | **0** |
| | Cross-phase checks | | 8 | 2 | 0 |
| | **Overall** | | **131** | **2** | **0** |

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

- [x] V.01 Open three disposable roots with duplicate filenames. Edit in two panes, save one file, kill the process, restart and compare disk hashes. Recover only unsaved revisions, then undo and redo across another restart. **Evidence** TestV005KillRecoverUndoAcrossRestarts.
- [x] V.02 Restore an old revision while an external program changes disk. Exercise autosave after delay and on focus change. Verify that comparison preserves both versions and an explicit save produces one new history entry. **Evidence** TestV005RestoreDuringExternalChange. A change made before the preview is opened is shown as the current text and saved to history before the restore.
- [x] V.03 Search near EOF in an editable 4 MiB file, edit the match, request a definition, inspect the diff, recover after interruption and verify undo. Repeat over the limit and check the visible fallback. **Evidence** TestV005LargeFileJourney.
- [x] V.04 Run identically named tests in two roots. Navigate to the one failure, fix it, rerun failed with coverage, then modify the file. Check that the correct report becomes stale and unrelated results remain intact. **Evidence** TestCoverageAcceptTwoRootsFixRerunAndStale.
- [x] V.05 Inject disk full, read-only config, corrupt records, interrupted writes, remote disconnect and canceled workers. Record expected and actual recovery, pending data and retry behavior. Confirm no accidental writes to another root. **Evidence** TestV005FaultInjection (read-only config, corrupt records), TestV005DiskFull (file size limit standing in for a full disk), TestRecoveryInterruptedPublication, TestRecoveryDisconnectedRemote, TestCoveragePartialCancelAndScope.
- [x] V.06 Compare cold startup, sustained typing, save latency, peak memory, storage growth, search cancellation and coverage scroll cost on the same fixtures and hardware. Record sample counts and before/after figures. Investigate regressions before closing. **Evidence** Figures in the V.06 table below.
- [~] V.07 Follow [ownframe-ui](../../skills/ownframe-ui/SKILL.md) for UI work. Inspect actual screenshots at compact and normal sizes. Exercise keyboard focus, pointer targets, split panes and themes. Check for an existing app before launch. Distinguish headless, native Linux and Windows/WSL evidence. **Evidence** Headless screenshots at compact and normal sizes. Native WSLg window: launch, test discovery and one palette command by keyboard. Missing: pointer targets, split panes, themes and coverage markers in the native window; Windows.
- [x] V.08 For HTML changes run `go generate ./internal/app` twice and verify stable generated output. Run focused tests, then the serial suite and static checks below. Report any TestSettingsThemesAndSelection failure explicitly, with its baseline and current result. **Evidence** See the 2027-01-01 evidence log row.
- [x] V.09 Update [features](../../documentation/features.md), [limits](../../documentation/limits.md), [keys](../../documentation/keys.md), [architecture](../../documentation/architecture.md) and [changelog](../../CHANGELOG.md) for shipped behavior. Include storage location, retention, disable and purge, migrations, supported runners and platform limitations. **Evidence** Changelog, limits, architecture, keys, features and both feature guides updated.
- [~] V.10 Reconcile each checked item against production wiring and observed results. Verify upgrade from an older single-root session and preservation of newer unknown data. List unresolved issues and recalculate phase totals before marking the plan complete. **Evidence** Upgrade and newer data: TestV005UpgradeAndNewerData, TestNewerSessionVersionIsLeftAlone. Every test name cited in these plans exists, and the sharded run passed apart from the two known failures. Missing: a row by row review of production wiring.

### V.06 measurements

`OWN_CODE_V006=1`, `TestV006Measure`, same fixtures and machine (WSL2, Xvfb), a3760c9 (before v0.0.5) against the working tree. 401 files; the edited file is 500 KiB. Two runs each.

| Measure | Samples | Before | After |
|---|---:|---|---|
| Cold startup, median | 10 | 26–41 ms | 26–32 ms |
| Keystroke to frame, median | 300 | 17–20 ms | 16–18 ms |
| Save, median | 20 | 15–16 ms | 27–36 ms |
| Search cancel, median | 20 | 68–93 µs | 69–95 µs |
| Peak memory | 1 | 192–193 MiB | 203 MiB |
| Storage after 300 keys and 20 saves | 1 | 0 | 10.3 MiB |

Save cost and storage come from local history keeping each saved version: with it disabled, save is 17–19 ms and storage 0; with history, persistent undo and recovery disabled, 13–15 ms. Accepted as the cost of phase 2 (limits: 50 versions per path, 256 MiB). Coverage scrolling on 100,000 lines, new in this version: 30–34 ms without markers, 26–29 ms with.

## Unresolved

- No native Windows, real SSH or WSL host run. Remote checks use an in-process SSH host.
- Native window checks are limited to what V.07 lists.
- Production wiring was not reviewed row by row (V.10).
- `remote.WalkDir` joins SSH paths with `filepath.Join`; walking below the top level of an SSH root likely fails.
- `gotoLine` can misplace the column on tab-indented lines in a file not yet in edit mode.
- Two tests fail as before this version: TestPanelGapsOfflineNoticeAndWorkspaceSwitchConfirmation and TestSelectionKeepsTextRunsAndCoversLineBreaks.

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
| 2027-01-01 | Working tree on 5f95600 | 6.01–6.19, 7.01–7.18, V.04, V.08 | Linux Xvfb, `go vet`, `go generate` twice, `go mod tidy -diff`, testexplorer and coverage packages, `internal/app` in 16 sequential shards | 13 shards passed. TestPanelGapsOfflineNoticeAndWorkspaceSwitchConfirmation and TestSelectionKeepsTextRunsAndCoversLineBreaks fail as logged before. The DAP live test failed only when the test binary ran with system Go 1.23 and passes under `go test`. An explorer compile-error path bug under Go 1.23 was fixed and its tests rerun. | Headless only. No real SSH, WSL or Windows run. |
| 2027-01-01 | Working tree on 5f95600 | 7.02, 7.13, 7.18, V.01–V.07, V.10 | Linux Xvfb, `go vet`, `go generate` twice, `go mod tidy -diff`, testexplorer and coverage packages, all 1540 `internal/app` tests in 16 shards four at a time; one native WSLg launch | 14 shards passed; the other two hold the two known failures. TestSettingsThemesAndSelection passes. The native launch showed that a test command given during first discovery was dropped; it now runs when discovery finishes. | See Unresolved. |
