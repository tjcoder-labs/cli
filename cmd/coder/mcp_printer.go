package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/tjcoder-labs/cli/internal/theme"
	"github.com/tjcoder-labs/cli/internal/tools"
)

// mcpToolPrinter uses the exact activity roles/glyphs from the TUI and the
// existing CLI ANSI painter. It owns no file/history sink. Arbitrary tool
// contents, command arguments and raw errors are intentionally NOT printed:
// filesystem/shell results may contain credentials (including the MCP URL).
type mcpToolPrinter struct {
	env       cliEnv
	mu        sync.Mutex
	now       func() time.Time
	cwd       string
	lastName  string
	lastStamp string
	// showCommands prints full commands and plain argument values instead of
	// the summary (coder mcp tunnel --show-commands or
	// CODER_MCP_SHOW_COMMANDS=1). Secret-looking values are still redacted
	// and bodies are still reduced to their size.
	showCommands bool
}

func (p *mcpToolPrinter) clock() time.Time {
	if p.now != nil {
		return p.now()
	}
	return time.Now()
}

func (p *mcpToolPrinter) line(mark, name, text string, start bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	th := theme.Current()
	st := style{th.Bright, true}
	if start {
		st = style{th.Deep, false}
	}
	at := p.clock().Format("3:04:05 PM MST")
	if start {
		p.lastName, p.lastStamp = mcpSafeName(name), at
	}
	stamp := p.env.paint(style{th.Dim, false}, at)
	label := p.env.paint(st, mark+" "+mcpSafeName(name))
	body := p.env.paint(style{th.Text, false}, "cwd="+mcpSafePath(p.cwd)+" · "+text)
	last := p.env.paint(style{th.Dim, false}, "last call="+p.lastStamp+" "+p.lastName)
	fmt.Fprintf(p.env.stderr, "%s  %s %s · %s\n", stamp, label, body, last)
}

func (p *mcpToolPrinter) started(name string, args json.RawMessage) func(tools.Result, error) {
	begin := p.clock()
	summary := mcpArgumentSummary(args)
	if p.showCommands {
		summary = mcpArgumentDetail(args)
	}
	p.line("→", name, summary, true)
	return func(result tools.Result, err error) {
		elapsed := p.clock().Sub(begin).Round(time.Millisecond)
		if elapsed < 0 {
			elapsed = 0
		}
		if err != nil {
			p.line("✗", name, fmt.Sprintf("failed · %s · %s", mcpErrorSummary(err), elapsed), false)
			return
		}
		p.line("✓", name, fmt.Sprintf("completed · %d bytes · %s", len(result.Content), elapsed), false)
	}
}

