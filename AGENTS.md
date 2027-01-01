# AGENTS.md

Guidance for coding agents working in this repository. Humans: see `README.md`, `documentation/` and
`CONTRIBUTING.md`.

## UI work: read the skill first

Anything that touches `components/html`, `components/css`, layout, clipping, scrolling or what is
drawn on screen: follow **`skills/ownframe-ui/SKILL.md`**. (Claude Code reads the identical copy at
`.claude/skills/ownframe-ui/SKILL.md`.) It is the single source for:

- which CSS is supported (the blinkless compatibility matrix) and how to keep a current copy in
  `~/.own-code/docs/` (ask the user before downloading),
- building the HTML/CSS from supported styles only,
- debugging with dev mode: `/debug/frame.png` screenshots and the `/debug/ops/all` display-list dump.

Implementation notes: `documentation/ui-rendering-and-debugging.md`.

## Testing on low RAM (all agents: Claude, Codex, Antigravity)

This machine is low on RAM.

- **Do not run `make test`, `go test ./...` or a whole `./internal/app` run** by default.
- **Run only the tests for what you changed**, picked by package and `-run` name, serially, with
  capped memory and CPU:

  ```sh
  GOMAXPROCS=4 GOMEMLIMIT=2GiB xvfb-run -a \
    go test -p 1 -parallel 2 -run '^(TestYourChange|TestAnother)$' ./internal/app
  ```

  Drop `xvfb-run -a` when a display is available.
- If `make test` really has to run, run it the same optimised way, and say why first:
  `GOMAXPROCS=4 GOMEMLIMIT=2GiB GOFLAGS='-p=1' make test`.
- In your report, name the tests you ran and say that the rest were not run.

## Rules in short

- Use only CSS that the compatibility matrix lists as implemented. Unsupported CSS is ignored
  silently.
- Do not start a second copy of the app if the user already has it running.
- Look at a screenshot before you call a UI change done.
- Testing: follow **Testing on low RAM** below. `TestSettingsThemesAndSelection` was already failing
  before the UI work; if you run it and it fails, report it, do not hide it.
- Editing an HTML template needs `go generate ./internal/app`.
- Do not remove the `replace` lines in `go.mod` or merge dependency branches to `master` unless asked.
