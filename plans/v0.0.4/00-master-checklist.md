# own-code v0.0.4 — Master Phase-Wise Checklist

> **Created:** 2026-11-30, moved out of [`plans/v0.0.2/`](../v0.0.2/00-master-checklist.md) when v0.0.2 was cut.
> **Status:** in progress (1.1 partial, 1.2 complete; 1.3–1.4 open).
> **Canonical ledger for v0.0.4:** this file only (do not fork status docs).
> **Earlier work:** [`plans/v0.0.2/`](../v0.0.2/00-master-checklist.md), [`plans/v0.0.1/`](../v0.0.1/).

## Rules

1. **Evidence per box.** Tick a box only after the code or command behind it was
   checked in the same change; put the evidence on the row. `[~]` is partial with
   the reason; `[ ]` is not done.
2. **Proof commands.** `xvfb-run -a go test -p 1 ./...`, `go vet ./...`,
   `gofmt -l assets.go cmd internal`, `go mod tidy -diff`. Tests run serially.
3. **UI.** Follow `skills/ownframe-ui/SKILL.md`: use only CSS the blinkless
   compatibility matrix lists as implemented, look at a screenshot before calling
   a UI change done, and say what was verified headless only.
4. **Templates.** Run `go generate ./internal/app` after any change under
   `components/html`, and check that `view_render_gen.go` does not change on a
   second run.
5. **Keys.** Every new default chord is checked against the docs/keys.md table
   and the `Tab`/`F12` accessibility contract, and is a rebindable catalog entry.
6. **Documented limits are load-bearing.** Changing a limit needs an edit to `docs/limits.md` in
   the same change.
7. **Do not** remove the `replace` lines in `go.mod`, or merge dependency
   branches to `master`, unless asked.
8. **Windows and WSL.** Anything that reads or writes files goes through
   `internal/remote`; test it with the in-process host where possible, and mark
   what could only be checked on Linux.

## Phase 1 — v0.0.4 gates

- [~] 1.1. Full proof suite recorded on the final commit (note: v0.0.2 and v0.0.3 shipped without this pass) (partial: `xvfb-run -a go test -count=1 -p 1 ./...` passed all 18/18 packages, `make lint` reported `0 issues`, `gofmt`, `go mod tidy -diff`, and `go generate ./internal/app` all passed on `feature/002-cleanup`; final release tag/commit gate still pending).
- [x] 1.2. `docs/keys.md` and `docs/limits.md` reviewed against the code; CHANGELOG entry for
  every shipped item (`CHANGELOG.md` `[Unreleased]` updated for PR #19, PR #20, and dependency pin updates).
- [ ] 1.3. Manual smoke pass and screenshot review on the real window, on
  Windows against a WSL distro as well as on Linux.
- [ ] 1.4. Release build and installer verification, as in `v0.0.1/24` phase G.

## Session log

| Date | Session | Outcome |
|------|---------|---------|
| 2026-11-30 | Moved | Phase 4 gates of the v0.0.2 plan became Phase 1 here (4.1–4.4 → 1.1–1.4). |
| 2026-12-17 | Parallel pass | Ran 5 parallel subagents (LSP semantic tokens on tabs + `completionItem/resolve`, minimap narrowing + drag + breadcrumb tests, overlay/find/terminal redraw optimizations, dirty tab/CRLF undo preservation + CSS tokens + light icon contrast, docs/changelog audit) and verified full serial suite + `go vet` + `gofmt` + `go mod tidy -diff` on working tree. |
| 2026-12-18 | Reliability/Perf/DAP | Fixed `internal/terminal` PTY process-group kill race (`10/10` + `-race`), profiled `perf-redraw-cost.md` open items, added `internal/dap` DAP client + Delve test, and verified `18/18` packages pass uncached (`xvfb-run -a go test -count=1 -p 1 ./...`) plus `make lint` (`0 issues`). |
| 2026-12-18 | DAP UI / SSH / Perf | Added `#debug-panel` + `dap_debug.go` session controller, `ssh://` remote host transport in `internal/remote`, keyboard scroll patching, and 2 MiB incremental typing (`16.27 ms/op`, `8.05 MB/op`); `18/18` packages pass uncached and `make lint` reports `0 issues`. |
