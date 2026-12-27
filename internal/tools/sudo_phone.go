package tools

import (
	"context"
	"errors"
	"fmt"
	"os/user"
	"time"
)

// Sudo approval on the owner's phone
//
// A command that arrives through an MCP tunnel may be approved in the
// owner's phone app as well as on this computer. The same card as always is
// shown here, the phone is asked at the same time, and whoever answers first
// decides. Without a SudoAsker on the context (everything typed here, stdio,
// SSH workspaces, headless without --phone-sudo) none of this runs and
// authorizeSudo is exactly what it was.
//
// A password typed on the phone is encrypted there for this computer
// (internal/mcpserver/sudo_phone.go), checked with `sudo -S -v` like one
// typed here, and zeroed. A phone can only allow one command at a time, and
// the ticket it primed is dropped when that command ends.

// SudoAsk is what the phone shows.
type SudoAsk struct {
	Command       string
	Dir           string
	User          string
	NeedsPassword bool
	// Retry is set when the last password was wrong.
	Retry bool
}

type SudoVerdict int

const (
	// SudoUnavailable: no phone could be asked.
	SudoUnavailable SudoVerdict = iota
	// SudoUnanswered: the phone was asked and nobody answered in time.
	SudoUnanswered
	SudoAllowed
	SudoRefused
)

// SudoReply is the phone's answer. Password is the caller's to zero, and nil
// when none came with the approval.
type SudoReply struct {
	Verdict  SudoVerdict
	Password []byte
	// Device is what the phone that answered is called, if known.
	Device string
}

func (r SudoReply) where() string {
	if r.Device != "" {
		return r.Device
	}
	return "your phone"
}

// AnsweredElsewhere is the cancel cause of a card whose question was answered
// on another device. The card then says so instead of "cancelled".
type AnsweredElsewhere struct {
	Allowed bool
	Device  string
}

func (e *AnsweredElsewhere) Error() string {
	if e.Allowed {
		return "approved on " + e.Device
	}
	return "denied on " + e.Device
}

// SudoAsker asks the owner's phone. AskSudo blocks until there is an answer,
// it gives up, or ctx ends; it then withdraws the question from the phone.
// A cancel cause of AnsweredElsewhere says how it was answered here.
type SudoAsker interface {
	AskSudo(ctx context.Context, ask SudoAsk) SudoReply
	// KeyCode identifies this computer's key, to compare with the phone.
	KeyCode() string
}

type sudoAskerKey struct{}
type sudoAlwaysAskKey struct{}
type sudoDirKey struct{}

// WithSudoAsker lets sudo commands run on ctx be approved on the phone too.
func WithSudoAsker(ctx context.Context, a SudoAsker) context.Context {
	return context.WithValue(ctx, sudoAskerKey{}, a)
}

// WithSudoAlwaysAsk makes the gate ask even if sudo was allowed for the whole
// session: the caller relies on this one approval.
func WithSudoAlwaysAsk(ctx context.Context) context.Context {
	return context.WithValue(ctx, sudoAlwaysAskKey{}, true)
}

func withSudoDir(ctx context.Context, dir string) context.Context {
	return context.WithValue(ctx, sudoDirKey{}, dir)
}

func sudoAskerFrom(ctx context.Context) SudoAsker {
	a, _ := ctx.Value(sudoAskerKey{}).(SudoAsker)
	return a
}

// passwordless is implemented by backends that can tell a NOPASSWD rule from
// a ticket that happens to be live.
type passwordless interface {
	Passwordless(ctx context.Context) bool
}

// Passwordless ignores (and keeps) a live ticket: an approval from the phone
// must not ride on a password somebody typed in this terminal.
func (s execSudo) Passwordless(ctx context.Context) bool {
	p, err := s.Path()
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return sudoCheck(ctx, p, "-k", "-n", "-v") == nil
}

func sudoNeedsPassword(ctx context.Context) bool {
	if p, ok := sudoOps.(passwordless); ok {
		return !p.Passwordless(ctx)
	}
	return !sudoOps.Cached(ctx)
}

const phonePasswordTries = 3

// phoneSudoSlot keeps phone-approved commands one at a time, so the end of
// one cannot drop the ticket of another.
var phoneSudoSlot = make(chan struct{}, 1)

