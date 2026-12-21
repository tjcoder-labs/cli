package tui

import (
	"os"
	"testing"
)

// After /reinvoke with a tunnel running, the relaunched process reopens it.
func TestReinvokeReopensTunnel(t *testing.T) {
	mcpNoLogin(t)
	a := newTestApp(t)
	a.reopenTunnelAfterReinvoke()
	if a.startupTunnel != nil {
		t.Fatal("no env: nothing to reopen")
	}
	t.Setenv(reinvokeTunnelEnv, "1")
	a.reopenTunnelAfterReinvoke()
	if a.startupTunnel == nil {
		t.Fatal("tunnel should reopen after reinvoke")
	}
	if os.Getenv(reinvokeTunnelEnv) != "" {
		t.Fatal("env must be consumed once")
	}
}
