package tooling

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/agent"
	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/tools"
)

// Queue tests adapted from TJ's async-run-command branch (c677157).

func TestDrainAsyncQueuesAndClears(t *testing.T) {
	var r Runner
	if got := r.drainAsync(); len(got) != 0 {
		t.Fatalf("expected empty queue, got %d", len(got))
	}
	r.enqueueAsync("run_command", tools.Result{Content: "out-1"}, nil)
	r.enqueueAsync("run_command", tools.Result{Content: "out-2"}, nil)
	if r.PendingAsync() != 2 {
		t.Fatalf("pending = %d", r.PendingAsync())
	}
	got := r.drainAsync()
	if len(got) != 2 || got[0].res.Content != "out-1" || got[1].res.Content != "out-2" {
		t.Fatalf("order not preserved: %+v", got)
	}
	if again := r.drainAsync(); len(again) != 0 {
		t.Fatalf("second drain returned %d", len(again))
	}
}

func TestEnqueueAsyncInvokesOnAsyncReadyWhenIdle(t *testing.T) {
	ready := make(chan struct{}, 1)
	r := Runner{OnAsyncReady: func() { ready <- struct{}{} }}
	r.enqueueAsync("run_command", tools.Result{Content: "late"}, nil)
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("OnAsyncReady was not invoked for an idle runner")
	}
}

func TestEnqueueAsyncSkipsResumeDuringTurn(t *testing.T) {
	ready := make(chan struct{}, 1)
	r := Runner{OnAsyncReady: func() { ready <- struct{}{} }}
	r.inTurn.Store(true)
	r.enqueueAsync("run_command", tools.Result{Content: "during"}, nil)
	select {
	case <-ready:
		t.Fatal("OnAsyncReady must not fire while a turn is running")
	case <-time.After(50 * time.Millisecond):
	}
}

func TestExecEnvAsyncSinkOnlyWithResumeHook(t *testing.T) {
	var r Runner
	if r.ExecEnv().AsyncResult != nil {
		t.Fatal("no OnAsyncReady: tools must fall back to notices, not a queue nobody drains")
	}
	r.OnAsyncReady = func() {}
	if r.ExecEnv().AsyncResult == nil {
		t.Fatal("OnAsyncReady set: AsyncResult must feed the runner queue")
	}
}

// asyncHookProvider runs hook during each Chat call, then answers like
// scriptedProvider.
type asyncHookProvider struct {
	scriptedProvider
	hook func(call int)
	n    int
}

func (p *asyncHookProvider) Chat(ctx context.Context, req client.ChatRequest, onEvent func(client.StreamEvent) error) (client.Message, error) {
	p.n++
	if p.hook != nil {
		p.hook(p.n)
	}
	return p.scriptedProvider.Chat(ctx, req, onEvent)
}

// TestAsyncResultDuringFinalModelCallStillResumes is the end-of-turn
// race: a result queued during the last model call (after the last drain,
// while inTurn) must trigger OnAsyncReady once the turn ends.
func TestAsyncResultDuringFinalModelCallStillResumes(t *testing.T) {
	ready := make(chan struct{}, 4)
	provider := &asyncHookProvider{scriptedProvider: scriptedProvider{responses: []client.Message{{Role: "assistant", Content: "done"}}}}
	r := &Runner{Provider: provider, Registry: tools.NewRegistry(provider), WorkspaceRoot: t.TempDir(), MaxSteps: 2,
		OnAsyncReady: func() { ready <- struct{}{} }}
	provider.hook = func(int) { r.enqueueAsync("run_command", tools.Result{Content: "raced"}, nil) }
	if _, err := r.Run(context.Background(), nil, "go", agent.Config{Name: "t", Prompt: "base"}, "m", nil, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("result queued during the final model call never triggered a resume")
	}
	if r.PendingAsync() != 1 {
		t.Fatalf("pending = %d, want the raced result still queued for the continuation", r.PendingAsync())
	}
}

