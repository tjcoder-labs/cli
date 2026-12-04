
# @tjcoder/cli

## **Open source, interactive command line agent harness built and maintained by TJ Coder AI Labs.**

A fast, keyboard-driven TUI that pairs a conversational agent with real developer tools: filesystem operations, shell execution, Git, task tracking, and a live "cognition" view of the model's reasoning. Runs against the TJ Coder (ergo) gateway by default, with three experimental TJ Coder models, or local Ollama models and other cloud providers.

[![License: MIT](https://img.shields.io/badge/License-MIT-6E56CF.svg)](./LICENSE)
[![Go](https://img.shields.io/badge/Go-1.25+-00ADD8.svg)](https://go.dev)
[![npm](https://img.shields.io/npm/v/@tjcoder/cli.svg)](https://www.npmjs.com/package/@tjcoder/cli)
[![Built by TJ Coder / AI Labs](https://img.shields.io/badge/by-TJ%20Coder%20%2F%20AI%20Labs-6E56CF.svg)](https://github.com/tjcoder-labs)
[![LinkedIn](https://img.shields.io/badge/LinkedIn-tjcoder-0A66C2.svg)](https://www.linkedin.com/in/tjcoder)

[![▶ Coder CLI demo — watch it in action](./demo/demo-poster.png)](./demo/coder-cli-demo.mp4)

---

## Highlights

- **Conversational coding agent** — understands your repo, edits files, runs commands, and iterates toward a working solution.
- **Adaptive TUI** — Conversation, Cognition (live reasoning), and Activity panes, with in-pane editors and a fullscreen mode for the transcript.
- **Interactive *and* headless** — drive it as a full TUI, or script it non-interactively with `coder -p "…"` (great for pipelines and CI).
- **Specialized agents** — swap between purpose-built agents (software engineer, terminal specialist, code reviewer, Android assistant, cloud expert, social researcher, storyteller).
- **Browser bridge** — drive real Chrome over CDP: navigate, click, type, screenshot, manage cookies and tabs across multiple isolated profiles. Lifecycle tools (`start_chrome` / `stop_chrome` / `chrome_status`) let agents spin up and clean up per-port browser sessions.
- **Social research mode** — the `social-researcher` agent combines `browser_bridge` with a persistent interaction ledger and scoped note store to research and search the web using Google Chrome in debug mode.
- **Multi-line paste** — paste entire code blocks or documents into the input field; they're kept as one message, not split at each newline.
- **Markdown table rendering** — GFM pipe tables in model output are rendered as box-drawn tables in the transcript, cognition, and recap panes.
- **Editable context injection** — a `{{token}}` environment template lets you control exactly what runtime context the model sees.
- **Robust tool invocation** — native tool-calls plus a fenced-JSON fallback parser, so even smaller local models can use tools reliably.
- **Session persistence** — conversation history, tasks, and project context survive across runs, per workspace.
- **Multi-provider** — the TJ Coder gateway (`tjcoder`, default; sign in via `/providers` or `/login`), Ollama (local), Ollama Cloud, and Google Gemini out of the box.
- **TJ Coder models (experimental)** — `ergo-flash`, `ergo-pro` and `ergo-genius`, experimental fine-tuned models served by the TJ Coder gateway. See [TJ Coder models](#tj-coder-models-experimental).

## Installation

### npm (recommended for Node users)

```bash
npm install -g @tjcoder/cli
```

The `postinstall` hook downloads the right prebuilt binary for your platform — no Go toolchain required. After install, `coder` is on your `PATH`.

### One-line install (macOS + Linux)

```bash
# macOS (Homebrew)
brew install tjcoder-labs/tap/coder

# Linux (or macOS without Homebrew) — pipe into zsh/bash
curl -fsSL https://raw.githubusercontent.com/tjcoder-labs/cli/main/install.sh | zsh
```

The one-line `curl | zsh` installer detects your OS/arch, downloads a prebuilt binary when available (falling back to a source build if `go` is present), and installs `coder` to `~/.local/bin`. It also checks for Ollama and offers to install it with a default model. Override with `INSTALL_DIR=/usr/local`, pin a release with `VERSION=…`, or auto-install Ollama with `INSTALL_OLLAMA=1`. `bash` works in place of `zsh` on any POSIX shell.

### Install with Ollama

```bash
# Install Coder CLI + Ollama + pull a default model in one go
INSTALL_OLLAMA=1 curl -fsSL https://raw.githubusercontent.com/tjcoder-labs/cli/main/install.sh | zsh

# Specify a different model
OLLAMA_MODEL=minimax-m3:cloud INSTALL_OLLAMA=1 curl -fsSL https://raw.githubusercontent.com/tjcoder-labs/cli/main/install.sh | zsh
```

### From source

```bash
git clone https://github.com/tjcoder-labs/cli.git
cd cli
make build          # produces ./bin/coder
make install        # installs `coder` onto your PATH
```

### Requirements

- **An LLM provider** — a TJ Coder account (sign in via `/providers` → `tjcoder`, or `/login`, in the TUI), a local or cloud [Ollama](https://ollama.com) endpoint, or a Google Gemini API key
- **Go 1.25+** (only for building from source)

## Quick Start

```bash
# Launch the interactive TUI in the current directory
coder

# Default provider is the TJ Coder gateway (tjcoder). The first time, sign in
# inside the TUI: /providers -> tjcoder -> Login (or just /login).

# Use a specific TJ Coder model
coder --model tjcoder/ergo-genius:cloud

# One-shot, non-interactive
coder --provider tjcoder --model tjcoder/ergo-pro:cloud -p "Explain this repo"

# Use local Ollama instead
coder --provider ollama --model gemma4:cloud

# Point at a remote Ollama-compatible endpoint
coder --host https://your-ollama-endpoint.com

# Use Google Gemini
export GEMINI_API_KEY="your-api-key"
coder --provider gemini --model gemini-2.5-flash
```

If you're running Ollama locally, pull a coding-capable model first:

```bash
ollama pull gemma4:cloud        # agents' default model on the ollama provider
ollama pull minimax-m3:cloud    # strong tool-use alternative
```

## TJ Coder models (experimental)

Signing in to the `tjcoder` provider (the TJ Coder gateway at `https://api.tjcoder.com`) unlocks three **experimental** TJ Coder fine-tuned models:

| Model id | Tier |
| --- | --- |
| `tjcoder/ergo-flash:cloud` | Fast: quick, economical answers |
| `tjcoder/ergo-pro:cloud` | Balanced: the default |
| `tjcoder/ergo-genius:cloud` | Most capable: deepest reasoning for hard problems |

These models are experimental: behaviour, speed and pricing may change between releases. Usage is billed to your TJ Coder wallet (see `/balance`).

**Sign in**

1. Run `coder` and type `/providers`.
2. Select `tjcoder`, then **Login (device code)**. (`/login` opens the same sign-in, plus switch account, other providers, and a retry of the message you sent while signed out. `/login ollama` goes straight to a provider.)
3. Enter your email, then approve the sign-in in your browser using the code and link shown in the TUI.
4. If another provider is active, choose **Activate** on `tjcoder` (`/providers use tjcoder` does the same).

The key is stored in your OS keychain (with a `0600` file fallback) and is reused by headless runs. `/logout` signs out. For CI you can set `ERGO_API_KEY` instead of signing in.

**Pick a model**

- In the TUI: `/model`, then choose one of the three `tjcoder/ergo-…:cloud` models in the `tjcoder` group.
- On the command line: `coder --model tjcoder/ergo-flash:cloud`.
- List what your account can use: `coder --provider tjcoder models`.

Your choice is remembered between sessions and shared with headless runs.

**Non-interactive use**

```bash
coder --provider tjcoder --model tjcoder/ergo-pro:cloud -p "Summarize the open TODOs in this repo"
coder --provider tjcoder --model tjcoder/ergo-flash:cloud --no-tools -p "Reply with the word OK"
```

A headless run whose final reply is empty exits with status 1 and a message on stderr.

## Interactive Mode

Type a message to chat, or use slash commands. Start typing `/` to see inline suggestions. Paste multi-line blocks directly — they're kept as a single message and submitted with Enter.

| Command | Description |
| --- | --- |
| `/agent` | Choose a specialized agent |
| `/agentinfo` | View the active agent's prompt and tools |
| `/model` | Switch the active model |
| `/providers` | Manage providers: sign in, activate, add a gateway |
| `/login [provider]` · `/logout` | Sign in, switch account or provider (`/login ollama` goes straight there) / sign out |
| `/balance` | TJ Coder wallet balance and top-up |
| `/usage` | Session token usage by model (requests, prompt, completion, total, and cost where the gateway prices it) |
| `/tools` | Toggle which tools are enabled |
| `/environment` | Edit the injected context template (`{{token}}` interpolation) |
| `/config` | Edit user config (e.g. `toolMax`, bubble width) |
| `/task` · `/tasks` | Create a task · open the interactive task pane |
| `/memory` | Manage persistent memories |
| `/reminder` · `/trigger` | Create a reminder · trigger an event |
| `/scroll` | Scroll the conversation transcript |
| `/about` | Show the welcome / about screen |
| `/clear` | Clear the current session |
| `/quit` | Exit |

### Token usage

Every model call's prompt and completion tokens are recorded per session (in `.ergo-cli-go/session.json`, so totals survive a `--session` resume). The footer shows a compact running counter such as `↑ 12.3k ↓ 4.5k tokens`, and `/usage` prints a table by model or gateway tier. A `~` marks values that are estimates: tokens counted locally because the provider reported none, or a cost worked out from the rates the TJ Coder gateway publishes. A cost the gateway reports itself (including research sub-calls, searches and tool steps) is shown as is. Local Ollama shows tokens only. When you're signed in, `/usage` and `/balance` show the same session spend, measured from your wallet.

Editors and selectors (config, environment, agent/model/tool pickers) open **in place of the Conversation pane**, keeping the Cognition and Activity panes visible alongside. Toggle fullscreen to give the transcript the whole width.

## Headless Mode

Run a single prompt without the TUI — ideal for scripts, automation, and CI. Prompts can be passed with `-p`, via the `ask` subcommand, or piped over stdin.

```bash
# One-shot prompt
coder -p "Summarize what internal/tooling/runner.go does"

# Pipe a file in as the prompt
cat TESTS.md | coder --all-tools

# Structured output — response is extracted, validated, and pretty-printed
coder -p "List the exported functions in cmd/coder/main.go as JSON" --format json
```

Useful headless flags:

| Flag | Description |
| --- | --- |
| `-p`, `--prompt` | One-shot prompt (or pipe via stdin) |
| `--agent <name>` | Agent to use (default: `software-engineer`) |
| `--model <name>` | Override the model |
| `--format {text,json,xml}` | Coerce and validate model output (`json` adds a top-level `usage` object with tokens, cost and per-model totals) |
| `--usage` | Write a one-line token usage summary to stderr (stdout stays clean) |
| `--all-tools` / `--no-tools` | Enable every tool / disable all tools |
| `--tool-max <n>` | Cap tool calls per turn (persisted in the session) |
| `--session` | Load/save session history for the workspace (default: on) |
| `--show-reasoning` | Also print `<think>…</think>` blocks to stderr |
| `--quiet` | Suppress tool activity on stderr |
| `--system <text>` | Extra text prepended to the system prompt |

## Agents

| Agent | Focus |
| --- | --- |
| `software-engineer` | General-purpose coding: read/edit/create, run commands, iterate |
| `terminal-specialist` | Shell, scripts, and environment administration |
| `code-reviewer` | High-signal review and investigation |
| `android-assistant` | Android system internals and device administration |
| `cloud-expert` | Google Cloud / gcloud CLI: firewalls, IAM audit, VM management, scaling |
| `social-researcher` | Browser-driven research & engagement on Reddit, LinkedIn, Google, Gemini — with automatic interaction dedup so nothing is ever liked/upvoted/PM'd twice |
| `storyteller` | Interactive multi-turn narrative engine; branching stories the user steers |

Select an agent in the TUI with `/agent`, or in headless mode with `--agent <name>`.

## Browser Bridge

`browser_bridge` gives an agent full control of a real Chrome instance over the Chrome DevTools Protocol (CDP). It's what powers the `social-researcher` agent, but any agent with the tool can use it.

**Lifecycle**

- `start_chrome` — launch Chrome with a dedicated profile. Defaults: port `9222` → `~/.chrome-debug`; any other port N → `~/.chrome-debug-N`. Supports `--headless`, custom `--user-data-dir`, and extra args.
- `stop_chrome` — graceful shutdown via `Browser.close`.
- `chrome_status` — probe a port; report pages/targets.

**Tab discipline**

- Every tab tracked in `~/.local/share/coder/browser-tabs.json` keyed by `port:targetID`, so two agents (or two Chrome instances) never touch each other's tabs.
- `new_tab` auto-claims; `claim_tab` takes over an existing tab; `release_tab` / `release_all` hand them back. Other sessions' tabs are rejected unless you pass `force`.

**Per-tab actions**

`navigate`, `reload`, `back`, `forward`, `evaluate`, `click`, `type`, `press_key`, `wait_for` (polls with shadow-DOM piercing using `>>>` selectors), `get_dom`, `screenshot`, `get/set/delete_cookie`, `clear_site_data`, `storage_get/set`, `emulate` (viewport/mobile/UA/locale/timezone).

**Supporting stores**

- `interaction_log` — persistent ledger at `~/.local/share/coder/interactions.json` for dedup of social actions (upvote / like / comment / DM). `check` before, `record` after — enforced by the `social-researcher` prompt.
- `research_note` — scoped file store at `~/.local/share/coder/research/` for scraped threads, transcripts, engagement reports. Path traversal protection; atomic writes.

**Headless example**

```bash
coder -p 'Use browser_bridge to start_chrome on port 9223, then new_tab to example.com' \
  --agent social-researcher --all-tools
```

## Configuration

Coder CLI is configured primarily through command-line flags, with a few supported environment variables and per-workspace state on disk.

**Environment variables**

```bash
export GEMINI_API_KEY="…"           # API key for the gemini provider
export CODER_HTTP_TIMEOUT="5m"      # provider HTTP timeout (Go duration, optional)
```

Provider, host, and model are selected per run via flags (`--provider`, `--host`, `--model`) and remembered between sessions (see below).

**Provider priority:** `tjcoder` → `ollama` (local) → `ollama-cloud`. With no `--provider` flag and no saved choice, the TUI starts on `tjcoder` and, if you are not signed in, prompts you to sign in (it never silently switches to Ollama). An explicit `--provider` is saved and always wins; the active provider set in `/providers` comes next. For scripts and CI, pass `--provider` explicitly (for example `--provider tjcoder` or `--provider ollama`). `ergo` is still accepted as an alias for `tjcoder`.

**Per-workspace state** lives under `.ergo-cli-go/` in your working directory:

- `session.json` — conversation history, tasks, memories, and the last-used agent/model
- `config.json` — user config such as `toolMax` (max tool calls per turn)
- `environment.tmpl` — your custom `/environment` template (absent = built-in default)

Model and agent selections persist across sessions, and the last-used model is shared between interactive and headless runs.

### The environment template

The `/environment` editor controls the context block injected ahead of every turn's system prompt. It supports `{{token}}` interpolation resolved live at runtime:

```
{{cwd}} {{workspace}} {{shell}} {{os}} {{arch}} {{user}} {{hostname}}
{{time}} {{timezone}} {{home}} {{locale}} {{model}} {{agent}} {{cli_version}}
```

Unknown tokens are left untouched so typos are easy to spot. Save to persist to `.ergo-cli-go/environment.tmpl`; saving the built-in default removes the file so you always track upstream changes.

### TJ Coder gateway models

The gateway serves the experimental `tjcoder/ergo-flash:cloud`,
`tjcoder/ergo-pro:cloud` (default) and `tjcoder/ergo-genius:cloud` models (see
[TJ Coder models](#tj-coder-models-experimental)), shown under `tjcoder` in
`/model` and listed by `coder models`. Legacy saved ids (`ergo`, `ergo/pro`,
`ergo-lite`, `ergo-genius`, …) are migrated automatically. Keys come from the
`tjcoder` sign-in (scope `ergo-cli`).

The client speaks the OpenAI protocol by default. To use the gateway's
Ollama-compatible API instead, set `ERGO_PROTOCOL=ollama` (optionally
`ERGO_OLLAMA_PATH=/ollama/api`; default `/api`), or set `"protocol": "ollama"`
and `"api_path"` on the `tjcoder` entry in `providers.json`. The registry's
active provider is honored at startup when no `--provider` or saved choice is set.

### Telemetry

Coder sends anonymous usage stats (PostHog), crash reports (Sentry) and an install/usage heartbeat to the ergo gateway (`POST /cli/heartbeat`) so we can see what breaks and how many installs are active. Every event is keyed by a random install id stored in `~/.config/tjcoder/coder-cli/settings.json`. Prompts, code, file paths, tool arguments, emails and keys are never sent. Error messages are scrubbed of paths, URLs, emails and tokens.

- `coder telemetry status|off|on` or `/telemetry` in the TUI. Turning it off stops all three, including a running TUI's heartbeat.
- `DO_NOT_TRACK=1` or `CODER_TELEMETRY=0` disables everything. Telemetry is always off in CI.
- The heartbeat (`install` once, `session_start`, then every 2 minutes) only runs in the interactive TUI. Headless `-p`/`ask` runs only send usage stats after you have seen the first-run notice in the TUI.


### Themes

Themes are user-global and live under the appdir (`internal/appdir.Dir()`):

```
$XDG_CONFIG_HOME/tjcoder/coder-cli/themes/
```

Falls back to `~/.config/tjcoder/coder-cli/themes/`.

Every theme is a JSON file with explicit colour markers. The markers are the only contract the UI uses. Defaults for the built-in purple theme live in the Go type (`theme.Purple()`); on first run the app writes that value to `themes/purple.json` so the markers can be edited by hand. If the file is missing or invalid the app falls back to the typed default. No colours are hard-coded elsewhere; every surface reads from the active theme.

```json
{
  "name": "purple",
  "dark": true,
  "colors": {
    "primary": "#A77CF8",
    "bright": "#C3A3FF",
    "soft": "#D4BEFD",
    "deep": "#793BED",
    "muted": "#4B317C",
    "text": "#E8E1F5",
    "dim": "#988BB1",
    "faint": "#56496E",
    "bg.root": "#000000",
    "bg.reasoning": "#0C0714",
    "bg.activity": "#090512",
    "bg.input": "#160E24",
    "bg.modal": "#23173A",
    "bg.select": "#30204E"
  }
}
```

Monochromatic is only a generation motif for new themes. Once written, any marker may be changed. Built-ins: purple (baseline), red, blue, ergo, atom, kawaii. `/theme` lists them; `/theme <name>` switches and persists. Purple remains the default and matches the pre-file look.

## How It Works

1. **Context injection** — runtime environment, repository instructions (`AGENTS.md` / `CODER.md`), and memories are composed into the system prompt.
2. **Tool invocation** — the model calls tools natively, or via a fenced-JSON fallback the runner parses and dispatches, then feeds results back.
3. **Agent loop** — the runner iterates tool calls up to a budget, then produces a checkpoint response and hands control back to you.
4. **Session management** — conversation, tasks, and memories persist per workspace.
5. **Live UI** — reasoning streams into the Cognition pane, tool activity into the Activity pane, and replies into the Conversation transcript.

## Project Layout

```
cli/
├── cmd/coder/            # CLI entry point (interactive + headless)
├── internal/
│   ├── agent/            # Agent definitions and orchestration
│   ├── browser/          # CDP client, tab registry, Chrome launcher, interaction ledger
│   ├── client/           # LLM provider clients (ergo, ollama, gemini)
│   ├── context/          # Runtime context + environment templating
│   ├── highlight/        # Syntax/markdown highlighting
│   ├── theme/            # Colour markers; Purple() is the typed default
│   ├── memories/         # Persistent memory store
│   ├── session/          # Session + preference persistence
│   ├── tasks/            # Task tracking
│   ├── tooling/          # Runner, tool parser, and registry
│   ├── tools/            # Tool implementations (fs, shell, git, browser_bridge, …)
│   ├── tracking/         # Item/activity tracking
│   └── tui/              # Terminal UI (markdown tables, cognition pane, scheduler)
├── npm/coder-cli/        # npm distribution wrapper (@tjcoder/cli)
├── install.sh            # Cross-platform installer (with optional Ollama setup)
├── Makefile
└── go.mod
```

## Development

```bash
make build     # build ./bin/coder
make run       # build and run the TUI
make fmt       # gofmt the tree
go test ./...  # run the unit test suite
```

An end-to-end harness that exercises the CLI against a live provider is available via `bash TESTS.sh` (see `TESTS.md` for the scenarios). Agent behavior directives live in [CODER.md](./CODER.md).

## Contributing

Contributions are welcome:

1. Fork the repository
2. Create a feature branch (`git checkout -b feature/your-feature`)
3. Commit with clear messages and `gofmt`-clean code
4. Push and open a pull request

See [CONTRIBUTING.md](./CONTRIBUTING.md) for details.

## License

MIT — see [LICENSE](./LICENSE).

## Attribution

**Coder CLI** is developed and maintained by [TJ Coder](mailto:tj@tjcoder.com) — [LinkedIn](https://www.linkedin.com/in/tjcoder) · [tjcoder-labs](https://github.com/tjcoder-labs) — part of the TJ Coder / AI Labs platform ecosystem of modern, AI-powered tooling for developers.

### MCP tunnels

After `/login` in interactive `coder`, run `coder mcp tunnel --workspace-root DIR`
in a terminal for a public, ephemeral secret capability URL. Bare `coder mcp`
shows usage on a terminal; `coder mcp --stdio` (or piped stdin/stdout) stays local.
Standalone tunnels deny sudo.

Inside the TUI, `/mcp tunnel` exposes that live session's tool registry and
workspace through the same relay. A full-width bar above the chat input shows
the URL with its secret token masked by default, plus expiry and key hints.
It has its own input-style surface with matching background, accent beam and
padding, separated from the chat input by a thin gutter.
F7 or `/mcp tunnel show` reveals the token, `/mcp tunnel hide` masks it again,
and after revealing it, F8 or `/mcp tunnel copy` copies the exact full URL via
the terminal clipboard (where supported), or select the URL-only row directly.
The slash commands are for devices without function keys (for example Termux).
Use Fn+F7/F8 on media-key keyboards. No modal overlays the chat and the link is
never saved in history. The banner shows unique connections, the tool call in
flight and `reconnecting…`; tunnels redial after dropouts and keep the same link
(10-minute grace, one-hour maximum). `/mcp tunnel save` persists the token so a
later `/mcp tunnel` can reattach until you `/mcp tunnel stop` or the lease
expires, including after a clean TUI exit. `/mcp tunnel stop` removes the bar
and revokes the link. Interactive sudo remains gated by the owner's existing
approval/password cards; consumers never receive passwords or approval choices.
Treat the link as a password, not permission for unattended root. `/mcp` tips
adapt to login, server names, subcommands and tunnel state. See
[MCP_SPEC.md](MCP_SPEC.md).
