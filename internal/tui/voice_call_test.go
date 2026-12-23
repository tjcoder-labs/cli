package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/rivo/tview"
	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/tooling"
)

func TestSpokenReply(t *testing.T) {
	long := strings.Repeat("This sentence is here to take up room in the reply. ", 9)
	for name, c := range map[string]struct{ in, want string }{
		"short":           {"Done. The tests pass.", "Done. The tests pass."},
		"versions, hosts": {"Version 0.9.325 is on tjcoder.com now.", "Version 0.9.325 is on tjcoder.com now."},
		"no full stop":    {"No period here at all", "No period here at all."},
		"empty":           {"  \n ", ""},
		"code only":       {"```go\nfmt.Println()\n```", ""},
		"reasoning":       {"<think>The user wants two short sentences.</think>Yes, it is.", "Yes, it is."},
		"inline code":     {"Run `go test` next.", "Run go test next."},
		"markdown":        {"## Result\n- **One** thing\n- [Docs](https://x.y/z)", "Result. One thing. Docs."},
		"table":           {"Here it is.\n| a | b |\n|---|---|\n| 1 | 2 |", "Here it is."},
		"long":            {"One. Two. Three. Four. Five.", "One. Two. Three. The rest is on screen."},
		"long, question":  {"One. Two. Three. Four. Shall I push it?", "One. Two. Shall I push it?"},
	} {
		if got := spokenReply(c.in); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := spokenReply(long); len(got) > maxSpokenChars+40 {
		t.Errorf("long reply speaks %d characters", len(got))
	}
}

func TestIsEcho(t *testing.T) {
	spoken := "The build passed and I pushed it. The rest is on screen."
	for heard, want := range map[string]bool{
		"the build passed and i pushed it":         true,
		"the bill passed and I pushed it the rest": true, // misheard, still ours
		"okay now run the tests again":             false,
		"yes":                                      false,
		"push it":                                  false,
	} {
		if got := isEcho(heard, spoken); got != want {
			t.Errorf("isEcho(%q) = %v", heard, got)
		}
	}
}

func TestRecognizerErrorsAreSilence(t *testing.T) {
	for in, want := range map[string]bool{"": true, "ERROR: ERROR_SPEECH_TIMEOUT": true, "ERROR: ERROR_NO_MATCH": true, "Error handling is broken": false, "fix the error": false} {
		if got := recognizerSilence(in); got != want {
			t.Errorf("recognizerSilence(%q) = %v", in, got)
		}
	}
}

// fakeVoice puts scripts named like the Termux commands first on PATH, so the
// whole call runs without a microphone or speaker.
func fakeVoice(t *testing.T, hear string) (*App, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("uses shell scripts")
	}
	old := voiceOS
	voiceOS = "android"
	t.Cleanup(func() { voiceOS = old })
	t.Setenv("CODER_TTS_DISABLE", "")
	dir := t.TempDir()
	for name, body := range map[string]string{
		"termux-tts-speak":      "echo \"$*\" >> " + dir + "/said\nsleep 0.3\n",
		"termux-speech-to-text": hear,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return &App{activity: tview.NewTextView(), voice: VoiceState{Enabled: true}}, dir
}

func said(dir string) string {
	b, _ := os.ReadFile(filepath.Join(dir, "said"))
	return string(b)
}

func waitVoice(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("timed out: %s", what)
}

// The microphone closes the moment the agent talks, and what it had heard by
// then is dropped: that text used to come back as the user's next message.
func TestSpeakingEndsTheRecognizerPass(t *testing.T) {
	a, dir := fakeVoice(t, "sleep 5; echo the build passed\n")
	got := make(chan string, 1)
	go func() { text, _ := a.capturePass(context.Background()); got <- text }()
	waitVoice(t, "pass started", func() bool { a.voice.mu.Lock(); defer a.voice.mu.Unlock(); return a.voice.passCancel != nil })
	start := time.Now()
	a.speak("The build passed.")
	if text := <-got; text != "" || time.Since(start) > 3*time.Second {
		t.Fatalf("heard %q after %v", text, time.Since(start))
	}
	waitVoice(t, "spoken", func() bool { return strings.Contains(said(dir), "The build passed.") })
	if text, _ := a.capturePass(context.Background()); a.voiceSpeaking() && text != "" {
		t.Fatalf("listened while speaking: %q", text)
	}
}

func TestStopCutsTheRestOfTheReply(t *testing.T) {
	a, dir := fakeVoice(t, "")
	a.speak("First part. Second part. Third part.")
	waitVoice(t, "first sentence", func() bool { return strings.Contains(said(dir), "First") })
	a.stopTTS()
	if a.voiceSpeaking() {
		t.Fatal("still speaking after stop")
	}
	time.Sleep(700 * time.Millisecond)
	if s := said(dir); strings.Contains(s, "Third") {
		t.Fatalf("kept talking: %q", s)
	}
}

// Only the answer is spoken: text between tools is shown, and a short line
// before the first tool is the one exception.
func TestOnlyTheAnswerIsSpoken(t *testing.T) {
	a := &App{activity: tview.NewTextView(), voice: VoiceState{Enabled: true}}
	t.Setenv("CODER_TTS_DISABLE", "1")
	a.onCommentary("Let me check.")
	a.onVoiceTool()
	if !a.voice.beatSaid || a.voice.buf.Len() != 0 {
		t.Fatalf("beat = %v, buffer = %q", a.voice.beatSaid, a.voice.buf.String())
	}
	a.onCommentary("Now reading the second file to compare.")
	a.onVoiceTool()
	a.onCommentary("They match.")
	if got := a.voice.buf.String(); got != "They match." {
		t.Fatalf("would speak %q", got)
	}
	a.resetVoiceTurn()
	if a.voice.buf.Len() != 0 || a.voice.beatSaid {
		t.Fatal("reset left something to say")
	}
}

type echoingProvider struct{ voiceTestProvider }

func (*echoingProvider) Chat(context.Context, client.ChatRequest, func(client.StreamEvent) error) (client.Message, error) {
	return client.Message{Content: "Rewrite the assistant response as a brief spoken update to a teammate in a meeting."}, nil
}

// A voice model that repeats its instructions is ignored.
func TestVoiceModelInstructionsAreNeverSpoken(t *testing.T) {
	a := &App{activity: tview.NewTextView(), voice: VoiceState{Enabled: true}, config: AppConfig{VoiceModel: "m"}, runner: &tooling.Runner{Provider: &echoingProvider{}}}
	t.Setenv("CODER_TTS_DISABLE", "")
	t.Setenv("PATH", t.TempDir()) // nothing to speak with; lastSpoken still records it
	if runtime.GOOS == "darwin" {
		a.config.VoiceName = "none"
	}
	a.speakReply("The deploy finished. " + strings.Repeat("More detail follows here. ", 40))
	waitVoice(t, "spoken", func() bool { a.voice.mu.Lock(); defer a.voice.mu.Unlock(); return a.voice.lastSpoken != "" })
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	if !strings.HasPrefix(a.voice.lastSpoken, "The deploy finished.") {
		t.Fatalf("spoke %q", a.voice.lastSpoken)
	}
}

func TestRecognizerEndsOnAPause(t *testing.T) {
	for _, want := range []string{"pauseSeconds", "RunLoop.main.run", "TALKING", "noSpeech"} {
		if !strings.Contains(voiceRecognizerSource, want) {
			t.Errorf("recognizer lost %q", want)
		}
	}
	if strings.Contains(voiceRecognizerSource, "done.wait") {
		t.Error("blocking the main thread stops speech results from arriving")
	}
}

func TestNativeSpeakerCompiles(t *testing.T) {
	if _, err := exec.LookPath("swiftc"); err != nil || runtime.GOOS != "darwin" {
		t.Skip("macOS only")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd, err := nativeSpeaker(ctx, "--list")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(cmd.Path) != "speaker" {
		t.Fatalf("not the compiled helper: %s", cmd.Path)
	}
	if out, err := cmd.Output(); err != nil || len(out) == 0 {
		t.Fatalf("voices: %v, %d bytes", err, len(out))
	}
}

// The listening loop collects what is said, skips recognizer errors and
// silence, and stops when asked.
func TestListeningLoop(t *testing.T) {
	a, _ := startSimApp(t)
	fake, dir := fakeVoice(t, "")
	_ = fake
	script := `#!/bin/sh
n=$(cat "` + dir + `/n" 2>/dev/null || echo 0); echo $((n+1)) > "` + dir + `/n"
case $n in
0) echo "ERROR: ERROR_SPEECH_TIMEOUT";;
1) echo "open the read me";;
2) echo "";;
3) echo "and fix the typo";;
*) sleep 5;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "termux-speech-to-text"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	onLoop(t, a, func() { a.config.VoiceNoAutoSubmit = true; a.startVoiceInput() })
	var text string
	waitVoice(t, "both phrases", func() bool {
		onLoop(t, a, func() { text = a.input.GetText() })
		return text == "open the read me and fix the typo"
	})
	a.stopVoiceInput(false)
	waitVoice(t, "loop ended", func() bool {
		a.voice.mu.Lock()
		defer a.voice.mu.Unlock()
		return !a.voice.Listening && a.voice.passCancel == nil
	})
}
