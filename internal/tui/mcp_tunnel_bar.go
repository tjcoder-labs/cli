package tui

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
	"github.com/rivo/uniseg"
	"github.com/tjcoder-labs/cli/internal/mcpserver"
)

const mcpCapabilityPrefix = "https://api.tjcoder.com/mcp/hosts/"

var mcpBarCapability = regexp.MustCompile(`^https://api\.tjcoder\.com/mcp/hosts/[A-Za-z0-9_-]{43}$`)

// The live URL exists only in tunnel-owned memory and the dedicated URL view.
// Never put it in activity, transcript, input, config, or a modal overlay.
func (a *App) setMCPTunnelLink(p mcpserver.Publication) {
	if a.mcpTunnel == nil || a.mcpTunnel.stopping || !mcpBarCapability.MatchString(p.URL) {
		return
	}
	a.mcpTunnel.url = p.URL
	a.mcpTunnel.expires = p.ExpiresAt
	a.mcpTunnel.revealed = false
	a.mcpTunnel.notice = ""
	a.refreshMCPTunnelBar()
	a.rebuildMCPTunnelBarLayout()
}

func (a *App) hasMCPTunnelBar() bool {
	return a.mcpTunnel != nil && !a.mcpTunnel.stopping && a.mcpTunnel.url != ""
}

// mcpBlockedNotice is shown in the tunnel bar when the relay refused to open
// a tunnel (monthly minutes used up, or the plan does not allow another one).
type mcpBlockedNotice struct {
	message    string
	resetsAt   string
	upgradeURL string
}

// showMCPBar is true while the bar has something to show: a live tunnel, or a
// refused start that the user should see until they act on it.
func (a *App) showMCPBar() bool {
	return a.hasMCPTunnelBar() || (a.mcpBlocked != nil && a.mcpTunnel == nil)
}

// setMCPBlocked pins a refused-start notice in the tunnel bar.
func (a *App) setMCPBlocked(n *mcpBlockedNotice) {
	a.mcpBlocked = n
	a.refreshMCPTunnelBar()
	a.rebuildMCPTunnelBarLayout()
}

// clearMCPBlocked removes a refused-start notice from the bar.
func (a *App) clearMCPBlocked() {
	if a.mcpBlocked == nil {
		return
	}
	a.mcpBlocked = nil
	if !a.hasMCPTunnelBar() {
		a.clearMCPTunnelBar()
	}
}

func (b *mcpBlockedNotice) line() string {
	msg := b.message
	if msg == "" {
		msg = "Your MCP tunnel minutes for this month are used up."
	}
	if reset := mcpResetSuffix(b.resetsAt); reset != "" {
		msg = strings.TrimSuffix(msg, ".") + reset + "."
	}
	return msg + " Upgrade to keep your tunnel open: F9 or /upgrade."
}

func (a *App) mcpDisplayedURL() string {
	if !a.hasMCPTunnelBar() {
		if a.showMCPBar() {
			return a.mcpBlocked.line()
		}
		return ""
	}
	if a.mcpTunnel.revealed {
		return a.mcpTunnel.url
	}
	return mcpCapabilityPrefix + strings.Repeat("•", 43)
}

