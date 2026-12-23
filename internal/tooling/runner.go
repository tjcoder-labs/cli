package tooling

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tjcoder-labs/cli/internal/agent"
	"github.com/tjcoder-labs/cli/internal/backgroundjobs"
	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/memories"
	"github.com/tjcoder-labs/cli/internal/session"
	"github.com/tjcoder-labs/cli/internal/tasks"
	"github.com/tjcoder-labs/cli/internal/tools"
	"github.com/tjcoder-labs/cli/internal/workspace"
)

// errTurnCancelledBySteering is returned by runChatTurn when the
// in-flight turn was aborted by a user steering message. The main
// Run loop checks for this sentinel (via errors.Is) and continues
// the next iteration instead of bubbling the error up to the
// caller. It is package-private because only the runner cares
// about the distinction; TUI callers see a normal, successful
// Run return.
var errTurnCancelledBySteering = errors.New("runner: turn cancelled by user steering")

type EventType string

const (
	EventReasoning  EventType = "reasoning"
	EventCommentary EventType = "commentary"
	// EventCommentaryCorrection is emitted after the runner has
	// post-processed the assistant's final message and stripped any
	// fallback tool-call wrappers (e.g. ‹tool_call›...‹/tool_call› or
	// <tool_call>...</tool_call>) from the commentary text. The Text
	// field carries the *cleaned* commentary. UIs should replace the
	// last rendered commentary block with this content so the
	// transcript does not show the wrapper text the user could
	// otherwise mistake for a missed tool invocation.
	EventCommentaryCorrection EventType = "commentary_correction"
	EventToolStart            EventType = "tool_start"
	EventToolResult           EventType = "tool_result"
	EventContext              EventType = "context"
	EventError                EventType = "error"
	// EventSteering is emitted when the runner has accepted a
	// mid-turn user steering message and queued it for the next
	// provider call. The Text field carries the user's message.
	// UIs should render the steering as a tagged user message in
	// the transcript so the user can see it took effect, and use
	// the ToolName field (always "steering") to style it
	// differently from a regular /submit message.
	EventSteering EventType = "steering"
	// EventUsage is emitted after every successful model call with the
	// call's token usage (and known cost) in Turn. UIs aggregate it into
	// session.State.Usage; it is never emitted for cancelled calls.
	EventUsage EventType = "usage"
)

type Event struct {
	Type     EventType
	ToolName string
	Text     string
	// Usage is set on EventContext events.
	Usage *client.ContextUsage
	// Turn is set on EventUsage events.
	Turn *session.TurnUsage
}

// Observer receives anonymous timing/outcome signals (telemetry). It
// never sees prompts, arguments, or tool output.
type Observer interface {
	ToolDone(name string, err error, d time.Duration)
	TurnDone(d time.Duration, promptTokens, outputTokens int, err error)
}

type Runner struct {
	Provider client.Provider
	// Observer, when non-nil, is told about each tool call and turn.
	Observer      Observer
	Registry      *tools.Registry
	WorkspaceRoot string
	MaxSteps      int
	// Sinks for TUI integration. Set by the app before calling Run if
	// running in TUI mode. nil in headless mode.
	HighlightSink  tools.HighlightSink
	CLICommandSink tools.CLICommandSink
	SessionState   *session.State
	PersistSession func() error
	// BackgroundJobMu serializes job snapshots with asynchronous job
	// completion/progress updates. It is separate from serializable State.
	BackgroundJobMu     sync.Mutex
	NotifyBackgroundJob func(client.Message)
	SyncSession         func()
	backgroundNoticeMu  sync.Mutex
	backgroundNotices   []client.Message
	// Prompter lets tools ask the user inline questions (TUI only);
	// Sudo carries the sudo authorization policy. Both nil headless
	// unless --allow-sudo sets Sudo.
	Prompter tools.Prompter
	// LiveEnabledTools, when non-nil, is re-read before every model
	// call so tools registered mid-turn (e.g. `/mcp add` run through
	// invoke_cli_command) are offered on the next round. nil keeps the
	// enabledTools slice passed to Run for the whole turn.
	LiveEnabledTools func() []string
	Sudo             *tools.SudoPolicy
	// Workspaces is the session's workspace set (primary cwd plus
	// /add'ed local and SSH folders). nil = WorkspaceRoot only.
	Workspaces *workspace.Set

	// Steering, if non-nil, is a buffered channel of user
	// mid-turn steering messages. The runner drains it at two
	// points: (1) between tool steps in Run's main loop, where a
	// queued message is appended to history and the next provider
	// call sees it, and (2) during an in-flight Chat stream, where
	// the first queued message cancels the in-flight turn (the
	// per-turn context derived in runChatTurn) so the runner can
	// re-enter the loop with the steering message already in
	// history. The send-side contract is non-blocking: producers
	// (e.g. the TUI's input capture) should size the channel and
	// use a non-blocking send so a user typing into a backed-up
	// channel never blocks the input goroutine. nil = disabled,
	// which is the default for headless / recap / compact callers.
	Steering <-chan string
	// pendingSteering stores a message consumed by the runChatTurn
	// watcher that hasn't yet been processed by the main Run loop.
	pendingSteering string

	// asyncMu guards asyncPending: final results of tool calls that
	// returned before their work finished (a run_command promoted to a
	// background job). The loop drains them into history before each
	// model call; when no turn is running, OnAsyncReady asks the host to
	// start a continuation turn (see WithContinuation).
	asyncMu      sync.Mutex
	asyncPending []asyncToolResult
	inTurn       atomic.Bool
	// OnAsyncReady, when non-nil, is called on a fresh goroutine when an
	// async result is queued while no turn is running, including one that
	// arrived during the final model call of a turn that then ended. When
	// nil, tools fall back to background_job notices (ExecEnv.AsyncResult
	// is left unset), so a result is never stranded in the queue.
	OnAsyncReady func()
}

