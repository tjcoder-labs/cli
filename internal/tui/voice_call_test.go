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
		if got := strings.Join(spokenSentences(c.in), " "); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
	if got := strings.Join(spokenSentences(long), " "); len(got) > maxSpokenChars+40 {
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
		"termux-tts-speak":      "[ \"$1 $2\" = \"-s MUSIC\" ] || exit 3\nread -r line || exit 0\necho \"$line\" >> " + dir + "/said\nsleep 0.3\n",
		"termux-speech-to-text": hear,
		"termux-media-player":   "exit 0\n", // never a real sound
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	a := &App{activity: tview.NewTextView(), voice: VoiceState{Enabled: true}}
	// PATH is shared: a speaker still running would be heard in the next test.
	t.Cleanup(func() { a.endVoiceTurn(); a.stopTTS(); a.coolDown() })
	return a, dir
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

// The first sentence is said while the reply is still being written, and the
// rest follows once the turn is over, each sentence once and in order.
func TestReplyIsSpokenAsItIsWritten(t *testing.T) {
	a, dir := fakeVoice(t, "")
	a.onCommentary("The build pas")
	a.onCommentary("sed. It took")
	waitVoice(t, "first sentence before the reply ends", func() bool { return said(dir) == "The build passed.\n" })
	a.onCommentary(" nine seconds. Shall I push it?")
	a.flushVoiceSpeech()
	waitVoice(t, "the rest", func() bool { return said(dir) == "The build passed.\nIt took nine seconds.\nShall I push it?\n" })
	waitVoice(t, "microphone may open", func() bool { return !a.voiceSpeaking() })
}

// One short line before the first tool is said; quick steps after it are only
// shown, and the answer always is said.
func TestQuickStepsAreNotTalkedThrough(t *testing.T) {
	a, dir := fakeVoice(t, "")
	a.onCommentary("Let me check.")
	a.onVoiceTool("read_file", "a.go")
	waitVoice(t, "line before the tool", func() bool { return said(dir) == "Let me check.\n" })
	a.onCommentary("Now reading the second file to compare. ")
	a.onVoiceTool("read_file", "b.go")
	a.onCommentary("They match.")
	a.flushVoiceSpeech()
	waitVoice(t, "answer", func() bool { return said(dir) == "Let me check.\nThey match.\n" })
}

func TestEscKeepsQuietUntilTheNextTurn(t *testing.T) {
	a, dir := fakeVoice(t, "")
	a.onCommentary("First part. Second")
	waitVoice(t, "first sentence", func() bool { return said(dir) != "" })
	a.onBargeIn()
	a.onCommentary(" part. Third part.")
	a.flushVoiceSpeech()
	time.Sleep(400 * time.Millisecond)
	if s := said(dir); s != "First part.\n" {
		t.Fatalf("kept talking: %q", s)
	}
	a.startVoiceTurn("again")
	a.onCommentary("Back again. ")
	waitVoice(t, "next turn", func() bool { return strings.Contains(said(dir), "Back again.") })
	a.endVoiceTurn()
}

func TestCompleteSentences(t *testing.T) {
	for in, want := range map[string]string{
		"Version 0.9.3":            "",
		"Version 0.9.328 is":       "",
		"Done.":                    "", // "Done.md" could still follow
		"Done. Now":                "Done.",
		"Run `a. b":                "",
		"Here it is:\n- one":       "Here it is.",
		"One. Two! Three":          "One. Two!",
		"```go\nx. y\n```\nDone. ": "Done.",
	} {
		if got := strings.Join(completeSentences(in), " "); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// A speech engine is ready before there is anything to say, and turning voice
// off lets go of it.
func TestSpeakerIsKeptWarm(t *testing.T) {
	a, dir := fakeVoice(t, "")
	a.warmUp()
	w := a.warm.next
	if w == nil {
		t.Fatal("no speaker ready")
	}
	a.speak("Hello there.")
	waitVoice(t, "spoken", func() bool { return said(dir) == "Hello there.\n" })
	select {
	case <-w.done:
	case <-time.After(3 * time.Second):
		t.Fatal("the ready speaker was not used")
	}
	waitVoice(t, "next one ready", func() bool { a.warm.mu.Lock(); defer a.warm.mu.Unlock(); return a.warm.next != nil })
	next := a.warm.next
	a.toggleVoice()
	select {
	case <-next.done:
	case <-time.After(3 * time.Second):
		t.Fatal("speaker still running with voice off")
	}
}

func TestLastHeard(t *testing.T) {
	for in, want := range map[string]string{
		"open\nopen the\nopen the read me\n": "open the read me",
		"open the\nERROR: ERROR_NO_MATCH\n":  "open the",
		"ERROR: ERROR_SPEECH_TIMEOUT\n":      "ERROR: ERROR_SPEECH_TIMEOUT",
		"":                                   "",
	} {
		if got := lastHeard(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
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

// A sentence cut off by a short pause is sent whole, and one that never gets
// its end is sent as it is.
func TestCutOffSentenceIsSentWhole(t *testing.T) {
	old := unfinishedWait
	unfinishedWait = 300 * time.Millisecond
	t.Cleanup(func() { unfinishedWait = old })
	a, _ := startSimApp(t)
	_, dir := fakeVoice(t, "")
	script := `#!/bin/sh
n=$(cat "` + dir + `/n" 2>/dev/null || echo 0); echo $((n+1)) > "` + dir + `/n"
case $n in
0) echo "/zzadd a task for";;
1) echo "voice calls";;
2) echo "/zzand then the";;
*) sleep 5;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "termux-speech-to-text"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	onLoop(t, a, func() { a.startVoiceInput() })
	var log string
	waitVoice(t, "both messages", func() bool {
		onLoop(t, a, func() { log = strings.Join(strings.Fields(a.activity.GetText(true)), " ") })
		return strings.Contains(log, "Heard: /zzadd a task for voice calls") && strings.Contains(log, "Heard: /zzand then the")
	})
	a.stopVoiceInput(false)
}
