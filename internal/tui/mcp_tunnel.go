package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/rivo/tview"
	"github.com/tjcoder-labs/cli/internal/auth"
	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/mcpserver"
	"github.com/tjcoder-labs/cli/internal/tools"
)

// mcpTunnelStartFunc replaces the live relay runner in tests.
// saved is non-nil when reattaching to a persisted publication.
type mcpTunnelStartFunc func(ctx context.Context, saved *mcpserver.Publication, announce func(mcpserver.Publication)) error

// All tunnel UI state is owned by the UI goroutine. Relay credentials and the
// URL are never appended to activity/history (both are persisted).
type interactiveMCPTunnel struct {
	cancel    context.CancelFunc
	leaveOpen context.CancelFunc // detaches without revoking, so a saved session can be reattached
	done      chan struct{}
	ready     bool
	stopping  bool
	url       string
	expires   string
	revealed  bool
	notice    string
	// Live status only; consumer ids are opaque server-assigned values and
	// never include caller IP/UA. Nothing here is persisted.
	reconnecting bool
	consumers    map[string]time.Time
	inFlight     []string
	publication  mcpserver.Publication // held so /mcp tunnel save can persist it
	// Plan and monthly usage as the relay last reported them. While the stream
	// is connected the bar counts up from usedMinutes since usageAt.
	hasUsage     bool
	plan         string
	monthly      *int // nil on plans without a monthly cap
	usedMinutes  float64
	usageAt      time.Time
	resetsAt     string
	upgradeURL   string
	dashboardURL string
	problem      string // quota, billing or plan notice shown in the bar
	warnedQuota  bool
}

// liveUsedMinutes is the last reported figure plus connected time since then.
func (t *interactiveMCPTunnel) liveUsedMinutes(now time.Time) float64 {
	used := t.usedMinutes
	if !t.usageAt.IsZero() && !t.reconnecting {
		used += now.Sub(t.usageAt).Minutes()
	}
	if t.monthly != nil && used > float64(*t.monthly) {
		used = float64(*t.monthly)
	}
	return used
}

const mcpConsumerIdle = 5 * time.Minute

func (t *interactiveMCPTunnel) connectionCount(now time.Time) int {
	n := 0
	for id, seen := range t.consumers {
		if now.Sub(seen) >= mcpConsumerIdle {
			delete(t.consumers, id)
			continue
		}
		n++
	}
	return n
}

// handleMCPRelayEvent runs on the UI goroutine.
func (a *App) handleMCPRelayEvent(tunnel *interactiveMCPTunnel, ev mcpserver.RelayEvent) {
	if a.mcpTunnel != tunnel || tunnel.stopping {
		return
	}
	switch ev.Kind {
	case mcpserver.RelayReconnecting:
		if !tunnel.reconnecting && !tunnel.usageAt.IsZero() {
			// The relay only meters connected time: freeze the count.
			tunnel.usedMinutes = tunnel.liveUsedMinutes(time.Now())
			tunnel.usageAt = time.Time{}
		}
		if !tunnel.reconnecting {
			a.appendActivity("MCP tunnel connection dropped; reconnecting with the same link…")
		}
		tunnel.reconnecting = true
	case mcpserver.RelayReconnected:
		if tunnel.reconnecting {
			a.appendActivity("MCP tunnel reconnected; the same link is live again.")
		}
		tunnel.reconnecting = false
		if tunnel.hasUsage && tunnel.usageAt.IsZero() {
			tunnel.usageAt = time.Now()
		}
	case mcpserver.RelayUsage:
		a.applyMCPUsage(tunnel, ev)
	case mcpserver.RelayServerNotice:
		a.handleMCPNotice(tunnel, ev.Notice)
	case mcpserver.RelayHeartbeat:
		a.checkMCPQuota(tunnel)
	case mcpserver.RelayConsumer:
		if tunnel.consumers == nil {
			tunnel.consumers = map[string]time.Time{}
		}
		tunnel.consumers[ev.ConsumerID] = time.Now()
	}
	a.refreshMCPTunnelBar()
}

func mcpTunnelSubcommand(name string) bool {
	switch name {
	case "stop", "save", "show", "hide", "copy":
		return true
	}
	return false
}

