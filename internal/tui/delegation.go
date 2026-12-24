package tui

import (
	"context"

	"github.com/tjcoder-labs/cli/internal/agent"
	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/session"
	"github.com/tjcoder-labs/cli/internal/tooling"
	"github.com/tjcoder-labs/cli/internal/tools"
	"github.com/tjcoder-labs/cli/internal/tracking"
)

// specialistDelegationRunner keeps the coordinator's history, model, tools
// and session persistence separate from the delegated specialist turn.
type specialistDelegationRunner struct {
	app  *App
	env  tools.ExecEnv
	root string
}

func (r *specialistDelegationRunner) RunDelegation(ctx context.Context, state *session.State, prompt string, specialist agent.Config, history []client.Message) ([]client.Message, error) {
	model := specialist.DefaultModel
	if model == "" {
		model = r.app.currentModel
	}
	if r.app.isErgoProvider() {
		model = r.app.sanitizeModel(model)
		if model == "" {
			model = r.app.currentModel
		}
	}
	registry := tools.NewRegistry(r.app.provider)
	registry.RegisterTool(tools.ManageItemsBridge{Impl: r.app.manageItemsFor(state, r.root)})
	// Deliberately no delegate registration/factory: specialist sessions are
	// leaves. Coordinator and specialist transcripts never share history.
	runner := &tooling.Runner{
		Provider: r.app.provider, Registry: registry, WorkspaceRoot: r.root,
		MaxSteps: 12, HighlightSink: r.env.Sink, CLICommandSink: r.env.CommandSink,
		// A specialist must NOT draw question cards: it runs in the
		// background while the coordinator's turn is still live, so a card
		// would race focus and can hide behind an open side panel. The relay
		// prompter defers every question back to the coordinator, which
		// answers it itself or relays it to the user.
		Prompter:     tools.NewRelayPrompter(),
		SessionState: state, Sudo: r.env.Sudo, Workspaces: r.env.Workspaces,
		PersistSession: func() error { return nil },
	}
	return runner.Run(ctx, history, prompt, specialist, model, r.app.withoutSwitchedOff(specialist.ToolNames), func(ev tooling.Event) {
		switch ev.Type {
		case tooling.EventToolStart:
			r.app.postUI(func() { r.app.appendActivity("Ergo → " + specialist.Name + ": " + ev.ToolName + " " + ev.Text) })
		case tooling.EventError:
			r.app.postUI(func() { r.app.appendActivity("Ergo → " + specialist.Name + " error: " + ev.Text) })
		}
	})
}

func newSpecialistDelegationRunner(app *App) tools.DelegationProviderFactory {
	return func(_ context.Context, env tools.ExecEnv, _ agent.Config) tools.DelegationRunner {
		return &specialistDelegationRunner{app: app, env: env, root: env.WorkspaceRoot}
	}
}

// withoutSwitchedOff drops tools turned off in /tools, so a specialist cannot
// be used to reach them.
func (a *App) withoutSwitchedOff(names []string) []string {
	a.enabledMu.RLock()
	defer a.enabledMu.RUnlock()
	kept := make([]string, 0, len(names))
	for _, name := range names {
		if !a.disabledTools[name] {
			kept = append(kept, name)
		}
	}
	return kept
}

func (a *App) manageItemsFor(state *session.State, root string) *tools.ManageItems {
	trackReg := tracking.NewRegistry()
	trackReg.Register(tracking.NewTaskTracker())
	trackReg.Register(tracking.NewMemoryTracker())
	trackReg.Register(tracking.NewReminderTracker(root))
	// Give the tool the session path so every read reloads from disk and every
	// write persists immediately (merged by id). This makes the on-disk copy
	// the source of truth for tasks and memories whether the call comes from
	// the agent's own turn or from a consumer over the MCP tunnel.
	return tools.NewManageItems(trackReg, state).WithSessionPath(session.Path(root))
}
