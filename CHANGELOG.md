# Changelog

<!-- Generated from release-notes/releases.json by `go run ./cmd/releasenotes`. Do not edit by hand. -->

All notable changes to Coder CLI. The source of truth is [release-notes/releases.json](release-notes/releases.json).

## 0.9.343 — 2026-12-26

**See which phone approved it.** A sudo card that was answered on your phone now says so, with the phone's name.

### Changed

- When a sudo command is approved or denied on your phone, the card in the terminal says Approved or Denied and names the phone, instead of cancelled.
- When you answer in the terminal first, the phone shows how it ended there before the question goes away.

## 0.9.342 — 2026-12-26

**Approve sudo from your phone.** When an AI app needs sudo through your tunnel, Ergo Sentinel on your phone asks too, and you can type the password there.

### Added

- A sudo command that comes in through an MCP tunnel is asked on your phone at the same time as in the terminal. The first answer counts, and the other one closes.
  The password is encrypted on the phone for this computer, so no server can read it. An approval from the phone is for one command only. CODER_PHONE_SUDO=0 turns it off. Needs Ergo Sentinel 1.3.80.
- coder mcp tunnel --headless --phone-sudo lets a tunnel without a terminal UI ask on the phone. Without it, sudo stays denied there.

### Fixed

- A sudo command through a tunnel that runs for long becomes a background job, instead of being stopped when the call ends.

## 0.9.341 — 2026-12-24

**Update on your phone.** Termux installs update themselves, and /update restarts with your tunnel.

### Added

- On Android, coder update and /update pull and rebuild a source install.

### Changed

- /update restarts coder on the new version and reopens an open MCP tunnel.

### Fixed

- Restarting a session that was started with --code no longer fails on the used code.

## 0.9.340 — 2026-12-24

**Rename from the session.** Name a computer with /rename, with safer slash commands over MCP.

### Added

- /rename &lt;name&gt; names this computer for MCP tunnels. On a headless tunnel an MCP consumer can run it too.

### Changed

- Slash commands run by a tool return what they printed, and unknown commands fail.

### Fixed

- MCP consumers can no longer quit, sign out, clear history or run a shell command through slash commands, and specialists no longer get tools switched off in /tools.

## 0.9.339 — 2026-12-24

**Switched-off tools stay off.** A tool you uncheck in /tools is no longer offered over MCP.

### Fixed

- MCP tunnels no longer list or run tools switched off in /tools. The choice now holds across agent switches and restarts, and /tools shows the tunnel-only tools too.

## 0.9.338 — 2026-12-24

**Two identical phones stay apart.** Each install keeps its own computer name.

### Fixed

- Two devices of the same model no longer share one name in the connector. The tunnel now sends a hashed install id.

## 0.9.337 — 2026-12-24

**Know which computer is connected.** Each computer has a name you can ask for, and a live tunnel says so.

### Added

- Computers are named as the system names them (a Mac's computer name, a phone's model). coder mcp tunnel --name changes it.

### Changed

- Linking with a setup code now shows the account, computer, folder and system before you agree.
- A live tunnel is marked in the tunnel bar and at the top of What's New.

## 0.9.336 — 2026-12-23

**Connect a computer in one command.** Copy one command from the TJ Coder connect page to install the CLI, sign in and open a tunnel.

### Added

- coder mcp tunnel --code signs this computer in with a one-time code from the connect page, then opens the tunnel.
  It names the account and asks before connecting.
- The one-line installer accepts --code too, and goes straight into the tunnel when it finishes.

## 0.9.335 — 2026-12-23

**Labelled tools.** AI apps can tell which tools only read and which can change things.

### Added

- Every tool a tunnel offers now has a readable name and says whether it only reads or can change things.
  Claude and ChatGPT use this to decide when to ask you first.

## 0.9.334 — 2026-12-23

**Heard on a silenced phone.** On Android, spoken replies and announcements use the media volume.

### Fixed

- On Android, the voice can be heard when the phone is on silent or vibrate.
  It used the notification volume. The tones already used the media volume.

## 0.9.333 — 2026-12-23

**Announcements you can hear.** An agent can tell you something out loud on your device, and changes to tasks and memories no longer get lost.

### Added

- The announce tool plays a tone, says a short line, and plays a tone.
  The agent can use it, and so can Claude, ChatGPT or Grok over an MCP tunnel, for example at the end of a long job. It works with voice mode off.

### Changed

- On a call, the tone for your turn plays before the microphone opens.
  The recognizer used to drown it out.

### Fixed

- Task and memory changes made over an MCP tunnel are saved at once, and the app no longer overwrites them.
  A deleted task stays deleted.
- A specialist that is still running cannot be resumed a second time, and a failed resume keeps its conversation.

## 0.9.332 — 2026-12-23

**Resumable specialists.** A delegation can now be resumed with its context intact, so a specialist that stopped for the user can keep going instead of starting over.

### Added

- Delegations can be resumed with collect(id=..., resume="...") to continue the same specialist conversation.
  Every delegation has a session id. A finished or waiting specialist can be resumed with a follow-up note or the user's answer, preserving its transcript across a TUI restart. Resuming is preferred over a fresh delegation when following up on earlier work.
- A specialist that needs the user now suspends itself with a question the coordinator can answer or relay.
  Specialists no longer draw their own question cards. Their ask_user questions come back to the coordinator, which answers from context or asks the user, then resumes the same thread.

## 0.9.330 — 2026-12-23

**Voice cues that ring true.** Voice call sound cues are hand-picked recordings, and they play in the right order so the listening tone is never swallowed by the microphone.

### Changed

- Voice call sound cues are now hand-picked recordings instead of synthesized tones.
  The six cues are embedded mono WAV recordings chosen by ear, so every call sounds exactly as intended.
- The listening cue now finishes before the microphone opens, so it is never cut off.
  On Android the speech recognizer ducks other audio as it starts; the cue is played out first, then the microphone opens.

## 0.9.329 — 2026-12-23

**Sound cues for voice calls.** Short tones tell you when it is your turn, and a pause in the middle of a sentence no longer sends half of it.

### Added

- Voice calls play short tones: your turn, heard you, working, done, error, and a question that needs you. (`/config`)
  Sound cues on a call in /config turns them off.

### Changed

- The voice has more of its ship's computer manner.

### Fixed

- A sentence that stops at a word like "for" or "and" waits up to four seconds for the rest, instead of being sent in two halves.

## 0.9.328 — 2026-12-23

**A voice that keeps up.** Voice replies start seconds sooner, long jobs come with short spoken updates, and the voice has some character.

### Added

- During longer work, the agent says in a short line what it is doing.
  A small, fast model writes the lines from the tool log. Voice progress model in /config picks the model or turns them off.
- On a call, the agent talks like a calm ship's computer with a dry sense of humor.
  The work still comes first.

### Changed

- The agent starts talking as soon as its first sentence is written, instead of when the whole turn is over.
- On Android, spoken replies start more than a second sooner.
  The phone's speech engine is kept ready while voice is on.
- On Android, the agent waits while you are still talking.
- Esc keeps the agent quiet until your next message.

### Fixed

- On Android, words are no longer lost when the recognizer ends with an error.
- On Android, local MCP servers that start other programs, such as npx, now run.