// TestContinuationInjectsResultWithoutRepeatingPrompt: the resume turn
// sees the async result as a system message and no duplicate user prompt.
func TestContinuationInjectsResultWithoutRepeatingPrompt(t *testing.T) {
	provider := &scriptedProvider{responses: []client.Message{{Role: "assistant", Content: "build passed"}}}
	r := &Runner{Provider: provider, Registry: tools.NewRegistry(provider), WorkspaceRoot: t.TempDir(), MaxSteps: 2, OnAsyncReady: func() {}}
	history := []client.Message{
		{Role: "user", Content: "run the build"},
		{Role: "assistant", ToolCalls: []client.ToolCall{{Function: client.ToolFunctionCall{Name: "run_command", Arguments: json.RawMessage(`{"command":"make"}`)}}}},
		{Role: "tool", ToolName: "run_command", Content: "promoted to background job job-1"},
		{Role: "assistant", Content: "it is running"},
	}
	r.enqueueAsync("run_command", tools.Result{Content: "make: ok"}, nil)
	out, err := r.Run(WithContinuation(context.Background()), history, "run the build", agent.Config{Name: "t", Prompt: "base"}, "m", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	users := 0
	var injected *client.Message
	for i, m := range provider.requests[0].Messages {
		if m.Role == "user" {
			users++
		}
		if strings.Contains(m.Content, "make: ok") {
			injected = &provider.requests[0].Messages[i]
		}
	}
	if users != 1 {
		t.Fatalf("continuation re-sent the user prompt: %d user messages", users)
	}
	if injected == nil || injected.Role != "system" {
		t.Fatalf("async result must be a system message (no unpaired tool message), got %+v", injected)
	}
	if out[len(out)-1].Content != "build passed" {
		t.Fatalf("last message = %+v", out[len(out)-1])
	}
}

func TestAsyncFailureKeepsOutput(t *testing.T) {
	var r Runner
	r.enqueueAsync("run_command", tools.Result{Content: "stderr: boom\n[exit code 2 · 1s]"}, errors.New("command failed: exit status 2"))
	h := r.appendAsyncResults(nil, nil)
	if len(h) != 1 || !strings.Contains(h[0].Content, "exit status 2") || !strings.Contains(h[0].Content, "stderr: boom") {
		t.Fatalf("history = %+v", h)
	}
}

// failingTool returns output and an error, like a failing command.
type failingTool struct{}

func (failingTool) Definition() client.ToolDefinition {
	return client.ToolDefinition{Type: "function", Function: client.FunctionDefinition{Name: "fail_tool", Parameters: map[string]any{"type": "object"}}}
}
func (failingTool) Execute(context.Context, json.RawMessage, tools.ExecEnv) (tools.Result, error) {
	return tools.Result{Content: "partial output before failure"}, errors.New("command failed: exit status 1")
}

func TestToolFailureHistoryMatchesMain(t *testing.T) {
	provider := &scriptedProvider{responses: []client.Message{
		{Role: "assistant", ToolCalls: []client.ToolCall{{Function: client.ToolFunctionCall{Name: "fail_tool", Arguments: json.RawMessage(`{}`)}}}},
		{Role: "assistant", Content: "saw it"},
	}}
	reg := tools.NewRegistry(provider)
	reg.RegisterTool(failingTool{})
	r := &Runner{Provider: provider, Registry: reg, WorkspaceRoot: t.TempDir(), MaxSteps: 3}
	out, err := r.Run(context.Background(), nil, "go", agent.Config{Name: "t", Prompt: "base"}, "m", []string{"fail_tool"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "tool fail_tool failed: command failed: exit status 1"
	for _, m := range out {
		if m.Role == "tool" {
			if m.Content != want {
				t.Fatalf("inline tool failure history = %q, want main format %q", m.Content, want)
			}
			return
		}
	}
	t.Fatal("no tool message")
}
