# Tasks

Open, tracked work items for Coder CLI. Each entry: status, problem, proposal, acceptance. Remove or mark done when shipped.

## Tunnel monitor: a TUI model that narrates and reviews MCP tunnel work (experimental)

Status: idea, parked until after the next release · Area: `/mcp tunnel` · Requested by TJ, 2026-12-20
Branch: do this on its own experimental branch, not on the release branch.

### Problem

While Claude, ChatGPT or Grok drives this machine through a tunnel, the owner sees a
stream of tool calls but no plain-language picture of what the consuming agent is
doing or why.

### Proposal

- A subcommand such as `/mcp tunnel monitor` (or `summarize`) hands the tunnel's live
  activity (tool names, arguments within the --show-commands redaction rules,
  results by size) to one of the TUI's own provider models.
- That model leaves short running commentary in the activity pane, for example:
  "Grok is inspecting the home directory and looking for files over a certain size",
  or "Claude is reviewing code in the CLI directory and editing the file that holds
  the version in its configuration".
- Later stage: the user can ask the TUI model directly, for example "review Claude's
  work in the current directory", so it observes, critiques, and possibly interacts
  with the consuming agent through the tunnel (for example by answering its
  ask_user calls or flagging risky commands before approval).

### Open questions

- Cost and rate: summarise per call, per batch, or on a timer.
- Privacy: what the monitor model may see (secrets redaction, file bodies).
- Interaction: whether the monitor may reply to the consuming agent, and how the
  owner stays in control of approvals.

### Acceptance

- Off by default; one command turns it on and off.
- Commentary never includes secret-looking values and never approves anything itself.

## Flag to show full tool calls in the MCP tunnel activity log

Status: done (2026-12-20) · Area: `coder mcp tunnel` · Requested by TJ, 2026-12-20

Shipped as `coder mcp tunnel --show-commands` / `CODER_MCP_SHOW_COMMANDS=1`
(`mcpArgumentDetail`, `mcpRevealText` in `cmd/coder/mcp_printer.go`; tests in
`mcp_printer_test.go`). Not done: a `/mcp tunnel` toggle in the TUI, which shows no
per-call arguments today.

### Problem

The host terminal's tunnel activity log hides what consumers actually run.
`mcpArgumentSummary` in `cmd/coder/mcp_printer.go` prints only the program name
for `run_command` (`git (arguments hidden)`) and `[hidden]` for any command
whose executable isn't on a short allowlist. Other arguments are
summarised or `[hidden]` too. That keeps secrets out of the scrollback, but the
owner can't see what a connected agent is doing on their machine.

### Proposal

- Add `--show-commands` to `coder mcp tunnel` (and an equivalent for
  `/mcp tunnel`, e.g. `/mcp tunnel verbose on|off`, or a config key such as
  `mcp_tunnel.show_commands`). Also honour an env var,
  `CODER_MCP_SHOW_COMMANDS=1`, for scripts and services.
- When on: print the full `command` (and `cwd`) for `run_command`, and the
  path and other plain-value arguments for the other tools.
- Keep redacting even when it is on: arguments whose key looks sensitive
  (`mcpSensitiveKey`), long token-like strings (`mcpLongSecret`), and
  `Authorization`/`Bearer` values inside commands (e.g. `curl -H`). Replace
  just the secret part with `[redacted]` instead of hiding the whole command.
