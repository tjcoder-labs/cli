package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/session"
	"github.com/tjcoder-labs/cli/internal/workspace"
)

type Result struct {
	Content string
	Preview string
}

type ExecEnv struct {
	WorkspaceRoot string
	Provider      client.Provider
	// Sink, when non-nil, lets tools push rendered code into the
	// TUI's /code panel. nil means "headless" — the highlight_code
	// tool will return the rendered string as its tool result
	// instead of streaming it to a panel.
	Sink HighlightSink
	// CommandSink, when non-nil, lets tools invoke slash commands on
	// behalf of the agent. nil means "headless" — the invoke_cli_command
	// tool will return a message about what would have been invoked.
	CommandSink CLICommandSink
	// SessionState and PersistSession let tools persist background jobs and
	// other session-scoped metadata outside the active turn.
	SessionState   *session.State
	PersistSession func() error
	// SyncSession, when non-nil, synchronously persists a TUI-owned
	// snapshot on its event loop without generating a conversation notice.
	SyncSession func()
	// BackgroundJobMu serializes job state and persistence snapshots. It
	// lives outside session.State because State is intentionally copied.
	BackgroundJobMu *sync.Mutex
	// NotifyBackgroundJob delivers a durable system message to the live
	// conversation. Implementations must not block on a provider call.
	NotifyBackgroundJob func(client.Message)
	// AsyncResult, when non-nil, delivers the final result of a tool call
	// that returned before its work completed (a run_command promoted to a
	// background job). The runner feeds it into the conversation before
	// the next model call, or resumes a finished turn. Implementations
	// must not block; nil means "post a background_job notice instead".
	AsyncResult func(toolName string, res Result, err error)
	// Prompter, when non-nil, lets tools ask the user numbered-choice
	// questions and authorizations inline in the transcript (ask_user,
	// the sudo gate). nil means headless: tools must not block on a user.
	Prompter Prompter
	// Sudo is the process-wide sudo policy (session approval state and
	// the headless --allow-sudo opt-in). nil denies sudo.
	Sudo *SudoPolicy
	// Workspaces is the session's set of workspaces (primary root plus
	// folders and SSH hosts added with /add). nil means WorkspaceRoot only.
	Workspaces *workspace.Set
}

// HighlightSink returns the /code panel sink wired to this env, or
// nil if none is configured.
func (e ExecEnv) HighlightSink() HighlightSink {
	return e.Sink
}

type Tool interface {
	Definition() client.ToolDefinition
	Execute(context.Context, json.RawMessage, ExecEnv) (Result, error)
}

type Registry struct {
	provider client.Provider
	mu       sync.RWMutex
	tools    map[string]Tool
}

// SetDelegationFactory enables the delegate and collect tools for this
// registry only. Specialists are built with a plain NewRegistry, so they
// never receive it: delegation cannot recurse and no process-wide mutable
// factory is needed. A single hub is shared by delegate and collect so the
// coordinator can poll in-flight runs without any process-wide state.
func (r *Registry) SetDelegationFactory(f DelegationProviderFactory) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if f == nil {
		delete(r.tools, "delegate")
		delete(r.tools, "collect")
		return
	}
	hub := &delegationHub{records: map[string]*delegationRecord{}}
	r.tools["delegate"] = delegationTool{factory: f, hub: hub}
	r.tools["collect"] = collectTool{factory: f, hub: hub}
}

func NewRegistry(provider client.Provider) *Registry {
	r := &Registry{
		provider: provider,
		tools:    map[string]Tool{},
	}
	for _, tool := range []Tool{
		searchCodeTool{},
		readFileTool{},
		listDirectoryTool{},
		runCommandTool{},
		backgroundJobTool{},
		editFileTool{},
		createFileTool{},
		writeFileTool{},
		// additional core tools
		fetchTool{},
		appendFileTool{},
		deleteFileTool{},
		moveFileTool{},
		gitLogTool{},
		// existing tools
		gitStatusTool{},
		runTestTool{},
		inspectProjectTool{},
		listAvailableModelsTool{},
		// scheduler / reminders
		reminderTool{},
		// IDE integration
		openInIDETool{},
		// UI control
		uiControlTool{},
		invokeCliCommandTool{},
		browserBridgeTool{},
		interactionLogTool{},
		manageLedgerTool{},
		researchNoteTool{},
		cloudflareTool{},
		resendTool{},
		askUserTool{},
		// Model management
		manageModelTool{},
		// delegate is injected by a coordinator-capable runtime (the TUI),
		// rather than being globally enabled for headless or specialist runs.
		// Code panel + Android device tools
		highlightCodeTool{},
		adbShellTool{},
	} {
		r.tools[tool.Definition().Function.Name] = tool
	}
	return r
}

// RegisterTool adds a runtime tool to the registry. If a tool with the
// same name already exists it is overwritten.
func (r *Registry) RegisterTool(t Tool) {
	if t == nil {
		return
	}
	name := t.Definition().Function.Name
	r.mu.Lock()
	r.tools[name] = t
	r.mu.Unlock()
}

// UnregisterTool removes a single tool by name. No-op if not present.
func (r *Registry) UnregisterTool(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.tools, name)
}

// UnregisterPrefix removes every tool whose name starts with the
// given prefix. Used by the MCP bridge to wipe `mcp_{server}_*`
// entries when a server is removed.
func (r *Registry) UnregisterPrefix(prefix string) {
	if prefix == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for name := range r.tools {
		if strings.HasPrefix(name, prefix) {
			delete(r.tools, name)
		}
	}
}

func (r *Registry) Definitions(names []string) []client.ToolDefinition {
	r.mu.RLock()
	defer r.mu.RUnlock()
	defs := make([]client.ToolDefinition, 0, len(names))
	for _, name := range names {
		tool, ok := r.tools[name]
		if ok {
			defs = append(defs, tool.Definition())
		}
	}
	return defs
}

func (r *Registry) Execute(ctx context.Context, name string, args json.RawMessage, env ExecEnv) (Result, error) {
	r.mu.RLock()
	tool, ok := r.tools[name]
	r.mu.RUnlock()
	if !ok {
		return Result{}, fmt.Errorf("unknown tool %q", name)
	}
	return tool.Execute(ctx, args, env)
}

func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.tools))
	for name := range r.tools {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (r *Registry) Has(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.tools[name]
	return ok
}

func objectSchema(required []string, properties map[string]any) map[string]any {
	return map[string]any{
		"type":       "object",
		"required":   required,
		"properties": properties,
	}
}

func stringProp(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func numberProp(description string) map[string]any {
	return map[string]any{"type": "number", "description": description}
}

func boolProp(description string) map[string]any {
	return map[string]any{"type": "boolean", "description": description}
}

func arrayProp(description string, items map[string]any) map[string]any {
	return map[string]any{"type": "array", "description": description, "items": items}
}

// FailureText is the tool-result text for a failed call: the error, then
// the tool's own output when it has any beyond the error, so a failing
// command's stdout/stderr reaches the model like a successful one's.
func FailureText(toolName string, res Result, err error) string {
	text := fmt.Sprintf("tool %s failed: %v", toolName, err)
	content := strings.TrimSpace(res.Content)
	if content != "" && content != strings.TrimSpace(err.Error()) {
		text += "\n" + res.Content
	}
	return text
}

func preview(text string) string {
	text = strings.TrimSpace(text)
	if len(text) <= 280 {
		return text
	}
	return text[:280] + "..."
}
