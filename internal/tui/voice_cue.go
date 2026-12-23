package tui

import (
	"bytes"
	"context"
	"embed"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Sound cues say what is happening on a voice call without a word: the agent
// is waiting for you, it heard you, work is running, the turn is over,
// something failed, or a question needs you.
//
// The six tones are hand-picked recordings, embedded in the binary, written
// once as small WAV files to the user cache directory, and played with
// whatever the platform has. A cue never blocks the turn and never plays over
// the agent's speech.

// cueFiles embeds the hand-picked recordings. Each is a mono 16-bit WAV.
//
//go:embed cues/*.wav
var cueFiles embed.FS

// cueKind names one of the six cues.
type cueKind string

const (
	cueListening cueKind = "listening"
	cueHeard     cueKind = "heard"
	cueWorking   cueKind = "working"
	cueDone      cueKind = "done"
	cueError     cueKind = "error"
	cueNeedsYou  cueKind = "needs-you"
)

// cueFileName maps each cue to its embedded recording. The needs-you cue is
// stored as needs.wav to avoid a hyphen in the embed name.
var cueFileName = map[cueKind]string{
	cueListening: "listening.wav",
	cueHeard:     "heard.wav",
	cueWorking:   "working.wav",
	cueDone:      "done.wav",
	cueError:     "error.wav",
	cueNeedsYou:  "needs.wav",
}

// cueVersion is bumped whenever the recordings change, so a new build never
// reuses a stale WAV left in the cache by an older one.
const cueVersion = "v3"

// cuePlayMargin is the room added after a cue before the microphone opens, so
// the last of its tail is never swallowed by the recognizer's audio ducking.
const cuePlayMargin = 60 * time.Millisecond

// The working cue plays once a tool has run in silence for workingCueAfter,
// then at most every workingCueEvery, so quick steps never chirp.
const (
	workingCueAfter = 3 * time.Second
	workingCueEvery = 12 * time.Second
)

// cueBytes returns the embedded recording for a cue.
func cueBytes(cue cueKind) ([]byte, error) {
	name := cueFileName[cue]
	if name == "" {
		return nil, os.ErrNotExist
	}
	return cueFiles.ReadFile("cues/" + name)
}

// wavDuration reads the length of a mono 16-bit PCM WAV from its header.
func wavDuration(data []byte) time.Duration {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return 0
	}
	byteRate := binary.LittleEndian.Uint32(data[28:32])
	dataSize := binary.LittleEndian.Uint32(data[40:44])
	if byteRate == 0 {
		return 0
	}
	return time.Duration(float64(dataSize) / float64(byteRate) * float64(time.Second))
}

// cueDuration returns the real length of a cue's recording, read from its WAV
// header so the listening wait matches what is actually played.
func cueDuration(cue cueKind) time.Duration {
	data, err := cueBytes(cue)
	if err != nil {
		return 0
	}
	return wavDuration(data)
}

// cueDir is the folder under the user cache dir where cue WAV files live.
func cueDir() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "tjcoder", "voice", "cues"), os.MkdirAll(filepath.Join(cache, "tjcoder", "voice", "cues"), 0o700)
}

