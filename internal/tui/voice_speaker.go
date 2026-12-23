package tui

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

// Speech runs beside the agent's turn, not after it. Sentences go into a queue
// as soon as they are complete, and one goroutine says them in order.

// spokenLine is one sentence waiting to be said.
type spokenLine struct {
	text string
	// narration is a progress line from voice_narrator.go. It is dropped if
	// the agent's own words arrive first.
	narration bool
	// cue is a tone to play instead of text.
	cue cueKind
}

// replyGap is how long the speaker waits for the next sentence of a reply that
// is still being written before it opens the microphone.
const replyGap = 4 * time.Second

// speak says text now, replacing anything being said. It returns at once.
func (a *App) speak(text string) {
	a.stopTTS()
	a.say(false, splitSentences(text)...)
}

// say queues sentences and returns at once. A sentence of four words or more
// is said once per turn: a repeat is almost always the model, not the user.
func (a *App) say(narration bool, lines ...string) {
	if os.Getenv("CODER_TTS_DISABLE") == "1" {
		return
	}
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	if !narration {
		a.voice.dropNarration()
	}
	for _, text := range lines {
		text = strings.TrimSpace(text)
		words := spokenWords(text)
		if len(words) == 0 {
			continue
		}
		key := strings.Join(words, " ")
		if len(words) >= 4 && slices.Contains(a.voice.saidThisTurn, key) {
			continue
		}
		a.voice.saidThisTurn = append(a.voice.saidThisTurn, key)
		a.voice.queue = append(a.voice.queue, spokenLine{text: text, narration: narration})
	}
	a.startSpeaker()
}

// enqueue adds lines as they are, without the once-per-turn rule of say.
func (a *App) enqueue(lines ...spokenLine) {
	if os.Getenv("CODER_TTS_DISABLE") == "1" {
		return
	}
	a.voice.mu.Lock()
	defer a.voice.mu.Unlock()
	a.voice.queue = append(a.voice.queue, lines...)
	a.startSpeaker()
}

// startSpeaker starts the speaker if there is something to say and none is
// running. The caller holds mu.
func (a *App) startSpeaker() {
	if len(a.voice.queue) == 0 || a.voice.speech != nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.voice.speechID++
	a.voice.speech = cancel
	go a.speechLoop(ctx, a.voice.speechID)
}

// dropNarration removes progress lines not said yet. The caller holds mu.
func (v *VoiceState) dropNarration() {
	v.queue = slices.DeleteFunc(v.queue, func(l spokenLine) bool { return l.narration })
}

// speechLoop says the queue, then opens the microphone again. The microphone
// is closed for as long as it talks, so the agent never hears itself.
func (a *App) speechLoop(ctx context.Context, id int) {
	if !a.waitForUserToFinish(ctx) {
		return
	}
	waiting := time.Now()
	var last cueKind // the tone played last, if nothing was said after it
	for {
		a.voice.mu.Lock()
		if a.voice.speechID != id || ctx.Err() != nil {
			a.voice.mu.Unlock()
			return
		}
		if len(a.voice.queue) == 0 {
			if a.voice.replyOpen && time.Since(waiting) < replyGap {
				a.voice.mu.Unlock()
				sleepCtx(ctx, 30*time.Millisecond)
				continue
			}
			// The tone that hands over to the user comes before the
			// microphone opens, so it is part of the speaking.
			if cue := a.yourTurnCue(); cue != "" && cue != last {
				a.voice.queue = append(a.voice.queue, spokenLine{cue: cue})
				a.voice.mu.Unlock()
				continue
			}
			a.voice.Speaking = false
			a.voice.speech()
			a.voice.speech = nil
			a.voice.quietAt = time.Now()
			if last != "" {
				// A tone leaves no words in the room to wait out.
				a.voice.quietAt = a.voice.quietAt.Add(-echoTail)
			}
			listening := a.voice.Listening
			a.voice.mu.Unlock()
			a.duckMusic(false, listening)
			return
		}
		line := a.voice.queue[0]
		a.voice.queue = a.voice.queue[1:]
		started := !a.voice.Speaking
		if started {
			a.voice.Speaking = true
			a.voice.lastSpoken = ""
		}
		a.voice.lastSpoken = strings.TrimSpace(a.voice.lastSpoken + " " + line.text)
		pass, listening := a.voice.passCancel, a.voice.Listening
		a.voice.mu.Unlock()
		if started {
			if pass != nil {
				pass()
			}
			a.duckMusic(true, listening)
		}
		if last = line.cue; last != "" {
			playCue(ctx, last)
		} else {
			if msg := a.sayOne(ctx, line.text); msg != "" && ctx.Err() == nil {
				a.postUI(func() { a.appendActivity("Voice output failed: " + msg) })
			}
			a.voice.mu.Lock()
			a.voice.talkedAt = time.Now()
			a.voice.mu.Unlock()
		}
		waiting = time.Now()
	}
}

