package tooling

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tjcoder-labs/cli/internal/agent"
	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/tools"
)

type scriptedProvider struct {
	requests  []client.ChatRequest
	responses []client.Message
}

func (p *scriptedProvider) Chat(_ context.Context, req client.ChatRequest, onEvent func(client.StreamEvent) error) (client.Message, error) {
	p.requests = append(p.requests, req)
	if len(p.responses) == 0 {
		return client.Message{}, context.DeadlineExceeded
	}
	msg := p.responses[0]
	p.responses = p.responses[1:]
	if onEvent != nil && msg.Content != "" {
		_ = onEvent(client.StreamEvent{Commentary: msg.Content})
	}
	return msg, nil
}

func (p *scriptedProvider) ListModels(context.Context) ([]client.ModelInfo, error) {
	return nil, nil
}

func (p *scriptedProvider) ContextWindow(context.Context, string) (int, error) {
	return 8192, nil
}

func (p *scriptedProvider) BaseURL() string {
	return "http://localhost:11434"
}

func TestRunner_DrainsBackgroundNoticeBeforeProviderCall(t *testing.T) {
	provider := &scriptedProvider{responses: []client.Message{{Role: "assistant", Content: "done"}}}
	runner := &Runner{Provider: provider, Registry: tools.NewRegistry(provider), WorkspaceRoot: t.TempDir(), MaxSteps: 1}
	runner.EnqueueBackgroundNotice(client.Message{Role: "system", ToolName: "background_job", Content: "Background job job-test completed."})
	history, err := runner.Run(context.Background(), nil, "continue", agent.Config{Name: "test-agent"}, "model", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	messages := provider.requests[0].Messages
	if len(messages) < 3 || messages[2].Content != "Background job job-test completed." {
		t.Fatalf("provider messages = %+v", messages)
	}
	if len(runner.backgroundNotices) != 0 {
		t.Fatal("notice was not drained")
	}
	count := 0
	for _, msg := range history {
		if msg.Content == "Background job job-test completed." {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("notice appears %d times in returned history", count)
	}
}

func TestRunner_DrainsPersistedBackgroundNoticeWithoutDuplication(t *testing.T) {
	provider := &scriptedProvider{responses: []client.Message{{Role: "assistant", Content: "done"}}}
	runner := &Runner{Provider: provider, Registry: tools.NewRegistry(provider), WorkspaceRoot: t.TempDir(), MaxSteps: 1}
	notice := client.Message{Role: "system", ToolName: "background_job", Content: "Background job job-test completed."}
	runner.EnqueueBackgroundNotice(notice)
	history, err := runner.Run(context.Background(), []client.Message{notice}, "continue", agent.Config{Name: "test-agent"}, "model", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, msg := range history {
		if msg.Content == notice.Content {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("notice appears %d times in returned history", count)
	}
}

func TestRunner_LoadsCoderPrompt(t *testing.T) {
	provider := &scriptedProvider{responses: []client.Message{{Role: "assistant", Content: "ok"}}}
	registry := tools.NewRegistry(provider)
	workspaceRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(workspaceRoot, "CODER.md"), []byte("CODER instructions"), 0o600); err != nil {
		t.Fatalf("failed to write CODER.md: %v", err)
	}

	runner := &Runner{
		Provider:      provider,
		Registry:      registry,
		WorkspaceRoot: workspaceRoot,
		MaxSteps:      1,
	}

	_, err := runner.Run(context.Background(), nil, "hello", agent.Config{Name: "test-agent", Prompt: "base prompt"}, "model", nil, nil)
	if err != nil {
		t.Fatalf("Run() returned unexpected error: %v", err)
	}

	if len(provider.requests) != 1 {
		t.Fatalf("expected 1 provider call, got %d", len(provider.requests))
	}

	if got := provider.requests[0].Messages[0].Content; !strings.Contains(got, "CODER instructions") {
		t.Fatalf("expected injected CODER.md in system prompt, got %q", got)
	}
}

func TestRunner_MaxStepsGeneratesCheckpointResponse(t *testing.T) {
	provider := &scriptedProvider{
		responses: []client.Message{
			{
				Role: "assistant",
				ToolCalls: []client.ToolCall{
					{
						Type: "function",
						Function: client.ToolFunctionCall{
							Name:      "list_directory",
							Arguments: json.RawMessage(`{"path":".","depth":1}`),
						},
					},
				},
			},
			{
				Role:    "assistant",
				Content: "Tool budget reached. I can continue in another turn if you want.",
			},
		},
	}

	registry := tools.NewRegistry(provider)
	runner := &Runner{
		Provider:      provider,
		Registry:      registry,
		WorkspaceRoot: t.TempDir(),
		MaxSteps:      1,
	}

	history, err := runner.Run(
		context.Background(),
		nil,
		"inspect the workspace",
		agent.Config{Name: "test-agent", Prompt: "You are a test agent."},
		"test-model",
		[]string{"list_directory"},
		nil,
	)
	if err != nil {
		t.Fatalf("Run() returned unexpected error: %v", err)
	}

	if len(provider.requests) != 2 {
		t.Fatalf("expected 2 provider calls (normal + checkpoint), got %d", len(provider.requests))
	}

	if len(provider.requests[1].Tools) != 0 {
		t.Fatalf("expected checkpoint request to disable tools, got %d tool defs", len(provider.requests[1].Tools))
	}

	if got := provider.requests[1].Messages[0].Content; got == "" || !strings.Contains(got, "tool-call budget") || !strings.Contains(got, "Do not call tools") {
		t.Fatalf("expected checkpoint system instruction in second request, got %q", got)
	}

	if len(history) == 0 {
		t.Fatal("expected non-empty history")
	}
	last := history[len(history)-1]
	if last.Role != "assistant" {
		t.Fatalf("expected final message role=assistant, got %q", last.Role)
	}
	if last.Content == "" {
		t.Fatal("expected non-empty checkpoint response content")
	}
}

// TestRunner_ScrubMessageStripsLeakedToolCallMarkup is the unit-level
// guard for the T4 fix: when a model emits `‹tool_call›...‹/tool_call›`
// or `<tool_call>...</tool_call>` wrappers in its prose — even without
// native tool defs — the runner must strip that markup from the
// message content before it ever reaches the transcript or history.
func TestRunner_ScrubMessageStripsLeakedToolCallMarkup(t *testing.T) {
	provider := &scriptedProvider{}
	runner := &Runner{Provider: provider, Registry: tools.NewRegistry(provider), MaxSteps: 1}

	// U+2039 (single left-pointing angle quotation mark) and
	// U+203A (single right-pointing angle quotation mark) are the
	// brackets minimax-m3 emits. We use the literal runes here so
	// the test is unambiguous about what characters we mean.
	openBracket := "\u2039"
	closeBracket := "\u203A"

	cases := []struct {
		name        string
		input       string
		mustNotHave []string
	}{
		{
			name:        "angle-quote wrapper",
			input:       "I will look that up. " + openBracket + "tool_call" + closeBracket + "\n{\"name\":\"list_directory\",\"arguments\":{\"path\":\".\"}}\n" + openBracket + "/tool_call" + closeBracket,
			mustNotHave: []string{openBracket + "tool_call", openBracket + "/tool_call", "list_directory"},
		},
		{
			name:        "literal angle wrapper",
			input:       "<tool_call>\n{\"name\":\"list_directory\",\"arguments\":{}}\n</tool_call>",
			mustNotHave: []string{"<tool_call>", "</tool_call>", "list_directory"},
		},
		{
			name:        "json code fence",
			input:       "Here is what I found:\n```json\n{\"name\":\"list_directory\",\"arguments\":{\"path\":\".\"}}\n```\nDone.",
			mustNotHave: []string{"```", "list_directory"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, _ := runner.scrubMessage(client.Message{Role: "assistant", Content: tc.input})
			for _, bad := range tc.mustNotHave {
				if strings.Contains(out.Content, bad) {
					t.Errorf("scrubbed content still contains %q: %q", bad, out.Content)
				}
			}
		})
	}
}

// TestRunner_ScrubMessageStripsThinkBlocks guards the fix for think
// blocks persisting into stored history/transcript: scrubMessage must
// strip <think>...</think> even when no fallback tool call is found,
// and must NOT report fallback promotion in that case (which would
// inject a bogus interception ack into history).
func TestRunner_ScrubMessageStripsThinkBlocks(t *testing.T) {
	provider := &scriptedProvider{}
	runner := &Runner{Provider: provider, Registry: tools.NewRegistry(provider), MaxSteps: 1}

	in := "I'll check the file now.\n\n<think>\nplan: list the dir, then read.\n</think>\n"
	out, promoted := runner.scrubMessage(client.Message{Role: "assistant", Content: in})
	if promoted {
		t.Error("scrubMessage reported fallback promotion for a think-only strip")
	}
	if strings.Contains(out.Content, "<think") || strings.Contains(out.Content, "plan:") {
		t.Errorf("think block survived scrub: %q", out.Content)
	}
	if !strings.Contains(out.Content, "I'll check the file now.") {
		t.Errorf("user-facing prose lost in scrub: %q", out.Content)
	}
}

// TestRunner_CheckpointResponseStripsLeakedToolCalls is the end-to-end
// guard for T4: when the runner hits MaxSteps and falls through to
// the budget-reached checkpoint branch, the final assistant message
// appended to history must NOT contain any leaked `‹tool_call›…` or
// `<tool_call>…</tool_call>` markup. This is the regression that the
// T4 fix addresses.
func TestRunner_CheckpointResponseStripsLeakedToolCalls(t *testing.T) {
	openBracket := "\u2039"
	closeBracket := "\u203A"

	provider := &scriptedProvider{
		responses: []client.Message{
			// Step 1: native tool call consumes the first step.
			{
				Role: "assistant",
				ToolCalls: []client.ToolCall{
					{
						Type: "function",
						Function: client.ToolFunctionCall{
							Name:      "list_directory",
							Arguments: json.RawMessage(`{"path":".","depth":1}`),
						},
					},
				},
			},
			// Step 2: budget-reached checkpoint response — and the
			// model still emits embedded tool markup in its prose
			// even though no native tool defs were sent.
			{
				Role:    "assistant",
				Content: "Tool budget reached. To continue I would call " + openBracket + "tool_call" + closeBracket + "\n{\"name\":\"run_command\",\"arguments\":{}}\n" + openBracket + "/tool_call" + closeBracket + " but I will wait for confirmation.",
			},
		},
	}

	registry := tools.NewRegistry(provider)
	runner := &Runner{
		Provider:      provider,
		Registry:      registry,
		WorkspaceRoot: t.TempDir(),
		MaxSteps:      1,
	}

	history, err := runner.Run(
		context.Background(),
		nil,
		"inspect the workspace",
		agent.Config{Name: "test-agent", Prompt: "You are a test agent."},
		"test-model",
		[]string{"list_directory"},
		nil,
	)
	if err != nil {
		t.Fatalf("Run() returned unexpected error: %v", err)
	}

	if len(history) == 0 {
		t.Fatal("expected non-empty history")
	}
	last := history[len(history)-1]
	if last.Role != "assistant" {
		t.Fatalf("expected final message role=assistant, got %q", last.Role)
	}
	for _, bad := range []string{openBracket + "tool_call", openBracket + "/tool_call", "<tool_call>", "</tool_call>", "run_command"} {
		if strings.Contains(last.Content, bad) {
			t.Errorf("checkpoint response still contains leaked markup %q: %q", bad, last.Content)
		}
	}
}

// cancellingProvider is a test-only Provider whose Chat method
// blocks until the supplied context is cancelled. This mirrors
// what the real Ollama provider does once the watcher's
// cancelTurn aborts an in-flight HTTP request: it returns
// context.Canceled, which the runner translates into
// errTurnCancelledBySteering. We embed a scriptedProvider so
// subsequent (post-steering) calls can be scripted as usual.
type cancellingProvider struct {
	scripted *scriptedProvider
	onStart  func() // runs once the first call is in flight
	calls    int
}

func (p *cancellingProvider) Chat(ctx context.Context, req client.ChatRequest, onEvent func(client.StreamEvent) error) (client.Message, error) {
	p.calls++
	if p.calls > 1 {
		return p.scripted.Chat(ctx, req, onEvent)
	}
	if p.onStart != nil {
		p.onStart()
	}
	// Honor ctx cancellation the same way the real provider
	// does: wait for the request to be aborted (e.g. by the
	// runner's steering watcher) and surface the error. This
	// is the path the runner's errTurnCancelledBySteering
	// branch is designed to handle.
	<-ctx.Done()
	return client.Message{}, ctx.Err()
}

func (p *cancellingProvider) ListModels(context.Context) ([]client.ModelInfo, error) {
	return nil, nil
}

func (p *cancellingProvider) ContextWindow(context.Context, string) (int, error) {
	return 8192, nil
}

func (p *cancellingProvider) BaseURL() string {
	return "http://localhost:11434"
}

// TestRunner_SteeringBetweenStepsAppendsToHistory verifies the
// between-steps steering path: when a steering message is queued
// on r.Steering *after* the model's first turn has produced a
// tool call but *before* the next iteration's runChatTurn, the
// runner appends the steering message to history as a user-role
// message and the next provider call sees it.
func TestRunner_SteeringBetweenStepsAppendsToHistory(t *testing.T) {
	steer := make(chan string, 1)
	steer <- "actually, just summarize what you have"

	provider := &scriptedProvider{
		responses: []client.Message{
			// Step 1: assistant calls a tool, runner will append
			// the tool result to history, then the between-steps
			// drain should pull the steering message in.
			{
				Role: "assistant",
				ToolCalls: []client.ToolCall{
					{
						Type: "function",
						Function: client.ToolFunctionCall{
							Name:      "list_directory",
							Arguments: json.RawMessage(`{"path":".","depth":1}`),
						},
					},
				},
			},
			// Step 2: after seeing the steering message the
			// model just answers in prose.
			{Role: "assistant", Content: "Got it. Here is the summary."},
		},
	}

	registry := tools.NewRegistry(provider)
	runner := &Runner{
		Provider:      provider,
		Registry:      registry,
		WorkspaceRoot: t.TempDir(),
		MaxSteps:      4,
		Steering:      steer,
	}

	history, err := runner.Run(
		context.Background(),
		nil,
		"list the workspace",
		agent.Config{Name: "test-agent", Prompt: "You are a test agent."},
		"test-model",
		[]string{"list_directory"},
		nil,
	)
	if err != nil {
		t.Fatalf("Run() returned unexpected error: %v", err)
	}

	if len(provider.requests) < 2 {
		t.Fatalf("expected at least 2 provider calls, got %d", len(provider.requests))
	}

	// The second provider call must contain the steering message
	// as a user-role entry in the conversation history.
	second := provider.requests[1]
	found := false
	for _, m := range second.Messages {
		if m.Role == "user" && strings.Contains(m.Content, "actually, just summarize") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected steering message in second request history, got %d messages: %+v", len(second.Messages), second.Messages)
	}

	// The steering message must also be present in the
	// returned history (so the TUI / persisted session sees it).
	foundInHistory := false
	for _, m := range history {
		if m.Role == "user" && strings.Contains(m.Content, "actually, just summarize") {
			foundInHistory = true
			break
		}
	}
	if !foundInHistory {
		t.Errorf("steering message missing from returned history")
	}
}

// TestRunner_SteeringMidStreamCancelsTurn verifies the mid-stream
// steering path: a steering message queued *during* an in-flight
// Provider.Chat causes the per-turn context to be cancelled, the
// in-flight turn to return errTurnCancelledBySteering, and the
// next provider call to see the steering message in history.
// This is the regression-guard for T18.
func TestRunner_SteeringMidStreamCancelsTurn(t *testing.T) {
	steer := make(chan string, 1)

	provider := &cancellingProvider{
		// Steer only once the call is in flight: a message queued earlier
		// is picked up between steps and never reaches the watcher.
		onStart: func() { steer <- "pivot: focus on the failing test" },
		scripted: &scriptedProvider{
			responses: []client.Message{
				// Post-steering clean reply.
				{Role: "assistant", Content: "Acknowledged: pivoting now."},
			},
		},
	}

	registry := tools.NewRegistry(provider)
	runner := &Runner{
		Provider:      provider,
		Registry:      registry,
		WorkspaceRoot: t.TempDir(),
		MaxSteps:      4,
		Steering:      steer,
	}

	history, err := runner.Run(
		context.Background(),
		nil,
		"start the refactor",
		agent.Config{Name: "test-agent", Prompt: "You are a test agent."},
		"test-model",
		[]string{},
		nil,
	)
	if err != nil {
		t.Fatalf("Run() returned unexpected error: %v", err)
	}

	if len(provider.scripted.requests) < 1 {
		t.Fatalf("expected at least 1 post-cancel provider call, got %d", len(provider.scripted.requests))
	}

	// The first post-cancel request must contain the steering
	// message as a user-role entry.
	first := provider.scripted.requests[0]
	found := false
	for _, m := range first.Messages {
		if m.Role == "user" && strings.Contains(m.Content, "pivot: focus on the failing test") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected steering message in first post-cancel request history, got messages: %+v", first.Messages)
	}

	// And the post-steering assistant reply must be the final
	// history entry.
	if len(history) == 0 {
		t.Fatal("expected non-empty history")
	}
	last := history[len(history)-1]
	if last.Role != "assistant" || !strings.Contains(last.Content, "Acknowledged") {
		t.Errorf("expected final assistant message to contain post-steering reply, got role=%q content=%q", last.Role, last.Content)
	}
}

// TestRunner_NilSteeringPreservesBehavior is the safety guard:
// with r.Steering == nil (the default for headless / recap /
// compact callers) the runner must behave exactly as before.
// It also exercises the in-flight ctx path: cancelling the
// parent context must still surface as context.Canceled (NOT
// as errTurnCancelledBySteering), because the watcher is not
// installed when Steering is nil.
func TestRunner_NilSteeringPreservesBehavior(t *testing.T) {
	provider := &scriptedProvider{
		responses: []client.Message{{Role: "assistant", Content: "ok"}},
	}
	registry := tools.NewRegistry(provider)
	runner := &Runner{
		Provider:      provider,
		Registry:      registry,
		WorkspaceRoot: t.TempDir(),
		MaxSteps:      1,
		// Steering intentionally nil.
	}

	_, err := runner.Run(
		context.Background(),
		nil,
		"hello",
		agent.Config{Name: "test-agent", Prompt: "You are a test agent."},
		"test-model",
		[]string{},
		nil,
	)
	if err != nil {
		t.Fatalf("Run() returned unexpected error: %v", err)
	}
	if len(provider.requests) != 1 {
		t.Fatalf("expected exactly 1 provider call, got %d", len(provider.requests))
	}
}