// savedTunnelReusable reports whether a persisted publication can still be
// used to reattach. Missing, unparseable, or expired entries are not reusable.
func savedTunnelReusable(saved *SavedMCPTunnel, now time.Time) (mcpserver.Publication, bool) {
	if saved == nil || saved.SessionID == "" || saved.RelayToken == "" {
		return mcpserver.Publication{}, false
	}
	exp, err := time.Parse(time.RFC3339, saved.ExpiresAt)
	if err != nil || !now.Before(exp) {
		return mcpserver.Publication{}, false
	}
	return mcpserver.Publication{ID: saved.SessionID, RelayToken: saved.RelayToken, URL: saved.URL, ExpiresAt: saved.ExpiresAt}, true
}

func (a *App) handleMCPTunnel(args []string) {
	if len(args) > 1 || (len(args) == 1 && !mcpTunnelSubcommand(args[0])) {
		a.appendActivity("Usage: /mcp tunnel [stop|save|show|hide|copy]. Opens a secret capability URL; /login required. Sudo is gated by you in the TUI. /mcp tunnel show, hide, and copy work without function keys (same as F7/F8). /mcp tunnel save persists the RelayToken for later reattach.")
		return
	}
	if len(args) == 1 {
		switch args[0] {
		case "save":
			a.handleMCPTunnelSave()
		case "stop":
			a.handleMCPTunnelStop()
		case "show":
			a.handleMCPTunnelReveal(true)
		case "hide":
			a.handleMCPTunnelReveal(false)
		case "copy":
			a.handleMCPTunnelCopyCmd()
		}
		return
	}
	if a.mcpTunnel != nil {
		a.appendActivity("An MCP tunnel is already running or stopping. Use /mcp tunnel stop to revoke it.")
		return
	}
	a.clearMCPBlocked()
	key := auth.ResolveErgoToken()
	if key == "" {
		a.appendActivity("Run /login first, then /mcp tunnel. Standalone: coder mcp tunnel (sudo denied).")
		return
	}
	if a.runner == nil || a.registry == nil {
		a.appendActivity("MCP tunnel unavailable: interactive tool registry is not initialized.")
		return
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	tunnel := &interactiveMCPTunnel{
		cancel:    func() { cancel(nil) },
		leaveOpen: func() { cancel(mcpserver.ErrLeaveOpen) },
		done:      make(chan struct{}),
	}
	a.mcpTunnel = tunnel
	registry := &interactiveMCPRegistry{app: a, ctx: ctx}
	server := &mcpserver.Server{Registry: registry, Version: a.appVersion}
	relay := &mcpserver.Relay{BaseURL: client.ErgoDefaultBaseURL, Key: key, Server: server, PhoneSudo: phoneSudoOn(), Events: func(ev mcpserver.RelayEvent) {
		a.postUI(func() { a.handleMCPRelayEvent(tunnel, ev) })
	}}

	savedPub, haveSaved := savedTunnelReusable(a.config.MCPTunnel, time.Now())
	var run func(context.Context, func(mcpserver.Publication)) error
	if a.mcpTunnelStart != nil {
		var savedArg *mcpserver.Publication
		if haveSaved {
			p := savedPub
			savedArg = &p
			a.appendActivity("Attempting to reattach to saved MCP tunnel…")
		} else {
			a.appendActivity("Opening MCP tunnel for this interactive workspace. Anyone holding its secret link can call tools; sudo uses your existing TUI approval gate, not unattended root.")
		}
		run = func(ctx context.Context, announce func(mcpserver.Publication)) error {
			return a.mcpTunnelStart(ctx, savedArg, announce)
		}
	} else if haveSaved {
		a.appendActivity("Attempting to reattach to saved MCP tunnel…")
		run = func(ctx context.Context, announce func(mcpserver.Publication)) error {
			wrapped := func(p mcpserver.Publication) {
				tunnel.publication = p
				announce(p)
			}
			err := relay.RunWithPublication(ctx, savedPub, wrapped)
			if !errorsIsSessionGone(err) || ctx.Err() != nil {
				return err
			}
			// The saved session is gone (revoked, expired, or the TUI was
			// closed longer than the relay's reconnect grace). Clear it and
			// open a fresh tunnel instead of leaving none running; the user
			// is told the link changed, so nothing is minted silently.
			a.postUI(func() {
				a.clearMCPTunnel()
				a.appendActivity("Saved MCP tunnel is no longer valid (revoked, expired, or not reattached within the relay's outage grace). Opening a new tunnel with a NEW link; run /mcp tunnel save again to keep it.")
			})
			return relay.Run(ctx, wrapped)
		}
	} else {
		a.appendActivity("Opening MCP tunnel for this interactive workspace. Anyone holding its secret link can call tools; sudo uses your existing TUI approval gate, not unattended root.")
		run = func(ctx context.Context, announce func(mcpserver.Publication)) error {
			return relay.Run(ctx, func(p mcpserver.Publication) {
				tunnel.publication = p
				announce(p)
			})
		}
	}
	a.runMCPTunnel(ctx, tunnel, run)
}

func (a *App) handleMCPTunnelSave() {
	if a.mcpTunnel == nil || !a.mcpTunnel.ready || a.mcpTunnel.publication.ID == "" {
		a.appendActivity("No active MCP tunnel to save. Start one with /mcp tunnel first.")
		return
	}
	if err := a.saveMCPTunnel(a.mcpTunnel.publication); err != nil {
		a.appendActivity("Failed to save MCP tunnel: " + tview.Escape(err.Error()))
		return
	}
	a.appendActivity("MCP tunnel saved. A later /mcp tunnel will try to reattach with the same RelayToken until you stop it or it expires.")
}

func (a *App) handleMCPTunnelStop() {
	if a.mcpTunnel == nil {
		if a.mcpBlocked != nil {
			a.clearMCPBlocked()
			a.appendActivity("Dismissed the MCP tunnel notice.")
			return
		}
		a.appendActivity("No MCP tunnel is running.")
		return
	}
	a.mcpTunnel.stopping = true
	a.mcpTunnel.cancel()
	a.clearMCPTunnelBar()
	a.clearMCPTunnel()
	a.appendActivity("Stopping MCP tunnel and revoking its link. Saved credentials cleared.")
	a.refreshContextBar()
}

func (a *App) handleMCPTunnelReveal(reveal bool) {
	if !a.hasMCPTunnelBar() {
		if reveal {
			a.appendActivity("No MCP tunnel link to show. Start one with /mcp tunnel first.")
		} else {
			a.appendActivity("No MCP tunnel link to hide. Start one with /mcp tunnel first.")
		}
		return
	}
	if a.mcpTunnel.revealed == reveal {
		if reveal {
			a.appendActivity("MCP tunnel link is already visible in the bar above the input. /mcp tunnel hide masks it; /mcp tunnel copy copies it.")
		} else {
			a.appendActivity("MCP tunnel link is already hidden. /mcp tunnel show reveals it.")
		}
		return
	}
	a.setMCPTunnelReveal(reveal)
	if reveal {
		a.appendActivity("MCP tunnel link revealed in the bar above the input. /mcp tunnel hide masks it again; /mcp tunnel copy copies the revealed link (or select the URL).")
	} else {
		a.appendActivity("MCP tunnel link hidden. /mcp tunnel show reveals it again.")
	}
}

func (a *App) handleMCPTunnelCopyCmd() {
	if !a.hasMCPTunnelBar() {
		a.appendActivity("No MCP tunnel link to copy. Start one with /mcp tunnel first.")
		return
	}
	a.appendActivity("MCP tunnel: " + a.copyMCPTunnelLink() + ".")
}

func errorsIsSessionGone(err error) bool {
	return err != nil && (strings.Contains(err.Error(), "tunnel session ended") || strings.Contains(err.Error(), "401"))
}

// The runner is injected here so lifecycle tests need not create a real public
// capability or contact the production relay.
func (a *App) runMCPTunnel(ctx context.Context, tunnel *interactiveMCPTunnel, run func(context.Context, func(mcpserver.Publication)) error) {
	go func() {
		// Idle consumers age out of the banner count even without new events.
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-tunnel.done:
				return
			case <-tick.C:
				a.postUI(func() {
					if a.mcpTunnel == tunnel {
						a.refreshMCPTunnelBar()
					}
				})
			}
		}
	}()
	go func() {
		defer close(tunnel.done)
		err := run(ctx, func(p mcpserver.Publication) {
			a.postUI(func() {
				if ctx.Err() != nil || a.mcpTunnel != tunnel {
					return
				}
				tunnel.ready = true
				tunnel.publication = p
				a.appendActivity("MCP tunnel ready. Its masked link is pinned above the input; F7 or /mcp tunnel show/hide the token, F8 or /mcp tunnel copy copies the revealed link. /mcp tunnel stop revokes it. /mcp tunnel save persists the token for later reattach.")
				a.setMCPTunnelLink(p)
				if n := mcpserver.SharedComputerName(); n != "" {
					a.appendActivity(tview.Escape(fmt.Sprintf("MCP tunnel is live. This computer is “%s”: ask your AI app to work on “%s”.", n, n)))
				}
				if a.whatsNewRefresh != nil {
					a.whatsNewRefresh()
				}
				a.refreshContextBar()
				a.autoSaveStartupTunnel()
			})
		})
		wasCanceled := ctx.Err() != nil
		tunnel.cancel()
		a.postUI(func() {
			if a.mcpTunnel != tunnel {
				return
			}
			a.clearMCPTunnelBar()
			a.mcpTunnel = nil
			var quota *mcpserver.QuotaError
			if err != nil && !wasCanceled && errors.As(err, &quota) {
				a.appendActivity("MCP tunnel not started: " + tview.Escape(quota.Error()) + ". F9 or /upgrade opens your plans.")
				a.setMCPBlocked(&mcpBlockedNotice{message: quotaMessage(quota), resetsAt: quota.ResetsAt, upgradeURL: quota.UpgradeURL})
			} else if err != nil && !wasCanceled {
				a.appendActivity("MCP tunnel failed: " + tview.Escape(err.Error()))
				if errorsIsSessionGone(err) {
					a.clearMCPTunnel()
				}
			} else {
				a.appendActivity("MCP tunnel stopped; its link is revoked (or expires with the relay lease if unreachable).")
				// Keep saved credentials so a later /mcp tunnel reattaches;
				// only explicit stop or a 401 clears them.
			}
			a.refreshContextBar()
		})
	}()
}