// defaultMaxToolSteps matches the TUI's default (tui.DefaultConfig). It is high
// enough that ordinary work finishes without stopping to ask for more.
const defaultMaxToolSteps = 40

// asyncToolResult is the final result of a promoted tool call.
type asyncToolResult struct {
	toolName string
	res      tools.Result
	err      error
}

// enqueueAsync queues a final async tool result. It is the callback handed
// to tools as ExecEnv.AsyncResult and never blocks.
func (r *Runner) enqueueAsync(toolName string, res tools.Result, err error) {
	r.asyncMu.Lock()
	r.asyncPending = append(r.asyncPending, asyncToolResult{toolName, res, err})
	r.asyncMu.Unlock()
	if !r.inTurn.Load() && r.OnAsyncReady != nil {
		go r.OnAsyncReady()
	}
}

// drainAsync returns and clears the queued async tool results.
func (r *Runner) drainAsync() []asyncToolResult {
	r.asyncMu.Lock()
	defer r.asyncMu.Unlock()
	out := r.asyncPending
	r.asyncPending = nil
	return out
}

// PendingAsync reports how many async results are waiting for a turn.
func (r *Runner) PendingAsync() int {
	r.asyncMu.Lock()
	defer r.asyncMu.Unlock()
	return len(r.asyncPending)
}

// appendAsyncResults moves queued async results into history. They are
// system messages, not tool messages: the tool call that started the work
// already got its own (promotion) tool result, so a second tool message
// would have no call to pair with. A failure keeps the command's output.
func (r *Runner) appendAsyncResults(history []client.Message, onEvent func(Event)) []client.Message {
	for _, p := range r.drainAsync() {
		content := p.res.Content
		if p.err != nil {
			content = tools.FailureText(p.toolName, p.res, p.err)
			if onEvent != nil {
				onEvent(Event{Type: EventError, ToolName: p.toolName, Text: fmt.Sprintf("tool %s failed: %v", p.toolName, p.err)})
			}
		} else if onEvent != nil {
			onEvent(Event{Type: EventToolResult, ToolName: p.toolName, Text: p.res.Preview})
		}
		history = append(history, client.Message{Role: "system", ToolName: p.toolName, Content: content})
	}
	return history
}

type thoughtParser struct {
	buf        string
	inThink    bool
	inToolCall bool
}

// Streaming control-token variants. `<think>` reasoning is routed to the
// cognition pane; tool-call wrappers are suppressed entirely so leaked tool
// markup never reaches the live transcript. Models vary the delimiter shape
// (plain `<tool_call>`, pipe-delimited `<|tool_call|>` / `<tool_call|>`, and
// the single-angle-quote `‹tool_call›` form used by minimax-m3), so we treat
// every recognized delimiter as a toggle: the first one opens a suppressed
// span and the next closes it. This mirrors the post-hoc cleaning done by
// scrubMessage/ExtractFallbackToolCall for stored history.
var toolCallDelims = []string{
	"<|/tool_call|>", "<|tool_call|>",
	"<|/tool_call>", "<|tool_call>",
	"</tool_call|>", "<tool_call|>",
	"</tool_call>", "<tool_call>",
	"\u2039/tool_call\u203a", "\u2039tool_call\u203a",
	// Anthropic/Claude-style markup that models (e.g. DeepSeek) sometimes
	// emit as prose instead of routing through the native tool channel.
	"<tool_calls>", "</tool_calls>",
	"</invoke>", "</parameter>",
}

