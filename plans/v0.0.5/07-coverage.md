# Phase 7 — Code coverage visualization

[Master checklist](00-master-checklist.md) · Medium priority · v0.0.5

Consume phase 6 run IDs, module mappings and cancellation. Use phase 4 size and rendering fixtures.

Run Go tests with coverage, see which executable source ranges ran, and jump to the next missed block. A stale report must never appear to describe the current source.

## A. Produce and ingest profiles

- [x] 7.01 Add Run with Coverage at test, package and workspace scope. Use the same targets, environment, dirty-file choice and cancellation as the test explorer. Explain when a selected test covers only part of a package. **Evidence** TestCoveragePartialCancelAndScope.
- [x] 7.02 Allocate private, unique profile locations per run and module. Keep artifacts outside the checkout, retrieve remote results safely, and remove temporary data on success, error, cancel and stale startup cleanup. **Evidence** TestStore, TestHostCommands, TestCoveragePartialCancelAndScope, TestCoverageOverSSH (in-process SSH host; no networked host).
- [x] 7.03 Parse Go coverprofile mode headers and block coordinates, statement counts and hit counts. Handle set, count and atomic. Reject negative values, reversed ranges, overflow, unsupported modes and truncated records with actionable diagnostics. **Evidence** TestParseRejects.
- [x] 7.04 Map module import paths to actual package directories using the run's package metadata. Cover replacements, go.work, nested modules, Windows paths and duplicate basenames. Never open arbitrary paths solely because a profile names them. **Evidence** TestRealModuleAgainstCoverFunc, TestReplacedAndNestedModules, TestWindowsPathsAndAmbiguity.
- [x] 7.05 Define aggregation for identical blocks across targets. Union hits for set, combine compatible counts safely, count statements once and refuse incompatible modes, different revisions or inconsistent block layouts. **Evidence** TestMergeAndRefusals.
- [x] 7.06 Mark partial profiles after failed tests or incomplete packages. Preserve the last complete report separately. Canceled runs and older workers must never replace the latest selected result. **Evidence** TestTrackerOrderingAndStaleness, TestCoveragePartialCancelAndScope.

## B. Compute and explain coverage

- [x] 7.07 Compute covered statements divided by total instrumented statements. Weight by statement count across files and packages. Show no data for zero statements and distinguish uninstrumented files from zero coverage. **Evidence** TestWorkedProfileAndTwoRoots, TestUnresolvedAndStaleSource.
- [x] 7.08 Convert Go source byte positions to editor columns using the exact source snapshot. Handle exclusive ends at the next line, tabs, Unicode, CRLF and multiple blocks on one physical line. Keep blank and comment-only lines neutral. **Evidence** TestColumnsUnicodeTabsAndColumnOne.
- [x] 7.09 Store per-file sorted intervals and a compact line lookup. Track covered, missed, mixed and uninstrumented lines separately. Preserve counts for tooltips even when the display is binary. **Evidence** coverage package tests.
- [x] 7.10 Bind coverage to source digest, root and run. Invalidate affected results on dirty edits, external writes, history restore, branch changes and file moves. Permit reuse only when the source matches again. **Evidence** TestCoverageRunMarkersStaleAndNavigation. History restore shares the file-change path and has no test of its own.
- [x] 7.11 Show scope, run time, covered and total statements, package breakdown and partial or stale status. Add actions for rerun, show or hide markers, clear, next missed and previous missed. **Evidence** TestCoverageRunMarkersStaleAndNavigation.

## C. Render without disrupting editing

- [x] 7.12 Trace `gutter_markers.go`, `build_view.go`, `retained_patch_code.go` and `components/html/editor.html`. Keep coverage separate from Git changes, breakpoints, active debug line, diagnostic markers, line numbers and selection. **Evidence** headless screenshots with change mark, breakpoint and coverage on one line.
- [x] 7.13 Use theme tokens and non-color cues with readable labels. Keep line-number width, caret hit testing and breakpoint targets stable when toggling. Verify dark, light and high-contrast configurations where available. **Evidence** headless dark, light and high-contrast screenshots; TestCoverageHoverAfterScroll for the hover label.
- [x] 7.14 Map markers to source lines through wrapping, folding, horizontal scroll, split panes and incremental redraw. Avoid repeating hit counts on continuation rows. Suppress overlays on unrelated diff, merge and preview surfaces. **Evidence** screenshots of wrap, fold, split, horizontal scroll and zoom.
- [x] 7.15 Render only visible rows from indexed data. Measure scrolling and toggle cost on 100,000 lines. Ensure hidden coverage adds no profile parsing or process launches during ordinary typing. **Evidence** TestCoverageLargeFileScrollAndToggle.

## Worked profile

```text
mode: set
example.org/demo/`calc.go`:3.15,4.12 2 1
example.org/demo/`calc.go`:4.13,4.25 1 0
example.org/demo/`calc.go`:5.2,5.10 1 1
```

Three of four statements are covered. Line 4 is mixed. The statement percentage is 75%, independent of how many editor rows wrap.

- [x] 7.16 Build a real temporary fixture with branches. Compare file and total results with go tool cover -func for the same profile. Exercise no tests, failed tests, repeated targets, stale data and unresolved paths. **Evidence** TestRealModuleAgainstCoverFunc, TestNoTests.
- [x] 7.17 Verify the example above, a multi-byte identifier before a missed block, two roots containing `calc.go` and a block ending at column one. Confirm navigation selects the correct root and source location. **Evidence** TestCoverageTwoRootsAndNoWorkspace, TestColumnsUnicodeTabsAndColumnOne.
- [x] 7.18 Capture before and after screenshots with Git changes, breakpoint and coverage on one line. Check keyboard navigation and hover after scrolling. Document totals, scope, stale state and profile retention. **Evidence** before and after screenshots; TestCoverageHoverAfterScroll; documentation/features/coverage.md.

```sh
xvfb-run -a go test -p 1 -count=1 ./internal/app -run 'Coverage|CoverProfile|Gutter|TestExplorer'
```

---

[Previous phase](06-test-explorer.md) · [Master checklist](00-master-checklist.md)
