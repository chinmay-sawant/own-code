# Development

Running the tests, capturing screenshots, building the site, and other developer notes.

```sh
go test -p 1 ./...
```

Capture review frames:

```sh
OWNFRAME_CODE_VIEW_SCREENSHOT=1 go test -run '^TestScreenshot$' ./internal/app
```

PNGs land in `/tmp/opencode/code-view-shots/`: `explorer`, `preview`, `palette`, `changes`, `split`, `details`, `edit`, `inline-card`, `split-editor`, `commit-tip`, `search`, `scrolled`, `scrollrails`, `ignored`, and `welcome`. Nothing is added to this repo.

Build the GitHub Pages site from `frontend/` into the repo-root `docs/` directory:

```sh
cd frontend && npm run build
```

Written documentation lives in `documentation/`; `docs/` holds only the built site output.

More: [architecture](architecture.md), [UI rendering and debugging](ui-rendering-and-debugging.md), [animation budget](animation-budget.md).
