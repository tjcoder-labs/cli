package tui

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/tools"
)

// lockedProvider records requests (thread-safe) and replies "continued".
type lockedProvider struct {
	mu       sync.Mutex
	requests []client.ChatRequest
}

func (p *lockedProvider) Chat(_ context.Context, req client.ChatRequest, _ func(client.StreamEvent) error) (client.Message, error) {
	p.mu.Lock()
	p.requests = append(p.requests, req)
	p.mu.Unlock()
	return client.Message{Role: "assistant", Content: "continued"}, nil
}
func (p *lockedProvider) ListModels(context.Context) ([]client.ModelInfo, error) { return nil, nil }
func (p *lockedProvider) ContextWindow(context.Context, string) (int, error)     { return 8192, nil }
func (p *lockedProvider) BaseURL() string                                        { return "http://localhost:11434" }
// count is the number of requests that carried the async result (the
// app may make unrelated startup calls, e.g. the session recap).
func (p *lockedProvider) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, r := range p.requests {
		for _, m := range r.Messages {
			if strings.Contains(m.Content, "build: ok") {
				n++
				break
			}
		}
	}
	return n
}

// TestMCPTunnelRunCommandReturnsOutputInline: a Coder Tahoe call gets a
// fast command's output in the same tools/call, and a promoted command
// never resumes the TUI agent (its result becomes a background_job notice).
func TestMCPTunnelRunCommandReturnsOutputInline(t *testing.T) {
	noArmDelay(t)
	a, _ := startSimApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	registry := &interactiveMCPRegistry{app: a, ctx: ctx}
	res, err := registry.Execute(ctx, "run_command", json.RawMessage(`{"command":"echo tahoe-ok"}`), tools.ExecEnv{})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !strings.Contains(res.Content, "tahoe-ok") || !strings.Contains(res.Content, "[exit code 0 · ") || strings.Contains(res.Content, "job-") {
		t.Fatalf("MCP run_command must return output inline: %q", res.Content)
	}

	res, err = registry.Execute(ctx, "run_command", json.RawMessage(`{"command":"sleep 0.5; echo tahoe-late","wait_ms":50}`), tools.ExecEnv{})
	if err != nil || !strings.Contains(res.Content, "job-") {
		t.Fatalf("expected promotion: err=%v %q", err, res.Content)
	}
	waitFor(t, a, "background_job notice with the late output", func() bool {
		for _, m := range a.history {
			if m.Role == "system" && strings.Contains(m.Content, "tahoe-late") {
				return true
			}
		}
		return false
	})
	if n := a.runner.PendingAsync(); n != 0 {
		t.Fatalf("MCP-promoted result must not be queued for the TUI agent: %d pending", n)
	}
}

// TestAsyncResultResumesWithoutRepeatingPrompt: a promoted command that
// finishes while idle starts a continuation turn that sees the result and
// does not append the last prompt again.
func TestAsyncResultResumesWithoutRepeatingPrompt(t *testing.T) {
	p := &lockedProvider{}
	a, _ := startSimAppWith(t, p, func(s tcell.SimulationScreen) tcell.Screen { return s })
	onLoop(t, a, func() {
		a.lastTurnPrompt = "run the build"
		a.history = []client.Message{{Role: "user", Content: "run the build"}, {Role: "assistant", Content: "started it"}}
	})
	sink := a.runner.ExecEnv().AsyncResult
	if sink == nil {
		t.Fatal("TUI runner must wire AsyncResult (OnAsyncReady set)")
	}
	sink("run_command", tools.Result{Content: "build: ok", Preview: "build: ok"}, nil)
	waitFor(t, a, "continuation turn", func() bool {
		return !a.busy && len(a.history) > 0 && a.history[len(a.history)-1].Content == "continued"
	})
	var users, results int
	onLoop(t, a, func() {
		for _, m := range a.history {
			if m.Role == "user" {
				users++
			}
			if m.Role == "system" && strings.Contains(m.Content, "build: ok") {
				results++
			}
		}
	})
	if users != 1 || results != 1 {
		t.Fatalf("history: %d user messages (want 1), %d async results (want 1)", users, results)
	}
	if p.count() != 1 {
		t.Fatalf("provider calls = %d, want exactly one continuation", p.count())
	}
	time.Sleep(200 * time.Millisecond)
	if p.count() != 1 {
		t.Fatal("continuation must not loop")
	}
}