// anthropicOpenRe matches opening tags with a name attribute and optional
// attributes, e.g. <invoke name="search_code"> or <parameter name="path">.
// We only need to detect the opener in the stream (the closer is a plain
// literal already in toolCallDelims), so a partial match is sufficient.
var anthropicOpenRe = regexp.MustCompile(`(?s)<(?:invoke|parameter)(?:\s+[^>]*?)?>`)

// earliestToolCallToken returns the byte index and matched text of the
// earliest tool-call delimiter (literal or attribute-bearing opener) in s.
// It returns (-1, "") when none is present. Attribute-bearing openers
// (<invoke ...>, <parameter ...>) are matched via regex so their name
// attributes do not defeat the literal search.
func earliestToolCallToken(s string) (int, string) {
	idx, tok := earliestToken(s, toolCallDelims)
	if m := anthropicOpenRe.FindStringIndex(s); m != nil && (idx == -1 || m[0] < idx) {
		idx, tok = m[0], s[m[0]:m[1]]
	}
	return idx, tok
}

// partialSuffixLen checks if the end of string 's' contains an incomplete
// prefix of the 'target' string (e.g., if s ends with "<thi" and target is "<think>")
func partialSuffixLen(s, target string) int {
	maxMatch := len(s)
	if len(target)-1 < maxMatch {
		maxMatch = len(target) - 1
	}
	for i := maxMatch; i > 0; i-- {
		if strings.HasSuffix(s, target[:i]) {
			return i
		}
	}
	return 0
}

// earliestToken returns the byte index and matched token for the earliest
// occurrence of any of tokens within s, or (-1, "") if none are present.
func earliestToken(s string, tokens []string) (int, string) {
	bestIdx, best := -1, ""
	for _, t := range tokens {
		if i := strings.Index(s, t); i != -1 && (bestIdx == -1 || i < bestIdx) {
			bestIdx, best = i, t
		}
	}
	return bestIdx, best
}

// maxPartialSuffix returns the largest partial-suffix length across tokens so
// a control token split across streaming chunks is held back until complete.
func maxPartialSuffix(s string, tokens []string) int {
	max := 0
	for _, t := range tokens {
		if n := partialSuffixLen(s, t); n > max {
			max = n
		}
	}
	return max
}

func (p *thoughtParser) Add(text string) (reasoning, commentary string) {
	p.buf += text
	for len(p.buf) > 0 {
		switch {
		case p.inThink:
			idx := strings.Index(p.buf, "</think>")
			if idx != -1 {
				reasoning += p.buf[:idx]
				p.buf = p.buf[idx+len("</think>"):]
				p.inThink = false
				continue
			}
			// If the buffer ends with a partial closing tag, hold it back.
			partial := partialSuffixLen(p.buf, "</think>")
			if partial > 0 {
				reasoning += p.buf[:len(p.buf)-partial]
				p.buf = p.buf[len(p.buf)-partial:]
				return reasoning, commentary
			}
			reasoning += p.buf
			p.buf = ""
			return reasoning, commentary

		case p.inToolCall:
			// Suppress everything until the next delimiter (which closes the
			// span); emit nothing.
			idx, tok := earliestToolCallToken(p.buf)
			if idx != -1 {
				p.buf = p.buf[idx+len(tok):]
				p.inToolCall = false
				continue
			}
			// Hold back a partial delimiter; discard the rest.
			partial := maxPartialSuffix(p.buf, toolCallDelims)
			p.buf = p.buf[len(p.buf)-partial:]
			return reasoning, commentary

		default:
			thinkIdx := strings.Index(p.buf, "<think>")
			toolIdx, toolTok := earliestToolCallToken(p.buf)

			// Pick whichever opener appears first in the buffer.
			nextIdx, kind := -1, ""
			if thinkIdx != -1 {
				nextIdx, kind = thinkIdx, "think"
			}
			if toolIdx != -1 && (nextIdx == -1 || toolIdx < nextIdx) {
				nextIdx, kind = toolIdx, "tool"
			}
			if nextIdx != -1 {
				commentary += p.buf[:nextIdx]
				if kind == "think" {
					p.buf = p.buf[nextIdx+len("<think>"):]
					p.inThink = true
				} else {
					p.buf = p.buf[nextIdx+len(toolTok):]
					p.inToolCall = true
				}
				continue
			}

			// No complete opener: hold back a partial opener of any kind.
			openTokens := append([]string{"<think>"}, toolCallDelims...)
			partial := maxPartialSuffix(p.buf, openTokens)
			if partial > 0 {
				commentary += p.buf[:len(p.buf)-partial]
				p.buf = p.buf[len(p.buf)-partial:]
				return reasoning, commentary
			}
			commentary += p.buf
			p.buf = ""
			return reasoning, commentary
		}
	}
	return reasoning, commentary
}

