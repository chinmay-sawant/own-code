# own-code v0.0.3 — Master Phase-Wise Checklist

> **Created:** 2026-11-30, moved out of [`plans/v0.0.2/`](../v0.0.2/00-master-checklist.md) when v0.0.2 was cut.
> **Status:** all boxes open.
> **Canonical ledger for v0.0.3:** this file only (do not fork status docs).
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

## Phase 1 — Architectural work (several days; each needs its own plan)

- [ ] 1.1. **Vertical split and grid layouts.** The code assumes exactly two
  groups (`tabs`/`tabs2`, the `[2]` arrays); this generalizes it. Start by
  writing down every per-group field, as was done for swap.
- [ ] 1.2. **Multi-cursor and column selection.** Touches the whole editing
  model (caret, selection, undo, LSP edits, find/replace). Plan 19.
- [ ] 1.3. **Piece-table or rope buffer** to lift the 512 KB / 20,000-line caps,
  with a read-only large-file mode above a new documented cap (about 50 MB). Gate
  on `perf_editor_bench_test.go`. Update `docs/limits.md` in the same change.
- [ ] 1.4. **Split `internal/app`** (120+ files; `app.go` 4.2k lines, `actions.go`
  3.3k) into packages (search, scm, explorer, ...), and turn the `actions.go`
  key dispatcher into per-feature handlers registered in a table (the keymap
  catalog already exists in `settings.go`). Do it in small, mechanical commits
  with no behavior change.
- [ ] 1.5. **Longer-term roadmap** (see `plans/v0.0.1/21-extensibility-and-later.md`
  for the decisions): debugger (DAP, reusing `internal/lsp/transport.go`), SSH
  remote (a headless own-code on the far side; `-web` is a head start), and a
  plugin API (WASM, only if there is real demand).

## Dependencies

- 1.3 (buffer) should start with encoding in mind; encoding landed in v0.0.2 (2.2).
- 1.1 and 1.2 both rewrite assumptions that swap (`v0.0.1/23` B5) and per-file
  wrap (B4) rely on; re-read those files first.
- 1.4 is easiest before 1.1 to 1.3, but only if it stays behavior-neutral.

## Session log

| Date | Session | Outcome |
|------|---------|---------|
| 2026-11-30 | Moved | Phase 3 of the v0.0.2 plan became Phase 1 here (3.1–3.5 → 1.1–1.5). |
