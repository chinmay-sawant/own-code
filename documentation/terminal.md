# Terminal

own-code includes an embedded terminal panel for commands, tests, and interactive shells. It runs inside the app window and does not need an external terminal or browser.

## Open, hide, and resize

Open the terminal from the terminal toggle in the app. The panel opens below the editor. Use the same toggle to hide it. Hiding the panel keeps its sessions running, including any command in progress.

Drag the divider between the editor and the terminal to resize the panel. On Unix, the app passes the new size to the shell's PTY, so full-screen programs redraw at the new dimensions. The Windows fallback cannot pass resize events to programs; see [Platform support](#platform-support).

Closing own-code terminates every terminal session, whether the panel is visible or hidden.

## Tabs and sessions

Click **+** to open a session with your default shell. Use the arrow beside **+** to choose another installed shell. Each session has its own shell, working directory, scrollback, and running process. Switch sessions from the tab strip. Switch to **Problems** to view diagnostics while your shell keeps running. Closing one tab terminates that session's shell and closes its terminal connection. The other tabs keep running.

If a shell exits on its own, its tab reports the exit and stops accepting input. Close the tab or create a new session.

## Focus and keyboard input

Click the terminal body or a tab to focus the terminal. While it has focus, keystrokes go to the shell: `Ctrl+C` interrupts the foreground process, `Ctrl+D` ends input, `Ctrl+Z` suspends the foreground job, and `Tab` completion and the arrow keys work as they do in a normal terminal. Use `Shift+PageUp` and `Shift+PageDown` to scroll through terminal scrollback, and `Ctrl+1` or `Ctrl+2` to jump focus back to an editor pane. Click outside the terminal to leave focus; app shortcuts apply again.

## Output, scrollback, and copy/paste

The terminal renders ANSI colors, cursor movement, erasing, and the common control sequences used by shells and command-line programs. It keeps a scrollback buffer for earlier output.

The panel follows live output while it is at the bottom. Mouse wheel and the scroll controls move through scrollback, and scrolling up keeps your place while new output arrives. Click **Jump to latest** to return to live output.

Copy puts the visible terminal output on the clipboard. It copies the current screen or the visible scrollback window; it does not copy an arbitrary text selection. Use Paste to send clipboard text to the focused shell, then press Enter to run it. The terminal's Copy and Paste controls are separate from the app's editing and explorer shortcuts. While the terminal has focus, `Ctrl+Shift+C` copies and `Ctrl+Shift+V` pastes; `Ctrl+C` interrupts the running command rather than copying. Press Ctrl plus the backtick key to toggle the panel from anywhere.

Paths in terminal output that look like `path:line` or `path:line:col` are links. Click one to open the file at that line in a preview tab. Relative paths resolve against the workspace root, absolute paths inside the workspace are relativized, and paths outside it open directly. Python tracebacks and Go compiler positions are recognized too; a missing file shows a toast instead of opening.

## Choose a shell

Use the shell picker for a single session. It lists installed Unix shells on Linux, macOS, and WSL. On Windows, it can also list Command Prompt and PowerShell. Set `OWN_CODE_SHELL` before starting own-code to change the default executable. own-code reads only the executable name or path from the variable. It does not read arguments from the value, and it does not run a command from it automatically.

The value can be an absolute path or a command on `PATH`.

```sh
OWN_CODE_SHELL=/bin/bash own-code
OWN_CODE_SHELL=/usr/bin/fish go run ./cmd/own-code
```

Windows CMD:

```bat
set OWN_CODE_SHELL=pwsh.exe
own-code
```

PowerShell:

```powershell
$env:OWN_CODE_SHELL = "pwsh.exe"
own-code
```

If `OWN_CODE_SHELL` is unset, own-code uses `$SHELL` on Unix when set, otherwise `/bin/sh`. On Windows it uses `%COMSPEC%` when set, otherwise `cmd.exe`. An invalid value shows an error in the terminal panel and does not affect the rest of the app.

## Working directory

A new session starts in the active workspace root (the directory passed with `-root`, or the most recent project when `-root` is omitted). In a [multi-root workspace](features/multi-root-workspaces.md), new sessions start in the folder that owns the active file. Removing a folder from a multi-root workspace does not stop terminals already running in it.

```sh
pwd
```

Each session has its own working directory. Changing directory in one tab does not move another tab, and new tabs start at the workspace root again. Selecting a file in the explorer does not change a running session's directory.

## Platform support

Unix systems, including Linux, macOS, and WSL, run the shell on a pseudo-terminal (PTY). Interactive programs such as `vim`, `less`, `top`, and prompts that read from `/dev/tty` work as they do in a normal terminal, including resize handling and signals.

Windows uses a pipe-backed terminal fallback with no PTY. Line-oriented commands and ordinary prompts work. The panel shows standard output and standard error. Full-screen programs, resizing, and signals have limited support. Use the app's WSL handoff for a Linux workspace when you need full PTY behavior on Windows.

## Security

Terminal commands run with your operating system user's privileges. There is no sandbox, no separate account, and no permission prompt inside the terminal. A command can read or change any file you can, use your network access, and read environment variables or credentials available to the app.

own-code starts a shell only when you open a terminal session. It does not run workspace files on its own. Only the executable name or path from `OWN_CODE_SHELL` is read; own-code does not run commands or arguments from that value. The shell starts normally and may read its usual startup files.

Only run commands you trust, especially commands pasted from a website or chat. Review a command before pressing Enter. Closing a tab or the app stops the session and its shell, but it does not undo files they changed.
