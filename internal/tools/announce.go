package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/tjcoder-labs/cli/internal/client"
)

// Announcement is something to be heard on the device: a tone, a short spoken
// line, a tone, in that order. Each part may be empty.
type Announcement struct {
	CueBefore, Say, CueAfter string
}

// Announcer plays announcements. The TUI implements it with the voice call's
// speech and tones.
type Announcer interface {
	Announce(Announcement) error
}

// AnnounceCues are the tones a caller can choose.
var AnnounceCues = []string{"success", "error", "attention", "done", "working", "listening"}

var announceAliases = map[string]string{"positive": "success", "negative": "error", "needs-you": "attention", "needs_you": "attention", "none": ""}

// AnnounceTool lets the agent, or an agent connected over an MCP tunnel, tell
// the user something out loud. The TUI registers it.
type AnnounceTool struct{ Announcer Announcer }

func (AnnounceTool) Definition() client.ToolDefinition {
	cue := func(when string) map[string]any {
		return map[string]any{"type": "string", "enum": AnnounceCues, "description": when}
	}
	return client.ToolDefinition{Type: "function", Function: client.FunctionDefinition{
		Name: "announce",
		Description: "Tell the user something out loud on the device this session runs on, such as their phone: a tone, a short spoken line, another tone. " +
			"Use it when they may not be looking, for example at the end of a long job or routine, or when you need them. It plays even when voice mode is off and the app is in the background. " +
			"You can and should put a tone before and after the line to signal the outcome: success (positive) for good news, error (negative) for a failure or problem, attention when the user is needed, done to close. " +
			`Examples: {"cue_before":"success","say":"Backup finished.","cue_after":"done"}, {"cue_before":"error","say":"The deploy failed. The site is still on the old version."}, {"cue_before":"attention","say":"I need your approval to go on."}. ` +
			"Everything plays in order and never over other speech. Keep the line to one or two plain sentences: no Markdown, code, paths or links, and nothing private, since others may hear it. " +
			"It returns as soon as the announcement is queued. A locked phone must keep the app awake to be reached: in Termux, hold its wake lock and turn off battery optimization.",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{
			"say":        map[string]any{"type": "string", "description": "What to say, in one or two short sentences. May be left out to play only a tone."},
			"cue_before": cue("Tone played before the line."),
			"cue_after":  cue("Tone played after the line."),
		}},
	}}
}

func (t AnnounceTool) Execute(_ context.Context, raw json.RawMessage, _ ExecEnv) (Result, error) {
	var args struct {
		Say       string `json:"say"`
		CueBefore string `json:"cue_before"`
		CueAfter  string `json:"cue_after"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{}, err
	}
	an := Announcement{Say: strings.TrimSpace(args.Say)}
	for _, c := range []struct {
		in  string
		out *string
	}{{args.CueBefore, &an.CueBefore}, {args.CueAfter, &an.CueAfter}} {
		name := strings.ToLower(strings.TrimSpace(c.in))
		if alias, ok := announceAliases[name]; ok {
			name = alias
		}
		if name != "" && !slices.Contains(AnnounceCues, name) {
			return Result{}, fmt.Errorf("unknown tone %q; use one of: %s", c.in, strings.Join(AnnounceCues, ", "))
		}
		*c.out = name
	}
	if an == (Announcement{}) {
		return Result{}, fmt.Errorf("nothing to announce: give say, cue_before or cue_after")
	}
	if t.Announcer == nil {
		return Result{}, fmt.Errorf("announcements need the interactive app")
	}
	if err := t.Announcer.Announce(an); err != nil {
		return Result{}, err
	}
	return Result{Content: "The announcement is queued and plays on the device now.", Preview: "announced"}, nil
}
