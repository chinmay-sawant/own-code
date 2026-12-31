# Phase 6 — Integrated test explorer

[Master checklist](00-master-checklist.md) · High priority · v0.0.5

Use phase 5 root routing. Start with a Go adapter and keep the result model usable by other runners.

Discover tests without executing them, run a single test or scope, follow failure locations and rerun only failures. Existing Make, npm, Cargo and Go palette tasks in `palette_tasks.go` must keep working.

## A. Discovery and identity

- [x] 6.01 Define separate discovery, execution and result types. Key a test by root, module, package import path, variant and full runtime name. Keep source positions and last-run status separate from identity. **Evidence** TestDiscoverKindsAndSignatures, TestRunWorkedExample.
- [x] 6.02 Discover Go modules and go.work membership without double listing nested roots. Honor active build constraints, platform, file suffixes, external test packages, vendor and exclusions. Report incomplete packages instead of hiding them. **Evidence** TestDiscoverConstraintsExclusionsAndBroken, TestDiscoverModulesWorkAndNestedRoots, TestDiscoverOverSSH (in-process host), TestRunModuleOutsideGoWork.
- [x] 6.03 Parse eligible Go test files with go/parser and go/ast. Verify signatures for Test functions and classify benchmarks, fuzz targets and runnable examples. Keep TestMain out of the runnable list. **Evidence** TestDiscoverKindsAndSignatures.
- [x] 6.04 Separate static parent discovery from dynamic subtests. Learn table-driven names from runtime events. Avoid executing package initialization, arbitrary project tasks or TestMain merely by expanding the tree. **Evidence** TestDiscoverKindsAndSignatures, TestEventsFixtures.
- [x] 6.05 Refresh affected packages on save, rename, delete, build configuration and root changes. Debounce watcher bursts, allow manual rediscovery and reject stale results by generation. **Evidence** TestDiscovererRefresh, TestExplorerFollowsWorkspaceChanges.

## B. Execute and stream results

- [x] 6.06 Add actions for test, package, folder, module, root and workspace. Show target, working directory and selected build flags before launch. Offer Save and Run, Run Saved Version or Cancel when relevant buffers are dirty. **Evidence** TestPlanScopes, TestExplorerDirtyBuffers, TestExplorerTwoModuleFailure, TestExplorerMultiRoot.
- [x] 6.07 Construct an argument vector without shell interpolation. Anchor and escape each component of a Go subtest pattern. Recognize that matching a child executes its parent. Show the actual expanded scope when exact targeting is unavailable. **Evidence** TestRunWorkedExample, TestArgsFlags.
- [x] 6.08 Use go test -json -p 1 -count=1 for fresh results. Run from the owning module, preserve environment and build tags and route remote commands through supported host execution. Provide an explicit unsupported state for missing toolchains. **Evidence** TestRunWorkedExample, TestRunOverSSH, TestRunUnsupportedWithoutToolchain.
- [x] 6.09 Parse interleaved package and test events incrementally. Preserve output order per test, elapsed times, skips, pauses, resumes, panics, build errors and package-level failures. Handle malformed records, large lines, nonzero exit without a terminal event and cancellation. **Evidence** TestEventsFixtures, TestEventsMalformedHugeAndMissingTerminal, TestRunPanic.
- [x] 6.10 Bound retained output, show truncation and keep failure locations accessible. Cancel the process tree, drain pipes and wait for exit. Ignore late events from canceled or superseded runs. **Evidence** TestEventsBoundedOutput, TestRunCancelKillsProcessTreeAndSupersede.
- [x] 6.11 Snapshot the failed IDs for Rerun Failed. Group by package without broadening the filter into unintended test combinations. Deduplicate parent failures caused only by children. Explain removed or renamed tests and package build failures. **Evidence** TestRunWorkedExample.

## C. Explorer interactions

- [x] 6.12 Integrate a Tests view with sidebar.html or details.html, `palette_commands.go` and existing activity reporting. Show hierarchy, status glyphs and text, counts, elapsed time, filter, refresh, stop and rerun controls. **Evidence** TestExplorer app tests and headless screenshots.
- [x] 6.13 Keep focus stable during event bursts. Add keyboard expand, collapse, run and jump-to-source. Preserve expanded nodes and filters per workspace. Distinguish never run, running, passed, failed, skipped, canceled and stale. **Evidence** TestExplorerKeysFilterAndState.
- [x] 6.14 Resolve file:line and file:line:column from package output, including paths with spaces, Windows drives and remote paths. Reuse `terminal_links.go` where appropriate. Offer the test declaration when no failure position exists. **Evidence** TestLocations, TestExplorerTwoModuleFailure, TestExplorerRunOutcomes (run with Go 1.23 and 1.26).
- [x] 6.15 Provide a result summary with separate package errors and test counts. Define leaf counting so a failed subtest and its failed parent cannot appear as two independent regressions. **Evidence** TestEventsFixtures, TestRunWorkedExample.
- [x] 6.16 Expose a run ID, immutable target set, source revision and artifact ownership to phase 7. A normal run must remain independent of coverage availability. **Evidence** TestRunWorkedExample, TestArgsFlags.

## Worked failure

In two modules define TestParse with subtests valid and bad+input. Fail only the latter in module B. A targeted command in B should resemble the following, with arguments passed directly.

```sh
go test -json -p 1 -count=1 -run '^TestParse$/^bad[+]input$' ./parser
```

- [x] 6.17 Verify the output opens the failing assertion in B, rerun excludes A and valid, and fixing B clears the failure. Repeat with skipped tests, compile error, panic, canceled long test and an empty package. **Evidence** TestExplorerTwoModuleFailure, TestExplorerRunOutcomes.
- [x] 6.18 Replay captured event fixtures with deterministic ordering and run real temporary Go modules. Assert zero discovery-time test side effects and no surviving child after cancellation. **Evidence** TestEventsFixtures, TestDiscoverKindsAndSignatures, TestRunCancelKillsProcessTreeAndSupersede.
- [x] 6.19 Inspect a large collapsed tree, a selected failure and an empty state at compact and normal widths. Document supported adapters, flags, dirty-file behavior and rerun scope. **Evidence** headless screenshots at 1100x700 and 1500x900; documentation/features/test-explorer.md.

```sh
xvfb-run -a go test -p 1 -count=1 ./internal/app -run 'TestExplorer|TestDiscovery|TestRun|RerunFailed|TerminalLink'
```

---

[Previous phase](05-multi-root-workspaces.md) · [Master checklist](00-master-checklist.md) · [Next phase](07-coverage.md)
