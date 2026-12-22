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

func TestMCPTunnelBarShowsRefusedStartForQuota(t *testing.T) {
	old := openBrowser
	openBrowser = func(string) error { return nil }
	t.Cleanup(func() { openBrowser = old })
	a := newTestApp(t)
	a.setMCPBlocked(&mcpBlockedNotice{
		message:    quotaMessage(&mcpserver.QuotaError{Message: "monthly minutes exhausted"}),
		resetsAt:   "2027-01-01T00:00:00Z",
		upgradeURL: "https://mcp.tjcoder.com/plans",
	})
	if !a.showMCPBar() || a.hasMCPTunnelBar() {
		t.Fatal("a refused start should show the bar without a live tunnel")
	}
	if a.mcpTunnelBarHeight() == 0 {
		t.Fatal("bar should reserve rows")
	}
	text := a.mcpURLView.GetText(true)
	for _, want := range []string{"minutes for this month are used up", "resets", "F9 or /upgrade"} {
		if !strings.Contains(text, want) {
			t.Fatalf("bar text %q missing %q", text, want)
		}
	}
	if !strings.Contains(a.mcpURLHint.GetText(true), "not started") {
		t.Fatalf("hint %q should say the tunnel did not start", a.mcpURLHint.GetText(true))
	}
	if !a.handleMCPTunnelBarKey(tcell.NewEventKey(tcell.KeyF9, 0, tcell.ModNone)) {
		t.Fatal("F9 should open plans from the refused-start bar")
	}
	a.handleMCPTunnelStop()
	if a.showMCPBar() {
		t.Fatal("/mcp tunnel stop should dismiss the notice")
	}
}
