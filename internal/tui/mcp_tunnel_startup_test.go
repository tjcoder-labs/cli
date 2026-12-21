package tui

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/mcpserver"
)

// `coder mcp tunnel` with no stored key opens the sign-in form and keeps the
// tunnel pending until sign-in succeeds.
func TestStartupTunnelSignsInFirstWhenLoggedOut(t *testing.T) {
	mcpNoLogin(t)
	a, _ := startSimApp(t)
	onLoop(t, a, func() {
		a.SetStartupMCPTunnel(false)
		a.runStartupTunnel()
		if a.startupTunnel == nil || !a.startupTunnel.waitingLogin {
			t.Fatal("startup tunnel should wait for sign-in")
		}
		if a.mcpTunnel != nil {
			t.Fatal("tunnel must not open before sign-in")
		}
		if !strings.Contains(a.activityLogText(), "Sign in to open your MCP tunnel") {
			t.Fatal("missing sign-in prompt")
		}
		// Without a key, resuming keeps waiting rather than opening a tunnel.
		a.resumeStartupTunnelAfterLogin()
		if a.mcpTunnel != nil || a.startupTunnel == nil {
			t.Fatal("resume without a key opened a tunnel")
		}
	})
}

// Signed in already: the tunnel opens straight away, and --save persists the
// link as soon as it is ready.
func TestStartupTunnelOpensAndSavesWhenSignedIn(t *testing.T) {
	t.Setenv("ERGO_API_KEY", "test-key")
	a, _ := startSimApp(t)
	pub := mcpserver.Publication{
		ID:         "sess-startup",
		RelayToken: "tok-startup-relay",
		URL:        testBarURL,
		ExpiresAt:  time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	}
	hook := func(ctx context.Context, _ *mcpserver.Publication, announce func(mcpserver.Publication)) error {
		announce(pub)
		<-ctx.Done()
		return nil
	}
	onLoop(t, a, func() {
		a.mcpTunnelStart = hook
		a.SetStartupMCPTunnel(true)
		a.runStartupTunnel()
		if a.startupTunnel != nil {
			t.Fatal("startup tunnel should be consumed once opened")
		}
	})
	waitFor(t, a, "tunnel ready", func() bool { return a.mcpTunnel != nil && a.mcpTunnel.ready })
	onLoop(t, a, func() {
		if !strings.Contains(a.activityLogText(), "MCP tunnel saved") {
			t.Fatal("--save did not persist the tunnel")
		}
		if a.tunnelAutoSave {
			t.Fatal("auto-save should fire once")
		}
		a.mcpTunnel.cancel()
	})
	waitFor(t, a, "tunnel dropped", func() bool { return a.mcpTunnel == nil })
}