- Keep the current behaviour as the default, and print one warning line at
  startup when it is on ("full commands will be shown in this terminal and
  its scrollback").
- Bodies (`write_file` content, `edit_file` text, `resend` html) stay
  summarised by size even when it is on.

### Acceptance

- Off by default; output unchanged.
- With the flag on: `run_command {"command":"git status -sb"}` logs
  `git status -sb`; `curl -H "Authorization: Bearer abc…" https://x` logs
  with the token replaced by `[redacted]`.
- Tests in `cmd/coder/mcp_printer_test.go` cover both modes and the
  redaction cases; `mcpUsage` and the README "MCP tunnels" section document
  the flag.

## OAuth sign-in for MCP tunnel connectors

Status: open, deferred to a future release · Area: `coder mcp tunnel`, relay (ergo-ai-server), mcp.tjcoder.com · Requested by TJ, 2026-12-20

For now the tunnel stays URL-only: the secret token in the link is the only credential.

### Problem

The tunnel link is a bearer secret. URLs leak more easily than people expect
(logs, screenshots, synced connector settings, pasted chats), and one link
serves every connected app, so access can't be cut off for one app without
replacing the link for all of them. With `--save`, quitting detaches rather
than revokes, so the link outlives the process.

### Proposal

- Support the MCP OAuth authorization flow on the relay, so Claude, ChatGPT
  and Grok connectors sign in to the user's TJ Coder account instead of
  relying on the secret path alone.
- Per-app grants: each connected app gets its own token, listed and
  revocable on mcp.tjcoder.com.
- Optional scopes, for example read-only versus run access.
- Keep URL-only mode for clients that don't support OAuth.

### Acceptance

- With OAuth required, a leaked tunnel URL alone grants no tool access.
- Revoking one app's grant on the dashboard leaves the other apps connected.
- Short-lived access tokens with refresh; URL-only mode still works when enabled.

## Sender tag and owner-priority rule for injected messages

Status: open, experimental, after the next major release (own branch) · Area: TUI turn context (`<tui_context>`), base agent prompt · Requested by TJ, 2026-12-20

### Problem

Today the TUI attaches an ephemeral `<tui_context>` block (user, model, agent,
git state, cwd and so on) to the latest user message. Nothing tells the model
who a message came from, that the owner's instructions always win, or that a
conversation may have more than one voice. That matters once a connected
agent (for example Claude over the MCP tunnel) can steer the TUI agent.

### Proposal

- Add a `sender` field to `<tui_context>` naming the source of the latest
  message (the owner, or a connected agent by name).
- The CLI adds the tag itself. A message body can never set or override it, so
  a connected model cannot claim to be the owner.
- State in the base prompt that the owner's messages always take priority,
  and that the chat may include more than one voice, told apart by that tag.
- Treat tunnel-sent messages as lower trust: they can never approve sudo or
  other approval cards.
- Related tools to explore: read the agent's recent conversation, and queue a
  message that lands after the current turn.

### Acceptance

- A message from a tunnel consumer is tagged with its agent name in the turn
  context; the owner's messages carry the owner tag.
- A consumer's text that imitates the tag has no effect.
- The base prompt contains the priority rule, covered by a prompt test.

## MCP tunnel should honour the TUI's enabled-tools list

Status: open, not in the next release · Area: `internal/mcpserver`, tunnel inside the TUI, `/tools` · Requested by TJ, 2026-12-20

### Problem

The TUI agents run against a switchable list of enabled tools (see
`LiveEnabledTools` in `internal/tooling/runner.go`). The MCP server ignores it:
`tools/list` and `tools/call` use the whole registry (`s.Registry.Names()` in
`internal/mcpserver/server.go`). A tool the owner has disabled in the TUI can
therefore still be called by a connected agent over the tunnel.

### Proposal

- One switch for both: disabling a tool in the TUI also removes it from the
  tunnel, and enabling it brings it back.
- Have the tunnel read the same enabled-tools source as the agents, re-read on
  every `tools/list` and `tools/call`, so changes apply live.
- A call to a disabled tool returns the same kind of error the agents get.
- Standalone `coder mcp tunnel --headless` keeps exposing the full registry
  unless a config key says otherwise.

### Acceptance

- Disable `run_command` in the TUI: it disappears from the tunnel's tool list
  and a direct call is refused. Re-enable it: it returns.
- A test covers list and call filtering against the enabled-tools source.
