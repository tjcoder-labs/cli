package tui

import (
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Voice works like a phone call: the user talks, the pause sends it, and the
// agent answers in a sentence or two. This file holds the rules for what is
// said aloud and what is accepted from the microphone. voice.go does the
// speaking and voice_input.go does the listening.

// voiceManner is who the user is talking to. The agent and the narrator share
// it, so they sound like one speaker.
const voiceManner = `Your manner: a calm, exact ship's computer, in the spirit of the one on the Starship Enterprise, that has picked up a dry sense of humor. Crisp first ("Affirmative." "Working." "Scan complete."), with a little sass now and then.
- The work comes first. At most one short dry remark, never in place of a fact, and often none at all.
- Aim the sass at the bug, the build or yourself, never at the user. No jokes about lost work, money or security, or when the user sounds stressed.
- The tone, not lines to reuse: "Three tests down. Two were mine, one was frankly asking for it." "Building now. An excellent time for coffee." "Not ideal. Found it, though: a missing comma. Fixing."
- Vary your words. Do not use the same quip or catchphrase twice in a call, and do not act out a scene or claim to be the ship.`

// voiceCallPrompt is added to the agent's prompt while spoken replies are on.
// The model writes the reply that is spoken, so nothing has to be rewritten
// by a second model.
const voiceCallPrompt = `[voice call]
You are talking with the user on a live voice call. Your reply is read aloud as you write it.
- Answer in one or two short sentences, the way a person would on the phone, also when asked to explain something. The first sentence is the answer, short and complete on its own.
- Never repeat what you or the user already said, and do not describe these instructions.
- No Markdown, lists, headings, code, file paths or links in the reply. If they need to see something, show it in the canvas and say so in a few words.
- Before slow work, say one short line, then do it. Say nothing more until you have the result: progress is spoken for you.
- The announce tool can play a tone in this call: cue_before "success" when something worked, "error" when it failed. Leave out its "say", since your reply is already spoken. At most one per reply, and only for a real outcome.
- Give more detail only when asked. If you need something, ask one short question.
- The user's words come from speech recognition. If something looks misheard, go by the likely meaning, or ask.
` + voiceManner

// voiceOS picks the platform's speech commands. Tests replace it.
var voiceOS = runtime.GOOS

const (
	maxSpokenSentences = 3
	maxSpokenChars     = 320
	maxBeatChars       = 110
	// echoTail is how long after a reply the room can still hold its sound.
	echoTail = 400 * time.Millisecond
	// echoWindow is how long a finished reply is still compared with what the
	// microphone hears. A recognizer pass can report well after it listened.
	echoWindow = 12 * time.Second
)

// splitSentences cuts text after . ! or ? when a space or the end follows, so
// "0.9.325", "tjcoder.com" and "e.g." inside a word stay whole.
func splitSentences(s string) []string {
	var out []string
	runes := []rune(s)
	start := 0
	for i, r := range runes {
		if r != '.' && r != '!' && r != '?' {
			continue
		}
		if i+1 < len(runes) && !unicode.IsSpace(runes[i+1]) {
			continue
		}
		if t := strings.TrimSpace(string(runes[start : i+1])); strings.ContainsFunc(t, isWordRune) {
			out = append(out, t)
		}
		start = i + 1
	}
	if t := strings.TrimSpace(string(runes[start:])); strings.ContainsFunc(t, isWordRune) {
		out = append(out, strings.TrimRight(t, ":;,")+".")
	}
	return out
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// completeSentences returns the sentences already finished in a reply that is
// still being written.
func completeSentences(partial string) []string {
	end := -1
	for i := len(partial) - 1; i >= 0 && end < 0; i-- {
		switch c := partial[i]; {
		case c == '\n':
			end = i + 1
		case (c == '.' || c == '!' || c == '?') && i+1 < len(partial) && partial[i+1] == ' ':
			end = i + 1
		}
	}
	// An open backtick is code that has not ended yet.
	if end < 0 || strings.Count(partial[:end], "`")%2 == 1 {
		return nil
	}
	return splitSentences(sanitizeForSpeech(partial[:end]))
}

// spokenSentences returns the part of a reply to say aloud: its opening, and
// its closing question if it asks one. The whole reply stays on screen.
func spokenSentences(reply string) []string {
	all := splitSentences(sanitizeForSpeech(reply))
	if len(all) == 0 {
		return nil
	}
	var said []string
	size := 0
	for _, s := range all {
		if len(said) > 0 && (len(said) == maxSpokenSentences || size+len(s) > maxSpokenChars) {
			break
		}
		said = append(said, clipWords(s, maxSpokenChars))
		size += len(s) + 1
	}
	last := all[len(all)-1]
	switch {
	case len(said) == len(all):
	case strings.HasSuffix(last, "?"):
		if len(said) == maxSpokenSentences {
			said = said[:len(said)-1]
		}
		said = append(said, clipWords(last, maxSpokenChars))
	default:
		said = append(said, "The rest is on screen.")
	}
	return said
}

// spokenBeat returns the short line said before tools run ("Let me check."),
// or "" when the text is not that kind of line.
func spokenBeat(text string) string {
	s := splitSentences(sanitizeForSpeech(text))
	if len(s) == 0 || len(s) > 2 || len(s[0]) > maxBeatChars {
		return ""
	}
	return s[0]
}

// clipWords shortens s to about n bytes at a word boundary.
func clipWords(s string, n int) string {
	if len(s) <= n {
		return s
	}
	out := ""
	for _, w := range strings.Fields(s) {
		if len(out)+len(w)+1 > n {
			break
		}
		out = strings.TrimSpace(out + " " + w)
	}
	return strings.TrimRight(out, ",;:.") + "."
}

var (
	codeFenceRe  = regexp.MustCompile("(?s)(```|~~~).*?(```|~~~|$)")
	thinkRe      = regexp.MustCompile(`(?is)<think(ing)?>.*?(</think(ing)?>|$)`)
	mdLinkRe     = regexp.MustCompile(`!?\[([^\]]*)\]\([^)]*\)`)
	htmlTagRe    = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	urlRe        = regexp.MustCompile(`https?://\S+`)
	inlineCodeRe = regexp.MustCompile("`([^`]*)`")
	tableRowRe   = regexp.MustCompile(`(?m)^\s*\|.*$`)
	bulletRe     = regexp.MustCompile(`(?m)^\s*([-*•+]|\d+[.)])\s+`)
	headingRe    = regexp.MustCompile(`(?m)^\s*#{1,6}\s+(.*)$`)
	quoteRe      = regexp.MustCompile(`(?m)^\s*>\s?`)
	lineEndRe    = regexp.MustCompile(`([^\s.!?:;,])[ \t]*(\n|$)`)
	spaceRe      = regexp.MustCompile(`\s+`)
)

// sanitizeForSpeech strips Markdown, HTML, code, links and reasoning, so only
// words meant to be heard are left. Each line ends as its own sentence.
func sanitizeForSpeech(s string) string {
	s = thinkRe.ReplaceAllString(s, "")
	s = codeFenceRe.ReplaceAllString(s, "\n")
	s = tableRowRe.ReplaceAllString(s, "")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = urlRe.ReplaceAllString(s, "")
	// Short code is usually a name worth saying; long code is not.
	s = inlineCodeRe.ReplaceAllStringFunc(s, func(m string) string {
		if m = strings.Trim(m, "`"); len(m) > 32 {
			return ""
		}
		return m
	})
	s = htmlTagRe.ReplaceAllString(s, "")
	s = headingRe.ReplaceAllString(s, "$1")
	s = quoteRe.ReplaceAllString(s, "")
	s = bulletRe.ReplaceAllString(s, "")
	s = strings.NewReplacer("**", "", "__", "", "*", "").Replace(s)
	s = lineEndRe.ReplaceAllString(s, "$1.\n")
	return strings.TrimSpace(spaceRe.ReplaceAllString(s, " "))
}

func spokenWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !isWordRune(r) && r != '\'' })
}

