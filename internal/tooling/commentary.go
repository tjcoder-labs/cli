package tooling

import (
	"strings"
	"sync"
)

// separateCommentary wraps onEvent so commentary from different steps of one
// turn does not run together. A model often says a sentence, calls a tool,
// then says another; each step's text streams with no newline of its own, so
// consumers used to show "Sudo denied.No Go here". The first commentary after
// a tool call now starts a new paragraph.
func separateCommentary(onEvent func(Event)) func(Event) {
	if onEvent == nil {
		return nil
	}
	var (
		mu    sync.Mutex
		spoke bool // commentary has been shown in this turn
		brk   bool // a tool ran since the last commentary
	)
	return func(ev Event) {
		mu.Lock()
		switch ev.Type {
		case EventToolStart:
			brk = brk || spoke
		case EventCommentary:
			if strings.TrimSpace(ev.Text) != "" {
				if brk {
					ev.Text = "\n\n" + strings.TrimLeft(ev.Text, "\n")
				}
				spoke, brk = true, false
			}
		}
		mu.Unlock()
		onEvent(ev)
	}
}
