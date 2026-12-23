package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const voiceRecognizerInfoPlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>com.tjcoder.coder.voice-recognizer</string>
<key>CFBundleExecutable</key><string>recognizer</string>
<key>CFBundleName</key><string>Coder Voice Recognizer</string>
<key>CFBundlePackageType</key><string>XPC!</string>
<key>NSMicrophoneUsageDescription</key><string>Coder uses the microphone to transcribe speech when you run /voice listen.</string>
<key>NSSpeechRecognitionUsageDescription</key><string>Coder transcribes speech into the input field only when you request voice input.</string>
</dict></plist>`

const voiceRecognizerSource = `import Foundation
import AVFoundation
import Speech

func fail(_ message: String, _ code: Int32) -> Never {
    fputs("ERROR: " + message + "\n", stderr)
    exit(code)
}
let timeoutSeconds = CommandLine.arguments.count > 1 ? Double(CommandLine.arguments[1]) ?? 30 : 30
let localeID = CommandLine.arguments.count > 2 ? CommandLine.arguments[2] : "en-US"
guard let recognizer = SFSpeechRecognizer(locale: Locale(identifier: localeID)) else {
    fail("speech recognition is unavailable for \(localeID)", 2)
}
let micAuth = DispatchSemaphore(value: 0)
var micAuthorized = false
if #available(macOS 10.14, *) {
    switch AVCaptureDevice.authorizationStatus(for: .audio) {
    case .authorized:
        micAuthorized = true
    case .notDetermined:
        AVCaptureDevice.requestAccess(for: .audio) { granted in
            micAuthorized = granted
            micAuth.signal()
        }
        if micAuth.wait(timeout: .now() + 30) == .timedOut {
            fail("microphone permission prompt timed out; check System Settings > Privacy & Security > Microphone for your terminal", 6)
        }
    default:
        fail("microphone permission denied; enable your terminal in System Settings > Privacy & Security > Microphone", 6)
    }
}
guard micAuthorized else {
    fail("microphone permission denied; enable your terminal in System Settings > Privacy & Security > Microphone", 6)
}
let auth = DispatchSemaphore(value: 0)
var authorizationReceived = false
var speechAuthorized = false
SFSpeechRecognizer.requestAuthorization { status in
    speechAuthorized = status == .authorized
    authorizationReceived = true
    auth.signal()
}
_ = auth.wait(timeout: .now() + 30)
guard authorizationReceived else {
    fail("speech recognition permission prompt timed out; enable your terminal in System Settings > Privacy & Security > Speech Recognition", 3)
}
guard speechAuthorized else {
    fail("speech recognition permission denied; enable your terminal in System Settings > Privacy & Security > Speech Recognition", 3)
}
guard recognizer.isAvailable else { fail("speech recognizer is unavailable", 4) }
if recognizer.supportsOnDeviceRecognition {
    fputs("Speech service: on-device recognition available\n", stderr)
} else {
    fputs("Speech service: macOS speech recognition service\n", stderr)
}
fflush(stderr)
let audioEngine = AVAudioEngine()
let request = SFSpeechAudioBufferRecognitionRequest()
request.shouldReportPartialResults = true
// Prefer on-device recognition when its language assets are installed;
// otherwise macOS uses its authorized speech service.
let input = audioEngine.inputNode
let format = input.outputFormat(forBus: 0)
var audioBufferCount = 0
var peakAudioLevel: Float = 0
input.installTap(onBus: 0, bufferSize: 2048, format: format) { buffer, _ in
    audioBufferCount += 1
    if let data = buffer.floatChannelData {
        let frames = Int(buffer.frameLength)
        for channel in 0..<Int(buffer.format.channelCount) {
            for frame in 0..<frames { peakAudioLevel = max(peakAudioLevel, abs(data[channel][frame])) }
        }
    }
    request.append(buffer)
}
var last = ""
var finished = false
var lastChange = Date()
// A pause this long after the last new word ends the message, like on a call.
let pauseSeconds = CommandLine.arguments.count > 3 ? Double(CommandLine.arguments[3]) ?? 1.1 : 1.1
var task: SFSpeechRecognitionTask?
var recognitionError: Error?
// Hearing nothing is normal between turns; it is not a failure.
func noSpeech(_ error: Error) -> Bool {
    let e = error as NSError
    return e.domain == "kAFAssistantErrorDomain" && [203, 216, 1101, 1107, 1110].contains(e.code)
}
func finish() {
    if finished { return }
    finished = true
    request.endAudio()
    if audioEngine.isRunning { audioEngine.stop(); input.removeTap(onBus: 0) }
    if let error = recognitionError, !last.isEmpty || !noSpeech(error) {
        fputs("ERROR: speech recognition failed: \(error.localizedDescription)\n", stderr)
    }
    print(last)
}
let started = Date()
task = recognizer.recognitionTask(with: request) { result, error in
    if finished { return }
    if let result = result {
        let heard = result.bestTranscription.formattedString
        if heard != last && !heard.isEmpty {
            if last.isEmpty { fputs("TALKING\n", stderr) }
            last = heard
            lastChange = Date()
        }
    }
    if let error = error { recognitionError = error }
    if result?.isFinal == true || error != nil { finish() }
}
do {
    audioEngine.prepare()
    try audioEngine.start()
    fputs("READY: microphone active\n", stderr)
    fflush(stderr)
} catch { fail("microphone failed: \(error.localizedDescription)", 5) }
// Speech results arrive on the main queue, so keep it running while waiting.
while !finished {
    RunLoop.main.run(mode: .default, before: Date().addingTimeInterval(0.05))
    let paused = !last.isEmpty && Date().timeIntervalSince(lastChange) > pauseSeconds
    let idle = last.isEmpty && Date().timeIntervalSince(started) > timeoutSeconds
    if paused || idle || Date().timeIntervalSince(started) > 120 { finish() }
}
task?.cancel()
fputs("Audio: \(audioBufferCount) buffers, peak level \(peakAudioLevel)\n", stderr)
if audioBufferCount == 0 || peakAudioLevel == 0 {
    fputs("ERROR: no microphone audio detected; check the input device and its level in System Settings > Sound > Input\n", stderr)
    exit(8)
}
exit(recognitionError == nil || !last.isEmpty || noSpeech(recognitionError!) ? 0 : 7)
`

func (a *App) handleVoiceCommand(parts []string) {
	sub := ""
	if len(parts) > 1 {
		sub = strings.ToLower(parts[1])
	}
	switch sub {
	case "listen", "input", "mic":
		a.startVoiceInput()
	case "call":
		a.voice.mu.Lock()
		on := a.voice.Enabled
		a.voice.mu.Unlock()
		if !on {
			a.toggleVoice()
		}
		a.startVoiceInput()
	case "stop":
		a.stopVoiceInput(true)
	default:
		a.toggleVoice()
	}
}

func (a *App) startVoiceInput() {
	if voiceOS != "darwin" {
		if _, err := exec.LookPath("termux-speech-to-text"); err != nil {
			a.appendActivity("Voice input currently requires macOS speech recognition or Termux (termux-api)")
			return
		}
		a.beginListening()
		return
	}
	if _, err := exec.LookPath("swift"); err != nil {
		a.appendActivity("Voice input requires Swift (install Xcode or Command Line Tools)")
		return
	}
	a.beginListening()
}

func (a *App) beginListening() {
	a.voice.mu.Lock()
	if a.voice.Listening {
		a.voice.mu.Unlock()
		a.appendActivity("Already listening; use /voice stop to finish")
		return
	}
	a.voice.mu.Unlock()
	a.stopTTS()
	// Play the listening cue to its end before the microphone opens. The
	// recognizer ducks other audio the instant it starts, so a tone begun
	// together with it would be swallowed.
	a.playCueWait(cueListening)
	a.voice.mu.Lock()
	a.voice.Listening = true
	a.voice.mu.Unlock()
	a.setVoicePlaceholder()
	if a.config.VoiceNoAutoSubmit {
		a.appendActivity("Listening. What you say collects in the input; press Enter to send it, /voice stop to finish")
	} else {
		a.appendActivity("Listening. Pause to send what you said; /voice stop to finish")
	}
	go a.captureVoiceInput()
}

func (a *App) stopVoiceInput(log bool) {
	a.voice.mu.Lock()
	listening := a.voice.Listening
	cancel := a.voice.listenCancel
	a.voice.listenCancel = nil
	a.voice.Listening = false
	a.voice.userTalking = false
	a.voice.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if listening {
		if log {
			a.appendActivity("Microphone off")
		}
		a.postUI(func() { a.setVoicePlaceholder() })
	}
}

func (a *App) setVoicePlaceholder() {
	if a.input == nil {
		return
	}
	a.voice.mu.Lock()
	listening := a.voice.Listening
	a.voice.mu.Unlock()
	if listening {
		a.input.SetPlaceholder("Listening… speak now; use /voice stop to finish")
	} else {
		a.setInputPlaceholder()
	}
}

func (a *App) captureVoiceInput() {
	defer a.stopVoiceInput(false)
	// No hard deadline: the recognizer loop should stay live until the user
	// runs /voice stop. That path cancels ctx through listenCancel.
	ctx, cancel := context.WithCancel(context.Background())
	a.voice.mu.Lock()
	a.voice.listenCancel = cancel
	a.voice.mu.Unlock()
	defer cancel()

	// Each pass is one thing the user says, ended by their pause. Passes repeat
	// until /voice stop, and none runs while the agent is talking.
	failures := 0
	held := "" // the start of a sentence that is still missing its end
	for a.waitUntilQuiet(ctx) {
		if held != "" {
			go a.endIdlePass(ctx, unfinishedWait)
		}
		text, err := a.capturePass(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			// One bad pass (a busy recognizer, a dropped connection) should not
			// end the call. Several in a row mean it cannot work.
			if failures++; failures >= 3 {
				a.postUI(func() { a.appendActivity("Voice input failed: " + err.Error()) })
				return
			}
			sleepCtx(ctx, time.Duration(failures)*time.Second)
			continue
		}
		failures = 0
		if text == "" && held == "" {
			sleepCtx(ctx, 200*time.Millisecond) // a pass that ends at once must not spin
			continue
		}
		if a.config.VoiceNoAutoSubmit {
			a.postUI(func() {
				// Add to what is in the input now, so sending or editing it
				// starts the next words from there.
				draft := strings.TrimSpace(a.input.GetText())
				if text = trimOverlap(draft, text); text == "" {
					return
				}
				a.input.SetText(strings.TrimSpace(draft + " " + text))
				a.tv.SetFocus(a.input)
				a.appendActivity("Heard: " + firstLine(text))
			})
			continue
		}
		if more := text != ""; more && unfinished(text) {
			held = strings.TrimSpace(held + " " + text)
			draft := held
			a.postUI(func() { a.input.SetText(draft) })
			continue
		}
		text = strings.TrimSpace(held + " " + text)
		held = ""
		a.stopTTS()
		a.resetVoiceTurn()
		a.postUI(func() {
			a.input.SetText(text)
			a.appendActivity("Heard: " + firstLine(text))
			a.submit()
		})
		a.playCue(cueHeard)
	}
}

// unfinishedWait is how long a sentence that stopped in the middle waits for
// the user to go on before it is sent as it is.
var unfinishedWait = 4 * time.Second

// endIdlePass ends the current recognizer pass if nothing has been heard in it
// after d.
func (a *App) endIdlePass(ctx context.Context, d time.Duration) {
	sleepCtx(ctx, d)
	a.voice.mu.Lock()
	cancel := a.voice.passCancel
	if a.voice.userTalking || ctx.Err() != nil {
		cancel = nil
	}
	a.voice.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// capturePass runs one recognizer pass that ends early if the agent starts to
// talk. It returns "" for silence, for a pass cut short, and for the agent's
// own voice.
func (a *App) capturePass(ctx context.Context) (string, error) {
	pass, cancel := context.WithCancel(ctx)
	defer cancel()
	a.voice.mu.Lock()
	if a.voice.Speaking {
		a.voice.mu.Unlock()
		return "", nil
	}
	a.voice.passCancel = cancel
	a.voice.mu.Unlock()

	text, err := a.captureOne(pass)

	a.voice.mu.Lock()
	a.voice.passCancel = nil
	a.voice.userTalking = false
	spoken := a.voice.lastSpoken
	recent := a.voice.Speaking || time.Since(a.voice.quietAt) < echoWindow
	a.voice.mu.Unlock()
	if pass.Err() != nil {
		return "", nil
	}
	if err == nil && recent && isEcho(text, spoken) {
		return "", nil
	}
	return text, err
}

// waitUntilQuiet waits until the agent has finished talking and the room has
// gone quiet. False means listening was stopped.
func (a *App) waitUntilQuiet(ctx context.Context) bool {
	for {
		a.voice.mu.Lock()
		quiet := !a.voice.Speaking && time.Since(a.voice.quietAt) > echoTail
		a.voice.mu.Unlock()
		if quiet || ctx.Err() != nil {
			return ctx.Err() == nil
		}
		sleepCtx(ctx, 100*time.Millisecond)
	}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// talkingWriter collects a recognizer's messages and notes the moment it
// first hears words.
type talkingWriter struct {
	strings.Builder
	a    *App
	seen bool
	// words is set when the output is the words themselves, not messages.
	words bool
}

func (w *talkingWriter) Write(p []byte) (int, error) {
	n, err := w.Builder.Write(p)
	if !w.seen && (strings.Contains(w.String(), "TALKING") || w.words && lastHeard(w.String()) != "" && !recognizerSilence(lastHeard(w.String()))) {
		w.seen = true
		w.a.voice.mu.Lock()
		w.a.voice.userTalking = true
		w.a.voice.mu.Unlock()
	}
	return n, err
}

// lastHeard returns the recognizer's last guess, which is the complete one. An
// error after words were heard does not lose the words.
func lastHeard(out string) string {
	last := ""
	for _, line := range strings.Split(out, "\n") {
		if line = strings.TrimSpace(line); line != "" && (last == "" || !recognizerSilence(line)) {
			last = line
		}
	}
	return last
}

// trimOverlap removes the leading words of next that already appear as a
// trailing run of prev. Returns the new suffix to append, or "" if next is
// entirely contained in prev's tail.
func trimOverlap(prev, next string) string {
	if prev == "" {
		return next
	}
	pw := strings.Fields(prev)
	nw := strings.Fields(next)
	if len(nw) == 0 {
		return ""
	}
	// Find the longest suffix of prev that is a prefix of next.
	overlap := 0
	max := len(pw)
	if len(nw) < max {
		max = len(nw)
	}
	for i := 1; i <= max; i++ {
		if joinWords(pw[len(pw)-i:]) == joinWords(nw[:i]) {
			overlap = i
		}
	}
	return joinWords(nw[overlap:])
}

func joinWords(w []string) string {
	return strings.Join(w, " ")
}

// captureOne runs a single recognizer pass and returns the transcript.
func (a *App) captureOne(ctx context.Context) (string, error) {
	var cmd *exec.Cmd
	if voiceOS != "darwin" {
		cmd = exec.CommandContext(ctx, "termux-speech-to-text", "-p")
	} else {
		exe, err := voiceRecognizerExecutable(ctx)
		if err != nil {
			return "", err
		}
		cmd = exec.CommandContext(ctx, exe, "30")
	}
	ownProcessGroup(cmd)
	var stdout strings.Builder
	stderr := &talkingWriter{a: a}
	cmd.Stdout = &stdout
	cmd.Stderr = stderr
	var partial *talkingWriter
	if voiceOS != "darwin" {
		// Termux prints each guess on its own line as the user talks.
		partial = &talkingWriter{a: a, words: true}
		cmd.Stdout = partial
	}
	err := cmd.Run()
	if partial != nil {
		stdout.WriteString(lastHeard(partial.String()))
	}
	text := strings.TrimSpace(stdout.String())
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		diagnostic := strings.TrimSpace(strings.ReplaceAll(stderr.String(), "TALKING", ""))
		if i := strings.LastIndex(diagnostic, "ERROR:"); i >= 0 {
			diagnostic = diagnostic[i:]
		} else if diagnostic == "" {
			diagnostic = text + " " + err.Error()
		}
		if recognizerSilence(text) && strings.Contains(strings.ToUpper(diagnostic), "NO SPEECH") {
			return "", nil
		}
		return "", fmt.Errorf("%s", firstLine(diagnostic))
	}
	if recognizerSilence(text) {
		return "", nil
	}
	return text, nil
}

// voiceRecognizerExecutable compiles the small native helper on demand.
// macOS provides both the compiler and the speech frameworks, so this
// avoids shipping a platform-specific binary or adding Go dependencies.
func voiceRecognizerExecutable(ctx context.Context) (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cache, "tjcoder", "voice")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	src := filepath.Join(dir, "recognizer.swift")
	plist := filepath.Join(dir, "Info.plist")
	exe := filepath.Join(dir, "recognizer")
	current, sourceErr := os.ReadFile(src)
	currentPlist, plistErr := os.ReadFile(plist)
	if sourceErr != nil || string(current) != voiceRecognizerSource || plistErr != nil || string(currentPlist) != voiceRecognizerInfoPlist {
		if err := os.WriteFile(src, []byte(voiceRecognizerSource), 0o600); err != nil {
			return "", err
		}
		if err := os.WriteFile(plist, []byte(voiceRecognizerInfoPlist), 0o600); err != nil {
			return "", err
		}
		cmd := exec.CommandContext(ctx, "swiftc", src, "-o", exe,
			"-Xlinker", "-sectcreate", "-Xlinker", "__TEXT", "-Xlinker", "__info_plist", "-Xlinker", plist)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("native helper build failed: %s", firstLine(string(out)))
		}
		// Embed Info.plist in the executable so macOS 13 can attribute
		// microphone and speech access without an application bundle.
		// The responsible terminal may own the privacy grant, as expected
		// for a CLI, while the ad-hoc signature replaces InvalidCode.
		cmd = exec.CommandContext(ctx, "codesign", "--force", "--sign", "-", "--identifier", "com.tjcoder.coder.voice-recognizer", exe)
		if out, err := cmd.CombinedOutput(); err != nil {
			return "", fmt.Errorf("native helper signing failed: %s", firstLine(string(out)))
		}
	}
	return exe, nil
}