func (a *App) refreshMCPTunnelBar() {
	if !a.showMCPBar() {
		return
	}
	if a.mcpURLView == nil {
		a.mcpURLView = tview.NewTextView().SetWrap(true).SetWordWrap(false).SetDynamicColors(false)
		a.mcpURLHint = tview.NewTextView().SetWrap(false).SetDynamicColors(false)
		a.mcpURLHint.SetBorderPadding(1, 0, promptTextInset, promptTextInset)
		a.mcpURLView.SetBorderPadding(0, 1, promptTextInset, promptTextInset)
	}
	if !a.hasMCPTunnelBar() {
		// Refused start: the reason, and how to fix it, in place of the link.
		a.mcpURLView.SetWrap(true).SetWordWrap(true)
		a.mcpURLView.SetTextColor(a.palette.Lavender).SetBackgroundColor(a.palette.BgInput)
		a.mcpURLHint.SetTextColor(a.palette.TextDim).SetBackgroundColor(a.palette.BgInput)
		a.mcpURLHint.SetText(strings.Join([]string{"MCP TUNNEL", "⚠ not started", "F9 or /upgrade plans", "/mcp tunnel stop dismisses"}, " · "))
		a.mcpURLView.SetText(a.mcpDisplayedURL()).ScrollToBeginning()
		return
	}
	a.mcpURLView.SetWordWrap(false)
	a.mcpURLView.SetTextColor(a.palette.Lavender).SetBackgroundColor(a.palette.BgInput)
	a.mcpURLHint.SetTextColor(a.palette.TextDim).SetBackgroundColor(a.palette.BgInput)
	action := "show"
	if a.mcpTunnel.revealed {
		action = "hide"
	}
	detail := a.mcpTunnel.notice
	if detail == "" {
		if expiry, err := time.Parse(time.RFC3339, a.mcpTunnel.expires); err == nil {
			detail = "expires " + expiry.Local().Format("Jan 2 3:04 PM MST")
		}
	}
	title := "● MCP TUNNEL LIVE"
	if a.mcpTunnel.reconnecting {
		title = "○ MCP TUNNEL"
	}
	if n := mcpserver.SharedComputerName(); n != "" {
		title += " · " + n
	}
	parts := []string{title, a.mcpTunnelStatus()}
	if usage := a.mcpTunnelUsage(); usage != "" {
		parts = append(parts, usage)
	}
	if a.mcpTunnel.problem != "" {
		parts = append(parts, "⚠ "+a.mcpTunnel.problem)
	}
	parts = append(parts, "F7 or /mcp tunnel "+action, "F8 or /mcp tunnel copy", "F9 or /upgrade plans")
	if detail != "" {
		parts = append(parts, detail)
	}
	a.mcpURLHint.SetText(strings.Join(parts, " · "))
	a.mcpURLView.SetText(a.mcpDisplayedURL()).ScrollToBeginning()
}

// mcpTunnelStatus is the live banner status: reconnecting, unique consumer
// connections (idle >5m drop off), and the tool currently in flight.
func (a *App) mcpTunnelStatus() string {
	t := a.mcpTunnel
	if t.reconnecting {
		return "reconnecting…"
	}
	n := t.connectionCount(time.Now())
	status := fmt.Sprintf("%d connections", n)
	if n == 1 {
		status = "1 connection"
	}
	if k := len(t.inFlight); k > 0 {
		status += " · → " + t.inFlight[k-1]
		if k > 1 {
			status += fmt.Sprintf(" +%d", k-1)
		}
	}
	return status
}

// The dock spans the full terminal width. Banner and input are sibling surfaces
// sharing the same chrome and content insets, separated by a root-colored gap.
// URL rows have no side-by-side chat/panel text to contaminate
// terminal selection. F8 copies the entire URL even when it wraps or is clipped.
func (a *App) newInputDock() *tview.Flex {
	dock := tview.NewFlex().SetDirection(tview.FlexRow)
	dock.SetBackgroundColor(a.palette.BgRoot)
	if a.showMCPBar() {
		a.refreshMCPTunnelBar()
		content := tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(a.mcpURLHint, 2, 0, false).
			AddItem(a.mcpURLView, 0, 1, false)
		content.SetBackgroundColor(a.palette.BgInput)
		// A separate sibling surface, not loose text or a continuation of the
		// input box. The root-colored gutter separates the two accent beams.
		surface := a.insetPromptSurface(a.newPromptSurface(content, false), false)
		a.mcpURLBar = tview.NewFlex().SetDirection(tview.FlexRow).
			AddItem(surface, 0, 1, false).
			AddItem(spacerBox(a.palette.BgRoot), panelGutter, 0, false)
		a.mcpURLBar.SetBackgroundColor(a.palette.BgRoot)
		dock.AddItem(a.mcpURLBar, a.mcpTunnelBarHeight(), 0, false)
	}
	dock.AddItem(a.inputRow, inputRowHeight, 0, true)
	a.inputDock = dock
	return dock
}

func (a *App) mcpTunnelBarHeight() int {
	if !a.showMCPBar() {
		return 0
	}
	width := 80
	if a.terminalScreen != nil {
		width, _ = a.terminalScreen.Size()
	}
	// Outer gutters + shared beam/padding + each TextView's content inset.
	width -= 2*(marginX-1) + 2*marginX + 2*promptTextInset
	if width < 1 {
		width = 1
	}
	rows := (uniseg.StringWidth(a.mcpDisplayedURL()) + width - 1) / width
	// Leave room for the conversation on tiny terminals. Dedicated copying is
	// independent of the visible width and always uses the complete URL.
	if rows > 4 {
		rows = 4
	}
	return 3 + rows + panelGutter
}