// Shutdown must not wait for UI callbacks: the event loop may already be gone.
// Relay.Run cancels outstanding tools/prompts and attempts DELETE before done.
func (a *App) shutdownMCPTunnel() {
	if a.mcpTunnel == nil {
		return
	}
	// A saved tunnel should survive a clean TUI exit so a later /mcp tunnel
	// can reattach. Detach without DELETE and keep the credentials. Unsaved
	// tunnels (and expired saves) are still revoked and cleared.
	if _, ok := savedTunnelReusable(a.config.MCPTunnel, time.Now()); ok && a.mcpTunnel.leaveOpen != nil {
		a.mcpTunnel.leaveOpen()
		a.scrubMCPTunnelLink()
	} else {
		a.mcpTunnel.cancel()
		a.scrubMCPTunnelLink()
		a.clearMCPTunnel()
	}
	// Bound exit if a third-party tool fails to honor cancellation. The relay
	// stops heartbeats on cancellation; its lease still expires if DELETE fails
	// or if a saved session is left open and nothing reattaches in time.
	if a.mcpTunnel.done != nil {
		select {
		case <-a.mcpTunnel.done:
		case <-time.After(5 * time.Second):
		}
	}
}

// Live registry access is marshalled onto the event loop so /mcp add/remove
// cannot race discovery. Tool execution reserves the same busy slot as an agent
// turn, and uses precisely the runner's ExecEnv (including Prompter + Sudo).
// Busy sessions fail clearly rather than silently interleaving tool mutations.
type interactiveMCPRegistry struct {
	app *App
	ctx context.Context
}

