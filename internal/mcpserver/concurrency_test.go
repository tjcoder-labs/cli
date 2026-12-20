package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/tools"
)

// blockingRegistry blocks run_command until release closes.
type blockingRegistry struct {
	started chan struct{}
	release chan struct{}
}

func (b *blockingRegistry) Names() []string {
	return []string{"run_command", "read_file", "manage_items"}
}
func (b *blockingRegistry) Definitions(names []string) []client.ToolDefinition {
	out := make([]client.ToolDefinition, 0, len(names))
	for _, n := range names {
		out = append(out, client.ToolDefinition{Type: "function", Function: client.FunctionDefinition{Name: n}})
	}
	return out
}
func (b *blockingRegistry) Execute(ctx context.Context, name string, _ json.RawMessage, _ tools.ExecEnv) (tools.Result, error) {
	switch name {
	case "run_command":
		close(b.started)
		<-b.release
		return tools.Result{Content: "done"}, nil
	case "manage_items":
		return tools.Result{Content: "partial output"}, errors.New("boom")
	}
	return tools.Result{Content: "ok"}, nil
}

func call(t *testing.T, s *Server, body string, within time.Duration) []byte {
	t.Helper()
	out := make(chan []byte, 1)
	go func() { out <- s.Handle(context.Background(), []byte(body)) }()
	select {
	case b := <-out:
		return b
	case <-time.After(within):
		t.Fatalf("call blocked: %s", body)
		return nil
	}
}

// A slow run_command must not stall lifecycle methods or other
// concurrent-safe tools (the old single mutex queued them all).
func TestSlowToolDoesNotBlockOtherCalls(t *testing.T) {
	reg := &blockingRegistry{started: make(chan struct{}), release: make(chan struct{})}
	s := &Server{Registry: reg}
	done := make(chan []byte, 1)
	go func() {
		done <- s.Handle(context.Background(), []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"run_command","arguments":{}}}`))
	}()
	<-reg.started
	call(t, s, `{"jsonrpc":"2.0","id":2,"method":"ping"}`, time.Second)
	call(t, s, `{"jsonrpc":"2.0","id":3,"method":"tools/list"}`, time.Second)
	call(t, s, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"read_file","arguments":{}}}`, time.Second)
	close(reg.release)
	if b := <-done; !strings.Contains(string(b), "done") {
		t.Fatalf("run_command result = %s", b)
	}
}

// A failed call keeps the tool's own output, not just the error.
func TestFailedCallKeepsOutput(t *testing.T) {
	s := &Server{Registry: &blockingRegistry{}}
	b := call(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"manage_items","arguments":{}}}`, time.Second)
	if !strings.Contains(string(b), "boom") || !strings.Contains(string(b), "partial output") {
		t.Fatalf("failure reply lost output: %s", b)
	}
}

// MCP calls get the long default wait window.
func TestHandleSetsMCPDefaultWait(t *testing.T) {
	var got context.Context
	s := &Server{Registry: ctxRegistry{func(ctx context.Context) { got = ctx }}}
	call(t, s, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"x","arguments":{}}}`, time.Second)
	if got == nil || !tools.HasDefaultWait(got, MCPDefaultWait) {
		t.Fatalf("MCP call context lacks the MCP default wait")
	}
}

type ctxRegistry struct{ see func(context.Context) }

func (ctxRegistry) Names() []string { return []string{"x"} }
func (ctxRegistry) Definitions([]string) []client.ToolDefinition {
	return nil
}
func (r ctxRegistry) Execute(ctx context.Context, _ string, _ json.RawMessage, _ tools.ExecEnv) (tools.Result, error) {
	r.see(ctx)
	return tools.Result{}, nil
}