var mcpLogIdentifier = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,63}$`)
var mcpLongSecret = regexp.MustCompile(`[A-Za-z0-9_+=%-]{24,}`)
var mcpExitCode = regexp.MustCompile(`(?:^|\s)exit code ([0-9]{1,3})(?:$|\s)`)

func mcpSafeName(name string) string {
	if !mcpLogIdentifier.MatchString(name) || mcpLongSecret.MatchString(name) {
		return "[tool name hidden]"
	}
	return name
}

func mcpSensitiveKey(key string) bool {
	key = strings.ToLower(key)
	for _, word := range []string{"password", "passwd", "secret", "token", "credential", "authorization", "cookie", "api_key", "apikey", "private_key", "bearer"} {
		if strings.Contains(key, word) {
			return true
		}
	}
	return false
}

// Only paths, a few numeric controls, and known executable names are shown.
// Unknown values are summarized by type/size, not dumped as JSON. This keeps
// editing bodies, search strings, headers, environment, URLs and passwords off
// the operator's terminal even when the tool echoes them in an error/result.
func mcpArgumentSummary(raw json.RawMessage) string {
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil {
		return "arguments hidden"
	}
	if len(args) == 0 {
		return "no arguments"
	}
	keys := make([]string, 0, len(args))
	for key := range args {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	summaries := make([]string, 0, 8)
	for _, key := range keys {
		if len(summaries) == 8 {
			summaries = append(summaries, "more arguments hidden")
			break
		}
		label := mcpSafeName(key)
		value := args[key]
		summary := "[hidden]"
		switch {
		case mcpSensitiveKey(key):
			summary = "[redacted]"
		case key == "command":
			if cmd, ok := value.(string); ok {
				summary = mcpExecutableSummary(cmd)
			}
		case key == "path" || key == "directory" || key == "cwd" || key == "workspace" || key == "workspace_root":
			if text, ok := value.(string); ok {
				summary = mcpSafePath(text)
			}
		case key == "start_line" || key == "end_line" || key == "limit" || key == "timeout_seconds" || key == "offset":
			if n, ok := value.(float64); ok {
				summary = fmt.Sprintf("%g", n)
			}
		case key == "background" || key == "recursive":
			if b, ok := value.(bool); ok {
				summary = fmt.Sprintf("%t", b)
			}
		}
		summaries = append(summaries, label+"="+summary)
	}
	return strings.Join(summaries, " · ")
}

func mcpExecutableSummary(command string) string {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return "[hidden]"
	}
	exe := filepath.Base(fields[0])
	switch exe {
	case "git", "ls", "cat", "rg", "sed", "awk", "go", "npm", "pnpm", "yarn", "node", "python", "python3", "curl", "wget", "pwd", "echo", "printf", "find", "mkdir", "make", "sudo":
		return exe + " (arguments hidden)"
	default:
		return "[hidden]"
	}
}

func mcpSafePath(text string) string {
	if len(text) > 160 || mcpSensitiveKey(text) || mcpLongSecret.MatchString(text) || strings.ContainsAny(text, ":?@\\\"'") {
		return "[hidden]"
	}
	for _, r := range text {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return "[hidden]"
		}
	}
	return fmt.Sprintf("%q", text)
}

func mcpErrorSummary(err error) string {
	switch {
	case errors.Is(err, context.Canceled):
		return "cancelled"
	case errors.Is(err, context.DeadlineExceeded):
		return "deadline exceeded"
	case errors.Is(err, os.ErrNotExist):
		return "file not found"
	case errors.Is(err, os.ErrPermission):
		return "permission denied"
	}
	// Return fixed vocabulary, never a slice of caller/tool-supplied error text.
	text := err.Error()
	if strings.HasPrefix(text, "sudo denied") {
		return "sudo denied (standalone tunnel)"
	}
	if strings.HasPrefix(text, "command failed:") {
		if m := mcpExitCode.FindStringSubmatch(text); m != nil {
			return "command exit code " + m[1]
		}
		return "command failed"
	}
	return "tool error (details withheld)"
}

// mcpShowCommandsEnv reports whether CODER_MCP_SHOW_COMMANDS asks for full
// commands in the tunnel activity log.
func mcpShowCommandsEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("CODER_MCP_SHOW_COMMANDS"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// mcpBodyKeys are arguments that carry file contents or message bodies; even
// with --show-commands they are reduced to their size.
var mcpBodyKeys = map[string]bool{
	"content": true, "contents": true, "text": true, "body": true, "html": true,
	"old_text": true, "new_text": true, "old_string": true, "new_string": true,
	"patch": true, "diff": true, "data": true, "code": true, "input": true,
}

const mcpDetailMaxValue = 300

// mcpArgumentDetail is the --show-commands form of mcpArgumentSummary: full
// commands, paths and plain values, with secrets still redacted.
func mcpArgumentDetail(raw json.RawMessage) string {
	var args map[string]any
	if json.Unmarshal(raw, &args) != nil {
		return "arguments hidden"
	}
	if len(args) == 0 {
		return "no arguments"
	}
	keys := make([]string, 0, len(args))
	for key := range args {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for i, key := range keys {
		if i == 12 {
			parts = append(parts, fmt.Sprintf("%d more arguments", len(keys)-i))
			break
		}
		label := mcpSafeName(key)
		var value string
		switch v := args[key].(type) {
		case string:
			switch {
			case mcpSensitiveKey(key):
				value = "[redacted]"
			case mcpBodyKeys[strings.ToLower(key)]:
				value = fmt.Sprintf("[%d chars]", len([]rune(v)))
			default:
				value = mcpRevealText(v)
			}
		case float64:
			value = fmt.Sprintf("%g", v)
		case bool:
			value = fmt.Sprintf("%t", v)
		case nil:
			value = "null"
		case []any:
			value = fmt.Sprintf("[%d items]", len(v))
		default:
			value = "[object]"
		}
		parts = append(parts, label+"="+value)
	}
	return strings.Join(parts, " · ")
}

var (
	mcpAuthHeader   = regexp.MustCompile(`(?i)\b(authorization\s*[:=]\s*(?:bearer|basic|token)?\s*|bearer\s+|basic\s+)("[^"]*"|'[^']*'|[^\s"']+)`)
	mcpSecretAssign = regexp.MustCompile(`(?i)\b((?:[a-z0-9]+[_-])*(?:password|passwd|pwd|secret|token|api[_-]?key|apikey|access[_-]?key|private[_-]?key|credentials?|cookie)s?["']?\s*[=:]\s*)("[^"]*"|'[^']*'|[^\s&"',;]+)`)
	mcpSecretFlag   = regexp.MustCompile(`(?i)(--?(?:password|passwd|pass|token|secret|api-?key|access-key|private-key)(?:\s+|=))("[^"]*"|'[^']*'|\S+)`)
	mcpUserPassFlag = regexp.MustCompile(`((?:^|\s)(?:-u|--user)(?:\s+|=))("?[^\s:"]+):("[^"]*"|\S+)`)
	mcpURLUserinfo  = regexp.MustCompile(`(?i)\b([a-z][a-z0-9+.-]*://)[^/\s:@]+:[^/\s@]+@`)
)

// mcpRevealText makes a value safe to print: terminal control and format
// characters (escape sequences, bidi overrides) are removed, newlines shown
// as ⏎, credentials redacted in place, and long values cut.
func mcpRevealText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteString(" ⏎ ")
		case r == '\t':
			b.WriteByte(' ')
		case unicode.IsControl(r) || unicode.Is(unicode.Cf, r):
		default:
			b.WriteRune(r)
		}
	}
	out := b.String()
	out = mcpURLUserinfo.ReplaceAllString(out, "${1}[redacted]@")
	out = mcpAuthHeader.ReplaceAllString(out, "${1}[redacted]")
	out = mcpSecretFlag.ReplaceAllString(out, "${1}[redacted]")
	out = mcpUserPassFlag.ReplaceAllString(out, "${1}${2}:[redacted]")
	out = mcpSecretAssign.ReplaceAllString(out, "${1}[redacted]")
	out = mcpLongSecret.ReplaceAllStringFunc(out, func(m string) string {
		if m == "[redacted]" {
			return m
		}
		return "[redacted]"
	})
	if r := []rune(out); len(r) > mcpDetailMaxValue {
		out = string(r[:mcpDetailMaxValue]) + "…"
	}
	return out
}