// cuePath returns the on-disk path for a cue, writing the embedded recording on
// first use. The cueVersion directory means an older build's WAVs are never
// reused.
func cuePath(cue cueKind) (string, error) {
	dir, err := cueDir()
	if err != nil {
		return "", err
	}
	sub := filepath.Join(dir, cueVersion)
	if err := os.MkdirAll(sub, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(sub, cueFileName[cue])
	want, err := cueBytes(cue)
	if err != nil {
		return "", err
	}
	if have, err := os.ReadFile(path); err == nil && bytes.Equal(have, want) {
		return path, nil
	}
	if err := os.WriteFile(path, want, 0o600); err != nil {
		return "", err
	}
	return path, nil
}

// cuePlayer is one candidate command for playing a WAV, with the function that
// builds its argument list. The first one on PATH wins.
type cuePlayer struct {
	name string
	args func(file string) []string
}

var cuePlayers = []cuePlayer{
	{"termux-media-player", func(f string) []string { return []string{"play", f} }},
	{"play-audio", func(f string) []string { return []string{f} }},
	{"afplay", func(f string) []string { return []string{f} }},
	{"paplay", func(f string) []string { return []string{f} }},
	{"aplay", func(f string) []string { return []string{"-q", f} }},
}

// cueCommand returns the first available audio player, or "" when none is
// installed. The fallback is silent: no player simply means no cue.
func cueCommand() (string, func(string) []string) {
	for _, p := range cuePlayers {
		if _, err := exec.LookPath(p.name); err == nil {
			return p.name, p.args
		}
	}
	return "", nil
}

// cueAllowed reports whether a cue may sound right now: voice is on, cues are
// not disabled, and the agent is neither speaking nor hearing the user.
func (a *App) cueAllowed() bool {
	if a.config.VoiceNoCues {
		return false
	}
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	return a.voice.Enabled && !a.voice.Speaking && len(a.voice.queue) == 0 && !a.voice.userTalking
}

// cueYourTurn marks the moment the agent stops talking at the end of a turn.
func (a *App) cueYourTurn() {
	a.voice.mu.Lock()
	working, listening := a.voice.turn != nil, a.voice.Listening
	a.voice.mu.Unlock()
	switch {
	case working:
	case listening:
		a.playCue(cueListening)
	default:
		a.playCue(cueDone)
	}
}

// cueQuestion plays the needs-you cue, after the sentence being said if there
// is one.
func (a *App) cueQuestion() {
	if !a.voiceOn() {
		return
	}
	go func() {
		for end := time.Now().Add(15 * time.Second); a.voiceSpeaking() && time.Now().Before(end); {
			time.Sleep(100 * time.Millisecond)
		}
		a.playCue(cueNeedsYou)
	}()
}

// playCue sounds one cue, if allowed. It starts the player and returns at
// once; nothing blocks the turn, and any failure is dropped.
func (a *App) playCue(cue cueKind) {
	if os.Getenv("CODER_TTS_DISABLE") == "1" || !a.cueAllowed() {
		return
	}
	path, err := cuePath(cue)
	if err != nil {
		return
	}
	name, args := cueCommand()
	if name == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	cmd := exec.CommandContext(ctx, name, args(path)...)
	ownProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		cancel()
		return
	}
	go func() { _ = cmd.Wait(); cancel() }()
}

// cueWait is how long to hold after a cue that must finish before the next
// step (the microphone opening): the recording's length plus a little room.
func cueWait(cue cueKind) time.Duration {
	return cueDuration(cue) + cuePlayMargin
}

// playCueWait sounds a cue and waits for it to finish. It is used where the
// microphone opens right after: the recognizer ducks other audio the moment it
// starts, so a tone played together with it would be swallowed. termux-media-
// player returns at once, so the wait is always the recording's length plus a
// margin.
func (a *App) playCueWait(cue cueKind) {
	if os.Getenv("CODER_TTS_DISABLE") == "1" || !a.cueAllowed() {
		return
	}
	path, err := cuePath(cue)
	if err != nil {
		return
	}
	name, args := cueCommand()
	if name == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	cmd := exec.CommandContext(ctx, name, args(path)...)
	ownProcessGroup(cmd)
	if err := cmd.Start(); err != nil {
		cancel()
		return
	}
	go func() { _ = cmd.Wait(); cancel() }()
	time.Sleep(cueWait(cue))
}

// workCueDue reports whether the working cue may sound now, and remembers the
// time so it stays infrequent. The caller holds mu.
func (v *VoiceState) workCueDue(now time.Time, every time.Duration) bool {
	if v.lastWorkCue.IsZero() || now.Sub(v.lastWorkCue) >= every {
		v.lastWorkCue = now
		return true
	}
	return false
}
