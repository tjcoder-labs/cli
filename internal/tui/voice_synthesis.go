package tui

import (
	"context"
	"strings"
	"time"

	"github.com/tjcoder-labs/cli/internal/client"
)

const voiceSynthesisPrompt = `Rewrite the assistant response as a brief spoken update to a teammate in a meeting. Use at most two short sentences. Sound natural, direct, and useful; preserve the result, important decision, or needed action. Never mention that you are rewriting, never use Markdown, code, headings, or bullet points. If details remain in the written response, naturally say that more context is on screen. Do not invent information.`

// synthesizeVoice asks the configured fast model for a true spoken
// summary. The transcript is untouched. Failures return an error so the
// caller can fall back to the existing local shortener.
func (a *App) synthesizeVoice(ctx context.Context, raw string) (string, error) {
	if a.runner == nil || a.runner.Provider == nil {
		return "", context.Canceled
	}
	model := a.voiceModel()
	if model == "" || model == "off" {
		return "", context.Canceled
	}
	msg, err := a.runner.Provider.Chat(ctx, client.ChatRequest{
		Model: model,
		Messages: []client.Message{
			{Role: "system", Content: voiceSynthesisPrompt},
			{Role: "user", Content: raw},
		},
		Stream: false,
	}, nil)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(msg.Content), nil
}

// voiceModel is the model set in /config to rewrite long replies for speech.
// Empty means none: the agent's own reply is spoken.
func (a *App) voiceModel() string { return strings.TrimSpace(a.config.VoiceModel) }

// speakReply says a finished reply: its own words, cut short, unless a voice
// model is set and the reply is long.
func (a *App) speakReply(raw string) {
	spoken := spokenReply(raw)
	if m := a.voiceModel(); m != "" && m != "off" && len(raw) > 2*maxSpokenChars {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		text, err := a.synthesizeVoice(ctx, raw)
		cancel()
		// A small model sometimes repeats its instructions. Never read those out.
		if err == nil && text != "" && !isEcho(spokenReply(text), voiceSynthesisPrompt) {
			spoken = spokenReply(text)
		}
	}
	a.voice.mu.Lock()
	repeat := spoken == a.voice.lastSpoken && time.Since(a.voice.quietAt) < repeatWindow
	enabled := a.voice.Enabled
	a.voice.mu.Unlock()
	if enabled && !repeat {
		a.speak(spoken)
	}
}