## 0.9.327 — 2026-12-23

**Voice that works like a phone call.** Talk, pause, and the agent answers in a sentence or two. It no longer hears itself, repeats itself or reads out its working.

### Added

- /voice call turns on spoken replies and the microphone together. (`/voice`)
- /mcp add --global sets up an MCP server once for every folder. (`/mcp`)
  A folder's own server wins over a global one of the same name.

### Changed

- With voice on, the agent answers in a sentence or two, as it would on the phone.
  The full reply stays on screen. Only the answer is spoken, not what it writes between tool calls.
- A pause sends what you said.
  On a Mac, it used to wait for a 30 second timer.
- The microphone closes while the agent talks, and opens again right after.
  Press Esc to cut a reply short. This replaces talking over a reply, which let the agent hear itself.
- /reinvoke now just relaunches, from any folder, and never builds. To build first, use /reinvoke build [path]. (`/reinvoke`)
  It keeps the session, arguments and tunnel link, and starts the newest installed version. The path to your clone is remembered.

### Fixed

- The agent no longer hears its own voice and answers itself.
- Recognizer errors such as ERROR_SPEECH_TIMEOUT are no longer sent as messages.
- Stopping a spoken reply on Termux stops everything after the current sentence.
  The rest used to play on in the background.
- Reasoning, code, tables, links and prompts are never read aloud, and a repeated word such as a second yes is no longer dropped.
- Spoken replies start sooner on a Mac.
  The speech helper is compiled once instead of before every reply.

## 0.9.325 — 2026-12-23

**Voice works on Termux, and sounds natural.** /voice listen now transcribes speech on Android through Termux, spoken replies use the Android voice instead of espeak, you can talk over a reply to stop it, and the voice no longer echoes itself or reads out markdown.

### Added

- /voice listen works on Termux, using the phone's speech recognizer through termux-speech-to-text.
  Requires the Termux:API app. The microphone stays on across pauses until /voice stop, adding each fragment to the input field.
- Spoken replies on Termux use the Android TTS engine, a natural voice instead of espeak.
  termux-tts-speak is preferred when available. A configured voice name selects the TTS engine id.
- Starting to speak stops the spoken reply, so you can talk over it without pressing Esc.
  The first recognized fragment during /voice listen cuts off any reply that is being spoken.
- A new Auto-send each dictation setting in /config sends each transcribed fragment as its own message.
  Without it, fragments collect in the input field until you press Enter.

### Changed

- What's New now shows every earlier release below the new ones, newest first with dates, and scrolls all the way back. (`/whatsnew`)
  Before, it stopped after five releases. /whatsnew opens the same history at any time.
- The agent now makes up to 40 tool calls in a turn before asking to continue, up from 8. (`/config`)
  Projects that already have a saved config keep their own limit. Change it with Tool steps per turn in /config.

### Fixed

- The microphone no longer picks up and re-transcribes the reply being spoken.
  Each recognition pass waits until speech has finished.
- Spoken replies no longer read out markdown, HTML tags, code or links.
  They are stripped before the text reaches the TTS engine.
- Pausing while dictating no longer resets or repeats the last words.
  Each fragment is added to what came before, and overlapping words are trimmed.
- Messages the agent writes between tool calls no longer run together.
  The first message after a tool call now starts a new paragraph, in the app, in headless output and in spoken replies.
- Code search works again on Mac hosts in SSH workspaces.
  Without ripgrep on the host, the search skipped every folder and reported no matches.
- Stopping a repeating /watch keeps its last output on screen. (`/watch`)
  Stopping in the middle of a run used to clear the canvas.
- A question or sudo approval no longer waits unseen behind an open pane.
  If the agent opened the pane, it closes to show the card. If you opened it, the pane says an answer is needed.

## 0.9.311 — 2026-12-22

**The tunnel bar tells you when your minutes are used up.** If the relay refuses to open a tunnel because your monthly minutes are used up, the tunnel bar now stays up with the reason, when your minutes reset, and F9 or /upgrade to open your plans. /mcp tunnel stop dismisses it.

### Fixed

- When your monthly MCP tunnel minutes are used up, starting a tunnel now keeps the tunnel bar up with the reason, the reset date and F9 or /upgrade.
  Covers /mcp tunnel and coder mcp tunnel --save. Before, the refusal only appeared as one line in the activity log. /mcp tunnel stop dismisses the notice.

## 0.9.310 — 2026-12-21

**The MCP tunnel bar shows your monthly minutes and how to upgrade.** The tunnel bar now shows connected minutes used out of your plan's monthly total (or unlimited), flags quota and plan problems instead of failing silently, and F9 or the new /upgrade command opens your plans at mcp.tjcoder.com.

### Added

- The MCP tunnel bar shows minutes used this month, such as 142 of 300 min, or unlimited on uncapped plans.
  Uses the plan and usage the relay reports when the tunnel opens, and counts up while the stream is connected. A relay that returns usage on heartbeats keeps it exact.
- Quota and plan notices from the relay now appear in the bar and the activity log, with a warning once at 80% of a capped plan.
  The CLI now reads the relay's notice events (monthly minutes exhausted, plan changed). Opening a tunnel when the month's minutes are used up shows the upgrade link and reset date instead of a bare HTTP 429.
- New /upgrade command, and F9 while a tunnel is open, open your MCP plans at mcp.tjcoder.com.
  Only pages on mcp.tjcoder.com are opened.

## 0.9.308 — 2026-12-20

**MCP HTTP servers accept a bearer token and custom headers.** /mcp add now takes --bearer and --header flags for HTTP MCP servers, so integrations like Heygen that require an Authorization header can connect without editing JSON config.

### Added

- /mcp add accepts --bearer &lt;token&gt; and --header Key=Value for HTTP servers, applied to every request including the initialize handshake. (`/mcp`)
  Static layer-1 auth: the bearer token becomes an Authorization: Bearer header and custom headers are sent verbatim. The token and headers are persisted in config (bearer_token / headers) and survive restart; they are never echoed into the activity log or status output.

## 0.9.307 — 2026-12-20

**Tunnel calls that need you wait for the turn, and /reinvoke keeps the tunnel.** A sudo command or ask_user call that arrives over the tunnel during a running turn now waits for the turn to finish instead of failing, and /reinvoke reopens a running tunnel on the same link.

### Fixed

- MCP tunnel calls that need you now wait for the current turn instead of failing.
  Sudo-bearing run_command and ask_user calls must not interleave their approval card with a running turn. They used to fail at once with 'interactive session is busy'. They now wait, re-checking every half second, and run as soon as the turn ends; the activity pane notes the wait. They give up only at the call's own deadline. Other tunnel calls already ran alongside a turn and still do.
- /reinvoke keeps a running MCP tunnel.
  The relaunched process used to come back without its tunnel, so consumers lost the connection until /mcp tunnel was run again. /reinvoke now saves the running tunnel and the new process reopens it, reattaching to the same link.

## 0.9.306 — 2026-12-20

**What's New pane after each upgrade.** After an upgrade, the app opens a dismissible What's New pane built from the bundled release notes, once per version. /whatsnew shows it again at any time.

### Added

