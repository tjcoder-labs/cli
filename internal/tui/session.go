package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/rivo/tview"
	"github.com/tjcoder-labs/cli/internal/agent"
	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/session"
)

// thinkBlockRe matches inline chain-of-thought blocks (including empty
// ones) that some models emit directly in message content. These are
// routed to the cognition pane live via the runner's thoughtParser, but
// the raw content stored in history retains them. We strip them when
// rendering the transcript on reload so stale (often empty)
// <think></think> markers do not appear in the conversation pane.
var thinkBlockRe = regexp.MustCompile(`(?is)<think>.*?</think>`)

// strayThinkTagRe catches unbalanced <think> / </think> tags left over
// when a block was never closed in the stored content.
var strayThinkTagRe = regexp.MustCompile(`(?i)</?think>`)

// stripThinkBlocks removes inline reasoning blocks from display content.
func stripThinkBlocks(s string) string {
	s = thinkBlockRe.ReplaceAllString(s, "")
	s = strayThinkTagRe.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

func (a *App) sessionPath() string {
	return filepath.Join(a.workspaceRoot, ".ergo-cli-go", "session.json")
}

func (a *App) loadSession() {
	state, exists, err := session.Load(a.workspaceRoot)
	if err != nil || !exists {
		a.setTranscriptSplash()
		return
	}

	a.restoreWorkspaces(state.Workspaces, state.ActiveWorkspace)
	if cfg, ok := agent.FindWithWorkspace(state.CurrentAgent, a.workspaceRoot); ok {
		a.currentAgent = cfg
	}
	if state.CurrentModel != "" {
		// A workspace session may hold a model from another provider
		// (an Ollama tag while on ergo, or an ergo agent while on
		// Ollama). Only restore it when it is valid for this provider.
		if m := a.sanitizeModel(state.CurrentModel); m != "" && (!a.isErgoProvider() || m == state.CurrentModel) {
			a.currentModel = m
		}
	}
	a.resetEnabledTools(a.currentAgent.ToolNames)
	if len(state.EnabledTools) > 0 {
		a.enabledMu.Lock()
		a.enabledTools = map[string]bool{}
		for _, name := range state.EnabledTools {
			a.enabledTools[name] = true
		}
		a.enabledMu.Unlock()
	}

	a.history = append([]client.Message(nil), state.History...)
	a.ctxUsage = client.ContextUsage{}
	if state.ContextUsage != nil && state.ContextUsage.Messages == len(a.history) {
		a.ctxUsage = *state.ContextUsage
	}
	a.refSet = map[string]struct{}{}
	a.refOrder = nil
	for _, ref := range state.RefOrder {
		if ref == "" {
			continue
		}
		if _, ok := a.refSet[ref]; ok {
			continue
		}
		a.refSet[ref] = struct{}{}
		a.refOrder = append(a.refOrder, ref)
	}

	if len(state.Transcript) > 0 {
		// Defer the transcript render until after the first draw pass:
		// user-message bubbles are sized from a.transcript.GetRect(),
		// which is 0×0 until the layout has been drawn. Rendering here
		// (before draw) forces every reloaded message into the
		// fixed-width fallback. Instead we stash the entries and flush
		// them via the after-draw callback in Run().
		a.pendingTranscript = append([]session.TranscriptEntry(nil), state.Transcript...)
	}
	a.reasoning.SetText(state.Reasoning)
	a.activity.SetText(a.palette.Theme.Normalize(state.Activity))
	if a.transcript.GetText(true) == "" && len(a.pendingTranscript) == 0 {
		a.setTranscriptSplash()
	}
	a.sessionState = state
	a.sessionID = state.SessionID
	a.setUsage(state.Usage)
	a.lastInteractionAt = state.LastInteractionAt
	// Header / footer / status pill are built once in build() with
	// default values, so we need to re-render them now that we've
	// restored the last-used agent + model from disk. Without this
	// the user would have to open the agent or model modal once
	// before the chosen values would show up in the UI.
	a.refreshHeader()
	a.refreshFooter()
	a.refreshContextBar()
	a.refreshStatusIndicator()
	a.appendActivity("Loaded saved session from " + a.sessionPath())
}

// renderTranscriptFromEntries rebuilds the conversation transcript from
// persisted entries. It is split out from loadSession so that it can be
// deferred until after the first draw pass: user-message bubbles are
// sized from a.transcript.GetRect(), which is 0×0 until the layout has
// been laid out on screen. Rendering before that point forces every
// reloaded message into the fixed-width fallback, so deferring ensures
// previous-session bubbles track the real pane width exactly like
// messages typed in the current session.
func (a *App) renderTranscriptFromEntries(entries []session.TranscriptEntry) {
	var b strings.Builder
	for _, e := range entries {
		role := strings.ToLower(e.Role)
		switch role {
		case "user", "you":
			b.WriteString(a.renderUserTurn(e.Content))
		case "assistant":
			content := stripThinkBlocks(e.Content)
			if content == "" {
				continue
			}
			if e.Timestamp != "" {
				fmt.Fprintf(&b, "[%s]%s[-]\n", a.palette.HexDim, e.Timestamp)
			}
			fmt.Fprintf(&b, "[%s::b]%s[-:-:-]\n", a.palette.HexPurple, a.assistantLabel())
			b.WriteString(a.highlightTranscriptText(content))
			b.WriteString("\n\n")
		default:
			// Skip tool/system messages: they are part of History
			// (replayed to the model) but are not conversation turns
			// the user should see rendered as assistant replies.
		}
	}
	a.transcript.SetText(b.String())
	a.transcript.ScrollToEnd()
}

// transcriptEntries returns persisted conversation turns (user and
// assistant only) from in-memory history. These are the source of
// truth for redrawing the transcript after a theme change.
func (a *App) transcriptEntries() []session.TranscriptEntry {
	entries := []session.TranscriptEntry{}
	for _, msg := range a.history {
		role := strings.ToLower(msg.Role)
		if role != "user" && role != "assistant" {
			continue
		}
		entries = append(entries, session.TranscriptEntry{
			Role:    msg.Role,
			Content: msg.Content,
		})
	}
	return entries
}

// restyleTranscript redraws the conversation using the current palette
// so a theme switch is visible immediately, without a new message or
// a restart. Settled turns are re-rendered from stored entry data.
// Mid-turn, the in-flight stream is not yet in history, so existing
// markup is retinted in place.
func (a *App) restyleTranscript(prev Palette) {
	if a.transcript == nil {
		return
	}
	if a.startupSplashVisible {
		a.setTranscriptSplash()
		return
	}
	if !a.busy {
		if entries := a.transcriptEntries(); len(entries) > 0 {
			a.renderTranscriptFromEntries(entries)
			return
		}
	}
	if text := a.transcript.GetText(false); text != "" {
		a.transcript.SetText(restylePaletteMarkup(text, prev, a.palette))
		a.transcript.ScrollToEnd()
	}
}

// restyleTaggedPanes retints cognition and activity markup that is not
// rebuilt from structured entries.
func (a *App) restyleTaggedPanes(prev Palette) {
	if a.reasoning != nil {
		if text := a.reasoning.GetText(false); text != "" {
			a.reasoning.SetText(restylePaletteMarkup(text, prev, a.palette))
		}
	}
	if a.activity != nil && (a.activePanel == "activity" || a.activePanel == "") {
		if text := a.activity.GetText(false); text != "" {
			a.activity.SetText(restylePaletteMarkup(text, prev, a.palette))
		}
	}
	if a.activityLog.Len() > 0 {
		restyled := restylePaletteMarkup(a.activityLog.String(), prev, a.palette)
		a.activityLog.Reset()
		a.activityLog.WriteString(restyled)
	}
}

// recordBackgroundJobNotice persists asynchronous job updates in the
// canonical conversation. The runner drains the same notices before its
// next model request. No provider call or in-flight cancellation occurs.
func (a *App) recordBackgroundJobNotice(msg client.Message) {
	if a.tv == nil {
		return
	}
	// Waiting here is UI handoff only: no provider request, process wait,
	// or ticker delay. It makes saveSession UI-owned and race-free.
	a.postUIWait(func() {
		a.history = append(a.history, msg)
		a.runner.EnqueueBackgroundNotice(msg)
		a.appendActivity("[" + a.palette.HexLavender + "]" + tview.Escape(msg.Content) + "[-]")
		if err := a.saveSession(); err != nil {
			a.appendActivity("[" + a.palette.HexAlert + "]background job save failed: " + tview.Escape(err.Error()) + "[-]")
		}
	})
}

func (a *App) saveSession() error {
	if a.workspaceRoot == "" {
		return nil
	}

	// Build the transcript from real conversation turns only. Tool and
	// system messages live in History (and are replayed to the model)
	// but must not be rendered as assistant replies on reload.
	entries := a.transcriptEntries()

	newState := session.State{
		SessionID:         a.ensureSessionID(),
		CurrentAgent:      a.currentAgent.Name,
		CurrentModel:      a.currentModel,
		ToolMax:           a.sessionState.ToolMax,
		EnabledTools:      a.enabledToolList(),
		History:           append([]client.Message(nil), a.history...),
		ContextUsage:      a.sessionContextUsage(),
		RefOrder:          append([]string(nil), a.refOrder...),
		Transcript:        entries,
		Reasoning:         a.reasoning.GetText(true),
		Activity:          a.activityLogText(),
		LastInteractionAt: a.lastInteractionAt,
		Tasks:             append([]session.Task(nil), a.sessionState.Tasks...),
		Articles:          append([]session.Article(nil), a.sessionState.Articles...),
		Memories:          append([]session.Memory(nil), a.sessionState.Memories...),
		BackgroundJobs:    append([]session.BackgroundJob(nil), a.sessionState.BackgroundJobs...),
		Usage:             a.usageSnapshot(),
	}
	if a.workspaces != nil {
		newState.Workspaces = a.workspaces.Specs()
		newState.ActiveWorkspace = a.workspaces.ActiveName()
	}

	// Safety check: prevent overwriting a valid session with empty data.
	// If the new state has no history/tasks/reasoning AND a valid session file
	// already exists on disk, skip this save to preserve existing data
	// (this can happen on early app exit or crash before full load).
	if len(newState.History) == 0 && len(newState.Tasks) == 0 && strings.TrimSpace(newState.Reasoning) == "" {
		// Check if an existing session has content we'd be about to lose
		if existing, exists, _ := session.Load(a.workspaceRoot); exists &&
			(len(existing.History) > 0 || len(existing.Tasks) > 0 || strings.TrimSpace(existing.Reasoning) != "") {
			// Skip save to preserve existing session
			return nil
		}
	}
	dir := filepath.Dir(a.sessionPath())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}

	if err := session.Save(a.workspaceRoot, newState); err != nil {
		return err
	}
	a.notifyConvSync(newState.History)
	return nil
}
