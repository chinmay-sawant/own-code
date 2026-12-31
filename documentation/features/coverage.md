# Code coverage

Run Go tests with coverage, see which statements ran and jump to the ones that did not.

## Running

- The shield button in the Tests header runs every test with coverage; **Coverage** in a selected
  test's details (or `c` on a test row) runs that item.
- `Coverage:` commands: Run All Tests / Test at Cursor / Package / Folder / Module / Workspace
  Folder of Current File with Coverage, Rerun, Show Summary, Show or Hide Markers, Next and
  Previous Missed Block, Clear, Rerun Failed Tests with Coverage.

It is a test run with `-coverprofile`: same targets, environment, unsaved-file choice and Stop
button. The confirmation shows the command; the profile path is a private temporary file.
Running a single test covers only what that test reaches, so the rest of its package shows as
missed. Without `-coverpkg`, only the packages under test are instrumented.

## Reading it

| Gutter bar | Meaning |
|---|---|
| solid | every block with code on the line ran |
| dashed | none of them ran |
| double | some ran and some did not |
| none | blank, comment, brace only or not instrumented |

The bar sits at the right edge of the line numbers, apart from the change mark and the breakpoint.
A wrapped line carries it on every visual row. Hovering the bar says Covered, Not covered or Partly
covered (plus hit counts when the profile's mode is `count` or `atomic`; a plain run is `set`,
which only records whether a block ran). Diff, merge and preview views have no markers.

`F7` and `Shift+F7` jump to the next and previous missed block, across files. Stale files are
skipped.

## Totals and scope

The summary at the bottom of the Tests view shows covered / total **statements**, not lines, with
the run's scope and start time, each package, and the active file. A package or file without
statements says "no statements", which differs from 0%. A file the run did not instrument says
"not instrumented".

**Partial** means a test failed, a package did not build or finish, a profile was missing or
unreadable, or a profiled file could not be matched to source; the reasons are listed. The last
complete run's total stays listed below a partial one.

## Stale reports

Coverage belongs to the source as it was when the run started. A file loses its markers as soon as
it has unsaved edits, and stays stale after it changes on disk (save, external write, local
history restore, branch change, move or delete) until its content matches what was covered again.
A canceled or superseded run never replaces the shown report.

## Profile retention

Profiles are written to `<user cache>/own-code/coverage/` (the host's temporary directory for
remote workspaces), outside the project, and removed as soon as the run is read, fails or is
canceled. Leftovers of a crashed process are removed at the next start (remote: older than a day,
at the next remote run). The report itself lives in memory: **Clear**, switching projects or
quitting drops it.

See also [Test explorer](test-explorer.md).

[Back to the features](../features.md)