- A What's New pane opens once after each upgrade.
  It lists every release between the version you last saw and the one now running (up to five, newest first) from the release notes bundled in the binary. Arrow keys scroll; Enter, Esc or q close it. A first install only records the version. It waits until after sign-in when coder mcp tunnel opens the sign-in form.
- /whatsnew shows the release notes for this version, or for a version you name (for example /whatsnew 0.9.305). (`/whatsnew`)

## 0.9.305 — 2026-12-20

**coder mcp tunnel opens the app and signs you in.** On a terminal, coder mcp tunnel now opens the interactive app, shows the sign-in form if you are not signed in yet, and opens the tunnel as soon as you are. --headless keeps the old background tunnel and is chosen automatically when there is no terminal.

### Added

- coder mcp tunnel opens the interactive app and signs you in first when needed.
  A first run of npx @tjcoder/cli mcp tunnel no longer stops with 'sign in with /login first': the sign-in form (email link and code, like /login) opens, and the tunnel starts once sign-in succeeds. --save saves the link as soon as the tunnel is ready. In the app, sudo goes through the usual approval prompt.
- coder mcp tunnel --headless runs the tunnel without the app.
  Activity goes to stderr, a prior /login is required and sudo is denied, as before. It is chosen automatically when stderr is not a terminal. Piped stdin or stdout still selects the local MCP server. --show-commands applies to headless tunnels.

### Fixed

- /mcp tunnel lists its subcommands before you type a space, with stop first.
  Typing /mcp tunnel now shows stop, show, hide, copy and save straight away; stop comes first so it stays visible on narrow terminals.

## 0.9.304 — 2026-12-20

**MCP tunnels reconnect on their own, stay responsive, and show where they run.** Tunnels now recover from sleep, network changes and outages without restarting the CLI, calls no longer queue behind one slow command, a saved tunnel survives exit and reattaches to the same URL, each tunnel reports its host name and folder to the dashboard, and --show-commands prints full tool calls in the activity log.

### Added

- Each MCP tunnel reports its host name, folder, OS and CLI version, so the mcp.tjcoder.com dashboard can tell tunnels apart.
  The relay sends {host:{hostname,cwd,os,client,clientVersion}} when it creates a tunnel and with every heartbeat, so a reattached tunnel also shows current details. cwd is the workspace the tunnel exposes. No secrets are sent. Set CODER_MCP_HIDE_HOST=1 to send nothing. Needs server 1.1.807+.
- coder mcp tunnel --show-commands prints full tool calls in the activity log.
  Off by default: the log keeps summarising calls (for example 'git (arguments hidden)'). With --show-commands or CODER_MCP_SHOW_COMMANDS=1 it shows full commands, paths and plain argument values. Secret-looking values (Authorization and Bearer headers, password, token and api-key flags and assignments, user:pass, URL passwords, long token-like strings) are still replaced with [redacted], file and message bodies are shown by size only, and terminal control characters are stripped.

### Fixed

- MCP tunnels reconnect after sleep, network changes and outages without restarting the CLI.
  Over HTTPS the stream, heartbeats and replies share one HTTP/2 connection. After sleep or a network change that connection could be dead with no error, and each /connect attempt queued behind it and waited forever, because the stream idle timer only starts once headers arrive. The relay now has its own transport with HTTP/2 health pings (dead connections are closed within about 25s), bounds each connect attempt to 30s, and drops pooled connections before every retry. It also no longer gives up on its own copy of the creation-time expiry: the relay decides when a session ends (401), so a session the server extended keeps reconnecting.
- MCP tunnel calls no longer queue behind one slow tool call.
  mcpserver.Server held one mutex for every request, including ping and tools/list, so a long run_command (or a sudo call awaiting approval) stalled the whole tunnel. Lifecycle methods now take no lock, read-only and job-guarded tools (run_command, read_file, search_code, background_job, …) share a read lock, and only state-changing tools run exclusively.
- The relay no longer drops a healthy stream when every slot is busy.
  With 8 calls in flight the stream reader blocked, stopped seeing keepalives, hit its 35s idle timeout and redialled, and the server then failed every pending request. The reader now never blocks: a request beyond the 8 slots gets an immediate 'host busy' error, and a malformed message is skipped instead of tearing the stream down.
- Long MCP calls still deliver their result.
  The reply POST shared the handler's 115s context, so a call that used its budget could not answer. Replies now use their own 15s context, the handler budget is 110s (under the relay's 120s), and run_command promotes a still-running command to a job 5s before the caller's deadline instead of being killed with the call.
- Over MCP, run_command waits for the inline result (up to 90s) instead of promoting after 1.5s.
  MCP callers cannot receive a promoted job's final result, so promotion after 1.5s forced extra background_job round trips through the tunnel. MCP calls default to a 90s wait window (still capped by the call's deadline); the tool description now says MCP callers must poll.
- A failed MCP tool call returns the command's output, not only the error.
  Handle replaced the result with 'tool X failed: …'; it now uses tools.FailureText like the model runner.
- Standalone tunnels no longer rewrite the whole session file after every call, and job completion no longer races it.
  Only state-changing tools persist after a call. Promoted and background jobs' completion saves are deferred until no call holds the lock, and notices and snapshots are taken under the job mutex.