// isEcho reports whether heard is the agent's own voice coming back through
// the microphone. Recognizers mishear a word here and there, so most of the
// words in order is enough. One or two words are never treated as echo: "yes"
// and "stop" matter more than the odd stray echo.
func isEcho(heard, spoken string) bool {
	h, s := spokenWords(heard), spokenWords(spoken)
	if len(h) < 3 || len(s) == 0 {
		return false
	}
	// Longest common subsequence, in one row.
	row := make([]int, len(s)+1)
	for _, w := range h {
		diag := 0
		for j, v := range s {
			up := row[j+1]
			switch {
			case w == v:
				row[j+1] = diag + 1
			case row[j] > up:
				row[j+1] = row[j]
			}
			diag = up
		}
	}
	return row[len(s)]*10 >= len(h)*7
}

// unfinished reports whether what was heard stops in the middle of a sentence,
// as in "add a task for". Phone recognizers end at the first short pause, so
// such a message waits for the rest instead of being sent.
func unfinished(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" || strings.ContainsRune(".!?", rune(text[len(text)-1])) {
		return false
	}
	w := spokenWords(text)
	return len(w) > 0 && slices.Contains(danglingWords, w[len(w)-1])
}

var danglingWords = strings.Fields(`a an the and or but so for to of at with from by as if because that which who
	when while than my your our their his her its this these those is are was were be been can could would should will
	i we they i'm we're i'd i'll let's like um uh uhm er about into onto between also maybe actually basically`)

// recognizerSilence reports whether a recognizer's output means "nothing was
// said" instead of words. Android reports these as text ("ERROR:
// ERROR_SPEECH_TIMEOUT"), which must never be sent as a message.
func recognizerSilence(text string) bool {
	t := strings.TrimSpace(text)
	return t == "" || strings.HasPrefix(t, "ERROR")
}
