# Test explorer

The flask button in the activity bar (or **Test: Show Test Explorer**) lists the workspace's tests.
The view supports Go only; see [tests outside Go](context-menus.md#tests-outside-go) for running other languages from the editor. Discovery reads and parses `*_test.go` files; it runs nothing.
Subtest names appear after the first run.

## Keys

With a test row focused: ↑ ↓ PgUp PgDn Home End move, → ← expand and collapse, Space folds,
`r` runs, `c` runs with coverage, `o` jumps to the first failure or the declaration, Enter folds
(on a selected test without subtests it jumps).

## Commands

`Test:` Run All Tests, Run Test at Cursor, Run Package / Folder / Module / Workspace Folder of
Current File, Rerun Failed Tests, Stop Test Run, Rediscover Tests. Type `test tags <tags>` in the
command palette to set Go build tags (`test tags none` clears them).

## What runs

Every run shows the working directory and command first:
`go test -json -p 1 -count=1 [-tags …] [-run …] [-bench …] <packages>`, from the owning module,
with the app's environment (including `GOFLAGS`). Fuzz targets run their seed corpus only.

**Unsaved files.** If a module about to run has unsaved files, choose Save and Run, Run Saved
Version or Cancel.

**Rerun Failed** runs only the failed tests, per package. A package that failed without a failed
test (a build error or a panic outside a test) is run again. Matching a subtest also runs its
parent.

## Freshness

Saves, explorer renames and deletes, and watched filesystem changes refresh discovery. A changed
Go file marks its module's earlier results stale. The watcher only sees folders that have been
opened in the explorer; opening the Tests view or **Rediscover** reads everything again.

Expanded rows, the filter, build tags and whether the view is open are kept with the workspace
session. Results are not kept across restarts.

## Coverage

See [Code coverage](coverage.md).

[Back to the features](../features.md)
