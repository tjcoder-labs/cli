# TJ Coder CLI

> An open source AI agent for your terminal, and a private MCP tunnel that lets Claude, ChatGPT, Grok and Codex work on your machine.

[Quick start](https://tjcoder.com/docs/quick-start) · [Docs](https://tjcoder.com/docs) · [Connect your AI app](https://tjcoder.com/connect) · [Source](https://github.com/tjcoder-labs/cli)

## Connect your AI app

In the folder you want it to work in:

```bash
npx @tjcoder/cli mcp tunnel --save
```

It signs you in if needed and prints a private link. Add that link to Claude, ChatGPT, Grok or Codex as a custom connector ([guides](https://tjcoder.com/docs)). `--save` keeps the same link after sleep and restarts. Treat the link like a password: anyone who has it can run tools on your machine. `sudo` always waits for your approval.

## The terminal agent

`coder` is a Go TUI that pairs a conversational AI agent with real
developer tools, streams the model's reasoning live in a "cognition"
pane, and ships 7 specialized agents plus 34 tools. It defaults to the
TJ Coder ergo gateway (provider `tjcoder`; sign in via `/providers` or
`/login`) and its three experimental TJ Coder models. It can instead use
local Ollama models (`--provider ollama`, so your code never leaves your
machine), Ollama Cloud or Google Gemini. This package is the npm
distribution: it downloads the right prebuilt binary for your platform on
`npm install`, so you don't need a Go toolchain.

## Install

```bash
npm install -g @tjcoder/cli
```

That's it. After install, `coder` is on your `PATH`:

```bash
coder --version
```

### Prerequisites

`coder` itself is a self-contained Go binary. The only requirement is
`node >= 18` (to run the postinstall downloader). To actually use the
TUI you'll also need one LLM provider:

- **TJ Coder gateway (default)**: run `coder`, then sign in via
  `/providers` → `tjcoder` → Login (or `/login`). Nothing else to install.
- **Local Ollama (optional)**: an [Ollama](https://ollama.com) server
  (default: `http://localhost:11434`) with at least one model pulled
  (`ollama pull gemma4:cloud` or similar), used with `--provider ollama`.

Want local Ollama too? The shell installer can set it up in one go:

```bash
curl -fsSL https://tjcoder.com/install.sh | INSTALL_OLLAMA=1 bash
```

## Features

- **Live cognition pane**: watch the model reason in real time
- **7 specialized agents**: software engineer, terminal specialist, code reviewer, Android assistant, cloud expert, social researcher, storyteller
- **34 tools**: filesystem, shell, Git, browser automation (CDP), Cloudflare DNS, email, and more
- **Multi-line paste**: paste code blocks or documents; they're kept as one message
- **Voice**: spoken replies and dictation on macOS and on Android with Termux (`/voice`, `/voice listen`)
- **Headless mode**: script it with `coder -p "…"` for CI and automation
- **Session persistence**: conversation history, tasks, and memories survive across runs
- **Provider priority**: defaults to the TJ Coder gateway (`tjcoder`), then local Ollama, then Ollama Cloud; use `--provider ollama` to keep everything on your machine

## TJ Coder models (experimental)

Signing in to the `tjcoder` provider unlocks three **experimental** TJ Coder
fine-tuned models:

| Model id | Tier |
|---|---|
| `tjcoder/ergo-flash:cloud` | Fast: quick, economical answers |
| `tjcoder/ergo-pro:cloud` | Balanced: the default |
| `tjcoder/ergo-genius:cloud` | Most capable: deepest reasoning for hard problems |

They are experimental: behaviour, speed and pricing may change between
releases. Usage is billed to your TJ Coder wallet (`/balance`).

**Sign in:** run `coder`, type `/providers`, select `tjcoder`, then
**Login (device code)** (`/login` is a shortcut that also lets you switch
account or provider). Enter your email and
approve the sign-in in your browser with the code shown. If another
provider is active, choose **Activate** (or `/providers use tjcoder`). The
key is kept in your OS keychain and reused by headless runs; `/logout`
signs out. In CI, set `ERGO_API_KEY` instead.

**Pick a model:** `/model` in the TUI, or `--model tjcoder/ergo-genius:cloud`
on the command line. `coder --provider tjcoder models` lists what your
account can use. The choice is remembered between sessions.

**Non-interactive:**

```bash
coder --provider tjcoder --model tjcoder/ergo-pro:cloud -p "Summarize this repo"
```

A headless run whose final reply is empty exits with status 1 and a
message on stderr.

## Updating

```bash
npm update -g @tjcoder/cli
```

The `postinstall` hook is idempotent and won't redownload a binary
that's already present.

## Uninstalling

```bash
npm uninstall -g @tjcoder/cli
```

The `preuninstall` hook removes the cached binary.

## Usage

```bash
coder                              # launch the TUI
coder --version                    # print version and exit
coder --provider tjcoder --model tjcoder/ergo-pro:cloud -p "…"   # one-shot prompt
coder --provider ollama --host http://localhost:11434
coder --provider gemini --gemini-api-key $GEMINI_API_KEY
coder --provider gemini models     # list available Gemini models
coder --workspace-root ~/code/foo
coder --model tjcoder/ergo-flash:cloud
coder --timeout 30m
```

### Environment variables

| Var | Default | Purpose |
|---|---|---|
| `ERGO_API_KEY` | _(unset)_ | TJ Coder gateway key for CI, instead of signing in |
| `GEMINI_API_KEY` | _(required for gemini)_ | API key for Google's Gemini API |
| `CODER_HTTP_TIMEOUT` | `5m` | HTTP client timeout (`time.ParseDuration`) |
| `CODER_CLI_REPO` | `tjcoder-labs/cli` | Override the GitHub repo used by `postinstall` |
| `CODER_CLI_VERSION` | _(matches this package)_ | Pin a specific `coder` binary version |
| `CODER_CLI_REQUIRE_DOWNLOAD` | _(unset)_ | Set to `1` to make a failed download fatal |

## Pinning a version

```bash
# install a specific coder version regardless of the @tjcoder/cli wrapper version
CODER_CLI_VERSION=v0.9.166 npm install -g @tjcoder/cli
```

## Troubleshooting

**`coder: native binary not found at .../lib/coder`**

The postinstall hook was skipped. Re-run with scripts enabled:

```bash
npm rebuild @tjcoder/cli
# or
npm install -g @tjcoder/cli --foreground-scripts
```

**`coder: download failed: 404 ...`**

There is no published release for your platform/arch, or the version
you pinned doesn't exist. Try a different version, or fall back to the
Go-based installer:

```bash
curl -fsSL https://tjcoder.com/install.sh | bash
```

## License

MIT. See the [LICENSE](./LICENSE) file. Built by [TJ Coder / AI Labs](https://github.com/tjcoder-labs).