// answeredPrompter hands authorizeSudo an answer the user already gave on
// the card; everything after it (the password card, the records) is live.
type answeredPrompter struct {
	Prompter
	answer *PromptAnswer
}

func (p *answeredPrompter) Ask(ctx context.Context, req PromptRequest) (PromptAnswer, error) {
	if p.answer != nil {
		a := *p.answer
		p.answer = nil
		return a, nil
	}
	return p.Prompter.Ask(ctx, req)
}

type localSudoAnswer struct {
	ans PromptAnswer
	err error
}

// authorizeSudoWithPhone runs the gate with the card and the phone side by
// side. real is the sudo binary.
func authorizeSudoWithPhone(ctx context.Context, command string, env ExecEnv, real string, asker SudoAsker) (*sudoGrant, error) {
	plain := WithSudoAsker(ctx, nil)
	policy := env.Sudo
	if policy == nil {
		policy = &SudoPolicy{}
		env.Sudo = policy
	}
	always, _ := ctx.Value(sudoAlwaysAskKey{}).(bool)
	if env.Prompter == nil && policy.AllowNonInteractive && !always {
		return authorizeSudo(plain, command, env)
	}
	if env.Prompter != nil && policy.SessionApproved() && !always {
		// Nothing to ask. A ticket that ran out is renewed here, as before.
		return authorizeSudo(plain, command, env)
	}

	who := "you"
	if u, err := user.Current(); err == nil {
		who = u.Username
	}
	dir, _ := ctx.Value(sudoDirKey{}).(string)
	ask := SudoAsk{Command: command, Dir: dir, User: who, NeedsPassword: sudoNeedsPassword(ctx)}

	for try := 1; ; try++ {
		local, reply, err := askBoth(ctx, command, env.Prompter, asker, ask)
		if err != nil {
			return nil, err
		}
		if local != nil {
			// Answered at this computer: the gate goes on as it always did.
			env.Prompter = &answeredPrompter{Prompter: env.Prompter, answer: local}
			if !always {
				return authorizeSudo(plain, command, env)
			}
			// Asked although the session was approved, so the answer counts
			// and not the session. What the card allows is still kept.
			own := &SudoPolicy{}
			env.Sudo = own
			g, err := authorizeSudo(plain, command, env)
			if own.SessionApproved() {
				t := true
				policy.set(&t, nil)
			}
			if own.TicketMayBeLive() {
				t := true
				policy.set(nil, &t)
			}
			return g, err
		}
		switch reply.Verdict {
		case SudoRefused:
			recordSudo(env, "sudo denied on "+reply.where()+": "+command)
			return nil, fmt.Errorf("%w: the user denied sudo for this command", errSudoDenied)
		case SudoUnanswered:
			return nil, fmt.Errorf("%w: nobody approved it in time, on the phone or at the computer. Nothing was run", errSudoDenied)
		case SudoUnavailable:
			if env.Prompter == nil {
				return nil, fmt.Errorf("%w: no phone with Ergo Sentinel is connected to approve it. Nothing was run", errSudoDenied)
			}
			return nil, fmt.Errorf("%w: nobody approved it in time. Nothing was run", errSudoDenied)
		}

		if !ask.NeedsPassword {
			zero(reply.Password)
			return phoneGrant(ctx, command, env, policy, real, nil, reply.where())
		}
		if len(reply.Password) == 0 {
			// An app that cannot send one yet. The password card is here.
			if env.Prompter == nil {
				return nil, fmt.Errorf("%w: the phone approved it without a password. Update Ergo Sentinel to type it there", errSudoDenied)
			}
			env.Prompter = &answeredPrompter{Prompter: env.Prompter, answer: &PromptAnswer{Index: 0, Choice: sudoOptions[0]}}
			env.Sudo = &SudoPolicy{}
			g, err := authorizeSudo(plain, command, env)
			if env.Sudo.TicketMayBeLive() {
				t := true
				policy.set(nil, &t)
			}
			return g, err
		}
		g, err := phoneGrant(ctx, command, env, policy, real, reply.Password, reply.where())
		if !errors.Is(err, errPhonePassword) {
			return g, err
		}
		if try >= phonePasswordTries {
			recordSudo(env, "sudo authentication failed: "+command)
			return nil, fmt.Errorf("%w: sudo authentication failed", errSudoDenied)
		}
		ask.Retry = true
	}
}

