package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// VoiceState holds the voice call: spoken replies and the microphone. The full
// reply always stays in the transcript; only a short part of it is spoken.
//
// All fields are guarded by mu. Never read Speaking or Listening without it.
type VoiceState struct {
	Enabled   bool
	Listening bool
	Speaking  bool
	mu        sync.Mutex

	// buf is the reply text of the current step. A tool call clears it, so
	// only the last step, the answer, is spoken.
	buf strings.Builder
	// beatSaid is set once this turn has said a short line before its tools.
	beatSaid bool

	// speech cancels the utterance in progress; speechID tells a finished
	// utterance whether it is still the current one.
	speech   context.CancelFunc
	speechID int
	// lastSpoken and quietAt feed the echo and repeat checks.
	lastSpoken string
	quietAt    time.Time

	// listenCancel ends listening. passCancel ends one recognizer pass, so
	// the microphone closes while the agent talks.
	listenCancel context.CancelFunc
	passCancel   context.CancelFunc
	// userTalking is set while a recognizer pass has heard words.
	userTalking bool
}

func (a *App) voiceOn() bool {
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	return a.voice.Enabled
}

func (a *App) voiceSpeaking() bool {
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	return a.voice.Speaking
}

func (a *App) isVoiceEligible() bool {
	// Voice works for any provider; only a TTS backend is required.
	if voiceOS == "darwin" {
		return true // native AVFoundation synthesizer is always available
	}
	return ttsBinary() != ""
}

// ttsBinary returns the system TTS binary name ("say" on Darwin,
// "espeak" elsewhere) or "" if none is installed.
func ttsBinary() string {
	if voiceOS == "darwin" {
		if _, err := exec.LookPath("say"); err == nil {
			return "say"
		}
		return ""
	}
	// termux-tts-speak drives the Android TTS engine (Google's, by default),
	// which sounds far more natural than espeak.
	if _, err := exec.LookPath("termux-tts-speak"); err == nil {
		return "termux-tts-speak"
	}
	if _, err := exec.LookPath("espeak"); err == nil {
		return "espeak"
	}
	if _, err := exec.LookPath("say"); err == nil {
		return "say"
	}
	return ""
}

func (a *App) toggleVoice() {
	if !a.isVoiceEligible() {
		a.appendActivity("Voice unavailable: no TTS binary (say/espeak) found on PATH")
		return
	}
	a.voice.mu.Lock()
	a.voice.Enabled = !a.voice.Enabled
	enabled := a.voice.Enabled
	a.voice.mu.Unlock()

	if enabled {
		a.appendActivity("Spoken replies on. /voice listen turns the microphone on; /voice call does both")
		a.speak("Voice on.")
	} else {
		a.stopVoiceInput(false)
		a.stopTTS()
		a.appendActivity("Voice mode off")
	}
}

func (a *App) onCommentary(text string) {
	if !a.isVoiceEligible() {
		return
	}
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	if !a.voice.Enabled {
		return
	}
	a.voice.buf.WriteString(text)
}

// onVoiceTool runs when the model calls a tool. A short line before the first
// tool ("Let me check") is spoken; anything else written between tools is only
// shown.
func (a *App) onVoiceTool() {
	a.voice.mu.Lock()
	text := a.voice.buf.String()
	a.voice.buf.Reset()
	say := a.voice.Enabled && !a.voice.beatSaid
	beat := ""
	if say {
		if beat = spokenBeat(text); beat != "" {
			a.voice.beatSaid = true
		}
	}
	a.voice.mu.Unlock()
	if beat != "" {
		a.speak(beat)
	}
}

// resetVoiceTurn drops reply text that must not be spoken: the user has said
// something new, or the turn failed.
func (a *App) resetVoiceTurn() {
	a.voice.mu.Lock()
	a.voice.buf.Reset()
	a.voice.beatSaid = false
	a.voice.mu.Unlock()
}

// flushVoiceSpeech speaks the answer once the turn is over.
func (a *App) flushVoiceSpeech() {
	a.voice.mu.Lock()
	raw := a.voice.buf.String()
	enabled := a.voice.Enabled
	a.voice.mu.Unlock()
	a.resetVoiceTurn()
	if !enabled || !a.isVoiceEligible() || strings.TrimSpace(raw) == "" {
		return
	}
	// Keep speech asynchronous and never delay transcript rendering.
	go a.speakReply(raw)
}

