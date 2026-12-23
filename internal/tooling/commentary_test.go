package tooling

import "testing"

func TestSeparateCommentaryStartsParagraphAfterTools(t *testing.T) {
	say := func(s string) Event { return Event{Type: EventCommentary, Text: s} }
	tool := Event{Type: EventToolStart, ToolName: "run_command"}
	for name, tc := range map[string]struct {
		in   []Event
		want string
	}{
		"between steps":        {[]Event{say("Sudo denied"), say("."), tool, tool, say("No Go"), say(" here.")}, "Sudo denied.\n\nNo Go here."},
		"tool first":           {[]Event{tool, say("Done.")}, "Done."},
		"no tools":             {[]Event{say("One"), say(" two.")}, "One two."},
		"model's own newlines": {[]Event{say("One."), tool, say("\n\nTwo.")}, "One.\n\nTwo."},
		"blank chunk waits":    {[]Event{say("One."), tool, say("\n"), say("Two.")}, "One.\n\n\nTwo."},
	} {
		got := ""
		sink := separateCommentary(func(ev Event) {
			if ev.Type == EventCommentary {
				got += ev.Text
			}
		})
		for _, ev := range tc.in {
			sink(ev)
		}
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", name, got, tc.want)
		}
	}
	if separateCommentary(nil) != nil {
		t.Error("a nil sink should stay nil")
	}
}
