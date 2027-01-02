# MCP (Model Context Protocol)

own-code works with MCP in two directions: its agent can use tools from MCP servers you add, and
`own-code mcp` is an MCP server that other clients can use.

## Use MCP servers in own-code

own-code sets up the four servers below on its first start, switched on, and starts them when a
local folder is open. Switching one off or removing it in **Settings → MCP** is remembered. A server
with the same name that you already had is left as it is.

To add one back, choose its preset; to add another, type a name and a command line and choose
**Add server**. Presets are added switched off; your own entry is started at once.

Playwright and Context7 are run by `npx`, which **downloads the pinned package from npm on first
start without asking**. A server that lacks a requirement shows it in its status and does not block
startup or chat.

| Preset | Command | Needs |
|---|---|---|
| Playwright | `npx -y @playwright/mcp@0.0.88` | Node.js; downloads on first start |
| Context7 | `npx -y @upstash/context7-mcp@4.9.22` | Node.js; downloads on first start |
| GitHub | `github-mcp-server stdio` | the binary on `PATH` and a token in `env` |
| own-code | `<own-code binary> mcp -root .` | nothing |

Each server shows its state and, once ready, its tools. For every tool you can turn **Use** off
(the model never sees it) or turn on **Allow without asking**. **Reconnect** restarts the enabled
servers and rereads the server list from `settings.json`.

The command line is split on spaces without a shell. Quotes group words; nothing is expanded and a
backslash is an ordinary character.

### settings.json

Servers are stored in your user `settings.json` (its path is shown in **Settings → About**).
Environment variables can only be set there:

```json
{
  "opencode": {
    "mcpServers": [
      {
        "name": "github",
        "command": "github-mcp-server",
        "args": ["stdio"],
        "env": { "GITHUB_PERSONAL_ACCESS_TOKEN": "..." },
        "enabled": true,
        "allowTools": [],
        "disabledTools": []
      }
    ]
  }
}
```

The value is stored as plain text. Press **Reconnect** after editing.

### Approval and safety

- A server is a program that runs with your user's filesystem and network access. It is not
  sandboxed, and it inherits own-code's environment variables plus its own `env`. Add only servers
  you trust.
- Only `settings.json` and the Settings tab add servers. Files in an opened project cannot.
- Every MCP tool call asks first, **also on Autopilot**, unless you allowed that tool or chose
  **Bypass approvals** in the chat sidebar's mode menu. Bypass runs every MCP tool without asking.
  Shell commands stay screened and sandboxed. It applies from your next message.
- Tool names, descriptions and results come from the server and are treated as untrusted data.

### Where it applies

- Agent turns with any connected provider get the tools. Subagents do not.
- Servers run in the open project folder and restart when you switch projects. They do not run for
  SSH or WSL folders, or without a project. In a multi-root workspace they need a folder granted
  with `OpenCode: Use Folder`.
- Transport is stdio only. HTTP servers, MCP resources and prompts are not supported.

## Use own-code as an MCP server

```sh
own-code mcp -root /path/to/project
```

It speaks MCP on stdin and stdout and offers read-only tools over that folder. Nothing writes files
or runs project code.

| Tool | Does |
|---|---|
| `list_changes` | changed files with line counts (working, staged or committed) |
| `get_diff` | diff with new-side line numbers |
| `review_changes` | code review: picks the diff and returns it with review instructions |
| `search_code` | text or regex search |
| `read_file` | a text file with line numbers |
| `go_symbols` | Go declarations by name |
| `list_go_tests` | Go tests, benchmarks, fuzz targets and examples |

`review_changes` does not call a model: the agent that asked does the review. With no arguments it
takes the staged changes, or all uncommitted changes when nothing is staged, as `/review` does. Give
`scope` or `base` (reviews `base..HEAD`) to choose another diff, and `path` to narrow it. A diff too
large for one answer names the files left out.

A typical client entry:

```json
{
  "mcpServers": {
    "own-code": { "command": "own-code", "args": ["mcp", "-root", "/path/to/project"] }
  }
}
```