// nativeSpeechScript speaks one utterance, or lists installed voices when
// invoked with "--list", through AVFoundation. Siri voices (Nicky, Nora, …)
// are invisible to `say`, so this is the only way to use the voice the user
// actually configured in System Settings. An empty voice name means the
// system default.
const nativeSpeechScript = `import AVFoundation
setvbuf(stdout, nil, _IONBF, 0)
let args = CommandLine.arguments
let wanted = args.count > 1 ? args[1] : ""
let text = args.count > 2 ? args[2] : ""
if wanted == "--list" {
    for v in AVSpeechSynthesisVoice.speechVoices() {
        let q = v.quality == .premium ? "premium" : (v.quality == .enhanced ? "enhanced" : "default")
        print("\(v.name)\t\(v.language)\t\(q)")
    }
    exit(0)
}
if text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { exit(0) }
let voices = AVSpeechSynthesisVoice.speechVoices()
var chosen: AVSpeechSynthesisVoice?
if !wanted.isEmpty {
    let needle = wanted.lowercased().replacingOccurrences(of: " (enhanced)", with: "").replacingOccurrences(of: " (premium)", with: "")
    chosen = voices.first { $0.name.lowercased() == needle }
    if chosen == nil { chosen = voices.first { $0.name.lowercased() == wanted.lowercased() } }
    if chosen == nil { fputs("ERROR: voice \(wanted) not found\n", stderr); exit(3) }
}
let synth = AVSpeechSynthesizer()
let utterance = AVSpeechUtterance(string: text)
if let voice = chosen { utterance.voice = voice }
synth.speak(utterance)
while synth.isSpeaking { RunLoop.current.run(mode: .default, before: Date().addingTimeInterval(0.05)) }
`

// nativeSpeechScriptPath materializes the native helper and returns its path.
func nativeSpeechScriptPath(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "tjcoder", "voice")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "speaker.swift")
	if current, err := os.ReadFile(path); err != nil || string(current) != nativeSpeechScript {
		if err := os.WriteFile(path, []byte(nativeSpeechScript), 0o600); err != nil {
			return "", err
		}
	}
	return path, nil
}

// nativeSpeaker returns the command that runs the native helper. It is compiled
// once and cached: running the script directly compiles it every time, which
// puts a second or more of silence before each reply.
func nativeSpeaker(ctx context.Context, args ...string) (*exec.Cmd, error) {
	script, err := nativeSpeechScriptPath(ctx)
	if err != nil {
		return nil, err
	}
	exe := strings.TrimSuffix(script, ".swift")
	built, err := os.ReadFile(exe + ".built")
	if err != nil || string(built) != nativeSpeechScript {
		if exec.CommandContext(ctx, "swiftc", "-O", script, "-o", exe).Run() != nil ||
			os.WriteFile(exe+".built", []byte(nativeSpeechScript), 0o600) != nil {
			return exec.CommandContext(ctx, "swift", append([]string{script}, args...)...), nil
		}
	}
	return exec.CommandContext(ctx, exe, args...), nil
}

// sayKnowsVoice reports whether `say -v <name>` accepts the configured voice.
func sayKnowsVoice(name string) bool {
	if name == "" {
		return true
	}
	clean := strings.TrimSpace(name)
	for _, suffix := range []string{"(Enhanced)", "(Premium)"} {
		clean = strings.TrimSpace(strings.TrimSuffix(clean, suffix))
	}
	needle := strings.ToLower(clean)
	if out, err := exec.Command("say", "-v", "?").Output(); err == nil {
		for _, line := range strings.Split(string(out), "\n") {
			hash := strings.Index(line, "#")
			if hash < 0 {
				continue
			}
			fields := strings.Fields(line[:hash])
			if len(fields) < 2 {
				continue
			}
			locale := fields[len(fields)-1]
			spoken := strings.ToLower(strings.TrimSpace(strings.TrimSuffix(line[:hash], locale)))
			if spoken == needle {
				return true
			}
		}
	}
	return false
}