func (p *thoughtParser) Flush() (reasoning, commentary string) {
	switch {
	case p.inThink:
		reasoning = p.buf
	case p.inToolCall:
		// Discard incomplete/unclosed tool-call markup entirely.
	default:
		commentary = p.buf
	}
	p.buf = ""
	return reasoning, commentary
}

// thinkEnabled maps the persisted ThinkMode to the ChatRequest.Think flag
// sent to the provider. "on" forces reasoning, "off" disables it, and the
// default ("auto"/unset) leaves the provider's own default in force.
func thinkEnabled(state *session.State) bool {
	if state == nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(state.ThinkMode)) {
	case "off":
		return false
	case "on":
		return true
	default:
		return true
	}
}

// thinkMode returns the raw persisted ThinkMode ("on"/"off"/"auto"), or
// "auto" when unset. It feeds the ergo gateway's X-Ergo-Think header, which
// distinguishes auto from an explicit on/off.
func thinkMode(state *session.State) string {
	if state == nil {
		return "auto"
	}
	m := strings.ToLower(strings.TrimSpace(state.ThinkMode))
	switch m {
	case "on", "off":
		return m
	default:
		return "auto"
	}
}

func (r *Runner) Run(ctx context.Context, history []client.Message, prompt string, agentCfg agent.Config, model string, enabledTools []string, onEvent func(Event)) ([]client.Message, error) {
	r.inTurn.Store(true)
	defer func() {
		r.inTurn.Store(false)
		// A result queued during the turn's last model call (after the
		// final drain) would otherwise wait for the user's next message.
		if r.OnAsyncReady != nil && r.PendingAsync() > 0 {
			go r.OnAsyncReady()
		}
	}()
	if r.Observer == nil {
		return r.run(ctx, history, prompt, agentCfg, model, enabledTools, onEvent)
	}
	start := time.Now()
	out, err := r.run(ctx, history, prompt, agentCfg, model, enabledTools, onEvent)
	var in, gen int
	for i := len(out) - 1; i >= len(history); i-- {
		if out[i].Role == "assistant" {
			in, gen = out[i].PromptEvalCount, out[i].EvalCount
			break
		}
	}
	r.Observer.TurnDone(time.Since(start), in, gen, err)
	return out, err
}

