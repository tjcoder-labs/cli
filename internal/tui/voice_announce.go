package tui

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/tjcoder-labs/cli/internal/tools"
)

// announceCues maps the tones of the announce tool to the voice call's.
var announceCues = map[string]cueKind{
	"success": cueDone, "error": cueError, "attention": cueNeedsYou,
	"done": cueDone, "working": cueWorking, "listening": cueListening,
}

const (
	// announceRepeat stops the same announcement from being made twice, and
	// announceLimit is how many may be made in announceWindow.
	announceRepeat = 30 * time.Second
	announceWindow = time.Minute
	announceLimit  = 8
)

type announceLog struct {
	last  string
	times []time.Time
}

// Announce implements tools.Announcer. It uses the voice call's speaker, so an
// announcement waits for speech in progress and closes the microphone, but it
// does not need voice mode to be on.
func (a *App) Announce(an tools.Announcement) error {
	if os.Getenv("CODER_TTS_DISABLE") == "1" {
		return errors.New("speech is turned off on this device (CODER_TTS_DISABLE)")
	}
	words := spokenSentences(an.Say)
	if an.Say != "" && len(words) == 0 {
		return errors.New("nothing in say can be spoken: use plain words")
	}
	if len(words) > 0 && !a.isVoiceEligible() {
		return errors.New("this device has no speech command (say, espeak or termux-tts-speak)")
	}
	if name, _ := cueCommand(); name == "" && len(words) == 0 {
		return errors.New("this device has no command that plays sound")
	}
	if err := a.announceAllowed(an, time.Now()); err != nil {
		return err
	}
	var lines []spokenLine
	if c := announceCues[an.CueBefore]; c != "" {
		lines = append(lines, spokenLine{cue: c})
	}
	for _, w := range words {
		lines = append(lines, spokenLine{text: w})
	}
	if c := announceCues[an.CueAfter]; c != "" {
		lines = append(lines, spokenLine{cue: c})
	}
	a.enqueue(lines...)
	if len(words) > 0 {
		a.postUI(func() { a.appendActivity("Announced: " + strings.Join(words, " ")) })
	}
	return nil
}

func (a *App) announceAllowed(an tools.Announcement, now time.Time) error {
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	log := &a.voice.announced
	key := fmt.Sprintf("%q", an)
	if n := len(log.times); n > 0 && log.last == key && now.Sub(log.times[n-1]) < announceRepeat {
		return errors.New("that was just announced; not repeating it")
	}
	for len(log.times) > 0 && now.Sub(log.times[0]) > announceWindow {
		log.times = log.times[1:]
	}
	if len(log.times) >= announceLimit {
		return errors.New("too many announcements in the last minute; put them together in one")
	}
	log.last, log.times = key, append(log.times, now)
	return nil
}
