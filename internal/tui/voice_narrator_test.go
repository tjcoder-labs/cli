package tui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/tooling"
)

type narratorProvider struct {
	mu       sync.Mutex
	requests []client.ChatRequest
	lines    []string
}

func (p *narratorProvider) Chat(_ context.Context, req client.ChatRequest, on func(client.StreamEvent) error) (client.Message, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	line := p.lines[min(len(p.requests), len(p.lines)-1)]
	p.requests = append(p.requests, req)
	if on != nil {
		_ = on(client.StreamEvent{Commentary: line})
	}
	return client.Message{Role: "assistant", Content: line}, nil
}
func (*narratorProvider) ListModels(context.Context) ([]client.ModelInfo, error) { return nil, nil }
func (*narratorProvider) ContextWindow(context.Context, string) (int, error)     { return 0, nil }
func (*narratorProvider) BaseURL() string                                        { return "https://ollama.test" }

func (p *narratorProvider) calls() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.requests) }

func quickNarrator(t *testing.T) {
	old := narratorGaps
	narratorGaps = []time.Duration{300 * time.Millisecond}
	t.Cleanup(func() { narratorGaps = old })
}

// A long turn gets a line about what it is doing, a repeat is not said twice,
// and nothing is said once the turn is over.
func TestNarratorTalksThroughLongWork(t *testing.T) {
	quickNarrator(t)
	a, dir := fakeVoice(t, "")
	p := &narratorProvider{lines: []string{"Running the test suite. Do try to contain your excitement."}}
	a.runner = &tooling.Runner{Provider: p}
	a.config.VoiceModel = "small"
	a.startVoiceTurn("why is the login test failing?")
	a.onVoiceTool("run_command", "go test ./internal/auth")
	waitVoice(t, "narration", func() bool {
		return said(dir) == "Running the test suite.\nDo try to contain your excitement.\n"
	})
	p.mu.Lock()
	req := p.requests[0]
	p.mu.Unlock()
	if req.Model != "small" || req.ThinkMode != "off" || !strings.Contains(req.Messages[1].Content, "go test") || !strings.Contains(req.Messages[1].Content, "login test") {
		t.Fatalf("request: %+v", req)
	}
	waitVoice(t, "asked again", func() bool { return p.calls() > 1 })
	time.Sleep(300 * time.Millisecond)
	a.flushVoiceSpeech()
	calls := p.calls()
	time.Sleep(700 * time.Millisecond)
	if p.calls() != calls || strings.Count(said(dir), "test suite") != 1 {
		t.Fatalf("calls %d to %d, said %q", calls, p.calls(), said(dir))
	}
}

func TestNarratorSaysWorkingWhileTheModelThinks(t *testing.T) {
	quickNarrator(t)
	a, dir := fakeVoice(t, "")
	for range 2 {
		a.startVoiceTurn("hm")
		time.Sleep(900 * time.Millisecond)
		a.endVoiceTurn()
	}
	if s := said(dir); s != "Working.\n" {
		t.Fatalf("said %q", s)
	}
}

func TestNarratorStaysQuiet(t *testing.T) {
	quickNarrator(t)
	a, dir := fakeVoice(t, "")
	p := &narratorProvider{lines: []string{"Checking."}}
	a.runner = &tooling.Runner{Provider: p}
	a.config.VoiceModel = "small"
	a.voice.userTalking = true
	a.startVoiceTurn("hm")
	a.onVoiceTool("read_file", "x")
	time.Sleep(700 * time.Millisecond)
	a.endVoiceTurn()
	if p.calls() != 0 || said(dir) != "" {
		t.Fatalf("talked over the user: %d calls, %q", p.calls(), said(dir))
	}
}

// The agent's own words replace progress lines that have not been said yet.
func TestAnswerReplacesNarration(t *testing.T) {
	a := &App{voice: VoiceState{Enabled: true, speech: func() {}}}
	t.Setenv("CODER_TTS_DISABLE", "")
	a.say(true, "Still digging.")
	a.say(false, "Found it.")
	if len(a.voice.queue) != 1 || a.voice.queue[0].text != "Found it." {
		t.Fatalf("queue: %+v", a.voice.queue)
	}
}

func TestNarrationLines(t *testing.T) {
	for in, want := range map[string]string{
		"SKIP":                        "",
		"skip.":                       "",
		"Running **the tests** now.":  "Running the tests now.",
		"One thing. Two. Three. Four": "One thing. Two.",
		"The user is on a phone call with you while you work.": "",
		"I am checking the login code now":                     "", // said before
	} {
		if got := strings.Join(narrationLines(in, []string{"Checking the login code now."}), " "); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestNarratorModel(t *testing.T) {
	a := &App{provider: client.NewErgo("https://x.test", "k", time.Second)}
	if m := a.narratorModel(); m != "tjcoder/ergo-flash:cloud" {
		t.Errorf("automatic on TJ Coder: %q", m)
	}
	a.config.VoiceModel = "off"
	if m := a.narratorModel(); m != "" {
		t.Errorf("off: %q", m)
	}
	other := &App{}
	if m := other.narratorModel(); m != "" {
		t.Errorf("automatic elsewhere: %q", m)
	}
}