func (r *Runner) run(ctx context.Context, history []client.Message, prompt string, agentCfg agent.Config, model string, enabledTools []string, onEvent func(Event)) ([]client.Message, error) {
	onEvent = separateCommentary(onEvent)
	if r.MaxSteps <= 0 {
		r.MaxSteps = defaultMaxToolSteps
	}
	// stepGrant is the configured cap. Continue adds this many steps,
	// not a hardcoded default, so /config toolMax is what the user gets.
	stepGrant := r.MaxSteps
	if !IsContinuation(ctx) {
		history = append(history, client.Message{Role: "user", Content: prompt})
	}
	history = r.drainBackgroundNotices(history)
	defs := r.Registry.Definitions(enabledTools)
	offered := make(map[string]bool, len(defs))
	for _, d := range defs {
		offered[d.Function.Name] = true
	}
	systemPrompt := agentCfg.Prompt
	if offered["ask_user"] {
		systemPrompt += "\n\n" + tools.AskUserGuidance
		if r.Prompter == nil {
			// Headless: nobody can answer, and a default is never used
			// in place of an answer.
			systemPrompt += "\n" + tools.AskUserHeadlessGuidance
		}
	}
	if injected := loadAgentsPrompt(r.WorkspaceRoot); injected != "" {
		systemPrompt += "\n\nRepository instructions from AGENTS.md (auto-injected):\n" + injected
	}
	if r.Workspaces != nil {
		if block := r.Workspaces.PromptBlock(); block != "" {
			systemPrompt += "\n\n" + block
		}
	}
	contextWindow, _ := r.Provider.ContextWindow(ctx, model)

	if r.SessionState != nil {
		memBlock := memories.FormatPromptBlock(memories.Load(*r.SessionState), 10)
		if strings.TrimSpace(memBlock) != "" {
			systemPrompt = memBlock + "\n\n" + systemPrompt
		}

		// Inject the open task list so the agent is aware of in-flight
		// work and can reference, create, or close tasks across turns.
		taskBlock := tasks.FormatPromptBlock(tasks.Load(*r.SessionState), 15)
		if strings.TrimSpace(taskBlock) != "" {
			systemPrompt = taskBlock + "\n\n" + systemPrompt
		}

		// Inject background job status so the agent sees queued/running/
		// completed jobs without a tool call. Terminal-state notifications
		// are also appended to history by the job goroutine.
		r.BackgroundJobMu.Lock()
		jobs := append([]session.BackgroundJob(nil), r.SessionState.BackgroundJobs...)
		r.BackgroundJobMu.Unlock()
		if len(jobs) > 0 {
			if jobBlock := backgroundjobs.FormatPromptBlock(jobs, 20); jobBlock != "" {
				systemPrompt = jobBlock + "\n\n" + systemPrompt
			}
		}
	}

	coderPrompt := loadCoderPrompt(r.WorkspaceRoot)
	if coderPrompt != "" {
		systemPrompt = "Repository instructions from CODER.md (auto-injected):\n" + coderPrompt + "\n\n" + systemPrompt
	}

	ctxTrack := newContextTracker(model, contextWindow, systemPrompt, defs)
	start := 0
budget:
	for step := start; step < r.MaxSteps; step++ {

		// 0. Mid-turn steering drain. Before each model call, drain
		// at most one queued steering message and append it to
		// history as a user-role message. This is the entry point
		// for both forms of steering:
		//   - "steered between steps": a message was sent while the
		//     runner was between tool executions; the previous
		//     iteration's tool loop completed normally, this
		//     iteration's drain picks it up, and the next provider
		//     call sees it.
		//   - "steered mid-stream": the in-flight turn was
		//     cancelled by the watcher in runChatTurn, which
		//     returned errTurnCancelledBySteering; the main loop
		//     continues (handled below) and this drain then
		//     appends the same message to history before the
		//     next provider call.
		if r.Steering != nil {
			var s string
			select {
			case s = <-r.Steering:
			default:
				s = r.pendingSteering
				r.pendingSteering = ""
			}

			if s = strings.TrimSpace(s); s != "" {
				if onEvent != nil {
					onEvent(Event{
						Type:     EventSteering,
						ToolName: "steering",
						Text:     s,
					})
				}
				history = append(history, client.Message{
					Role:    "user",
					Content: s,
				})
			}
		}

		// 1. The model generates its response for the current turn
		history = r.drainBackgroundNotices(history)
		history = r.appendAsyncResults(history, onEvent)
		if r.LiveEnabledTools != nil {
			defs = r.Registry.Definitions(r.LiveEnabledTools())
			offered = make(map[string]bool, len(defs))
			for _, d := range defs {
				offered[d.Function.Name] = true
			}
		}
		msg, err := r.runChatTurn(ctx, model, systemPrompt, history, defs, onEvent)
		if err != nil {
			// The per-turn context was cancelled because a steering
			// message arrived mid-stream. The watcher in
			// runChatTurn already consumed that first message from
			// r.Steering, so we don't drain again here; we just
			// loop so the next iteration's top-of-loop drain
			// appends the same message to history. Decrement step
			// so the cancelled turn doesn't burn one of the
			// tool-call budget slots — the cancellation happened
			// before the model produced a response, so it counts
			// against the user's UX, not the budget.
			if errors.Is(err, errTurnCancelledBySteering) {
				step--
				continue
			}
			return history, err
		}

		// --- HALLUCINATION INTERCEPTOR ---
		// Apply the same scrub to every assistant turn (including the
		// budget-reached checkpoint below) so models that emit
		// `‹tool_call›…` or `<tool_call>…</tool_call>` wrappers in their
		// prose — even when no native tool defs were sent — never leak
		// the markup into history or the user's transcript.
		msg, hadFallbackCalls := r.scrubMessage(msg)
		// ---------------------------------

		// 2. The sanitized message is appended to the conversation history
		history = append(history, msg)
		if onEvent != nil {
			onEvent(contextEvent(ctxTrack.assistant(history)))
		}

		// 3. If no tools were called (natively or via fallback), the turn ends
		if len(msg.ToolCalls) == 0 {
			return history, nil
		}

		// 3a. If fallback calls were extracted, inject a synthetic tool-acknowledged
		// message to help lower-end models understand their fallback format was parsed.
		// This ensures continuity in the SSE token stream and prevents models from
		// losing context after embedded tool calls.
		if hadFallbackCalls {
			numTools := len(msg.ToolCalls)
			toolNames := make([]string, numTools)
			for i, call := range msg.ToolCalls {
				toolNames[i] = call.Function.Name
			}
			ackMsg := fmt.Sprintf("[Intercepted fallback tool call(s): %v. Processing %d tool(s)...]", toolNames, numTools)
			history = append(history, client.Message{
				Role:    "system",
				Content: ackMsg,
			})
		}

		for _, call := range msg.ToolCalls {
			if onEvent != nil {
				onEvent(Event{
					Type:     EventToolStart,
					ToolName: call.Function.Name,
					Text:     strings.TrimSpace(string(call.Function.Arguments)),
				})
			}
			toolStart := time.Now()
			// Only tools offered this turn may run: a model (or the
			// fallback parser) naming a disabled tool gets an error
			// result instead of executing it. Tool-less runs (the
			// cognition recap, compaction) offer none, so they can
			// never pop an ask_user card or run a command.
			toolCtx, stopWatch := ctx, func() {}
			if call.Function.Name == "ask_user" {
				// A question blocks on the user; a steering message
				// sent instead of an answer must unblock it.
				toolCtx, stopWatch = r.watchSteering(ctx)
			}
			var result tools.Result
			var err error
			if !offered[call.Function.Name] {
				err = fmt.Errorf("tool %q is not enabled for this turn", call.Function.Name)
			} else {
				result, err = r.Registry.Execute(toolCtx, call.Function.Name, call.Function.Arguments, r.ExecEnv())
			}
			stopWatch()
			if r.Observer != nil {
				r.Observer.ToolDone(call.Function.Name, err, time.Since(toolStart))
			}
			if err != nil {
				errText := fmt.Sprintf("tool %s failed: %v", call.Function.Name, err)
				if onEvent != nil {
					onEvent(Event{Type: EventError, ToolName: call.Function.Name, Text: errText})
				}
				history = append(history, client.Message{
					Role:     "tool",
					ToolName: call.Function.Name,
					Content:  errText,
				})
				continue
			}
			history = append(history, client.Message{
				Role:     "tool",
				ToolName: call.Function.Name,
				Content:  result.Content,
			})
			if onEvent != nil {
				onEvent(Event{
					Type:     EventToolResult,
					ToolName: call.Function.Name,
					Text:     result.Preview,
				})
				// Send an estimated context signal after each tool
				// execution. The authoritative update happens when the
				// next assistant turn returns its PromptEvalCount, but
				// large tool payloads (e.g. old screenshot base64, big
				// search results) can grow history by hundreds of KB in
				// a single round. The user should see that spike
				// immediately rather than after the next model call.
				onEvent(contextEvent(ctxTrack.estimate(history)))
			}
		}
	}

	// Budget reached. Ask in the transcript rather than dumping a
	// markdown warning. Continue extends the cap and resumes the loop.
	if r.Prompter != nil {
		ans, askErr := r.Prompter.Ask(ctx, tools.PromptRequest{
			Kind:     tools.PromptNextSteps,
			Title:    "TOOL BUDGET",
			Question: fmt.Sprintf("Tool-call budget reached (%d steps).", r.MaxSteps),
			Detail:   fmt.Sprintf("Continue adds %d more steps.", stepGrant),
			Options:  []string{"Continue"},
		})
		if askErr == nil && !ans.Cancelled && ans.Index == 0 {
			start = r.MaxSteps
			r.MaxSteps += stepGrant
			goto budget
		}
	}

	if onEvent != nil {
		onEvent(Event{
			Type:     EventError,
			ToolName: "runner",
			Text:     fmt.Sprintf("reached max tool steps (%d); asking model for a checkpoint response", r.MaxSteps),
		})
	}

	checkpointPrompt := systemPrompt + "\n\nRuntime instruction: The tool-call budget for this assistant turn has been reached. Do not call tools in your next response. Summarize completed work, list remaining uncertainty, and explicitly ask the user whether to continue with another turn if additional tool calls are needed."
	msg, err := r.runChatTurn(ctx, model, checkpointPrompt, history, nil, onEvent)
	if err != nil {
		return history, fmt.Errorf("reached max tool steps and failed to generate checkpoint response: %w", err)
	}
	// T4: the model may still emit `‹tool_call›…` / `<tool_call>…</tool_call>`
	// wrappers in its prose even though no native tool defs were sent.
	// Run the same scrub as the main loop so the user does not see the
	// leaked markup in the transcript. We deliberately do NOT promote
	// any extracted fallback calls here: the budget guard's contract is
	// "no more tool calls this turn", so we discard them.
	msg, _ = r.scrubMessage(msg)
	if len(msg.ToolCalls) > 0 {
		msg.ToolCalls = nil
		if onEvent != nil {
			onEvent(Event{
				Type:     EventError,
				ToolName: "runner",
				Text:     "model attempted additional tool calls after tool budget guard; ignored tool calls in checkpoint response",
			})
		}
	}
	history = append(history, msg)
	if onEvent != nil {
		onEvent(contextEvent(ctxTrack.assistant(history)))
	}
	return history, nil
}