// askBoth shows the card and asks the phone, and returns the first answer:
// local when it came from the card, reply when it came from the phone. The
// other one is withdrawn. A "no" that arrives at the same moment wins.
func askBoth(ctx context.Context, command string, p Prompter, asker SudoAsker, ask SudoAsk) (*PromptAnswer, SudoReply, error) {
	phoneCtx, stopPhone := context.WithCancelCause(ctx)
	defer stopPhone(nil)
	phone := make(chan SudoReply, 1)
	go func() { phone <- asker.AskSudo(phoneCtx, ask) }()
	if p == nil {
		r := <-phone
		if err := ctx.Err(); err != nil && r.Verdict != SudoAllowed && r.Verdict != SudoRefused {
			return nil, r, err
		}
		return nil, r, nil
	}
	if ask.Retry {
		p.Record("That password was not right. Asking again.")
	} else if code := asker.KeyCode(); code != "" {
		p.Record("Also asking on your phone. This computer's key: " + code)
	}

	cardCtx, stopCard := context.WithCancelCause(ctx)
	defer stopCard(nil)
	card := make(chan localSudoAnswer, 1)
	go func() {
		ans, err := p.Ask(cardCtx, sudoCard(command))
		card <- localSudoAnswer{ans, err}
	}()

	select {
	case l := <-card:
		// With what was said here, for the phone to show.
		var said error
		if l.err == nil {
			said = &AnsweredElsewhere{Allowed: allowsSudo(l.ans)}
		}
		stopPhone(said)
		zero((<-phone).Password)
		if l.err != nil {
			return nil, SudoReply{}, l.err
		}
		return &l.ans, SudoReply{}, nil
	case r := <-phone:
		if r.Verdict == SudoAllowed || r.Verdict == SudoRefused {
			stopCard(&AnsweredElsewhere{Allowed: r.Verdict == SudoAllowed, Device: r.where()})
			if l := <-card; r.Verdict == SudoAllowed && l.err == nil && !allowsSudo(l.ans) {
				zero(r.Password)
				return &l.ans, SudoReply{}, nil
			}
			return nil, r, nil
		}
		// No phone, or nobody there: the card alone, as it always was.
		l := <-card
		if l.err != nil {
			return nil, SudoReply{}, l.err
		}
		return &l.ans, SudoReply{}, nil
	}
}

func allowsSudo(a PromptAnswer) bool {
	return !a.Cancelled && (a.Index == 0 || a.Index == 1) && a.Choice == sudoOptions[a.Index]
}

var errPhonePassword = errors.New("the password from the phone was rejected")

// phoneGrant primes sudo with password (nil when none is needed) and returns
// a grant for one command. password is zeroed.
func phoneGrant(ctx context.Context, command string, env ExecEnv, policy *SudoPolicy, real string, password []byte, where string) (*sudoGrant, error) {
	defer zero(password)
	select {
	case phoneSudoSlot <- struct{}{}:
	case <-ctx.Done():
		return nil, fmt.Errorf("%w: another administrator command is still running", errSudoDenied)
	}
	release := func() { <-phoneSudoSlot }
	if password != nil {
		// A live ticket would make `sudo -v` accept anything.
		sudoOps.Invalidate(ctx)
		if err := sudoOps.Validate(ctx, password); err != nil {
			release()
			return nil, errPhonePassword
		}
		t := true
		policy.set(nil, &t)
	}
	drop := func() {
		if password != nil {
			sudoOps.Invalidate(context.Background())
			f := false
			policy.set(nil, &f)
		}
		release()
	}
	g, err := newSudoShim(real)
	if err != nil {
		drop()
		return nil, err
	}
	recordSudo(env, "sudo allowed once on "+where+": "+command)
	g.Note = "[sudo: allowed once by the user]"
	inner := g.cleanup
	g.cleanup = func() {
		inner()
		drop()
	}
	return g, nil
}

func recordSudo(env ExecEnv, text string) {
	if env.Prompter != nil {
		env.Prompter.Record(text)
	}
}
