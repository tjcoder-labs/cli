package tools

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePhone answers from a list; an empty list waits until it is withdrawn.
type fakePhone struct {
	mu        sync.Mutex
	replies   []SudoReply
	asks      []SudoAsk
	withdrawn int
	sent      [][]byte
}

func (p *fakePhone) KeyCode() string { return "AAAA BBBB CCCC" }
func (p *fakePhone) AskSudo(ctx context.Context, ask SudoAsk) SudoReply {
	p.mu.Lock()
	p.asks = append(p.asks, ask)
	if len(p.replies) > 0 {
		r := p.replies[0]
		p.replies = p.replies[1:]
		p.sent = append(p.sent, r.Password)
		p.mu.Unlock()
		return r
	}
	p.mu.Unlock()
	<-ctx.Done()
	p.mu.Lock()
	p.withdrawn++
	p.mu.Unlock()
	return SudoReply{Verdict: SudoUnanswered}
}

// waitingPrompter is a card nobody answers: it goes when it is withdrawn.
type waitingPrompter struct {
	fakePrompter
	cards     int
	withdrawn int
	cause     error
}

func (p *waitingPrompter) Ask(ctx context.Context, _ PromptRequest) (PromptAnswer, error) {
	p.cards++
	<-ctx.Done()
	p.withdrawn++
	p.cause = context.Cause(ctx)
	return PromptAnswer{Index: -1, Cancelled: true}, ctx.Err()
}

func phoneCtx(p *fakePhone) context.Context {
	return withSudoDir(WithSudoAsker(context.Background(), p), "/work")
}

func TestPhoneApprovesWithPassword(t *testing.T) {
	f := &fakeSudo{}
	withFakeSudo(t, f)
	pw := []byte("hunter2")
	phone := &fakePhone{replies: []SudoReply{{Verdict: SudoAllowed, Password: pw, Device: "moto g"}}}
	card := &waitingPrompter{}
	pol := &SudoPolicy{}
	g, err := authorizeSudo(phoneCtx(phone), "sudo id", ExecEnv{Prompter: card, Sudo: pol})
	if err != nil {
		t.Fatal(err)
	}
	if f.gotPassword != "hunter2" || !pol.TicketMayBeLive() {
		t.Fatalf("password not checked: %q", f.gotPassword)
	}
	if string(pw) != strings.Repeat("\x00", 7) {
		t.Fatal("password not zeroed")
	}
	if card.cards != 1 || card.withdrawn != 1 {
		t.Fatalf("the card must show and go: %+v", card)
	}
	var on *AnsweredElsewhere
	if !errors.As(card.cause, &on) || !on.Allowed || on.Device != "moto g" {
		t.Fatalf("the card must know who approved: %v", card.cause)
	}
	if last := card.recorded[len(card.recorded)-1]; last != "sudo allowed once on moto g: sudo id" {
		t.Fatalf("recorded %q", last)
	}
	if a := phone.asks[0]; a.Command != "sudo id" || a.Dir != "/work" || !a.NeedsPassword || a.User == "" {
		t.Fatalf("wrong question %+v", a)
	}
	if pol.SessionApproved() {
		t.Fatal("a phone allows one command, never the session")
	}
	before := f.invalidated
	g.Close()
	if f.invalidated != before+1 || pol.TicketMayBeLive() {
		t.Fatal("the ticket must go with the command")
	}
	for _, r := range card.recorded {
		if strings.Contains(r, "hunter2") {
			t.Fatal("password recorded")
		}
	}
}

func TestPhoneAskedAgainAfterWrongPassword(t *testing.T) {
	f := &fakeSudo{validateErr: errors.New("no")}
	withFakeSudo(t, f)
	bad := func() SudoReply { return SudoReply{Verdict: SudoAllowed, Password: []byte("x")} }
	phone := &fakePhone{replies: []SudoReply{bad(), bad(), bad(), bad()}}
	_, err := authorizeSudo(phoneCtx(phone), "sudo id", ExecEnv{Prompter: &waitingPrompter{}, Sudo: &SudoPolicy{}})
	if !errors.Is(err, errSudoDenied) || f.validated != 3 || len(phone.asks) != 3 {
		t.Fatalf("want 3 tries, got %d (%v)", f.validated, err)
	}
	if phone.asks[0].Retry || !phone.asks[1].Retry {
		t.Fatal("the phone must know that the password was wrong")
	}
	// The slot is free again.
	f.validateErr = nil
	phone.replies = []SudoReply{bad()}
	g, err := authorizeSudo(phoneCtx(phone), "sudo id", ExecEnv{Prompter: &waitingPrompter{}, Sudo: &SudoPolicy{}})
	if err != nil {
		t.Fatal(err)
	}
	g.Close()
}

func TestPhoneDenies(t *testing.T) {
	f := &fakeSudo{}
	withFakeSudo(t, f)
	card := &waitingPrompter{}
	_, err := authorizeSudo(phoneCtx(&fakePhone{replies: []SudoReply{{Verdict: SudoRefused}}}), "sudo id", ExecEnv{Prompter: card, Sudo: &SudoPolicy{}})
	if !errors.Is(err, errSudoDenied) || f.validated != 0 || card.withdrawn != 1 {
		t.Fatalf("got %v, %+v", err, card)
	}
	var on *AnsweredElsewhere
	if !errors.As(card.cause, &on) || on.Allowed || on.Device != "your phone" {
		t.Fatalf("the card must say that it was denied there: %v", card.cause)
	}
}