func (a *App) inputDockHeight() int { return inputRowHeight + a.mcpTunnelBarHeight() }

// This callback receives only the live application's screen, not a throwaway
// screenshot renderer. It also resizes the reserved region before layout draws.
func (a *App) beforeDraw(screen tcell.Screen) bool {
	a.terminalScreen = screen
	if a.inputDock != nil && a.rootFlex != nil {
		if a.mcpURLBar != nil && a.showMCPBar() {
			a.inputDock.ResizeItem(a.mcpURLBar, a.mcpTunnelBarHeight(), 0)
		}
		if root, ok := a.rootFlex.(*tview.Flex); ok {
			root.ResizeItem(a.inputDock, a.inputDockHeight(), 0)
		}
	}
	return false
}

func (a *App) setMCPTunnelReveal(revealed bool) {
	if !a.hasMCPTunnelBar() {
		return
	}
	a.mcpTunnel.revealed = revealed
	a.mcpTunnel.notice = ""
	a.refreshMCPTunnelBar()
}

func (a *App) toggleMCPTunnelReveal() {
	if !a.hasMCPTunnelBar() {
		return
	}
	a.setMCPTunnelReveal(!a.mcpTunnel.revealed)
}

// copyMCPTunnelLink implements F8 and /mcp tunnel copy. It never writes the
// URL into activity or history. The token must already be revealed.
func (a *App) copyMCPTunnelLink() string {
	if !a.hasMCPTunnelBar() {
		return "no tunnel link to copy"
	}
	if !a.mcpTunnel.revealed {
		a.mcpTunnel.notice = "F7 or /mcp tunnel show reveals the token before copying"
		a.refreshMCPTunnelBar()
		return a.mcpTunnel.notice
	}
	if a.terminalScreen == nil {
		a.mcpTunnel.notice = "select the revealed URL to copy"
		a.refreshMCPTunnelBar()
		return a.mcpTunnel.notice
	}
	// tcell uses the terminal's clipboard facility (OSC 52 where supported).
	// No shell, temporary file, clipboard read, or automatic copying on reveal.
	a.terminalScreen.SetClipboard([]byte(a.mcpTunnel.url))
	a.mcpTunnel.notice = "copy requested (terminal support required)"
	a.refreshMCPTunnelBar()
	return a.mcpTunnel.notice
}

func (a *App) handleMCPTunnelBarKey(event *tcell.EventKey) bool {
	if !a.hasMCPTunnelBar() {
		if a.showMCPBar() && event.Key() == tcell.KeyF9 {
			a.openMCPPlans()
			return true
		}
		return false
	}
	switch event.Key() {
	case tcell.KeyF7:
		a.toggleMCPTunnelReveal()
	case tcell.KeyF8:
		a.copyMCPTunnelLink()
	case tcell.KeyF9:
		a.openMCPPlans()
	default:
		return false
	}
	return true
}

func (a *App) scrubMCPTunnelLink() {
	if a.mcpTunnel != nil {
		a.mcpTunnel.url = ""
		a.mcpTunnel.expires = ""
		a.mcpTunnel.revealed = false
		a.mcpTunnel.notice = ""
		a.mcpTunnel.consumers = nil
		a.mcpTunnel.inFlight = nil
		a.mcpTunnel.reconnecting = false
		a.mcpTunnel.problem = ""
		a.mcpTunnel.usageAt = time.Time{}
	}
	if a.mcpURLView != nil {
		a.mcpURLView.SetText("")
	}
	if a.mcpURLHint != nil {
		a.mcpURLHint.SetText("")
	}
}

func (a *App) clearMCPTunnelBar() {
	a.scrubMCPTunnelLink()
	a.mcpURLBar = nil
	a.mcpURLView = nil
	a.mcpURLHint = nil
	a.rebuildMCPTunnelBarLayout()
}

// Adding/removing chrome must not steal focus from an approval card, form or
// unfinished chat draft. None of the bar's primitives takes keyboard focus.
func (a *App) rebuildMCPTunnelBarLayout() {
	var focus tview.Primitive
	if a.tv != nil {
		focus = a.tv.GetFocus()
	}
	a.rebuildLayout()
	if focus != nil {
		a.focusOrQueue(focus)
	}
}

