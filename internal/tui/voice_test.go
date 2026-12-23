package tui

import (
	"strings"
	"testing"

	"github.com/rivo/tview"
)

func TestIsVoiceEligible(t *testing.T) {
	a := &App{currentModel: "tjcoder/ergo-pro:cloud"}
	if ttsBinary() == "" {
		if a.isVoiceEligible() {
			t.Error("expected ineligible without TTS binary")
		}
		return
	}
	if !a.isVoiceEligible() {
		t.Error("expected eligible with TTS binary present")
	}
}

func TestVoiceToggle(t *testing.T) {
	if ttsBinary() == "" {
		t.Skip("no TTS binary on PATH")
	}
	a := &App{currentModel: "tjcoder/ergo-flash:cloud"}
	// Stub activity so appendActivity doesn't nil-panic on a.TextView.
	a.activity = tview.NewTextView()
	defer func() { a.stopTTS() }()
	if a.voice.Enabled {
		t.Fatal("should start disabled")
	}
	a.toggleVoice()
	if !a.voice.Enabled {
		t.Error("toggle should enable")
	}
	a.toggleVoice()
	if a.voice.Enabled {
		t.Error("second toggle should disable")
	}
}

func TestCommentaryBuffer(t *testing.T) {
	if ttsBinary() == "" {
		t.Skip("no TTS binary on PATH")
	}
	a := &App{currentModel: "tjcoder/ergo-pro:cloud", voice: VoiceState{Enabled: true}, activity: tview.NewTextView()}
	defer func() { a.stopTTS() }()
	a.onCommentary("Hello. ")
	a.onCommentary("This is a longer reply with three sentences. Extra.")
	a.voice.mu.Lock()
	buf := a.voice.buf.String()
	a.voice.mu.Unlock()
	if !strings.Contains(buf, "Hello.") || !strings.Contains(buf, "three") {
		t.Errorf("buffer missing text: %q", buf)
	}
	if got := strings.Join(spokenSentences(buf), " "); got != "Hello. This is a longer reply with three sentences. Extra." {
		t.Errorf("spoken = %q", got)
	}
}
