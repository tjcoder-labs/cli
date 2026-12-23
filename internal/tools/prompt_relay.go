package tools

import "context"

// relayPrompter is the Prompter handed to a delegated specialist.
//
// A specialist runs in the background while the coordinator's own turn
// is still live, so it must never mount a question card: runPrompt
// blocks on the UI goroutine, liveCardView hides the card behind an
// open side panel, and two cards would fight over focus. Instead every
// prompt is refused with ErrPromptDeferred. ask_user turns that into a
// NEEDS-USER result carrying the question back to the coordinator,
// which answers it itself when it can and relays it to the user when it
// cannot.
//
// Sudo, update and secret prompts are deferred the same way: a
// specialist must not be able to approve a privileged action on the
// user's behalf while the user is not looking.
type relayPrompter struct{}

// NewRelayPrompter returns a Prompter that defers every prompt to the
// coordinator instead of drawing a card. Tools that receive it report a
// NEEDS-USER outcome rather than blocking.
func NewRelayPrompter() Prompter { return relayPrompter{} }

// Ask always defers; it never blocks and never touches the UI.
func (relayPrompter) Ask(context.Context, PromptRequest) (PromptAnswer, error) {
	return PromptAnswer{}, ErrPromptDeferred
}

// AskSecret defers: a specialist must never capture a secret the user
// has not been asked for.
func (relayPrompter) AskSecret(context.Context, string, string) ([]byte, error) {
	return nil, ErrPromptDeferred
}

// Record is a no-op: the specialist's activity already reaches the
// user through the coordinator's delegation transcript.
func (relayPrompter) Record(string) {}