// mcpPlansURL is where /upgrade and F9 go unless the relay names its own
// page on the same site.
const mcpPlansURL = "https://mcp.tjcoder.com/plans"

// openMCPPlans opens the MCP plans page in the browser, never blocking the UI.
func (a *App) openMCPPlans() {
	target := mcpPlansURL
	if a.mcpTunnel != nil && strings.HasPrefix(a.mcpTunnel.upgradeURL, "https://mcp.tjcoder.com/") {
		target = a.mcpTunnel.upgradeURL
	} else if a.mcpBlocked != nil && strings.HasPrefix(a.mcpBlocked.upgradeURL, "https://mcp.tjcoder.com/") {
		target = a.mcpBlocked.upgradeURL
	}
	go func() { _ = openBrowser(target) }()
	a.appendActivity("Opening " + target + " in your browser. If nothing opens, visit that address to manage your plan.")
}

// mcpTunnelUsage is "142 of 300 min" on capped plans and "unlimited" on
// uncapped ones; empty until the relay has reported anything.
func (a *App) mcpTunnelUsage() string {
	t := a.mcpTunnel
	if t == nil || !t.hasUsage {
		return ""
	}
	if t.monthly == nil {
		if t.plan != "" {
			return "unlimited"
		}
		return fmt.Sprintf("%d min used", int(t.liveUsedMinutes(time.Now())))
	}
	return fmt.Sprintf("%d of %d min", int(t.liveUsedMinutes(time.Now())), *t.monthly)
}

// applyMCPUsage records plan and usage from the relay (tunnel open, or a
// heartbeat that carries them).
func (a *App) applyMCPUsage(t *interactiveMCPTunnel, ev mcpserver.RelayEvent) {
	if ev.Plan != "" {
		t.plan = ev.Plan
		t.monthly = ev.MonthlyMinutes
		t.hasUsage = true
	}
	if ev.Usage != nil {
		t.usedMinutes = ev.Usage.UsedMinutes
		t.usageAt = time.Now()
		if t.reconnecting {
			t.usageAt = time.Time{}
		}
		if ev.Usage.ResetsAt != "" {
			t.resetsAt = ev.Usage.ResetsAt
		}
		t.hasUsage = true
	}
	if ev.DashboardURL != "" {
		t.dashboardURL = ev.DashboardURL
	}
	a.checkMCPQuota(t)
}

// checkMCPQuota warns once in activity when a capped plan reaches 80%.
func (a *App) checkMCPQuota(t *interactiveMCPTunnel) {
	if t.monthly == nil || *t.monthly <= 0 || t.warnedQuota {
		return
	}
	used := t.liveUsedMinutes(time.Now())
	if used < 0.8*float64(*t.monthly) {
		return
	}
	t.warnedQuota = true
	a.appendActivity(fmt.Sprintf("MCP tunnel: %d of %d minutes used this month%s. When they run out the tunnel stops; F9 or /upgrade opens your plans.", int(used), *t.monthly, mcpResetSuffix(t.resetsAt)))
}

// handleMCPNotice shows a relay notice in the bar and in activity.
func (a *App) handleMCPNotice(t *interactiveMCPTunnel, n *mcpserver.RelayNotice) {
	if n == nil {
		return
	}
	if n.UpgradeURL != "" {
		t.upgradeURL = n.UpgradeURL
	}
	if n.ResetsAt != "" {
		t.resetsAt = n.ResetsAt
	}
	if n.Plan != "" {
		t.plan = n.Plan
	}
	switch n.Code {
	case "monthly_minutes_exhausted":
		t.problem = "quota reached" + mcpResetSuffix(t.resetsAt)
		if t.monthly != nil {
			t.usedMinutes = float64(*t.monthly)
		}
	case "plan_downgraded":
		t.problem = "plan changed to " + n.Plan
	default:
		t.problem = strings.ReplaceAll(n.Code, "_", " ")
	}
	msg := n.Message
	if msg == "" {
		msg = t.problem
	}
	a.appendActivity("MCP tunnel: " + msg + " F9 or /upgrade opens your plans.")
}

// mcpResetSuffix is ", resets Jan 1" for an RFC 3339 time, else "".
func mcpResetSuffix(at string) string {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return ""
	}
	return ", resets " + t.Local().Format("Jan 2")
}
