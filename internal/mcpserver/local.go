package mcpserver

import (
	"sync"
	"time"

	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/session"
	"github.com/tjcoder-labs/cli/internal/tools"
	"github.com/tjcoder-labs/cli/internal/tracking"
	"github.com/tjcoder-labs/cli/internal/workspace"
)

// NewLocalServer builds the default interactive toolset with independent session
// state for standalone stdio/tunnel commands. Live TUI tunnels instead attach
// through the interactive registry adapter, without a second saved session.
func NewLocalServer(abs, key, version string) (*Server, error) {
	provider := client.NewErgo(client.ErgoDefaultBaseURL, key, 2*time.Minute)
	registry := tools.NewRegistry(provider)
	state, _, err := session.Load(abs)
	if err != nil {
		return nil, err
	}
	track := tracking.NewRegistry()
	track.Register(tracking.NewTaskTracker())
	track.Register(tracking.NewMemoryTracker())
	track.Register(tracking.NewReminderTracker(abs))
	registry.RegisterTool(tools.ManageItemsBridge{Impl: tools.NewManageItems(track, &state).WithSessionPath(session.Path(abs))})
	// Tools switched off in /tools for this workspace stay off here too.
	for _, name := range state.DisabledTools {
		registry.UnregisterTool(name)
	}
	// Concurrent tools and promoted jobs' completion goroutines touch
	// state.BackgroundJobs and state.History under jobMu, so the snapshot
	// is taken under it too. No caller holds jobMu while persisting.
	jobMu := &sync.Mutex{}
	persist := func() error {
		jobMu.Lock()
		defer jobMu.Unlock()
		// Merge tracked slices (tasks, memories, articles, jobs) by id with the
		// on-disk copy instead of writing the whole document, so a tools-only
		// connector never clobbers a running TUI's conversation or its edits.
		return session.MergeItemsSave(session.Path(abs), state)
	}
	env := tools.ExecEnv{WorkspaceRoot: abs, Provider: provider, SessionState: &state, PersistSession: persist, Workspaces: workspace.NewSet(abs), BackgroundJobMu: jobMu, CommandSink: headlessCommands{}}
	server := &Server{Registry: registry, Env: env, Version: version}
	// Out-of-band saves (job promotion and completion) are deferred until
	// no call holds the server lock, so they never race an exclusive tool
	// that is mutating state.
	server.Env.SyncSession = server.persistAsync
	return server, nil
}
