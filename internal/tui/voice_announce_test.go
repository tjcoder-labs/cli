package tui

import (
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/tools"
)

// An announcement plays tone, words, tone, with voice mode off, and waits for
// speech in progress.
func TestAnnounce(t *testing.T) {
	a, dir := fakeCues(t, "")
	a.voice.Enabled = false
	a.speak("Something else.")
	if err := a.Announce(tools.Announcement{CueBefore: "success", Say: "**Backup** finished. See `x`.", CueAfter: "attention"}); err != nil {
		t.Fatal(err)
	}
	want := "Something else.\n<done>\nBackup finished.\nSee x.\n<needs>\n"
	waitVoice(t, "announcement", func() bool { return said(dir) == want })
	waitVoice(t, "quiet", func() bool { return !a.voiceSpeaking() })
	if s := said(dir); s != want {
		t.Fatalf("said %q", s)
	}
}

func TestAnnounceLimits(t *testing.T) {
	a := &App{}
	now := time.Now()
	one := tools.Announcement{Say: "One."}
	if err := a.announceAllowed(one, now); err != nil {
		t.Fatal(err)
	}
	if a.announceAllowed(one, now.Add(time.Second)) == nil {
		t.Error("the same announcement twice in a row")
	}
	if err := a.announceAllowed(one, now.Add(announceRepeat+time.Second)); err != nil {
		t.Errorf("a later repeat: %v", err)
	}
	later := now.Add(time.Hour)
	for i := range announceLimit {
		if err := a.announceAllowed(tools.Announcement{Say: string(rune('a' + i))}, later); err != nil {
			t.Fatal(err)
		}
	}
	if a.announceAllowed(tools.Announcement{Say: "more"}, later) == nil {
		t.Error("no limit")
	}
	if a.announceAllowed(tools.Announcement{Say: "more"}, later.Add(2*announceWindow)) != nil {
		t.Error("the limit does not lift")
	}
}

func TestAnnounceNeedsWords(t *testing.T) {
	a, _ := fakeCues(t, "")
	if a.Announce(tools.Announcement{Say: "```\ncode\n```"}) == nil {
		t.Error("code only should be refused")
	}
}