// watchSteering returns a child of ctx that is cancelled with cause
// tools.ErrSteered when a steering message arrives (the message is kept
// in r.pendingSteering for the next loop iteration). stop must be
// called when the tool returns; it waits for the watcher to exit, so
// no goroutine outlives the tool and pendingSteering is never written
// concurrently with the main loop.
func (r *Runner) watchSteering(ctx context.Context) (context.Context, func()) {
	if r.Steering == nil {
		return ctx, func() {}
	}
	cctx, cancel := context.WithCancelCause(ctx)
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		select {
		case s := <-r.Steering:
			r.pendingSteering = s
			cancel(tools.ErrSteered)
		case <-done:
		case <-cctx.Done():
		}
	}()
	return cctx, func() {
		close(done)
		<-exited
		cancel(nil)
	}
}

func (r *Runner) runChatTurn(ctx context.Context, model, systemPrompt string, history []client.Message, defs []client.ToolDefinition, onEvent func(Event)) (client.Message, error) {
	// Derive a per-turn cancellable context. The watcher goroutine
	// below cancels this context (only) when a steering message
	// arrives on r.Steering mid-stream, which causes the
	// in-flight HTTP request to abort and Provider.Chat to
	// return with an error wrapping context.Canceled. We then
	// translate that into errTurnCancelledBySteering so the
	// main loop can distinguish "user steered" from a real
	// failure. The parent ctx is never touched by the watcher;
	// if the caller cancels the whole Run we still surface
	// context.Canceled unchanged.
	turnCtx, cancelTurn := context.WithCancel(ctx)
	defer cancelTurn()

	// Watcher: drains the first steering message that arrives
	// during this turn and cancels turnCtx. The watcher exits
	// as soon as the turn finishes (done channel closes) so
	// it never outlives the call to Provider.Chat and never
	// races with the next turn's watcher.
	watcherDone := make(chan struct{})
	if r.Steering != nil {
		go func() {
			select {
			case s := <-r.Steering:
				r.pendingSteering = s
				cancelTurn()
			case <-watcherDone:
			}
		}()
	}
	closeWatcher := func() {
		select {
		case <-watcherDone:
			// already closed
		default:
			close(watcherDone)
		}
	}
	defer closeWatcher()

	parser := &thoughtParser{}
	// Strip prior-turn chain-of-thought before replaying history to the
	// model. Thinking is retained in stored history for display, but
	// re-sending it bloats the context window and can destabilize
	// smaller models by feeding their own reasoning back as input.
	sanitized := make([]client.Message, len(history))
	for i, m := range history {
		m.Thinking = ""
		sanitized[i] = m
	}
	// Ephemeral turn metadata (WithTurnContext) rides only on the latest
	// user message of this request copy; stored history stays clean.
	if block := TurnContextFrom(ctx); block != "" {
		sanitized = ApplyTurnContext(sanitized, block)
	}
	req := client.ChatRequest{
		Model: model,
		Messages: append([]client.Message{
			{Role: "system", Content: systemPrompt},
		}, sanitized...),
		Tools:     defs,
		Think:     thinkEnabled(r.SessionState),
		ThinkMode: thinkMode(r.SessionState),
	}
	msg, err := r.Provider.Chat(turnCtx, req, func(stream client.StreamEvent) error {
		if stream.Reasoning != "" && onEvent != nil {
			onEvent(Event{Type: EventReasoning, Text: stream.Reasoning})
		}
		if stream.Commentary != "" && onEvent != nil {
			reasoning, commentary := parser.Add(stream.Commentary)
			if reasoning != "" {
				onEvent(Event{Type: EventReasoning, Text: reasoning})
			}
			if commentary != "" {
				onEvent(Event{Type: EventCommentary, Text: commentary})
			}
		}
		return nil
	})
	if err != nil {
		// Discriminate: was this turn cancelled because the
		// user steered, or because the caller cancelled the
		// parent context, or because the provider hit a real
		// error? We only translate to the steering sentinel
		// when the *per-turn* context is cancelled but the
		// parent context is still alive — that's the exact
		// pattern the watcher produces. Any other
		// context.Canceled / DeadlineExceeded propagates
		// untouched.
		if errors.Is(err, context.Canceled) && turnCtx.Err() != nil && ctx.Err() == nil {
			return client.Message{}, errTurnCancelledBySteering
		}
		return client.Message{}, err
	}
	if onEvent != nil {
		turn := session.NewTurnUsage(model, client.ProviderKey(r.Provider), client.UsageFromMessage(req.Messages, msg))
		onEvent(Event{Type: EventUsage, Turn: &turn})
	}
	if onEvent != nil {
		reasoning, commentary := parser.Flush()
		if reasoning != "" {
			onEvent(Event{Type: EventReasoning, Text: reasoning})
		}
		if commentary != "" {
			onEvent(Event{Type: EventCommentary, Text: commentary})
		}
	}
	return msg, nil
}

