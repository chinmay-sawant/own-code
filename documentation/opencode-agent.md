# AI providers and agents

own-code runs a local agent workbench that connects to **OpenCode Console**, **OpenAI Codex**, **Claude Code**, and **Antigravity**. It does not start `opencode serve` or use OpenCode Server session routes. You can pick one model to lead a conversation and a different model for delegated subagents.

## Providers and setup

Open **Settings → AI & Agents** (`AI Providers & Agents`) to configure providers. All four backends register in `agent.ProviderRegistry` and contribute to one deduplicated, scrollable model catalog:

| Provider | Detection and model catalog | Request path |
|---|---|---|
| OpenCode Console | API key in Settings, `OPENCODE_API_KEY`, or `OPENCODE_ZEN_API_KEY`; loads models from `GET https://opencode.ai/console/api/v1/models` | Direct HTTP to the model's advertised `base_url` (`chat-completions`, `responses`, `messages`, or `generate-content`) |
| OpenAI Codex | `codex login status`; queries `codex app-server --stdio` over JSON-RPC for visible models | `codex exec --sandbox read-only --output-schema` (strips `OPENAI_API_KEY` from subprocess env) |
| Claude Code | `claude auth status`; curated catalog (`sonnet`, `opus`, `haiku`, `claude-sonnet-4-5`, `claude-opus-4-5`) | `claude -p --output-format json --json-schema --tools ""` (strips `ANTHROPIC_API_KEY` from subprocess env) |
| Antigravity | `agy` or `antigravity` `login --status`; parses `agy models` with curated fallback | `agy -p --output-format json --json-schema` |

- **CLI provider setup.** Install the provider CLI separately, put it on `PATH`, and sign in with that CLI. own-code detects installed CLIs at startup; click **Detect CLI providers** in Settings after installing or signing in to recheck, or connect and refresh each row individually.
- **Structured outputs for CLIs.** CLI adapters request constrained JSON-schema responses and disable built-in CLI tools where applicable. own-code validates every requested tool call and routes it through its own tool registry, approval settings, and proposal review. Undeclared tools are rejected.
- **OpenCode Console API key.** Stored in a single `0600` file named `opencode-console-api-key` under `ownframe/code-view` in the OS user config directory. It is never written to `settings.json`, SQLite history, session files, or the workspace. Stored tool input, output, and errors redact bearer tokens and API keys. **Clear** in Settings deletes the file. Catalog membership does not guarantee inference access, so an HTTP 403 is reported as an access error.
- **Default model selection.** Automatic selection prefers `deepseek-v4-flash` when available, then other eligible DeepSeek models. Explicit model selections must resolve to an eligible catalog entry; invalid selections return an error.

## Subagent orchestration

A parent model can delegate tasks to subagents on the same provider or a different provider (for example, a Claude Code parent delegating read-only searches to a DeepSeek model on OpenCode while a Codex subagent drafts a patch). Delegation is one level deep: children never receive subagent tools.

| Role | Tools available | Concurrency |
|---|---|---|
| `explore` | `read_file`, `list_files`, `search_files` | Parallel |
| `plan` | `read_file`, `list_files`, `search_files` | Parallel |
| `general` | `read_file`, `list_files`, `search_files`, `write_file`, `edit_file`, `delete_file`, `move_file` (proposals only) | Serialized by a single writer lock |

- **Orchestration tools.** When subagents are enabled, the parent receives `spawn_subagent`, `subagent_status`, `subagent_list`, `subagent_wait`, and `subagent_cancel`. Built-in child roles have no shell tool.
- **Concurrency and cancellation.** Up to **4** subagents run concurrently by default (configurable from **1 to 8** in Settings), with excess requests waiting in a bounded queue (default 24). Canceling the parent turn cancels its children. A subagent that hits its step limit returns a partial report.
- **Model overrides.** In **Settings → AI & Agents**, choose a **Parent model**, a **Subagent model**, and optionally a separate **Explore subagent model (read-only)**. Leave Explore inherited to reuse the regular subagent model.

## Step limits and settings

Parent turns and subagents each default to **1,000 steps** (`DefaultMaxSteps = 1000`), with no default wall-clock timeout on the subagent manager.

- **Settings controls.** **Parent max steps** and **Subagent max steps** steppers offer `50, 100, 200, 300, 500, 1000, 2000, 5000, Unlimited` plus **Reset**.
- **Config file.** Non-secret preferences live under `"opencode"` in `settings.json`: `providerId`, `modelId`, `subagentProviderId`, `subagentModelId`, `exploreProviderId`, `exploreModelId`, `subagentsDisabled`, `subagentMaxConcurrent`, `maxSteps`, `subagentMaxSteps`, `dockWidth`, `manualApprovals`, and `panelStartHidden`. For `maxSteps` and `subagentMaxSteps`, `0` uses the 1,000 default, a positive integer sets a custom cap, and `-1` selects Unlimited.

## Tool permissions and Autopilot