func (r *interactiveMCPRegistry) onUI(fn func()) bool {
	done := make(chan struct{})
	r.app.postUI(func() {
		if r.ctx.Err() == nil {
			fn()
		}
		close(done)
	})
	select {
	case <-done:
		return r.ctx.Err() == nil
	case <-r.ctx.Done():
		return false
	}
}
func (r *interactiveMCPRegistry) Names() []string {
	// Buffered replies avoid races if cancellation wins while a UI closure runs.
	out := make(chan []string, 1)
	r.onUI(func() { out <- r.app.mcpExposedTools() })
	select {
	case names := <-out:
		return names
	default:
		return nil
	}
}
func (r *interactiveMCPRegistry) Definitions(names []string) []client.ToolDefinition {
	out := make(chan []client.ToolDefinition, 1)
	r.onUI(func() { out <- r.app.registry.Definitions(names) })
	select {
	case defs := <-out:
		return defs
	default:
		return nil
	}
}
func (r *interactiveMCPRegistry) Execute(ctx context.Context, name string, args json.RawMessage, _ tools.ExecEnv) (tools.Result, error) {
	type reservation struct {
		env         tools.ExecEnv
		err         error
		interactive bool
	}
	interactive := isInteractiveMCPTool(name, args)
	waited := false
	for {
		out := make(chan reservation, 1)
		r.app.postUI(func() {
			if ctx.Err() != nil || r.ctx.Err() != nil {
				out <- reservation{err: context.Canceled}
				return
			}
			// Checked here too: the user may switch a tool off after the
			// consumer listed it, or while this call waits for the turn.
			if !slices.Contains(r.app.mcpExposedTools(), name) {
				out <- reservation{err: fmt.Errorf("tool %q is switched off in this session", name)}
				return
			}
			// Interactive tools (ask_user, sudo-bearing run_command, etc.) must
			// not interleave their prompt/sudo card with an in-flight turn, so
			// they wait for the busy slot. Non-interactive tools run
			// concurrently with whatever the session is doing.
			if interactive && r.app.busy {
				if !waited {
					r.app.appendActivity("MCP consumer's " + tview.Escape(name) + " needs you; it waits for the current turn to finish.")
				}
				out <- reservation{err: errMCPSessionBusy}
				return
			}
			if interactive {
				r.app.busy = true
				r.app.mcpExecuting = true
			}
			r.app.appendActivity("MCP consumer is calling " + tview.Escape(name) + "; any sudo approval is yours to grant or deny.")
			if t := r.app.mcpTunnel; t != nil {
				t.inFlight = append(t.inFlight, name)
				r.app.refreshMCPTunnelBar()
			}
			out <- reservation{env: r.app.runner.ExecEnv(), interactive: interactive}
		})
		// Always observe the reservation result, even if cancellation races it; if it
		// acquired the slot we must release it before allowing another agent turn.
		var v reservation
		select {
		case v = <-out:
		case <-r.ctx.Done():
			go func() {
				select {
				case v := <-out:
					if v.err == nil {
						r.release(name, v.interactive)
					}
				case <-r.app.uiq.stopped:
				}
			}()
			return tools.Result{}, context.Canceled
		}
		if errors.Is(v.err, errMCPSessionBusy) {
			waited = true
			select {
			case <-time.After(mcpBusyPoll):
				continue
			case <-ctx.Done():
				return tools.Result{}, fmt.Errorf("interactive session stayed busy until the call's deadline; retry when its current turn finishes")
			case <-r.ctx.Done():
				return tools.Result{}, context.Canceled
			}
		}
		if v.err != nil {
			return tools.Result{}, v.err
		}
		return r.run(ctx, name, args, v.env, v.interactive)
	}
}

