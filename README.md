
# TJ Coder CLI

**An open source AI agent for your terminal, and a private MCP tunnel that lets Claude, ChatGPT, Grok and Codex work on your machine.**

[Quick start](https://tjcoder.com/docs/quick-start) · [Docs](https://tjcoder.com/docs) · [Connect your AI app](https://tjcoder.com/connect) · [Tools](https://tjcoder.com/docs/tools) · [Release notes](./CHANGELOG.md)

Built and maintained by TJ Coder AI Labs. The TUI pairs a conversational agent with real developer tools: files, shell, Git, a browser, task tracking, and a live view of the model's reasoning. It runs on the TJ Coder gateway by default, or on local Ollama models and other cloud providers.

[![License: MIT](https://img.shields.io/badge/License-MIT-6E56CF.svg)](./LICENSE)
[![Go](https://img.shields.io/badge/Go-1.25+-00ADD8.svg)](https://go.dev)
[![npm](https://img.shields.io/npm/v/@tjcoder/cli.svg)](https://www.npmjs.com/package/@tjcoder/cli)
[![Built by TJ Coder / AI Labs](https://img.shields.io/badge/by-TJ%20Coder%20%2F%20AI%20Labs-6E56CF.svg)](https://github.com/tjcoder-labs)
[![LinkedIn](https://img.shields.io/badge/LinkedIn-tjcoder-0A66C2.svg)](https://www.linkedin.com/in/tjcoder)

[![TJ Coder CLI running its own demo. Watch it on tjcoder.com](./demo/demo-tour.png)](https://tjcoder.com/cli)

---

## Highlights

- **MCP tunnels:** one command gives Claude, ChatGPT, Grok or Codex a private link to your machine. See [MCP tunnels](#mcp-tunnels).
- **Conversational coding agent:** understands your repo, edits files, runs commands, and iterates toward a working solution.
- **Adaptive TUI:** Conversation, Cognition (live reasoning), and Activity panes, with in-pane editors and a fullscreen mode for the transcript.
- **Interactive *and* headless:** drive it as a full TUI, or script it non-interactively with `coder -p "…"` (great for pipelines and CI).
- **Specialized agents:** swap between purpose-built agents (software engineer, terminal specialist, code reviewer, Android assistant, cloud expert, social researcher, storyteller).
- **Voice:** talk to the agent and hear its replies, on macOS and on Android with Termux. See [Voice](#voice).
- **Browser bridge:** drive real Chrome over CDP: navigate, click, type, screenshot, manage cookies and tabs across multiple isolated profiles. Lifecycle tools (`start_chrome` / `stop_chrome` / `chrome_status`) let agents spin up and clean up per-port browser sessions.
- **Social research mode:** the `social-researcher` agent combines `browser_bridge` with a persistent interaction ledger and scoped note store to research and search the web using Google Chrome in debug mode.
- **Multi-line paste:** paste entire code blocks or documents into the input field; they're kept as one message, not split at each newline.
- **Markdown table rendering:** GFM pipe tables in model output are rendered as box-drawn tables in the transcript, cognition, and recap panes.
- **Editable context injection:** a `{{token}}` environment template lets you control exactly what runtime context the model sees.
- **Robust tool invocation:** native tool-calls plus a fenced-JSON fallback parser, so even smaller local models can use tools reliably.
- **Session persistence:** conversation history, tasks, and project context survive across runs, per workspace.
- **Multi-provider:** the TJ Coder gateway (`tjcoder`, default; sign in via `/providers` or `/login`), Ollama (local), Ollama Cloud, and Google Gemini out of the box.
- **TJ Coder models (experimental):** `ergo-flash`, `ergo-pro` and `ergo-genius`, experimental fine-tuned models served by the TJ Coder gateway. See [TJ Coder models](#tj-coder-models-experimental).

## Installation

### npm (recommended for Node users)

```bash
npm install -g @tjcoder/cli
```

The `postinstall` hook downloads the right prebuilt binary for your platform, so no Go toolchain is needed. After install, `coder` is on your `PATH`.

### Homebrew (macOS)

```bash
brew install tjcoder-labs/tap/coder
```

### One-line install (Linux, macOS, Termux)

No Node needed:

```bash
curl -fsSL https://tjcoder.com/install.sh | bash
```

The installer detects your OS and architecture and downloads a prebuilt binary, or builds from source if there isn't one and `go` is installed. It installs `coder` to `~/.local/bin` (in Termux, to its own `bin`). It also checks for Ollama and offers to install it with a default model. Options go before `bash`:

```bash
# Install somewhere else, or pin a version
curl -fsSL https://tjcoder.com/install.sh | INSTALL_DIR=/usr/local/bin VERSION=v0.9.325 bash

# Also install Ollama and pull a default model
curl -fsSL https://tjcoder.com/install.sh | INSTALL_OLLAMA=1 bash

# Choose the model
curl -fsSL https://tjcoder.com/install.sh | INSTALL_OLLAMA=1 OLLAMA_MODEL=minimax-m3:cloud bash
```

### From source

```bash
git clone https://github.com/tjcoder-labs/cli.git
cd cli
make build          # produces ./bin/coder
make install        # installs `coder` onto your PATH
```

### Requirements

- **An LLM provider:** a TJ Coder account (sign in via `/providers` → `tjcoder`, or `/login`, in the TUI), a local or cloud [Ollama](https://ollama.com) endpoint, or a Google Gemini API key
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

## MCP tunnels

Give your AI app a computer to work on. In the folder you want it to use, run:

```bash
npx @tjcoder/cli mcp tunnel --save
```

or, with the CLI installed, `coder mcp tunnel --save`. It signs you in if needed, opens the TUI, and prints a private link. Add that link to Claude, ChatGPT, Grok or Codex as a custom connector: the [guides](https://tjcoder.com/docs) show the exact menus for each. No open ports, no server to host.

> **Treat the link like a password.** Anyone who has it can run tools on your machine. It is masked on screen until you show it.

- **One link that lasts.** With `--save`, the tunnel comes back on the same link after sleep, a network change or a restart. How long a dropped tunnel waits, and how long a link lives, depend on your plan.
- **You stay in control.** Every call shows up live in the TUI, and `sudo` always waits for your approval there, or on your phone if you use Ergo Sentinel. The AI app never sees your password, and one typed on the phone is encrypted for that computer.
- **Free to start.** Watch your live tunnels, minutes and plan at [mcp.tjcoder.com](https://mcp.tjcoder.com).

Inside the TUI:

| Command | Key | What it does |
| --- | --- | --- |
| `/mcp tunnel` | | Open a tunnel for this session |
| `/mcp tunnel show` · `/mcp tunnel hide` | F7 | Show or mask the link |
| `/mcp tunnel copy` | F8 | Copy the full link, once it is shown |
| `/mcp tunnel save` | | Keep the same link for next time |
| `/mcp tunnel stop` | | Close the tunnel and revoke the link |
| `/upgrade` | F9 | Open your plans |

Useful flags and settings:

- `--workspace-root DIR` shares a folder other than the current one.
- `--headless` runs without the TUI. It needs an earlier `/login`, and `sudo` is denied unless you add `--phone-sudo`, which asks on your phone every time. With `--save`, Ctrl-C disconnects without revoking the link.
- `--show-commands` (or `CODER_MCP_SHOW_COMMANDS=1`) shows full commands in the activity log. Values that look like secrets stay hidden.
- `CODER_MCP_HIDE_HOST=1` keeps your host name, folder, OS and CLI version off the dashboard.
- `coder mcp --stdio` serves the same tools to a local MCP client, with no tunnel.

More: [How tunnels work](https://tjcoder.com/docs/how-tunnels-work), [Security](https://tjcoder.com/docs/security), [every tool](https://tjcoder.com/docs/tools), and [MCP_SPEC.md](./MCP_SPEC.md) for the protocol.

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

Type a message to chat, or use slash commands. Start typing `/` to see inline suggestions. Paste multi-line blocks directly: they're kept as a single message and submitted with Enter.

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
| `/voice call` · `/voice` | Talk both ways · spoken replies only (see [Voice](#voice)) |
| `/mcp` | Connect MCP servers, or open a [tunnel](#mcp-tunnels) |
| `/mcp add [--global] <name> <url or command>` | Connect a server in this folder, or in every folder with `--global`. A folder's own server wins over a global one of the same name |
| `/canvas` · `/watch` | Open a file beside the chat · watch a command's live output |
| `/add` · `/use` | Add another folder or an SSH host · switch between them |
| `/compact` | Summarize the conversation to free context |
| `/whatsnew` · `/update` | Release notes · install an update |
| `/reinvoke` | Relaunch with the same session, arguments and tunnel link. Does not build; starts the newest installed version |
| `/reinvoke build [path]` | Build and install the CLI from its source code, then relaunch. `path` is your clone of this repo, remembered for next time |
| `/scroll` | Scroll the conversation transcript |
| `/about` | Show the welcome / about screen |
| `/clear` | Clear the current session |
| `/quit` | Exit |

### Token usage

Every model call's prompt and completion tokens are recorded per session (in `.ergo-cli-go/session.json`, so totals survive a `--session` resume). The footer shows a compact running counter such as `↑ 12.3k ↓ 4.5k tokens`, and `/usage` prints a table by model or gateway tier. A `~` marks values that are estimates: tokens counted locally because the provider reported none, or a cost worked out from the rates the TJ Coder gateway publishes. A cost the gateway reports itself (including research sub-calls, searches and tool steps) is shown as is. Local Ollama shows tokens only. When you're signed in, `/usage` and `/balance` show the same session spend, measured from your wallet.

Editors and selectors (config, environment, agent/model/tool pickers) open **in place of the Conversation pane**, keeping the Cognition and Activity panes visible alongside. Toggle fullscreen to give the transcript the whole width.

## Voice

Voice works like a phone call: talk, pause, and the agent answers in a sentence or two. The full reply stays on screen.

- `/voice call` turns on spoken replies and the microphone together. `/voice stop` turns the microphone off.
- `/voice` turns only spoken replies on or off, and `/voice listen` only the microphone.
- The agent starts talking as soon as its first sentence is written. During longer work, a short line now and then says what it is doing.
- Short tones say when it is your turn, when you were heard, when work is running, and when a question or an error needs you. **Sound cues on a call** in `/config` turns them off.
- An agent can announce something with a tone and a short spoken line, also with voice off and over an [MCP tunnel](#mcp-tunnels): ask it to tell you out loud when a job is done. To reach a locked Android phone, hold Termux's wake lock and turn off battery optimization for it.
- The microphone is closed while the agent talks. Press Esc to cut it short.
- **Voice progress model** in `/config` picks the model that writes those lines, or turns them off. On TJ Coder it is `ergo-flash` unless you change it, and its tokens are part of `/usage`. On other providers there are none until you pick a model.
- **Auto-send each dictation** in `/config` chooses whether a pause sends what you said (the default) or collects it in the input until you press Enter.

On Android, voice uses the phone's own speech recognizer and voices. Install the Termux:API app, then run `pkg install termux-api`.

## Headless Mode

Run a single prompt without the TUI. Ideal for scripts, automation, and CI. Prompts can be passed with `-p`, via the `ask` subcommand, or piped over stdin.

```bash
# One-shot prompt
coder -p "Summarize what internal/tooling/runner.go does"

# Pipe a file in as the prompt
cat TESTS.md | coder --all-tools

# Structured output: the response is extracted, validated, and pretty-printed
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
| `social-researcher` | Browser-driven research & engagement on Reddit, LinkedIn, Google and Gemini, with automatic interaction dedup so nothing is ever liked/upvoted/PM'd twice |
| `storyteller` | Interactive multi-turn narrative engine; branching stories the user steers |

Select an agent in the TUI with `/agent`, or in headless mode with `--agent <name>`.

## Browser Bridge

`browser_bridge` gives an agent full control of a real Chrome instance over the Chrome DevTools Protocol (CDP). It's what powers the `social-researcher` agent, but any agent with the tool can use it.

**Lifecycle**

- `start_chrome`: launch Chrome with a dedicated profile. Defaults: port `9222` → `~/.chrome-debug`; any other port N → `~/.chrome-debug-N`. Supports `--headless`, custom `--user-data-dir`, and extra args.
- `stop_chrome`: graceful shutdown via `Browser.close`.
- `chrome_status`: probe a port; report pages/targets.

**Tab discipline**

- Every tab tracked in `~/.local/share/coder/browser-tabs.json` keyed by `port:targetID`, so two agents (or two Chrome instances) never touch each other's tabs.
- `new_tab` auto-claims; `claim_tab` takes over an existing tab; `release_tab` / `release_all` hand them back. Other sessions' tabs are rejected unless you pass `force`.

**Per-tab actions**

`navigate`, `reload`, `back`, `forward`, `evaluate`, `click`, `type`, `press_key`, `wait_for` (polls with shadow-DOM piercing using `>>>` selectors), `get_dom`, `screenshot`, `get/set/delete_cookie`, `clear_site_data`, `storage_get/set`, `emulate` (viewport/mobile/UA/locale/timezone).

**Supporting stores**

- `interaction_log`: persistent ledger at `~/.local/share/coder/interactions.json` for dedup of social actions (upvote / like / comment / DM). `check` before, `record` after, enforced by the `social-researcher` prompt.
- `research_note`: scoped file store at `~/.local/share/coder/research/` for scraped threads, transcripts, engagement reports. Path traversal protection; atomic writes.

**Headless example**

```bash
coder -p 'Use browser_bridge to start_chrome on port 9223, then new_tab to example.com' \
  --agent social-researcher --all-tools
```

## Configuration

TJ Coder CLI is configured primarily through command-line flags, with a few supported environment variables and per-workspace state on disk.

**Environment variables**

```bash
export GEMINI_API_KEY="…"           # API key for the gemini provider
export CODER_HTTP_TIMEOUT="5m"      # provider HTTP timeout (Go duration, optional)
```

Provider, host, and model are selected per run via flags (`--provider`, `--host`, `--model`) and remembered between sessions (see below).

**Provider priority:** `tjcoder` → `ollama` (local) → `ollama-cloud`. With no `--provider` flag and no saved choice, the TUI starts on `tjcoder` and, if you are not signed in, prompts you to sign in (it never silently switches to Ollama). An explicit `--provider` is saved and always wins; the active provider set in `/providers` comes next. For scripts and CI, pass `--provider` explicitly (for example `--provider tjcoder` or `--provider ollama`). `ergo` is still accepted as an alias for `tjcoder`.

**Per-workspace state** lives under `.ergo-cli-go/` in your working directory:

- `session.json`: conversation history, tasks, memories, and the last-used agent/model
- `config.json`: user config such as `toolMax` (tool calls per turn, 40 by default)
- `environment.tmpl`: your custom `/environment` template (absent = built-in default)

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

## How It Works

1. **Context injection:** runtime environment, repository instructions (`AGENTS.md` / `CODER.md`), and memories are composed into the system prompt.
2. **Tool invocation:** the model calls tools natively, or via a fenced-JSON fallback the runner parses and dispatches, then feeds results back.
3. **Agent loop:** the runner iterates tool calls up to a budget, then produces a checkpoint response and hands control back to you.
4. **Session management:** conversation, tasks, and memories persist per workspace.
5. **Live UI:** reasoning streams into the Cognition pane, tool activity into the Activity pane, and replies into the Conversation transcript.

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

MIT. See [LICENSE](./LICENSE).

## Attribution

**TJ Coder CLI** is developed and maintained by [TJ Coder](mailto:tj@tjcoder.com) ([LinkedIn](https://www.linkedin.com/in/tjcoder) · [tjcoder-labs](https://github.com/tjcoder-labs)), part of the TJ Coder / AI Labs platform ecosystem of modern, AI-powered tooling for developers.
