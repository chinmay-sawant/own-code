# 24 — Next phase for v0.0.1 (Tier 1)

> **Created:** 2026-11-30, after `23-next-steps.md` phases A and B were finished.
> **Scope:** the quickest items that are left, plus the release and the checks
> that only the owner's machine can do. Everything bigger lives in
> [`plans/v0.0.2/00-master-checklist.md`](../v0.0.2/00-master-checklist.md).
> **Rules (same as `23`):** a box is ticked only after the code or command
> behind it was checked in the same change, with the evidence on the row. `[~]`
> is partial with the reason; `[ ]` is not done.
> **UI work:** follow `skills/ownframe-ui/SKILL.md` (CSS from the compatibility
> matrix, a screenshot before calling it done). **Templates:** run
> `go generate ./internal/app` after any change under `components/html`, and
> check that `view_render_gen.go` does not drift on a second run.
> **Proof:** `xvfb-run -a go test -p 1 ./...`, `go vet ./...`,
> `gofmt -l assets.go cmd internal`, `go mod tidy -diff`.

## Phase F — Small code items (one commit each)

- [x] F1. Settings-panel switches for the toggles that are palette-only today:
  line numbers, whitespace, wrap for this file, and format on save through the
  language server. Each is one entry in the settings UI, wired to the same
  setters the palette commands use (`toggleLineNumbers`, `toggleWhitespace`,
  `toggleWrapThisFile`, `toggleLSPFormatOnSave`). Needs a template change, so
  regenerate and screenshot.
  *Done:* line numbers, whitespace and wrap-this-file are in Appearance ("Editor display"; wrap is disabled with no file open), format on save is in Language servers. Proof: `TestSettingsPanelDisplaySwitches`, headless screenshot checked, `go generate` stable on a second run, full `go test -p 1 ./...` and `go vet` clean.
- [x] F2. Keyboard shortcuts for the actions that have none: Swap Editors and the
  display toggles. Catalog entries in `settings.go` so they are rebindable; check
  every default chord against the README Keys table and the `Tab`/`F12`
  accessibility contract; add the rows to the README Keys table; tests.
  *Done:* `Ctrl+Shift+\` swap editors, `Ctrl+Shift+N` line numbers, `Ctrl+Shift+B` whitespace; all in the catalog (rebindable), shown in the palette and the Help tab, in the README table. Checked against every `Ctrl`/`Alt` chord in the code (`TestKeymapDefaultChordsAreUnique`); none uses `Tab` or `F12`. `Ctrl+Shift+\` used to split like `Ctrl+\` (that branch ignores Shift); it now swaps. Wrap-this-file and format-on-save got no chord. Not tried on a real Windows window (H2).
- [x] F3. "Match OS light/dark" theme mode, and a theme preview in Settings
  (plan 18, Accessibility and ergonomics).
  *Done:* Appearance has Fixed / Match OS light/dark; each theme row shows a mini code preview in its own colors. ownframe has no system-scheme API, so `theme_os.go` asks the platform (Windows registry, `defaults` on macOS, gsettings on Linux, `reg.exe` under WSL) every 5 s off the UI loop. Clicking a theme with the mode on fills the light or dark slot for its kind. Settings `themeMode`/`themeLight`/`themeDark`. Tests stub the probe (`TestMatchOSThemeFollowsTheSystem`); headless screenshot checked. The real probes were not run against a changing OS setting (macOS and Windows not available here).
- [x] F4. Sticky scroll for Markdown headings (plan 18, Editor surface; sticky
  scroll exists, see `15-sticky-scroll.md`).

## Phase G — Release (mostly outside the code)

- [x] G1. Tag and publish `v0.0.1`. *Done 2026-11-30:* PR #16 merged to `master` (`6846b28`), annotated tag `v0.0.1` there; the `release` workflow published https://github.com/chinmay-sawant/own-code/releases/tag/v0.0.1. First the dependencies had to be published (the build used `replace ../ownframe` and unpublished pseudo-versions): blinkless `v0.1.13`, ownframe `v0.0.12` (release notes in the ownframe repo), then own-code pinned both.
- [x] G2. Verify the six release builds (Linux, macOS, Windows; amd64 and arm64)
  and the `SHA256SUMS` asset after the tag workflow finishes.
  *Verified:* all six build jobs and `publish` succeeded; the release has the six binaries and `SHA256SUMS`; downloaded into a clean directory, `sha256sum -c` says OK for all six; `file` shows ELF x86-64, Mach-O arm64 and PE32+ Aarch64 as expected. The binaries were not run.
- [~] G3. Verify the `install.bat` flow: it installs a checksum-verified release
  and does not replace an existing binary on failure. (Master checklist 11.3.)
  *Partial:* the release assets and `SHA256SUMS` it downloads now exist, and the script reads correctly (stages the download, checks the sum, keeps the old binary on failure). It needs a Windows machine to run (H-phase).
- [x] G4. Record whether `Config.Render` and `Config.CullWindow` apply to this
  app (master checklist 11.3, last row).
  *Recorded 2026-11-30:* `Config.Render` already applies: `internal/app/app.go` sets `Render: renderAppPage`, the ownframegen-compiled zero-reflection renderer over all templates. `Config.CullWindow` does not apply and stays off: the editor, preview and diff panes already slice their rows themselves (`windowSliceForGroup`, `windowSliceReserve`, a page spacer for scroll height), so culling the display list on top would add a second window to keep in step with the first, for rows that are already few.

## Phase H — Checks that need the owner's machine

These could not be run in the sessions that built the features (they ran on
Linux, headless).

- [ ] H1. **Windows running against a WSL2 distro:** edit a file in own-code,
  change the same file from a WSL shell, and confirm the changed-on-disk prompt
  appears within about two seconds, that Reload / Keep Mine / Compare behave,
  and that a save cannot overwrite the newer file. (`external_change.go`; the
  stamp-and-hash probe goes through `internal/remote`, tested in-process only.)
- [ ] H2. Same setup: confirm `Ctrl+Tab`, `Ctrl+Left/Right/Backspace/Delete` and
  `Ctrl+Shift+...` chords actually reach the app from the Windows window and are
  not taken by the OS or the window.
- [ ] H3. Manual smoke pass: `go run ./cmd/own-code -root ./testdata/sample`;
  open, edit, save, replace, goto, split, swap, preview, session restore,
  lazy expand. (Master checklist 11.1.)
- [ ] H4. Full screenshot review of the real window, including the changed-on-disk
  prompt and Compare, the whitespace view, line numbers off, per-file wrap in a
  split, and a hung-server format on save. (Master checklist 11.1.)

## Moved to v0.0.2

Everything from `23-next-steps.md` Phases C and E, and the Tier 2 to Tier 4 items
listed in the sizing, now live in
[`plans/v0.0.2/00-master-checklist.md`](../v0.0.2/00-master-checklist.md).