// speechCommands returns the commands that say text, in order.
func (a *App) speechCommands(ctx context.Context, text string) ([]*exec.Cmd, error) {
	voiceName := strings.TrimSpace(a.config.VoiceName)
	// Siri voices (Nicky, Nora, …) exist only in AVFoundation, and an empty
	// name should use the System Settings voice. Both cases need the native
	// synthesizer; `say` would silently substitute a different speaker.
	if voiceOS == "darwin" && (voiceName == "" || !sayKnowsVoice(voiceName)) {
		cmd, err := nativeSpeaker(ctx, voiceName, text)
		return []*exec.Cmd{cmd}, err
	}
	bin := ttsBinary()
	if bin == "" {
		return nil, nil
	}
	flag, parts := "-v", []string{text}
	if bin == "termux-tts-speak" {
		// -n is the engine id (com.google.android.tts). Android finishes a
		// sentence it was already given, so hand it one at a time: stopping
		// then cuts everything after the current sentence.
		flag, parts = "-n", splitSentences(text)
	}
	var cmds []*exec.Cmd
	for _, p := range parts {
		args := []string{p}
		if voiceName != "" {
			args = []string{flag, voiceName, p}
		}
		cmds = append(cmds, exec.CommandContext(ctx, bin, args...))
	}
	return cmds, nil
}

// speak says text, replacing anything being said. It returns at once. The
// microphone is closed for as long as it talks, so it never hears itself.
func (a *App) speak(text string) {
	text = strings.TrimSpace(text)
	if text == "" || os.Getenv("CODER_TTS_DISABLE") == "1" {
		return
	}
	a.stopTTS()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	a.voice.mu.Lock()
	a.voice.speechID++
	id := a.voice.speechID
	a.voice.speech = cancel
	a.voice.mu.Unlock()

	go func() {
		defer cancel()
		if !a.waitForUserToFinish(ctx) {
			return
		}
		a.voice.mu.Lock()
		if a.voice.speechID != id || ctx.Err() != nil {
			a.voice.mu.Unlock()
			return
		}
		a.voice.Speaking = true
		a.voice.lastSpoken = text
		pass, listening := a.voice.passCancel, a.voice.Listening
		a.voice.mu.Unlock()
		if pass != nil {
			pass()
		}
		a.duckMusic(true, listening)

		cmds, err := a.speechCommands(ctx, text)
		for _, cmd := range cmds {
			if err != nil || ctx.Err() != nil {
				break
			}
			ownProcessGroup(cmd)
			var out []byte
			if out, err = cmd.CombinedOutput(); err != nil && ctx.Err() == nil {
				msg := firstLine(strings.TrimSpace(string(out)))
				if msg == "" {
					msg = err.Error()
				}
				a.postUI(func() { a.appendActivity("Voice output failed: " + msg) })
			}
		}

		a.voice.mu.Lock()
		current := a.voice.speechID == id
		if current {
			a.voice.Speaking = false
			a.voice.quietAt = time.Now()
		}
		listening = a.voice.Listening
		a.voice.mu.Unlock()
		if current {
			a.duckMusic(false, listening)
		}
	}()
}

// waitForUserToFinish holds a reply while the user is mid-sentence. Their
// message then replaces it, or it is spoken in the pause. False means the
// reply was cancelled.
func (a *App) waitForUserToFinish(ctx context.Context) bool {
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		a.voice.mu.Lock()
		talking := a.voice.userTalking
		a.voice.mu.Unlock()
		if !talking {
			break
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(100 * time.Millisecond):
		}
	}
	return ctx.Err() == nil
}

// stopTTS stops the agent talking, or a reply that is about to be spoken.
func (a *App) stopTTS() {
	a.voice.mu.Lock()
	cancel := a.voice.speech
	a.voice.speech = nil
	a.voice.speechID++
	if a.voice.Speaking {
		a.voice.quietAt = time.Now()
	}
	a.voice.Speaking = false
	listening := a.voice.Listening
	a.voice.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	a.duckMusic(false, listening)
}

// onBargeIn handles Esc while the agent talks: it stops and listens.
func (a *App) onBargeIn() {
	a.stopTTS()
	a.appendActivity("Stopped talking")
}
