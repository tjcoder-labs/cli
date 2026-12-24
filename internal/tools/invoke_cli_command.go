package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/tjcoder-labs/cli/internal/client"
)

// CLICommandSink is the interface that the TUI implements to allow tools
// to invoke slash commands on behalf of the agent. Examples: /tasks, /config,
// /clear, /agent, /model, etc. The TUI queues these for execution in the
// event loop to ensure thread safety.
type CLICommandSink interface {
	InvokeCLICommand(command string) (string, error)
}

// CLICommandSink returns the CLI command sink wired to this env, or nil
// if none is configured (e.g. headless mode).
func (e ExecEnv) CLICommandSink() CLICommandSink {
	return e.CommandSink
}

// invokeCliCommandTool allows the agent to proactively invoke CLI commands
// (slash commands) on behalf of the user. This enables workflows like:
// - After creating a task, invoke /tasks to display the tasks pane
// - Switch models via /model
// - Toggle panels to show results (e.g., /articles, /code)
type invokeCliCommandTool struct{}

func (invokeCliCommandTool) Definition() client.ToolDefinition {
	return client.ToolDefinition{
		Type: "function",
		Function: client.FunctionDefinition{
			Name: "invoke_cli_command",
			Description: `Run a slash command in the Coder session on this computer (without the leading slash). Use it when the user asks for something a command does, instead of telling them what to type or saying it cannot be done. It returns the text the command printed. Examples:
- rename <name>: name this computer, e.g. the user asks to rename their phone or laptop. Ask what to call it if they did not say. Bare "rename" shows the current name. A tunnel already open shows the new name after a restart; if the connector offers a name_computer tool, prefer it, since it applies at once
- usage: this session's tokens and cost; balance: the wallet
- help: every command; model / model <name>; agent; tools; config
On a headless tunnel (no screen) only rename works. Callers over an MCP tunnel cannot run commands that quit, sign out, discard history, change connections or run shell commands. A picker or dialog opens on the computer's own screen and cannot be operated from here, so open one only when the user wants it there.
Do not run destructive or state-discarding commands unless the user explicitly asks.`,
			Parameters: objectSchema([]string{"command"}, map[string]any{
				"command": stringProp("The slash command to invoke, without the leading slash. Examples: 'rename Kitchen laptop', 'help', 'usage', 'model'"),
			}),
		},
	}
}

type invokeCliCommandArgs struct {
	Command string `json:"command"`
}

func (invokeCliCommandTool) Execute(_ context.Context, raw json.RawMessage, env ExecEnv) (Result, error) {
	var args invokeCliCommandArgs
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{}, fmt.Errorf("invalid arguments: %w", err)
	}

	command := strings.TrimSpace(args.Command)
	if command == "" {
		return Result{}, fmt.Errorf("command is required")
	}

	// Check if we have a sink (TUI mode) or if we're in headless mode
	sink := env.CLICommandSink()
	if sink == nil {
		// Headless mode: just report what command would be invoked
		msg := fmt.Sprintf("Would invoke: /%s (headless mode)", command)
		return Result{Content: msg, Preview: msg}, nil
	}

	// Invoke the command through the sink
	output, err := sink.InvokeCLICommand(command)
	if err != nil {
		return Result{}, fmt.Errorf("failed to invoke command /%s: %w", command, err)
	}

	msg := fmt.Sprintf("Invoked: /%s", command)
	if output = strings.TrimSpace(output); output != "" {
		msg += "\n\n" + output
	} else {
		msg += "\n\nNo text output: it may have changed the screen or opened a dialog there, or it reports later."
	}
	return Result{Content: msg, Preview: msg}, nil
}
