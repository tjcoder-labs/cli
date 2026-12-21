package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/tjcoder-labs/cli/internal/mcpserver"
)

func newQuotaTestTunnel(t *testing.T) *App {
	t.Helper()
	a := newTestApp(t)
	a.mcpTunnel = &interactiveMCPTunnel{}
	a.setMCPTunnelLink(mcpserver.Publication{URL: mcpCapabilityPrefix + strings.Repeat("a", 43), ExpiresAt: time.Now().Add(time.Hour).UTC().Format(time.RFC3339)})
	if !a.hasMCPTunnelBar() {
		t.Fatal("tunnel bar should be showing")
	}
	return a
}

func TestMCPTunnelBarShowsMinutesAndUpgradeKey(t *testing.T) {
	a := newQuotaTestTunnel(t)
	cap := 300
	a.handleMCPRelayEvent(a.mcpTunnel, mcpserver.RelayEvent{Kind: mcpserver.RelayUsage, Plan: "free", MonthlyMinutes: &cap, Usage: &mcpserver.TunnelUsage{UsedMinutes: 142}})
	hint := a.mcpURLHint.GetText(true)
	for _, want := range []string{"142 of 300 min", "F9 or /upgrade"} {
		if !strings.Contains(hint, want) {
			t.Fatalf("bar %q missing %q", hint, want)
		}
	}
}

func TestMCPTunnelBarUnlimited(t *testing.T) {
	a := newQuotaTestTunnel(t)
	a.handleMCPRelayEvent(a.mcpTunnel, mcpserver.RelayEvent{Kind: mcpserver.RelayUsage, Plan: "unlimited", Usage: &mcpserver.TunnelUsage{UsedMinutes: 900}})
	if hint := a.mcpURLHint.GetText(true); !strings.Contains(hint, "unlimited") {
		t.Fatalf("bar %q should say unlimited", hint)
	}
}

func TestMCPTunnelQuotaNoticeAndWarning(t *testing.T) {
	a := newQuotaTestTunnel(t)
	cap := 300
	a.handleMCPRelayEvent(a.mcpTunnel, mcpserver.RelayEvent{Kind: mcpserver.RelayUsage, Plan: "free", MonthlyMinutes: &cap, Usage: &mcpserver.TunnelUsage{UsedMinutes: 250}})
	if !a.mcpTunnel.warnedQuota {
		t.Fatal("80% warning should fire at 250 of 300")
	}
	a.handleMCPRelayEvent(a.mcpTunnel, mcpserver.RelayEvent{Kind: mcpserver.RelayServerNotice, Notice: &mcpserver.RelayNotice{Code: "monthly_minutes_exhausted", UpgradeURL: "https://mcp.tjcoder.com/plans", ResetsAt: "2027-01-01T00:00:00Z", Message: "Monthly free MCP tunnel quota (300 minutes) exhausted."}})
	if hint := a.mcpURLHint.GetText(true); !strings.Contains(hint, "quota reached") {
		t.Fatalf("bar %q should show quota reached", hint)
	}
}

func TestMCPTunnelF9OpensPlans(t *testing.T) {
	a := newQuotaTestTunnel(t)
	got := make(chan string, 1)
	prev := openBrowser
	openBrowser = func(u string) error { got <- u; return nil }
	t.Cleanup(func() { openBrowser = prev })
	if !a.handleMCPTunnelBarKey(tcell.NewEventKey(tcell.KeyF9, 0, tcell.ModNone)) {
		t.Fatal("F9 should be handled while the bar is showing")
	}
	select {
	case u := <-got:
		if u != mcpPlansURL {
			t.Fatalf("opened %q, want %q", u, mcpPlansURL)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("F9 did not open the plans page")
	}
}