- `coder mcp tunnel --save` now actually keeps the tunnel across exits.
  Exit always DELETEd the session and wiped the saved entry, so a later run could never reattach. With --save, a signal now detaches without revoking (reattach within the relay's outage grace, 30 minutes by default and longer on paid plans); without --save, exit revokes and clears as before. A saved session that is no longer valid falls back to a new tunnel with a clearly announced NEW URL, in the TUI as well.
- The standalone tunnel no longer clobbers or wipes config.json.
  It wrote back a config snapshot read at startup, undoing changes made meanwhile, and after a parse failure overwrote the file with defaults. It now re-reads and changes only the mcp_tunnel key, and never rewrites a config it could not parse.
- The context bar now picks up git branch switches.
  The cached branch name was never refreshed once non-empty; it is now refreshed in the background after a few seconds.

## 0.9.303 — 2026-12-14

**Typing is instant again: no git fork per keystroke.** The context bar's git-branch annotation used to run `git rev-parse` as a subprocess on every keystroke, which lagged typing badly on Intel macOS. The branch is now cached and refreshed asynchronously in the background.

### Fixed

- Typing no longer lags on Intel macOS: the context bar's git-branch annotation is cached instead of forking `git rev-parse` on every keystroke.
  gitBranchName used to run a git subprocess on every SetChangedFunc → refreshContextBar, one fork per keypress. The branch name is now cached and refreshed at most once every few seconds on a background goroutine, so the keystroke path never spawns a process.

## 0.9.302 — 2026-12-06

**run_command answers fast commands at once and promotes slow ones in place.** run_command now waits briefly for a command: quick ones return their output in the same call, in the same format as before, including over the MCP tunnel, and slow ones become a background job without being restarted. Builds on TJ's async-run-command work.

### Added

- run_command takes wait_ms (default 1500): a command that finishes in time returns its output inline, in the same format as the previous synchronous run_command. (`/tools`)
  A command still running when the window closes is promoted to a background job in place: the same process keeps running, output so far is carried into the job log and returned with the job id, and nothing is re-run. wait_ms=0 or background=true returns a job id immediately. Builds on TJ's async-run-command branch: its result queue, resume hook and tests were reused.
- A promoted command's final result is fed back into the conversation, and a finished turn continues with it automatically.
  The result arrives as a system message before the next model call. If no turn is running, a continuation turn starts without re-sending your last message. A result that lands during a turn's final reply still resumes once the turn ends. Over the MCP tunnel the caller polls background_job instead, and the TUI agent is not woken.

### Changed

- timeout_seconds bounds the whole run of a foreground command, even after promotion, and the timeout kills the command's whole process group.
  Only background=true jobs keep the one-hour minimum. Cancelling a turn while a command is still in its wait window kills it as before; once promoted it runs until it exits or its timeout.
- A promoted run_command's final result keeps the command's output next to the error, including exit code and duration.
  Inline (non-promoted) results, including MCP replies and the tool message for a command that finished in the wait window, keep the previous synchronous format: combined output only, and a failing command is reported as "command failed: ..." with that output on the Result, the same way CombinedOutput did. Promoted jobs may add a status footer when they later finish.

### Fixed

- run_command and background jobs no longer fail with "mkdir /.ergo-cli-go: read-only file system" when the workspace root is / or empty.
  Job folders are created only when a command is promoted, and a workspace root of / or empty falls back to the user cache folder (coder/jobs), then the temp folder. Nothing is ever created at a filesystem root, so a tunnel started from / on macOS keeps working.

## 0.9.286 — 2026-11-28

**Restore the approved sign-in wording.** The sign-in menu, email form, code and success screens, and failure messages now use the approved wording. Layout for short and narrow terminals, environment-key handling, and heading alignment are unchanged.

### Changed

- Sign-in copy matches the approved wording: the /login menu, the email form, Contacting TJ Coder AI Labs, the code and success screens, and every failure message. (`/login`, `/logout`, `/providers`)
  Startup now says to type a message or /login to get started. Help lists /login [provider]  sign in or switch provider. A signed-in session shows Balance: checking… until the wallet is known. Switch account signs this device out first. Failures are titled Sign-in didn't complete and offer Try again and Back.

## 0.9.285 — 2026-11-28

**One sign-in menu for /login, a first message, and a rejected key.** /login is now a single sign-in menu: sign in, switch account, sign out, pick another provider, or open the wallet. The same menu appears when you send a first message while signed out and when the gateway rejects your key, instead of a red error. Coder no longer opens a sign-in form on launch.

### Added

- /login opens one sign-in menu that adapts to your account: Get started when signed out, an account menu when signed in, and Sign in again when the gateway has rejected your key. (`/login`, `/logout`, `/providers`)
  Signed in, it offers Switch account (signs this device out first, then asks for the new email), Sign out (returns to Get started), and Open wallet. Every state also offers Use a different provider (Ollama, Ollama Cloud, or any provider you added) and Configure providers. If you sent a message while signed out, Try again resends it.
- /login &lt;provider&gt; goes straight to a provider and the names autocomplete: tjcoder signs in with your email, ollama switches to local Ollama, and ollama-cloud asks for its API key first. (`/login`, `/providers`)
  An unknown name lists the providers you have. /providers use now also saves the choice for the next launch, like Activate in the provider manager.
- After you sign in with a message waiting, the success screen offers Send my message. Nothing is sent until you choose it. (`/login`)

### Changed

- Sending a first message while signed out, or a key the gateway rejects, now opens the sign-in menu instead of the sign-in form or a red error.
  Your message stays in the input while you decide, and the rejected-key menu offers Try again to resend the turn. A suspended account (account_inactive) and out-of-credits (402) still show their own errors, because signing in again would not fix them.
- The sign-in screens are reworded and titled Sign in. Failures now offer Try again and Back.
  The email form explains the link and the $5 credit for new accounts, then shows Contacting TJ Coder AI Labs and a Check your email screen. The code and success screens switch to a compact layout on narrow or short terminals (such as Termux) so the email, the code, and the buttons stay on screen. The agent list on the success screen now lines up in one column.
- Coder no longer opens the sign-in form when it starts signed out. It adds a hint to the activity panel and skips the startup cognition recap until you sign in. (`/login`)

### Fixed

- Modal headings such as SIGN IN now line up with the fields and lists under them instead of sitting one column to the left.

## 0.9.284 — 2026-11-28

**Reveal the MCP tunnel link without function keys.** Devices without function keys, such as Termux, can now show, hide, and copy the MCP tunnel link with /mcp tunnel show, hide, and copy. A saved tunnel also survives a clean TUI exit so a later /mcp tunnel can reattach until you stop it or it expires.

### Added

- /mcp tunnel show, hide, and copy reveal, mask, and copy the tunnel link the same way F7 and F8 do, so the link is reachable without function keys. (`/mcp`)
  The banner, /mcp help, tips, and autocomplete mention the new subcommands alongside F7 and F8. The URL is never written to activity or history. Copy still requires the token to be revealed first.

### Fixed

- /mcp tunnel save now keeps the relay token across a clean TUI exit so a later /mcp tunnel can reattach to the same link until you stop it or it expires.
  Exit no longer revokes a saved session or clears its credentials. /mcp tunnel stop still revokes the link and clears the save. Unsaved tunnels are still revoked on exit.

## 0.9.283 — 2026-11-27

**Clearer watch, usage, and canvas guidance for agents.** Agents are steered to open live command output in the canvas watch, to invoke /usage and /balance for the user, and to stop offering VS Code at session start.

### Changed

- The software-engineer prompt and the ui_control, invoke_cli_command, and run_command tools now distinguish canvas watch from run_command, and invoke_cli_command examples include usage and balance.
  Live output such as a dev server or tail -f should use ui_control canvas watch and be stopped when done. Session tokens and spend should be opened with invoke_cli_command. /compact may be suggested when context is low, but is not invoked unless the user asks.
- The terminal-specialist agent can now use ui_control and invoke_cli_command, and no longer asks to co-develop in VS Code at session start.
- The default environment template no longer asks the user to co-develop in VS Code or to use open_in_ide at session start; it points at the TUI canvas instead.

## 0.9.281 — 2026-11-27

**Patch release.** Routine patch release.

### Changed

- Routine patch release with no user-facing changes.

## 0.9.280 — 2026-11-26

**Async delegation so Ergo never blocks while specialists work.** Ergo's delegate tool now returns immediately with a delegation ID; the specialist runs in the background while Ergo keeps orchestrating, and a new collect tool merges the specialist's report, tasks, and memories back into the session.

### Added

- delegate now starts a specialist in the background and returns a delegation ID instead of blocking the coordinator loop. (`/delegate`)
  Independent specialists can run in parallel. The specialist's finished report is auto-delivered to the conversation, and its isolated transcript is saved under .ergo-cli-go/delegations/.
- new collect tool retrieves a delegation's result and merges the specialist's shared tasks and memories into the session exactly once. (`/collect`)
  collect returns 'running' until the specialist finishes, then merges shared state and returns the full report.

### Fixed

- /config no longer freezes while enumerating installed voices; the list loads in the background and fills in when ready.
  Opening the config modal now warms the voice cache on a background goroutine and shows a 'loading voices…' placeholder until enumeration completes, instead of blocking the UI on the system voice listing.
- Background specialists no longer pop the interactive tool-budget card into the live TUI.
  A delegated specialist that hits its tool-call budget now produces a headless checkpoint response instead of stealing the user's focus with a Continue prompt.

## 0.9.279 — 2026-11-25

**Attach files to emails sent with the resend tool.** The resend tool's send action accepts an attachments list of file paths, reads each file, and attaches it with an inferred MIME type so invoices and other documents can be emailed directly.

### Added

- resend send now takes an attachments array of file paths; each file is read and attached with its basename and an inferred content type.
  Content types are inferred from the extension (html, txt, pdf, png, jpg, csv, json, zip, and more), falling back to application/octet-stream. Missing or empty files fail with a clear error before sending.

## 0.9.278 — 2026-11-24

**Count every open TUI and tag CLI usage.** Each TUI launch now has its own session, so two windows on one machine are counted separately, and calls to the tjcoder.com gateway identify themselves as the CLI.

### Added

- Each TUI launch sends a random session id with its heartbeat, so concurrent windows on the same machine are counted as separate open sessions.
  Older clients that do not send a session id keep working as before.
- Requests to the tjcoder.com gateway identify themselves as the Coder CLI, including the install and launch session when those ids already exist.
  Usage on the gateway is recorded as coming from the CLI rather than falling back to another source. Telemetry opt-out still applies: an install id is never created just to tag a request.

## 0.9.277 — 2026-11-23

**Watch a command's live output in the canvas.** The canvas can now stream a command's output, in color, as it runs. Start it with /watch, or let the agent open it, to follow a dev server, a log or a test run next to the conversation.

### Added

- /watch &lt;command&gt; streams the command's live, colorized output into the canvas.
  It reuses the canvas surface, so it has the same full-height layout, title row, Alt+C and /canvas toggle, Ctrl+E focus and theme. The command runs in the active local workspace on a pseudo-terminal, with FORCE_COLOR and CLICOLOR_FORCE set, so tools that only color a terminal still do. The last 5,000 lines are kept.
- /watch -n &lt;secs&gt; &lt;command&gt; re-runs a command on an interval, like watch, and shows each run's output in one update.
  Also /watch stop, restart, clear, close and status. --no-pty uses pipes instead of a terminal. Running /watch on its own shows or hides the watch canvas, and opening a file in the canvas leaves the watch running in the background.
- Watch keys: with the canvas focused (Ctrl+E), f toggles follow, s stops, r re-runs, c clears and Esc returns to the input.
  Scrolling up pauses follow, and End or G resumes it.
- The agent can open the same canvas in watch mode with ui_control (panel canvas, command, optional interval_seconds) and end it with action stop.

### Changed

- Watched commands pass the same safety checks as run_command and never run sudo.
  Each watch runs in its own session and process group, away from the TUI's terminal. Stopping it, starting another or quitting coder ends the whole process group. Watches the agent starts stop after an hour, like background jobs.

## 0.9.276 — 2026-11-21

**See what every session costs in tokens.** Every model call's prompt and completion tokens are tracked per session, for every provider. The footer shows a running counter, /usage breaks totals down by model or gateway tier, and headless runs can report usage too.

### Added

- A compact token counter in the footer, such as ↑ 12.3k ↓ 4.5k tokens.
  Counts come from each provider's own usage report (the TJ Coder gateway, Ollama, Ollama Cloud, Gemini and OpenAI-compatible providers). When a provider reports nothing, tokens are estimated and marked with ~.
- /usage prints a table of requests, prompt, completion and total tokens by model or gateway tier, with a total row.
  A cost column appears only when the TJ Coder gateway prices the calls. A cost the gateway reports, including research sub-calls, searches and tool steps, is shown as is. Otherwise the cost is estimated from the gateway's published rates and marked ~. Local Ollama shows tokens only. When you are signed in, /usage and /balance show the same session spend, measured from your wallet.
- Headless runs: --format json adds a top-level usage object, and --usage writes a one-line summary to stderr.
  The usage object has this run's tokens, cost and per-model breakdown, plus the session total. If the reply is not a JSON object, stdout is left unchanged and the usage object goes to stderr.

### Changed

- Usage totals are saved in the session file, so /usage stays correct after a --session resume. Older session files still load.

## 0.9.275 — 2026-11-21

**Conversations follow your tjcoder.com account.** When you are signed in to the tjcoder.com gateway, each session's transcript is saved to your account's conversations in the background, whichever provider you chat with.

### Added

- Signed-in sessions sync their transcript (your messages, replies and tool calls) to your tjcoder.com conversations, including turns served by Ollama, OpenAI-compatible, Gemini or other providers.
  Sync runs in the background after each turn and never blocks or fails a turn. Unsynced turns stay in the session and are sent later, without duplicates, if you are offline. API keys, tokens and private keys are masked before upload. Each conversation records the provider, model, agent, working directory and CLI version.
- Opt out with CODER_TRANSCRIPT_SYNC=0 or "transcript_sync": false in prefs.json.
  Signed-out sessions never sync. /clear starts a new conversation.

## 0.9.274 — 2026-11-13

**Reliable background updates and conversation resume.** Background commands can deliver periodic progress without blocking the conversation. Reply sizing fits short panes better, and resuming after a break retains the true conversation gap.

### Added

- Background run_command jobs accept check_after_seconds for recurring progress updates without a blocking status check.
  Progress and completion updates are saved in the conversation and delivered to the next model request without interrupting an active response or starting a provider call while idle.

### Changed

- Reduced the transcript-aware reply word budget to better fit narrow, short panes.
- The agent now knows how long it has been since the last completed turn when a conversation resumes after a meaningful pause.
  The timestamp advances only after a completed assistant reply, so reopening the CLI preserves the original gap.

### Fixed

- Background job updates now persist through the live conversation without racing the TUI or disappearing after a turn.
- Session reloads retain the last completed interaction timestamp for accurate resume guidance.

## 0.9.273 — 2026-11-13

**Better package discovery.** Sharper npm and Homebrew metadata so the CLI is easier to find: keyword-rich descriptions and search terms that reflect its 7 agents and 30+ tools.

### Changed

- Updated the npm package description and keywords, and the Homebrew formula description, for better search discoverability.
  Now leads with open-source, terminal, AI coding assistant, Go, 7 agents, 30+ tools, and local/private Ollama.

## 0.9.272 — 2026-11-13

**Release hardening and docs.** Fixes a stale transcript assertion and documents reusable stored agent skills.

### Changed

- Added a proposal document for reusable stored agent skills.

### Fixed

- The submit deadlock regression test now asserts errors on the activity log and dismisses the retry card, matching current error handling.
  Errors no longer write to the transcript; they log to the activity pane and mount a retry card.

## 0.9.271 — 2026-11-13

**First-launch welcome and agent picker.** On your very first launch the CLI shows a short welcome document and opens the agent picker so you can choose how to get started.

### Added

- First launch renders a welcome (INTRO.md) describing each agent, then opens /agent so you can pick one.
  Shown once across all workspaces; the choice is stored in the cross-workspace prefs file.

## 0.9.270 — 2026-11-13

**Voice mode for any provider.** Telephone-style voice mode (/voice) speaks short summaries of assistant replies using the system TTS, with Esc barge-in to interrupt.

### Added

- New /voice toggle reads the assistant's first 1-2 sentences aloud via macOS say or Linux espeak. (`/voice`)
  Works with any provider and model; only a TTS binary on PATH is required.
- Press Esc while voice is speaking to barge in; the assistant yields with "Go ahead".

## 0.9.269 — 2026-11-13

**Patch bump.** Routine patch release.

### Changed

- Routine patch release with no user-facing changes.

## 0.9.268 — 2026-11-07

**Agent picks up MCP servers added in the TUI.** The in-TUI agent now receives tools from servers added with /mcp add, including later in the same turn.

### Fixed

- Tools from servers added with /mcp add (or restored from config) are now offered to the agent, including on the next model call of the same turn.
  MCP tools default to enabled, can be toggled in /tools, and stop being offered after /mcp remove.

## 0.9.267 — 2026-11-07

**Workspace-aware standalone MCP tunnel activity.** The themed standalone tunnel log now includes the last tool call, timestamp, tool name, and cwd without exposing secrets or changing JSON-RPC output.

### Changed

- Standalone tunnel activity includes safe session cwd and the most recent consumer tool invocation on start and completion lines.
  Uses the existing TUI theme and CLI painter, honors NO_COLOR and TERM=dumb, and keeps activity on stderr only.

## 0.9.266 — 2026-11-07

**Canvas-sized code excerpts and in-TUI settings from the software engineer.** The software-engineer agent now sizes code and config excerpts to the live canvas, switches panes contextually with ui_control, and opens pickers and settings for you with invoke_cli_command.

### Added

- tui_context now reports canvas_width_cols and canvas_visible_lines.
  Measured from the canvas viewport; when another panel is showing, the height is projected to the full right column the canvas will fill. Omitted before the layout is drawn.

### Changed

- The software-engineer prompt sizes canvas excerpts to the viewport, accounting for wrapped long lines, and prefers the relevant function or config section over the whole file.
  It re-evaluates ui_control every turn: canvas for code, config and docs, tasks or memories after changes, activity otherwise.
- The software engineer opens features, option pickers and settings (config, model, agent, providers, mcp) with invoke_cli_command instead of only telling you what to type.
  Destructive commands such as quit, clear, compact and logout still run only when you ask. ui_control and invoke_cli_command tool descriptions were updated to match.

## 0.9.265 — 2026-11-07

**Persistent MCP tunnels, live banner status and /mcp completions.** MCP tunnels now keep the same link across network changes and dropouts, the tunnel banner shows connections and in-flight tool calls, and /mcp completes as you type like /add.

### Added

- The interactive tunnel banner shows unique consumer connections, the tool call in flight (for example → run_command) and reconnecting... while the relay redials.
  Connections are counted by opaque server-assigned IDs; caller IP and user agent never reach the CLI. Consumers idle for five minutes drop off the count.
- /mcp now completes as you type with the same argument palette as /add: Tab inserts the highlighted option and Shift+Tab cycles.
  Suggestions cover list, status, add, remove, tunnel and tunnel stop, plus configured server names for remove. /mcp rm is accepted as an alias for /mcp remove.

### Changed

- coder mcp tunnel and /mcp tunnel reconnect automatically with the same capability URL after a dropout, sleep or network change.
  The relay redials the same session with backoff and keeps heartbeating; the server holds the link for a 10-minute reconnect grace within the unchanged one-hour maximum. A revoked or expired session ends the tunnel with a message instead of silently minting a new URL. Requires server 1.1.752 or later.

### Known limits

- The secret URL is still never written to activity or history; reconnect notices contain no link.

## 0.9.264 — 2026-11-07

**An input-style surface for the MCP tunnel banner.** The pinned interactive tunnel banner now has its own surface modeled after the chat input, instead of appearing as loose text above it.

### Changed

- The tunnel banner and input share the same themed background, focus-sensitive accent beam, symmetric edge padding and text insets. A root-colored gutter separates them into two sibling surfaces.
  The banner adds matching top/bottom breathing room and recalculates URL wrapping for the padded content width. It remains above the input without overlaying the conversation.

### Known limits

- Token masking by default, F7 show/hide, F8 exact-link copying, non-persistence and stop/exit scrubbing are unchanged. Restart the TUI after updating to see the surface.

## 0.9.263 — 2026-11-07

**Pinned, copyable interactive MCP tunnel links.** Interactive /mcp tunnel now pins its link above the chat input instead of overlaying a dialog, so copying does not collect chat text behind it.

### Added

- F7 reveals or hides the secret token (hidden by default). After revealing it, F8 requests an exact full-link clipboard copy through the terminal, even when the URL wraps.
  The bar documents both keys. If terminal clipboard support is unavailable, select the revealed URL-only rows instead. On keyboards using media function keys, use Fn+F7/F8.

### Changed

- The tunnel link stays in its own full-width, themed bar above the input. The URL has separate rows without transcript or side-panel text behind them; resizing and fullscreen keep it pinned.

### Security

- The secret remains in memory only, never activity/history. Stop immediately removes and scrubs the bar; TUI exit scrubs it and revokes as before. Copying requires explicitly revealing the token first.

### Known limits

- The link is the credential. Clipboard managers, terminal recording and screenshots can retain a revealed/copied link; keep it private and stop the tunnel to revoke it.
- Standalone tunnel pretty-printing, local stdio and sudo policy are unchanged. Restart the TUI after updating to use the new bar.

## 0.9.262 — 2026-11-07

**Themed activity for standalone MCP tunnels.** The terminal hosting coder mcp tunnel now shows consumer tool starts and success/error outcomes using the same theme and glyphs as the TUI.

### Added

- Public tunnel hosts print timestamped tool activity to stderr: the TUI’s Deep arrow, Bright bold success/error marks, and Text/Dim body/timestamp roles. NO_COLOR and TERM=dumb disable ANSI styling.

### Security

- Invocation summaries show safe paths, numeric controls and known executable names; credentials, full commands, tool contents, URLs and raw errors are withheld from activity output.
  Activity reports completion size/duration or a fixed-vocabulary failure reason. It is operator-terminal output only, not persisted history. The initial secret link display and protocol results remain unchanged.

### Known limits

- Local --stdio and piped modes remain clean JSON-RPC without activity output. Standalone sudo stays denied; interactive approval gates are unchanged.

## 0.9.261 — 2026-11-07

**Explicit MCP tunnels and contextual command tips.** Use coder mcp tunnel or /mcp tunnel to open a short-lived secret link; interactive calls reuse the live session and its user-controlled sudo gate.

### Added

- /mcp tunnel starts an outbound relay for the live interactive registry and workspace; /mcp tunnel stop or TUI exit revokes it. The capability URL and expiry appear in a non-persisted dialog.
- MCP input tips adapt to the subcommand, configured server names, login state and tunnel lifecycle, with escaped names and actionable usage.

### Changed

- coder mcp tunnel [--workspace-root DIR] is the explicit public command. Bare coder mcp on a terminal shows usage; --stdio and piped stdin/stdout remain local-only.

### Security

- Interactive MCP calls use the live session’s Prompter and SudoPolicy; only the TUI owner approves sudo and enters a masked password. Standalone tunnels still deny sudo.
  Consumers receive command output or a denial, never passwords or whether approval was once-only or session-wide. Calls reserve the interactive execution slot instead of racing an agent turn.

### Known limits

- The entire URL is a credential. Interactive sudo is user-gated, not unattended root. Allow sudo for this session is the existing explicit owner choice and applies to the shared session.
- No infrastructure, server routes or Slack integrations changed. Remote calls return a retryable tool error while the interactive agent is busy.

## 0.9.260 — 2026-11-07

**Ledger count skips expired entries.** manage_ledger count now totals every live ledger entry and ignores expired ones, instead of asking ListRecent for zero rows.

### Fixed

- Ledger count walks the full recent list, skips entries whose TTL has elapsed, and no longer calls ListRecent(0), which returned an empty set.

## 0.9.259 — 2026-11-07

**One secret link for remote MCP access.** The ephemeral MCP URL itself now grants access; consuming agents no longer need a separate Authorization header.

### Changed

- coder mcp prints one secret capability URL plus expiry. A consuming agent can initialize, list and call the local tools using that link alone.

### Security

- The URL contains a random 256-bit capability, hashed server-side and bound to session expiry/revocation. Relay credentials remain separate; capability guesses are rate-limited.

### Known limits

- Treat the entire URL as a secret. Do not post it publicly; proxy access logs and browser referrers can expose it. Anyone holding it can use the published tools until exit or expiry.
- Requires api.tjcoder.com host-session server 1.1.750 or newer. No Slack integration.

## 0.9.258 — 2026-11-07

**Ephemeral public MCP host sessions.** Publish Coder’s local interactive toolset to a remote MCP consumer with a short-lived, authenticated outbound relay.

### Added

- coder mcp publishes the default interactive tool registry, including files, shell, browser, tasks and memories. coder mcp --stdio serves local newline-delimited JSON-RPC without a relay.
- Public sessions use an outbound HTTPS stream, distinct host and invocation capabilities, 10-second heartbeats, 30-second leases and a one-hour hard expiry.

### Security

- Session-bound Bearer credentials, no public local listener or credential persistence, bounded messages/concurrency and disconnect revocation. Existing workspace rules and sudo denial remain.

### Known limits

- No Slack integration or re-export of Ergo server tools. Publishing deliberately delegates local tool use to the capability holder; this is not an OS sandbox.
- Requires the new api.tjcoder.com host-session routes. Resources, prompts, sampling, TUI attachment, imported MCP tool re-export, OAuth discovery and newer MCP revisions are not included.

## 0.9.257 — 2026-11-07

**Local MCP servers and connection visibility.** Complete the MCP client with stdio support, persistent argv configuration, tool listings and connection status.

### Added

- Connect local MCP servers with /mcp add &lt;name&gt; &lt;command&gt; [args...], restore them from config and stop their processes on removal or shutdown. (`/mcp`)
- /mcp list includes discovered tools and descriptions; /mcp status reports transport, target, last-observed connection state, tool count and errors.

### Fixed

- MCP initialization reports the running CLI version and initialized notifications omit the JSON-RPC id.

### Security

- Stdio uses newline-delimited JSON-RPC and direct argv execution with a restricted inherited environment; no shell or implicit credential forwarding.

### Known limits

- MCP_SPEC.md documents a proposed authenticated, ephemeral coder mcp gateway through api.tjcoder.com, based on ergo-ai-server tunnel/auth code. The tunnel, new routes and coder mcp subcommand are not implemented.

## 0.9.256 — 2026-11-06

**Interactive browser relay built into Coder.** Interactive Coder registers its own executable and keeps the local browser relay running until the TUI exits.

### Added

- Interactive native browser relay and coder browser-host register/unregister; no separate host binary required.

### Security

- Exact extension origin validation, separate owner-only Unix command and extension sockets, and session-bound cleanup; CDP remains unchanged.

### Known limits

- Load the Coder Browser Bridge extension and reconnect after starting interactive coder. No automatic browser launch, public listener, or stealth-to-CDP fallback.
- One interactive browser relay per OS user. Same-user processes remain trusted; Windows native registration is unsupported.

## 0.9.255 — 2026-11-06

**Fail closed for private browser tabs.** Private-window requests must explicitly use the stealth extension transport.

### Security

- Reject incognito requests on raw CDP instead of risking opening a private URL in a normal tab.

### Known limits

- Coder Browser Bridge extension remains version 0.9.254 and is compatible with CLI 0.9.255.

## 0.9.254 — 2026-11-06

**Local stealth browser extension bridge.** Opt into a local native messaging bridge while preserving the default CDP path.

### Added

- MV3 Coder Browser Bridge, native host registration, private Unix-socket transport, tabs, navigation, isolated evaluation, DOM inspection and screenshots.
- Stable extension ID, reproducible downloadable zip and install guide.

### Security

- Exact extension-origin allowlist and owner-only local sockets; no telemetry or public listener.

### Known limits

- Native cookies, storage, trusted input and advanced CDP are deferred. Chrome 135+ and Allow User Scripts are required for evaluate.

## 0.9.253 — 2026-11-03

**Sudo-elevated binary updates and more engineering tools.** Automatic and manual binary updates can now escalate to sudo when the install directory is root-owned, and the software-engineer agent gains the highlight_code, adb_shell, manage_ledger, manage_model, research_note, and interaction_log tools.

### Added

- Binary updates that fail with a permission error now offer sudo elevation and retry the install, so root-owned install directories (e.g. /usr/local/bin on macOS) update without reinstalling. (`/update`)
- The software-engineer agent now has access to the highlight_code, adb_shell, manage_ledger, manage_model, research_note, and interaction_log tools.

## 0.9.252 — 2026-11-03

**Generalized event ledger tool.** A new manage_ledger tool replaces the social-only interaction log with a schema-free event ledger for tracking arbitrary events and enforcing deduplication, plus a --session flag for coder ask so separate conversations can target their own session files.

### Added

- New manage_ledger tool records, checks, and lists arbitrary events keyed by free-form namespace:key with optional JSON payloads and TTL.
- coder ask now accepts --session &lt;path&gt; to load and save history from an explicit session file, enabling subsessions.

## 0.9.251 — 2026-11-03

**Wallet top-up flow, reminders, and TUI polish.** This release adds a Stripe top-up path directly from the out-of-credits error card and a wallet pane with live balance polling, plus reminder support in manage_items, git-branch context, and a batch of TUI rendering fixes.

### Added

- Insufficient-credits (402) error cards now offer a "Top up now (Stripe)" option that opens the wallet pane.
- The wallet pane polls your balance every few seconds while open, so a completed payment shows up without reopening.
- manage_items now supports reminders (list, get, create, update, delete), backed by the on-disk reminders store.
- The execution-context block now names the current git branch next to the working directory.

### Fixed

- Deleting an installed reminder also strips its crontab entry instead of leaving a stale cron line behind.
- Canvas code wrapping, user-bubble colors, and input/context spacing all render cleanly.

## 0.9.250 — 2026-11-02

**TUI header shows @tjcoder/cli.** The TUI header (and version/product identity) now reads @tjcoder/cli instead of @tjcoder, matching the published npm package name.

### Changed

- TUI header title now shows @tjcoder/cli instead of @tjcoder.

## 0.9.249 — 2026-11-02

**Out-of-credits error card offers Stripe top-up.** When the ergo gateway returns a 402 (insufficient credits), the error card now includes a second numbered option: "Top up now (Stripe)". Selecting it opens the existing wallet pane (balance + numbered Stripe packs) so the user can top up and retry without leaving the conversation.

### Added

- Insufficient-credits error card adds a "Top up now (Stripe)" option that launches the wallet pane.

## 0.9.248 — 2026-11-02

**manage_items can list, delete and reference reminders.** The reminder tracker is now registered in both the TUI and headless modes, so manage_items can list, reference and delete reminders uniformly with tasks and memories. Deleting a reminder now also removes its crontab line when it was installed.

### Added

- manage_items now supports the reminder type (list, get, create, update, delete), backed by the on-disk reminders.json.

### Fixed

- Deleting a reminder now also strips its crontab line when the entry was installed, instead of leaving a stale cron entry behind.
- Fixed two TUI build errors (a palette-field typo and an out-of-scope timezone reference) that prevented go build ./... from completing.

## 0.9.240 – 0.9.247 — 2026-11-02

**Formatter-style canvas wrapping; activity no longer bleeds into it.** Canvas lines now wrap the way a formatter would: breaks land at argument commas and operators instead of the last space, continued rows hang-indent under the original leading whitespace, and the line-number gutter is capped so long files keep their columns. Separately, the activity stream no longer writes into the canvas or get saved as file contents, and prompt cards close with a single blank padded row instead of two.

### Added

- Context blocks name the active provider next to the model (e.g. Provider: ollama (local)), so the agent knows where it is running.
- Auto-compact: /config can set a context-window percentage that triggers automatic compaction after a turn.
- Ctrl+E focuses the right-hand panel (canvas/activity/tasks) for scrolling; Esc returns focus to input.
- Context bar now shows the current git branch next to the cwd (e.g. /path [main]).

### Changed

- Canvas code wraps at commas and operators with a hanging indent, so narrow panes keep code readable instead of breaking mid-string.
- Think mode is forwarded to the ergo gateway via the X-Ergo-Think header (auto/on/off).

### Fixed

- Activity output no longer runs into the canvas; switching back to the activity panel restores the log.
- Saving a session while the canvas is open no longer stores the displayed file as the activity log.
- The canvas no longer washes a highlighted line range in purple; code keeps its syntax colours and only the gutter marker shows the range.
- Prompt cards (ask_user, sudo, password, tool budget, error/retry) close with a single blank padded row at the bottom, so the accent rule keeps one line of padding and no longer doubles up.
- The focused (live) prompt card now matches its answered copy's spacing: two blank rows of padding above and below, instead of one above and three below.
- User message bubbles now use pure white text on the purple fill instead of the off-white body tint.
- The chat input surface now shows a single blank row between the typed text and the context strip below it, instead of two.
- The chat input surface now shows a single blank row below the context strip, instead of two.
- The [execution-context] block now names the current git branch (e.g. Git: main clean) with a {{git}} token available to custom /environment templates.
- A model chosen on the tjcoder gateway now persists across restarts; it was saved under one prefs key and read from another.
- User message bubbles now hug short text with two cells of padding on each side, and fill the full pane width when the message wraps.

## 0.9.234 — 2026-11-01

**manage_model validates against the three ergo tiers.** For the tjcoder gateway, manage_model now validates an explicit model against exactly tjcoder/ergo-flash:cloud, tjcoder/ergo-pro:cloud, and tjcoder/ergo-genius:cloud, rejecting anything else.

### Changed

- manage_model accepts only the three ergo tiers (flash/pro/genius) on the tjcoder gateway.

## 0.9.233 — 2026-11-01

**manage_model validates against the full catalog.** manage_model now checks an explicit model against the full provider catalog (ergo's unified ListAllModels, or the provider's /tags) and rejects unknown models. The TUI reflects the change via /model and persists it like a manual pick.

### Changed

- manage_model rejects model names not served by the provider instead of switching to a non-existent model.
- manage_model enumerates ergo's full unified catalog (tiers plus xai/, ollama/, google/, ...) when validating a model.

## 0.9.232 — 2026-11-01

**manage_model works with any provider + /capture screenshot shorthand.** manage_model now switches models on any provider (Ollama local, Ollama Cloud, Gemini, ergo tiers, OpenAI-compatible gateways) via an explicit model name or ergo tier direction. Added /capture screenshot as a shorthand for /screenshot and a first-pass live frame sampler for /capture start|stop.

### Added

- manage_model switches models on any provider (not just ergo tiers), via an explicit model name.
- /capture screenshot shorthand renders a single frame like /screenshot.
- /capture start|stop records live frames to a numbered PNG sequence (video encoding is a follow-up).

### Changed

- manage_model persists think mode and auto-tier alongside the model choice.

## 0.9.231 — 2026-11-01

**Console screenshots: /screenshot and /capture.** Added /screenshot to render a high-resolution console screenshot to PNG via an embedded Go font, plus a /capture start|stop stub for recording. The output directory is configurable (default ~/Downloads).

### Added

- New /screenshot command renders the console to a high-resolution PNG using an embedded Go font.
- New /capture start|stop command (status-marker stub) for recording console frames.
- Screenshot output directory configurable via /config (captureDir, default ~/Downloads).

## 0.9.230 — 2026-11-01

**Background job status in prompt + terminal notifications.** Background jobs are now injected into the system prompt as a status table, and terminal states (completed/failed) append a system message so the model is informed without a tool call.

### Added

- Background job status block injected into system prompt on every turn.
- System message appended to history when a background job completes or fails.

## 0.9.229 — 2026-10-31

**manage_model tool: dynamic ergo tier switching.** Added /manage_model tool for on-the-fly switching between tjcoder/ergo-flash, -pro, and -genius tiers, plus thinking mode control. Also included client identification headers for improved telemetry.

### Added

- New manage_model tool lets agents and users switch ergo tiers (flash↔pro↔genius) and control reasoning (think on/off/auto) without restarting. Persists choice across sessions.
- ergo gateway requests now include X-Ergo-Client, X-Ergo-Client-Version, and X-Ergo-Interface headers for better telemetry and debugging.

### Changed

- Updated provider priority in factory: ergo is now first in ProviderOrder (['ergo', 'ollama', 'ollama-cloud']).
  Matches the documented default provider order and resolves unknown-provider guidance accordingly.

### Fixed

- Corrected NormalizeErgoModel to properly map legacy ids like ergo-lite → tjcoder/ergo-flash:cloud and handle tjcoder/* prefixes consistently.
  Fixes model resolution for saved legacy aliases and explicit tjcoder/* inputs.

## 0.9.227 — 2026-10-31

**Transcript auto-scrolls to bottom.** The conversation transcript now automatically scrolls to the latest content on load, when new messages arrive, and during streaming replies.

### Added

- Transcript scrolls to end on startup after loading persisted messages from the previous session.
  Previously the transcript stayed at the top on reload, requiring manual scroll to see the latest messages.
- User messages, assistant replies, steered messages, and streaming commentary all keep the transcript at the bottom automatically.