// scrubMessage runs the hallucination interceptor on a finished
// assistant message. It strips `‹tool_call›…` / `<tool_call>…</tool_call>`
// wrappers and embedded ```json / ``` fenced tool definitions from
// the message content, and (when the wrapper contained a valid tool
// name) promotes them into msg.ToolCalls. The second return value is
// true if at least one fallback call was promoted, which the runner
// uses to decide whether to inject the synthetic "Intercepted fallback
// tool call(s)" acknowledgement into history. This is the single
// shared code path used by both the main turn loop and the
// budget-reached checkpoint branch so a model that emits embedded
// tool markup in its prose can never leak that markup into the
// transcript.
func (r *Runner) scrubMessage(msg client.Message) (client.Message, bool) {
	fallbackCalls, cleanedContent := ExtractFallbackToolCall(msg.Content, r.Registry)
	// Always adopt the cleaned content: even when no fallback tool call
	// was recovered, ExtractFallbackToolCall strips <think>...</think>
	// blocks and HTML comments that must never persist into the stored
	// transcript/history (reasoning is routed to Cognition separately).
	msg.Content = cleanedContent
	if len(fallbackCalls) > 0 {
		msg.ToolCalls = append(msg.ToolCalls, fallbackCalls...)
	}
	// The bool strictly means "fallback tool calls were promoted" — the
	// caller uses it to inject a synthetic acknowledgement message, so it
	// must NOT fire when only think-blocks/comments were stripped.
	return msg, len(fallbackCalls) > 0
}

