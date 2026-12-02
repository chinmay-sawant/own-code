# perf: patch retained v0.0.2 UI updates in place

Suggested title: `perf: patch retained v0.0.2 UI updates in place`

## Summary

Reduce full-page redraws during editor scrolling and related UI updates by patching rendered elements in place. This PR also updates ownframe to the released `v0.0.13` module version.

## Why

The recorded profiling report identifies page style resolution and layout as the main scroll cost. On the Windows DirectX 11 setup in that report, the file-row patch reduced wheel-scroll redraws from 90–95 to 28–30 over 10 seconds, and average frame time from 5.0–5.5 ms to 4.0–4.1 ms.

## Changes

### App and backend

- Patch file rows, scrollbar thumb, and changed-files navigator during eligible pure-scroll updates, with full redraw fallback when the rendered state cannot be safely patched.
- Add retained updates for sticky content, breadcrumbs, minimap, diff scrolling, and the command palette.
- Pin `github.com/chinmay-sawant/ownframe` to `v0.0.13` and update its module checksums.

### UI and components

- Share the code-row template between regular rendering and retained patches so both paths use the same markup.
- Preserve the existing rendered UI while avoiding full-page redraws on eligible updates.

### Docs and fixtures

- Add the redraw-cost profiling report and regression tests for retained-patch output and fallback conditions.

## Impact

| Area | Impact | Notes |
|---|---|---|
| Editor and diff | Extended | In-place updates for eligible scrolling and retained content |
| Source Control | None | No Source Control workflow changes |
| Terminal | None | No terminal workflow changes |
| Keys and focus | None | No key or focus behavior changes |
| Platform support | None | No platform-specific code changes |
| Build and dependencies | Changed | OwnFrame pin moves to `v0.0.13` |
| Docs | Changed | Adds the redraw-cost profiling report |

## Screenshots or recordings

Not applicable; the intended change is rendering performance with unchanged appearance.

## Test plan

- [ ] `xvfb-run -a go test -p 1 ./...` (not run in this turn; CI will run it)
- [ ] `go build ./cmd/own-code` (not run in this turn; CI will run it)
- [x] `git diff --check`
- [ ] Manual UI check at the default window size and the 840x700 minimum
- [ ] Keyboard path check: Tab order, Esc, focus return, and no trapped focus
- [ ] Screenshots checked in light and dark themes when colors changed (no color changes in this PR)
- [ ] Terminal and merge workflow checks (these areas are unchanged)
- [ ] Windows pipe fallback and WSL path checks (these areas are unchanged)
- [ ] External file change and unsaved edit checks (these paths are unchanged)

## Related issues

No related issue identified.

## Behavior and security checks

- [x] Git writes still require an explicit user action; this PR does not add automatic Git writes.
- [x] Terminal commands still start from explicit terminal actions; workspace files are not executed automatically.
- [x] Terminal subprocess and pipe lifecycle is unchanged.
- [x] Workspace path handling is unchanged.
- [x] No runtime dependency on Chromium, a browser, or a network service is added.
- [x] No secrets, tokens, private paths, or user data are added.
- [x] Existing editor and Source Control workflows are unchanged; this PR changes redraw paths and updates OwnFrame.

## Breaking changes

None.

## Checklist

- [x] Regression tests added or updated for retained patch behavior; they are pending CI in this PR.
- [x] No README or user guide update is needed for this internal performance change.
- [x] No new UI strings.
- [x] No screenshots are needed because the rendered appearance is intended to remain the same.
- [x] No release binaries or vendored changes.
- [x] `git diff --check` is clean.