- **Autopilot (sandboxed).** Enabled by default (`manualApprovals: false`) in **Settings → AI & Agents**. Read, list, and search tools stay inside the session worktree, write tools only create proposals, and shell commands run inside a bubblewrap sandbox with dangerous commands refused.
- **Manual approvals.** Turn **Autopilot (sandboxed)** off to prompt before every `run_shell`, `write_file`, `edit_file`, `delete_file`, and `move_file` call. Shell approvals display the exact command, working directory, and time limit. Dismissal, timeout, and cancellation count as denial, and each approval binds to one session, turn, tool call, worktree, and argument set. Output is bounded and truncation is marked.
- **Multi-root workspaces.** In a multi-root workspace, the agent has no folder access until you run `OpenCode: Use Folder` from the command palette. Granting a folder includes any nested workspace folders inside it. Stop a running turn before switching folders.

## Chat panel, context, and inline edit

- **Chat panel (`Ctrl+Shift+L`).** Docked on the right of the editor and resizable by dragging its left divider (width persists). **Open the chat sidebar at startup** is on by default in Settings. A history dropdown switches, renames, and archives local sessions. The composer shows a **Parent** model pill and a **Subagent** model pill side by side, both backed by the connected multi-provider catalog (the subagent menu includes **Auto (DeepSeek default)** and **Off**).
- **Local session history.** Sessions, messages, tool calls, approval outcomes, and turn status live in `agent-workbench/sessions.sqlite` beside `settings.json` (a private `0700` directory with a profile lock). Saved sessions stay readable offline. Unfinished turns are marked interrupted on the next start, and calls with uncertain outcomes are marked unknown and never replayed automatically.
- **Context and `@` mentions.** Nothing is sent unless you attach it. Type `@` in the composer to attach the active file, selection, working-tree diff, Problems, or a file by fuzzy name. Each source becomes a removable chip with a preview before send. Context actions (Explain Selection, Explain Problem, Review Changes) only populate the composer and chips. `.env`, key and credential files, ignored files, and `.git` are excluded and reported. Stale chips block send until refreshed.
- **Inline line card (`Ctrl+I`) and inline edit.** Press `Ctrl+I` on a source line to open the floating card with **Parent** and **Sub** model pills, an inline multi-provider picker, one-click **Explain**, **Add to chat**, or a prompt to start a new chat about those lines. From the command palette, inline edit runs tool-less on the selection or caret, streams into a card, and applies on accept as one undoable edit (refused if the buffer changed).

## Proposals and per-hunk review

Write, edit, delete, and move tool calls stage proposals in private per-session directories without touching your checkout. Pending proposals and hunk decisions survive restarts.

- Open proposals in the unified or split diff view to accept, reject, or revert individual hunks. Only agent-owned lines are applied, so your own unsaved or staged edits stay intact. Hunk actions never run git.
- Deletes (`delete_file`) and moves (`move_file`) are reviewed as whole-file Accept or Reject units.
- Applying rechecks the baseline, paths, symlinks, dirty buffers, and staged Git state; renames check both source and destination.

## Known limits

Models without tool support or a supported API family cannot run agent turns. Exactly-once side effects across crashes are not claimed.

## Code review

The **Code reviews** icon in the activity bar opens a full layout: the current review, the previous
ones (newest first, kept across restarts, up to 20) and the reviewers. The same review card also
appears in the chat panel for `/review`.

Every reviewer can be turned on or off and edited: the built-in ones, the ones that come from an
installed review skill, and your own. An edit holds instructions of up to 20,000 characters and
optionally a file with more (up to 32 KB, relative to the project or starting with `~/`, read each time
a review runs and added after the instructions; files that look like secrets are refused). Built-in and
skill reviewers keep their name and the kind of problem they report; **Reset to default** gives them
their own text back. You can add up to 10 reviewers of your own, rename them and remove them.

The reviewers are saved for every project in `reviewers.json`, beside `settings.json` (on Linux
`~/.config/ownframe/code-view/`):

- It is written only when you change a reviewer, through a temporary file that then replaces it.
- Each change first reads the file again and touches one reviewer, by name. A second own-code window,
  or saving another setting, does not undo it. The file is also read again when the layout opens and
  when a review starts.
- If a change cannot be saved, own-code says so and keeps the text you typed.
- A damaged file is reported and never written over. Fix or delete it, then reopen the layout.
- Older versions kept the reviewers under `review` in `settings.json`. That is read until
  `reviewers.json` exists.

The `review_changes` tool of the MCP server uses the same saved reviewers, installed skills included.
The calling agent does the review, so long checklists are shortened to leave room for the diff.

A review started with a button first asks for confirmation, showing the files and reviewers. Typing
`/review` starts at once.

To keep reviews cheap, each reviewer gets a tool-call budget that grows with the change (about 4 to
24 calls), the prompt includes the code around each change, and a change of only documentation and
dependency lists skips Concurrency, Error handling, Tests and Performance. The result lists the
calls each reviewer made.