// Whatever is answered on the card must end exactly as without a phone.
func TestCardAnswersAsBeforeWhilePhoneIsAsked(t *testing.T) {
	cases := []struct {
		name    string
		answer  PromptAnswer
		secret  []byte
		allowed bool
		session bool
	}{
		{"once", PromptAnswer{Index: 0, Choice: "Allow once"}, []byte("pw"), true, false},
		{"session", PromptAnswer{Index: 1, Choice: "Allow sudo for this session"}, []byte("pw"), true, true},
		{"deny", PromptAnswer{Index: 2, Choice: "Deny"}, nil, false, false},
		{"esc", PromptAnswer{Index: -1, Cancelled: true}, nil, false, false},
		{"password cancelled", PromptAnswer{Index: 0, Choice: "Allow once"}, nil, false, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			run := func(ctx context.Context) (*fakePrompter, *fakeSudo, *SudoPolicy, string, error) {
				f := &fakeSudo{}
				withFakeSudo(t, f)
				p, pol := &fakePrompter{answers: []PromptAnswer{c.answer}, secret: c.secret}, &SudoPolicy{}
				g, err := authorizeSudo(ctx, "sudo id", ExecEnv{Prompter: p, Sudo: pol})
				note := ""
				if g != nil {
					note = g.Note
					g.Close()
				}
				return p, f, pol, note, err
			}
			p0, f0, pol0, note0, err0 := run(context.Background())
			phone := &fakePhone{}
			p1, f1, pol1, note1, err1 := run(phoneCtx(phone))
			if (err1 == nil) != c.allowed || (err0 == nil) != c.allowed || (err0 != nil && err0.Error() != err1.Error()) {
				t.Fatalf("errors differ: %v / %v", err0, err1)
			}
			if note0 != note1 || pol1.SessionApproved() != c.session || pol0.SessionApproved() != c.session || pol0.TicketMayBeLive() != pol1.TicketMayBeLive() {
				t.Fatalf("outcome differs: %q %q", note0, note1)
			}
			if f0.validated != f1.validated || f0.invalidated != f1.invalidated || p0.secrets != p1.secrets {
				t.Fatalf("sudo used differently: %+v / %+v", f0, f1)
			}
			if p1.asked[0].Detail != p0.asked[0].Detail || p1.asked[0].Question != p0.asked[0].Question || len(p1.asked[0].Options) != 3 {
				t.Fatal("the card changed")
			}
			if phone.withdrawn != 1 {
				t.Fatal("the phone must stop asking")
			}
		})
	}
}

func TestNoPhoneLeavesTheCardWaiting(t *testing.T) {
	withFakeSudo(t, &fakeSudo{cached: true})
	card := &slowPrompter{after: 30 * time.Millisecond, answer: PromptAnswer{Index: 0, Choice: "Allow once"}}
	g, err := authorizeSudo(phoneCtx(&fakePhone{replies: []SudoReply{{Verdict: SudoUnavailable}}}), "sudo id", ExecEnv{Prompter: card, Sudo: &SudoPolicy{}})
	if err != nil {
		t.Fatal(err)
	}
	g.Close()
}

type slowPrompter struct {
	fakePrompter
	after  time.Duration
	answer PromptAnswer
}

func (p *slowPrompter) Ask(ctx context.Context, _ PromptRequest) (PromptAnswer, error) {
	select {
	case <-time.After(p.after):
		return p.answer, nil
	case <-ctx.Done():
		return PromptAnswer{Index: -1, Cancelled: true}, ctx.Err()
	}
}

func TestSessionApprovalSkipsThePhoneUnlessAsked(t *testing.T) {
	f := &fakeSudo{cached: true}
	withFakeSudo(t, f)
	yes := true
	pol := &SudoPolicy{}
	pol.set(&yes, nil)
	phone := &fakePhone{}
	p := &fakePrompter{}
	g, err := authorizeSudo(phoneCtx(phone), "sudo id", ExecEnv{Prompter: p, Sudo: pol})
	if err != nil || len(phone.asks) != 0 || len(p.asked) != 0 {
		t.Fatalf("session approval must not ask: %v", err)
	}
	g.Close()
	// A caller that asked for no approval of its own relies on this one.
	p.answers = []PromptAnswer{{Index: 2, Choice: "Deny"}}
	_, err = authorizeSudo(WithSudoAlwaysAsk(phoneCtx(phone)), "sudo id", ExecEnv{Prompter: p, Sudo: pol})
	if !errors.Is(err, errSudoDenied) || len(p.asked) != 1 {
		t.Fatalf("must ask and obey: %v", err)
	}
	if !pol.SessionApproved() {
		t.Fatal("the session approval itself stays")
	}
}

func TestHeadlessPhone(t *testing.T) {
	f := &fakeSudo{}
	withFakeSudo(t, f)
	env := ExecEnv{Sudo: &SudoPolicy{}}
	g, err := authorizeSudo(phoneCtx(&fakePhone{replies: []SudoReply{{Verdict: SudoAllowed, Password: []byte("pw")}}}), "sudo id", env)
	if err != nil {
		t.Fatal(err)
	}
	g.Close()
	for _, v := range []SudoReply{{Verdict: SudoUnavailable}, {Verdict: SudoUnanswered}, {Verdict: SudoRefused}, {Verdict: SudoAllowed}} {
		if _, err := authorizeSudo(phoneCtx(&fakePhone{replies: []SudoReply{v}}), "sudo id", env); !errors.Is(err, errSudoDenied) {
			t.Fatalf("%+v must deny, got %v", v, err)
		}
	}
}