func EncodeArgs(v any) string {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return ""
	}
	return string(data)
}

func loadAgentsPrompt(workspaceRoot string) string {
	path := filepath.Join(workspaceRoot, "AGENTS.md")
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(data))
	if len(text) > 12000 {
		text = text[:12000] + "\n...[truncated]"
	}
	return text
}

func loadCoderPrompt(workspaceRoot string) string {
	path := filepath.Join(workspaceRoot, "CODER.md")
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	text := strings.TrimSpace(string(data))
	if len(text) > 12000 {
		text = text[:12000] + "\n...[truncated]"
	}
	return text
}

// formatTokensCompact renders a token count using K/M suffixes to
// conserve horizontal space in the context bar. Values under 1000
// are shown as-is; thousands use "nK" (one decimal if not whole);
// millions use "nM".
func formatTokensCompact(n int) string {
	if n < 1000 {
		return fmt.Sprintf("%d", n)
	}
	if n < 1_000_000 {
		v := float64(n) / 1000
		if v == float64(int(v)) {
			return fmt.Sprintf("%dK", int(v))
		}
		return fmt.Sprintf("%.1fK", v)
	}
	v := float64(n) / 1_000_000
	if v == float64(int(v)) {
		return fmt.Sprintf("%dM", int(v))
	}
	return fmt.Sprintf("%.1fM", v)
}

// EnqueueBackgroundNotice queues an asynchronous system message for the
// next model request. It is safe to call from job watcher goroutines.
func (r *Runner) EnqueueBackgroundNotice(msg client.Message) {
	r.backgroundNoticeMu.Lock()
	r.backgroundNotices = append(r.backgroundNotices, msg)
	r.backgroundNoticeMu.Unlock()
}

func (r *Runner) drainBackgroundNotices(history []client.Message) []client.Message {
	r.backgroundNoticeMu.Lock()
	defer r.backgroundNoticeMu.Unlock()
	for _, notice := range r.backgroundNotices {
		// Idle TUI notices are already saved in canonical history. Active
		// turns can supersede that slice, so merge by identity once.
		found := false
		for _, existing := range history {
			if existing.Role == notice.Role && existing.ToolName == notice.ToolName && existing.Content == notice.Content {
				found = true
				break
			}
		}
		if !found {
			history = append(history, notice)
		}
	}
	r.backgroundNotices = nil
	return history
}

// DrainBackgroundNotices merges pending asynchronous notices into the
// final TUI history before it is persisted at turn completion.
func (r *Runner) DrainBackgroundNotices(history []client.Message) []client.Message {
	return r.drainBackgroundNotices(history)
}

// ExecEnv is the execution context shared by agent turns and interactive MCP
// calls. In particular, neither transport can bypass the TUI sudo gate.
func (r *Runner) ExecEnv() tools.ExecEnv {
	return tools.ExecEnv{WorkspaceRoot: r.WorkspaceRoot, Provider: r.Provider,
		Sink: r.HighlightSink, CommandSink: r.CLICommandSink,
		SessionState: r.SessionState, PersistSession: r.PersistSession,
		BackgroundJobMu: &r.BackgroundJobMu, NotifyBackgroundJob: r.NotifyBackgroundJob,
		AsyncResult: r.asyncResultSink(),
		SyncSession: r.SyncSession,
		Prompter:    r.Prompter, Sudo: r.Sudo, Workspaces: r.Workspaces}
}

// asyncResultSink is ExecEnv.AsyncResult: the runner's queue when a host
// can resume finished turns (OnAsyncReady), else nil so promoted commands
// post a background_job notice instead of waiting in a queue nobody reads.
func (r *Runner) asyncResultSink() func(string, tools.Result, error) {
	if r.OnAsyncReady == nil {
		return nil
	}
	return r.enqueueAsync
}
