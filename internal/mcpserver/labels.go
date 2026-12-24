package mcpserver

import "strings"

// label is what an AI app shows for a tool and how it decides whether to ask
// first: apps may run read-only tools without asking, and ask before
// destructive ones. Claude and ChatGPT both read these.
type label struct {
	title string
	// readOnly: the tool never changes anything on the computer or elsewhere.
	readOnly bool
	// destructive: it can overwrite or remove something, or act for the user.
	destructive bool
	// openWorld: it can reach the internet or other outside systems.
	openWorld bool
}

// A tool that both reads and writes, depending on its arguments, is labelled
// by the most it can do.
var toolLabels = map[string]label{
	"read_file":             {title: "Read file", readOnly: true},
	"list_directory":        {title: "List folder", readOnly: true},
	"search_code":           {title: "Search files", readOnly: true},
	"inspect_project":       {title: "Inspect project", readOnly: true},
	"git_status":            {title: "Git status", readOnly: true},
	"git_log":               {title: "Git history", readOnly: true},
	"background_job":        {title: "Read command output", readOnly: true},
	"list_available_models": {title: "List AI models", readOnly: true, openWorld: true},
	"create_file":           {title: "Create file"},
	"append_file":           {title: "Append to file"},
	"highlight_code":        {title: "Show code in the terminal"},
	"open_in_ide":           {title: "Open in editor"},
	"set_reminder":          {title: "Set reminder"},
	"announce":              {title: "Speak an announcement"},
	"ask_user":              {title: "Ask the user"},
	"collect":               {title: "Collect delegated work"},
	"edit_file":             {title: "Edit file", destructive: true},
	"write_file":            {title: "Overwrite file", destructive: true},
	"move_file":             {title: "Move or rename file", destructive: true},
	"delete_file":           {title: "Delete file", destructive: true},
	"run_command":           {title: "Run command", destructive: true, openWorld: true},
	"run_test":              {title: "Run tests", destructive: true, openWorld: true},
	"adb_shell":             {title: "Run command on Android device", destructive: true, openWorld: true},
	"browser_bridge":        {title: "Control the browser", destructive: true, openWorld: true},
	"cloudflare":            {title: "Manage Cloudflare", destructive: true, openWorld: true},
	"resend":                {title: "Send and manage email", destructive: true, openWorld: true},
	"fetch":                 {title: "Fetch a web address", destructive: true, openWorld: true},
	"delegate":              {title: "Delegate to another agent", destructive: true, openWorld: true},
	"invoke_cli_command":    {title: "Run a Coder command", destructive: true, openWorld: true},
	"ui_control":            {title: "Control the Coder screen", destructive: true, openWorld: true},
	"interaction_log":       {title: "Interaction log", destructive: true},
	"manage_items":          {title: "Manage tasks and memories", destructive: true},
	"manage_ledger":         {title: "Manage the ledger", destructive: true},
	"manage_model":          {title: "Change the AI model", destructive: true},
	"research_note":         {title: "Save research note", destructive: true},
}

// labelFor returns the label for a tool. Anything unknown, such as a tool from
// a connected MCP server, is treated as able to change things.
func labelFor(name string) label {
	if l, ok := toolLabels[name]; ok {
		return l
	}
	words := strings.ReplaceAll(strings.TrimPrefix(name, "mcp_"), "_", " ")
	if words = strings.TrimSpace(words); words == "" {
		words = name
	} else {
		words = strings.ToUpper(words[:1]) + words[1:]
	}
	return label{title: words, destructive: true, openWorld: true}
}

func (l label) annotations() map[string]any {
	return map[string]any{
		"title":           l.title,
		"readOnlyHint":    l.readOnly,
		"destructiveHint": l.destructive,
		"openWorldHint":   l.openWorld,
	}
}