// sayOne says one sentence and returns when it has been heard, with the reason
// if it could not be said.
func (a *App) sayOne(ctx context.Context, text string) string {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if ttsBinary() == "termux-tts-speak" {
		return a.sayWarm(ctx, text)
	}
	cmd, err := a.speechCommand(ctx, text)
	if err != nil {
		return err.Error()
	}
	if cmd == nil {
		return ""
	}
	ownProcessGroup(cmd)
	out, err := cmd.CombinedOutput()
	return speechFailure(out, err)
}

func speechFailure(out []byte, err error) string {
	if err == nil {
		return ""
	}
	if msg := firstLine(strings.TrimSpace(string(out))); msg != "" {
		return msg
	}
	return err.Error()
}

// warmSpeaker is a termux-tts-speak that has started and waits for its text.
// Android takes over a second to start its speech engine, so one is kept
// ready while voice is on.
type warmSpeaker struct {
	voice  string
	born   time.Time
	stdin  io.WriteCloser
	out    bytes.Buffer
	cancel context.CancelFunc
	done   chan struct{}
	err    error
}

func newWarmSpeaker(voice string) (*warmSpeaker, error) {
	ctx, cancel := context.WithCancel(context.Background())
	// The default stream is notifications, which is silent when the phone is
	// on silent or vibrate. Speech and tones both use the media volume.
	args := []string{"-s", "MUSIC"}
	if voice != "" {
		args = append(args, "-n", voice)
	}
	cmd := exec.CommandContext(ctx, "termux-tts-speak", args...)
	ownProcessGroup(cmd)
	w := &warmSpeaker{voice: voice, born: time.Now(), cancel: cancel, done: make(chan struct{})}
	cmd.Stdout, cmd.Stderr = &w.out, &w.out
	var err error
	if w.stdin, err = cmd.StdinPipe(); err == nil {
		err = cmd.Start()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	go func() { w.err = cmd.Wait(); cancel(); close(w.done) }()
	return w, nil
}

func (w *warmSpeaker) usable(voice string) bool {
	select {
	case <-w.done:
		return false
	default:
		return w.voice == voice && time.Since(w.born) < 5*time.Minute
	}
}

type warmSlot struct {
	mu   sync.Mutex
	next *warmSpeaker
}

// warmUp keeps one speaker ready. It does nothing outside Termux.
func (a *App) warmUp() {
	if os.Getenv("CODER_TTS_DISABLE") == "1" || !a.voiceOn() || ttsBinary() != "termux-tts-speak" {
		return
	}
	voice := strings.TrimSpace(a.config.VoiceName)
	a.warm.mu.Lock()
	defer a.warm.mu.Unlock()
	if a.warm.next != nil {
		if a.warm.next.usable(voice) {
			return
		}
		a.warm.next.cancel()
	}
	a.warm.next, _ = newWarmSpeaker(voice)
}

// takeWarm hands over the ready speaker, or nil if there is none.
func (a *App) takeWarm(voice string) *warmSpeaker {
	a.warm.mu.Lock()
	defer a.warm.mu.Unlock()
	w := a.warm.next
	a.warm.next = nil
	if w != nil && !w.usable(voice) {
		w.cancel()
		return nil
	}
	return w
}

func (a *App) coolDown() { a.takeWarm("\x00") }

func (a *App) sayWarm(ctx context.Context, text string) string {
	voice := strings.TrimSpace(a.config.VoiceName)
	w := a.takeWarm(voice)
	if w == nil {
		var err error
		if w, err = newWarmSpeaker(voice); err != nil {
			return err.Error()
		}
	}
	stop := context.AfterFunc(ctx, w.cancel)
	defer stop()
	_, _ = io.WriteString(w.stdin, strings.ReplaceAll(text, "\n", " ")+"\n")
	_ = w.stdin.Close()
	// Start the next one while this one talks, so there is no gap.
	a.warmUp()
	<-w.done
	return speechFailure(w.out.Bytes(), w.err)
}

// waitForUserToFinish holds speech while the user is mid-sentence. Their
// message then replaces it, or it is spoken in the pause. False means it was
// cancelled.
func (a *App) waitForUserToFinish(ctx context.Context) bool {
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); {
		a.voice.mu.Lock()
		talking := a.voice.userTalking
		a.voice.mu.Unlock()
		if !talking {
			break
		}
		sleepCtx(ctx, 100*time.Millisecond)
		if ctx.Err() != nil {
			return false
		}
	}
	return ctx.Err() == nil
}

// stopTTS stops the agent talking and drops everything it was about to say.
func (a *App) stopTTS() {
	a.voice.mu.Lock()
	cancel := a.voice.speech
	a.voice.speech = nil
	a.voice.speechID++
	a.voice.queue = nil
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

// onBargeIn handles Esc while the agent talks: it stops, says nothing more
// about this turn's reply, and listens.
func (a *App) onBargeIn() {
	a.voice.mu.Lock()
	a.voice.hushed = true
	a.voice.mu.Unlock()
	a.stopTTS()
	a.voice.mu.Lock()
	cue := a.yourTurnCue()
	a.voice.mu.Unlock()
	if cue != "" {
		a.queueCue(cue, false)
	}
	a.appendActivity("Stopped talking")
}
