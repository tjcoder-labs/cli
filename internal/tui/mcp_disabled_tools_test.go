package tui

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/tjcoder-labs/cli/internal/tools"
)

// A tool switched off in /tools is neither listed nor callable over an MCP
// tunnel, including after an agent switch.
func TestMCPTunnelHidesSwitchedOffTools(t *testing.T) {
	noArmDelay(t)
	a, _ := startSimApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	registry := &interactiveMCPRegistry{app: a, ctx: ctx}
	if !slices.Contains(registry.Names(), "run_command") {
		t.Fatal("run_command should be offered by default")
	}
	onLoop(t, a, func() {
		a.setToolOn("run_command", false)
		a.resetEnabledTools(a.currentAgent.ToolNames)
	})
	if slices.Contains(registry.Names(), "run_command") {
		t.Fatal("switched-off run_command is still listed")
	}
	if _, err := registry.Execute(ctx, "run_command", json.RawMessage(`{"command":"echo no"}`), tools.ExecEnv{}); err == nil {
		t.Fatal("switched-off run_command still runs")
	}
	onLoop(t, a, func() { a.setToolOn("run_command", true) })
	if !slices.Contains(registry.Names(), "run_command") {
		t.Fatal("run_command did not come back")
	}
}
