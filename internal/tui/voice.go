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

	// buf is the reply text of the current step. Its first sentence is said as
	// soon as it is complete; the rest is said if the step turns out to be the
	// answer, and dropped if a tool call follows.
	buf strings.Builder
	// stepSaid is set once this step's first sentence is on its way out, and
	// beatSaid once this turn has said anything.
	stepSaid bool
	beatSaid bool
	// replyOpen is set while a reply is being written, so the speaker waits
	// for its next sentence.
	replyOpen bool
	// hushed is set by Esc: nothing more is said until the next turn.
	hushed bool

	// queue holds what is waiting to be said, and saidThisTurn what has been.
	queue        []spokenLine
	saidThisTurn []string
	turn         *voiceTurn
	workingAt    time.Time

	// lastWorkCue stamps when the working cue last sounded, so it stays
	// infrequent during long tool work.
	lastWorkCue time.Time

	// speech stops the speaker; speechID tells a stopped one that another has
	// taken over.
	speech   context.CancelFunc
	speechID int
	// lastSpoken and quietAt feed the echo and repeat checks.
	lastSpoken string
	quietAt    time.Time
	// talkedAt is when words, not a tone, were last said.
	talkedAt time.Time
	// announced limits the announce tool.
	announced announceLog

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
		a.speak("Voice interface online.")
	} else {
		a.endVoiceTurn()
		a.stopVoiceInput(false)
		a.stopTTS()
		a.coolDown()
		a.appendActivity("Voice mode off")
	}
}

// beatGap is how long after the last words a step's opening line may be said
// on its own. Closer together, a turn with many quick steps never stops
// talking.
const beatGap = 6 * time.Second

// onCommentary takes the reply as it is written and says its first sentence
// without waiting for the rest.
func (a *App) onCommentary(text string) {
	a.voice.mu.Lock()
	if !a.voice.Enabled || a.voice.hushed {
		a.voice.mu.Unlock()
		return
	}
	a.voice.buf.WriteString(text)
	a.voice.replyOpen = true
	first := ""
	if !a.voice.stepSaid {
		s := completeSentences(a.voice.buf.String())
		// Two sentences in a row are an answer, not a line before a tool.
		if len(s) > 1 || len(s) == 1 && a.voice.mayOpen() {
			first = clipWords(s[0], maxSpokenChars)
			a.voice.stepSaid, a.voice.beatSaid = true, true
		}
	}
	a.voice.mu.Unlock()
	if first != "" {
		a.say(false, first)
	}
}

// mayOpen reports whether one lone sentence may be said now. The caller holds
// mu.
func (v *VoiceState) mayOpen() bool {
	return !v.beatSaid || !v.Speaking && len(v.queue) == 0 && time.Since(v.talkedAt) > beatGap
}

// onVoiceTool runs when the model calls a tool. A short line before it ("Let
// me check") is spoken; the rest of what was written is only shown.
func (a *App) onVoiceTool(name, args string) {
	a.voice.mu.Lock()
	text := a.voice.buf.String()
	a.voice.buf.Reset()
	a.voice.replyOpen = false
	beat := ""
	if a.voice.Enabled && !a.voice.hushed && !a.voice.stepSaid && a.voice.mayOpen() {
		if beat = spokenBeat(text); beat != "" {
			a.voice.beatSaid = true
		}
	}
	a.voice.stepSaid = false
	if t := a.voice.turn; t != nil {
		t.running++
		t.note("started " + name + ": " + clipWords(oneLine(args), 160))
	}
	a.voice.mu.Unlock()
	if beat != "" {
		a.say(false, beat)
	}
}

// onVoiceToolDone gives the narrator a tool's outcome.
func (a *App) onVoiceToolDone(name, result string, failed bool) {
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	t := a.voice.turn
	if t == nil {
		return
	}
	t.running = max(0, t.running-1)
	outcome := "finished "
	if failed {
		outcome = "failed "
	}
	t.note(outcome + name + ": " + clipWords(oneLine(result), 160))
}

// resetVoiceTurn drops reply text that must not be spoken: the user has said
// something new, or the turn failed.
func (a *App) resetVoiceTurn() {
	a.voice.mu.Lock()
	a.voice.buf.Reset()
	a.voice.stepSaid = false
	a.voice.beatSaid = false
	a.voice.replyOpen = false
	a.voice.mu.Unlock()
}

// flushVoiceSpeech says the rest of the answer once the turn is over.
func (a *App) flushVoiceSpeech() {
	a.endVoiceTurn()
	a.voice.mu.Lock()
	raw, opened := a.voice.buf.String(), a.voice.stepSaid
	quiet := !a.voice.Enabled || a.voice.hushed
	a.voice.mu.Unlock()
	if !quiet && a.isVoiceEligible() {
		lines := spokenSentences(raw)
		if opened && len(lines) > 0 {
			lines = lines[1:]
		}
		a.say(false, lines...)
	}
	a.resetVoiceTurn()
	// With nothing to say, the tone is the only sign that the turn is over.
	// Otherwise it follows the last sentence.
	a.voice.mu.Lock()
	cue := a.yourTurnCue()
	silent := a.voice.speech == nil
	a.voice.mu.Unlock()
	if silent && cue != "" {
		a.queueCue(cue, false)
	}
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

// speechCommand returns the command that says text, or nil if there is none.
// Termux has its own path; see sayWarm.
func (a *App) speechCommand(ctx context.Context, text string) (*exec.Cmd, error) {
	voiceName := strings.TrimSpace(a.config.VoiceName)
	// Siri voices (Nicky, Nora, …) exist only in AVFoundation, and an empty
	// name should use the System Settings voice. Both cases need the native
	// synthesizer; `say` would silently substitute a different speaker.
	if voiceOS == "darwin" && (voiceName == "" || !sayKnowsVoice(voiceName)) {
		return nativeSpeaker(ctx, voiceName, text)
	}
	bin := ttsBinary()
	if bin == "" {
		return nil, nil
	}
	args := []string{text}
	if voiceName != "" {
		args = []string{"-v", voiceName, text}
	}
	return exec.CommandContext(ctx, bin, args...), nil
}