// mcpExposedTools is what an interactive tunnel offers: every registered
// tool except those switched off in /tools, which are neither listed nor
// callable.
func (a *App) mcpExposedTools() []string {
	registered := a.registry.Names()
	a.enabledMu.RLock()
	defer a.enabledMu.RUnlock()
	names := make([]string, 0, len(registered))
	for _, name := range registered {
		on, set := a.enabledTools[name]
		if a.disabledTools[name] || (strings.HasPrefix(name, "mcp_") && set && !on) {
			continue
		}
		names = append(names, name)
	}
	return names
}

// watchRunsCommand reports whether a ui_control call asks to run a command.
func watchRunsCommand(args json.RawMessage) bool {
	var req struct {
		Command string `json:"command"`
	}
	return json.Unmarshal(args, &req) == nil && strings.TrimSpace(req.Command) != ""
}

// errMCPSessionBusy marks an interactive MCP call that must wait for the
// session's running turn.
var errMCPSessionBusy = errors.New("interactive session is busy")

// mcpBusyPoll is how often a waiting interactive MCP call re-checks the turn.
var mcpBusyPoll = 500 * time.Millisecond

// run executes a reserved MCP call and releases its slot.
func (r *interactiveMCPRegistry) run(ctx context.Context, name string, args json.RawMessage, env tools.ExecEnv, interactive bool) (tools.Result, error) {
	v := struct {
		env         tools.ExecEnv
		interactive bool
	}{env, interactive}
	defer r.release(name, v.interactive)
	if err := ctx.Err(); err != nil {
		return tools.Result{}, err
	}
	// The MCP caller gets run_command output in this call when it finishes
	// within wait_ms. A command promoted to a job must not resume the TUI
	// agent's turn (it did not ask for it): without AsyncResult the final
	// result becomes a background_job notice the caller can poll.
	v.env.AsyncResult = nil
	// A consumer gets a restricted set of slash commands, and may not use a
	// canvas watch to run a shell command while run_command is switched off.
	v.env.CommandSink = remoteCommandSink{r.app}
	if name == "ui_control" && watchRunsCommand(args) && !slices.Contains(r.app.mcpExposedTools(), "run_command") {
		return tools.Result{}, fmt.Errorf("run_command is switched off in this session, so ui_control cannot run a command")
	}
	result, err := r.app.registry.Execute(ctx, name, args, v.env)
	// Local sudo records stay in the TUI. Consumers receive command output or
	// a denial, not whether approval was once-only or session-wide.
	if name == "run_command" {
		result.Content = stripMCPSudoDecision(result.Content)
		result.Preview = stripMCPSudoDecision(result.Preview)
	}
	return result, err
}
func (r *interactiveMCPRegistry) release(name string, interactive bool) {
	r.app.postUI(func() {
		if t := r.app.mcpTunnel; t != nil {
			for i := len(t.inFlight) - 1; i >= 0; i-- {
				if t.inFlight[i] == name {
					t.inFlight = append(t.inFlight[:i], t.inFlight[i+1:]...)
					break
				}
			}
			r.app.refreshMCPTunnelBar()
		}
		if name == "manage_items" {
			r.app.refreshItemPanes()
		}
		if interactive {
			r.app.mcpExecuting = false
			r.app.busy = false
			if err := r.app.saveSession(); err != nil {
				r.app.appendActivity("MCP session save failed: " + tview.Escape(err.Error()))
			}
			r.app.runIdleQueue()
			r.app.refreshFooter()
		}
	})
}

