# Getting started

How to run own-code from a checkout, its command-line flags, and how it opens a workspace.

## Layout

The entry point is `cmd/own-code/main.go`. App code lives in `internal/app/` (app core) alongside focused internal packages including `internal/edit/` (text buffer and selection), `internal/agent/`, `internal/subagent/`, and `internal/opencode/` (AI providers and orchestration), `internal/multiroot/` (multi-root workspaces), `internal/localhistory/` and `internal/undolog/` (history and persistent undo), `internal/testexplorer/` and `internal/coverage/` (Go tests and coverage), `internal/lsp/` and `internal/dap/` (language servers and debugging), and `internal/wsl/` and `internal/remote/` (WSL/SSH remote hosts). See [architecture](architecture.md#layout) for the full map. The embedded `components/`, `fixtures/`, and `testdata/` trees live at the repo root and are served via the root `owncode` package (`assets.go`). `go.mod`, `documentation/`, `install.sh`, `install-local.sh`, and `README.md` stay at the root. Dependencies, including `ownframe`, resolve through the Go module proxy; `vendor/` is local-only and never committed.

## Run

You need Go 1.26 or newer. Dependencies download automatically.

```sh
git clone https://github.com/chinmay-sawant/own-code.git
cd own-code
go mod tidy
go run ./cmd/own-code
```

Point it at a directory or a multi-root workspace manifest:

```sh
go run ./cmd/own-code -root /path/to/repo
go run ./cmd/own-code -root /path/to/monorepo -files 25000
go run ./cmd/own-code -root /path/to/project.own-workspace.json
```

Useful flags:

```sh
go run ./cmd/own-code -web
go run ./cmd/own-code -web -addr 127.0.0.1:8145
go run ./cmd/own-code -dev
go run ./cmd/own-code -perf=false
go run ./cmd/own-code -window-control=false
go run ./cmd/own-code -remote-server
```

Launch the desktop window without holding the terminal:

```sh
own-code -d
```

`-d` (or `-detach`) re-execs the GUI in its own session, so closing the
terminal leaves it running. Its warnings and fatal errors append to
`own-code.log` in the OS cache directory (`~/.cache/own-code/own-code.log`
on Linux). At 1 MiB the next detached launch moves it to `own-code.log.1`
and starts a fresh log; only that one previous file is kept.

The viewer reopens the last opened project when `-root` is omitted and reads the working tree diff at startup. Pass `-root` explicitly to open somewhere else. The default window is 1500x900 with a minimum of 840x700. `F12` opens the developer dock. The scan stops at 10,000 files unless `-files` raises the budget, and the status bar reports when the limit hits. `testdata/sample` (embedded via root `owncode.SampleFiles`) is the deterministic fixture the tests use. `-web` serves the same tick, key, wheel, click, and live frame loop in a browser. It does not start the file watcher.

On Windows, a workspace under a WSL network path (`\\wsl$\...`) stays in the Windows window while its files, git, search, terminals, and watching run in WSL: own-code starts a headless helper inside the distro through `wsl.exe` (see [architecture](architecture.md#wsl-remote-host-windows)). The helper is the Linux `own-code` binary next to `own-code.exe`, or the one `-wsl-bin` names; without it, the folder opens over the network share. The window shows such paths as the Linux path inside the distro (`/home/...`), for both `\\wsl$` and `\\wsl.localhost`; files are still opened through the full path, and editor and terminal content is shown unchanged. The folder browser detects WSL too: with WSL installed it offers Browse WSL files (distro list, then `\\wsl$\<distro>\...`) alongside This PC. `-wsl=false` forces the native Windows build. The WSL detect, path, and re-exec helpers live in `internal/wsl/` and are wired from `cmd/own-code/main.go` (startup) and the folder browser actions (runtime).

Next: [Install](install.md), [Keys](keys.md), [Limits](limits.md).
