package tui

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// allCues lists every cue so tests cover each recording.
var allCues = []cueKind{cueListening, cueHeard, cueWorking, cueDone, cueError, cueNeedsYou}

func TestEmbeddedCuesAreValidShortWAVs(t *testing.T) {
	for _, cue := range allCues {
		data, err := cueBytes(cue)
		if err != nil {
			t.Fatalf("%s: %v", cue, err)
		}
		if len(data) < 44 {
			t.Fatalf("%s: too small (%d bytes)", cue, len(data))
		}
		if string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
			t.Fatalf("%s: not a WAV (%q %q)", cue, data[0:4], data[8:12])
		}
		// Mono 16-bit PCM.
		if got := binary.LittleEndian.Uint16(data[22:24]); got != 1 {
			t.Errorf("%s: channels %d, want 1", cue, got)
		}
		if got := binary.LittleEndian.Uint16(data[34:36]); got != 16 {
			t.Errorf("%s: bits per sample %d, want 16", cue, got)
		}
		d := wavDuration(data)
		if d <= 0 {
			t.Fatalf("%s: zero duration", cue)
		}
		if d > 700*time.Millisecond {
			t.Errorf("%s: %v, want under 0.7s", cue, d)
		}
	}
}

func TestWAVDurationReadsHeader(t *testing.T) {
	// A synthetic 44.1 kHz mono 16-bit header for exactly 0.5 s of audio.
	buf := make([]byte, 44)
	copy(buf[0:4], "RIFF")
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 1)
	binary.LittleEndian.PutUint32(buf[24:28], 44100)
	binary.LittleEndian.PutUint32(buf[28:32], 88200) // byte rate = 44100 * 2
	binary.LittleEndian.PutUint16(buf[32:34], 2)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], 44100) // 0.5 s of samples
	got := wavDuration(buf)
	if got != 500*time.Millisecond {
		t.Fatalf("wavDuration = %v, want 500ms", got)
	}
}

func TestCueFileFollowsItsRecording(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	path, err := cuePath(cueHeard)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("an older tone"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := cuePath(cueHeard); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b[:4]) != "RIFF" {
		t.Fatal("a changed recording was not written again")
	}
}

func TestCueVersionBumpsRegenerate(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("HOME", dir)
	path, err := cuePath(cueHeard)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(path, cueVersion) {
		t.Fatalf("cue path %q missing version %q", path, cueVersion)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("cue not written: %v", err)
	}
}

func TestWorkCueThrottle(t *testing.T) {
	v := &VoiceState{}
	now := time.Now()
	every := time.Second
	if !v.workCueDue(now, every) {
		t.Fatal("first work cue should be due")
	}
	if v.workCueDue(now.Add(500*time.Millisecond), every) {
		t.Fatal("work cue fired too soon")
	}
	if !v.workCueDue(now.Add(2*time.Second), every) {
		t.Fatal("work cue should be due again after the gap")
	}
}

// fakeCues records cues in the same file as speech, so their order shows.
func fakeCues(t *testing.T, hear string) (*App, string) {
	a, dir := fakeVoice(t, hear)
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	script := "#!/bin/sh\necho \"<$(basename \"$2\" .wav)>\" >> " + dir + "/said\n"
	if err := os.WriteFile(filepath.Join(dir, "termux-media-player"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return a, dir
}

// The listening tone comes once, after the last sentence of the turn, and not
// after a short line said while work goes on.
func TestListeningCueFollowsTheReply(t *testing.T) {
	a, dir := fakeCues(t, "")
	a.voice.Listening = true
	a.startVoiceTurn("hm")
	a.onCommentary("Let me check. ")
	waitVoice(t, "beat", func() bool { return said(dir) == "Let me check.\n" })
	a.onVoiceTool("read_file", "a.go")
	waitVoice(t, "beat over", func() bool { return !a.voiceSpeaking() })
	a.onCommentary("They match.")
	a.flushVoiceSpeech()
	waitVoice(t, "tone after the answer", func() bool { return said(dir) == "Let me check.\nThey match.\n<listening>\n" })
	time.Sleep(200 * time.Millisecond)
	if s := said(dir); strings.Count(s, "<") != 1 {
		t.Fatalf("extra tones: %q", s)
	}
}

func TestSilentTurnEndsWithATone(t *testing.T) {
	a, dir := fakeCues(t, "")
	a.startVoiceTurn("hm")
	a.flushVoiceSpeech()
	waitVoice(t, "done", func() bool { return said(dir) == "<done>\n" })
}

func TestCuesCanBeTurnedOff(t *testing.T) {
	a, dir := fakeCues(t, "")
	a.config.VoiceNoCues = true
	a.playCue(cueDone)
	a.config.VoiceNoCues = false
	a.voice.Enabled = false
	a.playCue(cueDone)
	a.cueQuestion()
	time.Sleep(200 * time.Millisecond)
	if s := said(dir); s != "" {
		t.Fatalf("played %q", s)
	}
}

// A question's tone waits for the sentence being said.
func TestQuestionCueWaitsForSpeech(t *testing.T) {
	a, dir := fakeCues(t, "")
	a.startVoiceTurn("hm")
	defer a.endVoiceTurn()
	a.speak("One question.")
	waitVoice(t, "speaking", a.voiceSpeaking)
	a.cueQuestion()
	waitVoice(t, "tone", func() bool { return said(dir) == "One question.\n<needs>\n" })
}

// The listening cue finishes before the microphone opens, so the recognizer's
// audio ducking cannot swallow it. termux-media-player returns at once, so
// beginListening waits the cue's full duration before opening the mic.
func TestListeningCuePrecedesMic(t *testing.T) {
	a, dir := fakeVoice(t, "")
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("HOME", t.TempDir())
	// A player that returns immediately, like termux-media-player does.
	instant := "#!/bin/sh\necho go >> " + dir + "/said\n"
	if err := os.WriteFile(filepath.Join(dir, "termux-media-player"), []byte(instant), 0o755); err != nil {
		t.Fatal(err)
	}
	a.voice.Enabled = true
	go a.beginListening()
	// Wait until the player has started (the "go" line is written), then the
	// microphone must still be closed for the remainder of cueWait.
	waitVoice(t, "cue started", func() bool { return strings.Contains(said(dir), "go") })
	a.voice.mu.Lock()
	early := a.voice.Listening
	a.voice.mu.Unlock()
	if early {
		t.Fatal("microphone opened before the listening cue finished")
	}
	// After cueWait plus a margin it opens.
	waitVoice(t, "mic open", func() bool { a.voice.mu.Lock(); defer a.voice.mu.Unlock(); return a.voice.Listening })
	a.stopVoiceInput(false)
}

func TestUnfinished(t *testing.T) {
	for in, want := range map[string]bool{
		"would you also add a task for": true, "and um": true, "I think that": true,
		"add a task for voice calls": false, "thank you": false, "turn it on": false, "yes": false, "": false, "is that what it is for?": false,
	} {
		if got := unfinished(in); got != want {
			t.Errorf("%q: %v", in, got)
		}
	}
}