// isInteractiveMCPTool reports whether a tool may block on the user (ask_user)
// or gate on sudo approval, in which case it must not run concurrently with an
// in-flight turn. Read-only / non-prompting tools are safe to run in parallel.
func isInteractiveMCPTool(name string, args json.RawMessage) bool {
	switch name {
	case "ask_user":
		return true
	case "run_command":
		// Only sudo-bearing commands gate on the user. Inspect the command
		// field the same way the shell tool does.
		var req struct {
			Command string `json:"command"`
		}
		if json.Unmarshal(args, &req) == nil && tools.IsSudoCommand(req.Command) {
			return true
		}
		return false
	}
	return false
}

// phoneSudoOn: CODER_PHONE_SUDO=0 keeps sudo approvals on this computer only.
func phoneSudoOn() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CODER_PHONE_SUDO"))) {
	case "0", "false", "no", "off":
		return false
	}
	return true
}

func isMCPHint(text string) bool {
	fields := strings.Fields(text)
	return len(fields) > 0 && strings.EqualFold(fields[0], "/mcp")
}

func stripMCPSudoDecision(text string) string {
	line, rest, ok := strings.Cut(text, "\n")
	if ok && (strings.HasPrefix(line, "[sudo:") || strings.HasPrefix(line, "[sudo on ")) && strings.HasSuffix(line, " by the user]") {
		return rest
	}
	return text
}

// quotaMessage turns the relay's refusal into one plain sentence for the bar.
func quotaMessage(q *mcpserver.QuotaError) string {
	switch {
	case q.Message == "" || q.Message == "monthly minutes exhausted":
		return "Your MCP tunnel minutes for this month are used up."
	default:
		m := strings.TrimSpace(q.Message)
		if len(m) > 0 {
			m = strings.ToUpper(m[:1]) + m[1:]
		}
		return strings.TrimSuffix(m, ".") + "."
	}
}
