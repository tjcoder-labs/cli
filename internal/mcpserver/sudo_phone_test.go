package mcpserver

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/tools"
)

func b64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// phoneSeal does what SudoSeal.kt does: check the signature over what is
// shown, then encrypt.
func phoneSeal(t *testing.T, q sudoQuestion, password string) (*sudoSealed, bool) {
	t.Helper()
	needs := "0"
	if q.NeedsPassword {
		needs = "1"
	}
	digest := sha256.Sum256(sudoTranscript([]byte(q.ID), b64(t, q.Key), []byte(q.Command), []byte(q.Dir), []byte(q.User), []byte(q.Computer), []byte(needs)))
	raw := b64(t, q.Identity)
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if !ecdsa.VerifyASN1(pub, digest[:], b64(t, q.Signature)) {
		return nil, false
	}
	mine, _ := ecdh.P256().GenerateKey(rand.Reader)
	theirs, err := ecdh.P256().NewPublicKey(b64(t, q.Key))
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := mine.ECDH(theirs)
	key, _ := hkdf.Key(sha256.New, shared, digest[:], sudoSealVersion+" password", 32)
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	plain := make([]byte, sudoPlainSize)
	binary.BigEndian.PutUint16(plain, uint16(len(password)))
	copy(plain[2:], password)
	nonce := make([]byte, 12)
	rand.Read(nonce)
	return &sudoSealed{
		Key:  base64.StdEncoding.EncodeToString(mine.PublicKey().Bytes()),
		Data: base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, plain, digest[:])),
	}, true
}

func phoneRelay(t *testing.T, answer func(sudoQuestion) (int, any)) (*phoneAsker, chan string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var q sudoQuestion
	deleted := make(chan string, 4)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /s/sudo", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			t.Error("wrong auth")
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
		}
		w.WriteHeader(201)
		fmt.Fprint(w, `{"id":"ask-1"}`)
	})
	mux.HandleFunc("GET /s/sudo/ask-1", func(w http.ResponseWriter, r *http.Request) {
		code, body := answer(q)
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(body)
	})
	mux.HandleFunc("POST /s/sudo/ask-1/closed", func(w http.ResponseWriter, r *http.Request) {
		var how sudoSettled
		json.NewDecoder(r.Body).Decode(&how)
		deleted <- how.Outcome
		w.WriteHeader(204)
	})
	mux.HandleFunc("DELETE /s/sudo/ask-1", func(w http.ResponseWriter, r *http.Request) { deleted <- "ask-1"; w.WriteHeader(204) })
	ts := httptest.NewTLSServer(mux)
	t.Cleanup(ts.Close)
	return &phoneAsker{relay: &Relay{BaseURL: ts.URL, Client: ts.Client()}, path: "/s", token: "tok"}, deleted
}

var question = tools.SudoAsk{Command: "sudo id", Dir: "/tmp/ä", User: "tj", NeedsPassword: true}

func TestPhoneSudoRoundtrip(t *testing.T) {
	var seen string
	p, _ := phoneRelay(t, func(q sudoQuestion) (int, any) {
		s, ok := phoneSeal(t, q, "hunter2 ß")
		if !ok {
			t.Error("bad signature")
		}
		b, _ := json.Marshal(s)
		seen = string(b)
		return 200, map[string]any{"status": "approved", "sealed": s}
	})
	r := p.AskSudo(context.Background(), question)
	if r.Verdict != tools.SudoAllowed || string(r.Password) != "hunter2 ß" {
		t.Fatalf("got %v %q", r.Verdict, r.Password)
	}
	if strings.Contains(seen, "hunter2") {
		t.Fatal("the relay can read the password")
	}
	if a, b := p.KeyCode(), p.KeyCode(); a == "" || a != b {
		t.Fatalf("the computer's key must stay: %q %q", a, b)
	}
}

func TestPhoneSudoNoticesATamperingRelay(t *testing.T) {
	// Another command on the phone than the one that would run.
	p, _ := phoneRelay(t, func(q sudoQuestion) (int, any) {
		q.Command = "sudo ls"
		if _, ok := phoneSeal(t, q, "pw"); ok {
			t.Error("a changed command must not verify")
		}
		return 200, map[string]any{"status": "denied"}
	})
	if r := p.AskSudo(context.Background(), question); r.Verdict != tools.SudoRefused {
		t.Fatalf("got %v", r.Verdict)
	}
	// A password sealed for another question.
	var old *sudoSealed
	p, _ = phoneRelay(t, func(q sudoQuestion) (int, any) {
		if old == nil {
			old, _ = phoneSeal(t, q, "pw")
			return 200, map[string]any{"status": "denied"}
		}
		return 200, map[string]any{"status": "approved", "sealed": old}
	})
	p.AskSudo(context.Background(), question)
	if r := p.AskSudo(context.Background(), question); r.Verdict == tools.SudoAllowed {
		t.Fatal("a replayed answer must not approve")
	}
}

func TestPhoneSudoUnavailableAndWithdrawn(t *testing.T) {
	p, _ := phoneRelay(t, func(sudoQuestion) (int, any) { return 200, map[string]any{"status": "pending"} })
	p.path = "/older-server"
	if r := p.AskSudo(context.Background(), question); r.Verdict != tools.SudoUnavailable {
		t.Fatalf("got %v", r.Verdict)
	}
	p, deleted := phoneRelay(t, func(sudoQuestion) (int, any) {
		time.Sleep(5 * time.Millisecond)
		return 200, map[string]any{"status": "pending"}
	})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(60*time.Millisecond, cancel)
	if r := p.AskSudo(ctx, question); r.Verdict == tools.SudoAllowed {
		t.Fatal("not approved")
	}
	select {
	case <-deleted:
	case <-time.After(3 * time.Second):
		t.Fatal("the question must leave the phone")
	}
	// Answered here while the question is still on its way.
	p, deleted = phoneRelay(t, func(sudoQuestion) (int, any) { return 200, map[string]any{"status": "pending"} })
	gone, stop := context.WithCancel(context.Background())
	stop()
	p.AskSudo(gone, question)
	select {
	case <-deleted:
	case <-time.After(3 * time.Second):
		t.Fatal("a question sent at the last moment must leave the phone too")
	}
	// The phone is told how it was answered here.
	for allowed, want := range map[bool]string{true: "approved", false: "denied"} {
		p, deleted = phoneRelay(t, func(sudoQuestion) (int, any) { return 200, map[string]any{"status": "pending"} })
		here, answer := context.WithCancelCause(context.Background())
		answer(&tools.AnsweredElsewhere{Allowed: allowed})
		p.AskSudo(here, question)
		select {
		case got := <-deleted:
			if got != want {
				t.Fatalf("told %q, want %q", got, want)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("not told")
		}
	}
	long := question
	long.Command = "sudo echo " + strings.Repeat("x", sudoMaxCommand)
	if r := p.AskSudo(context.Background(), long); r.Verdict != tools.SudoUnavailable {
		t.Fatal("what cannot be shown in full is not asked there")
	}
}

func TestSudoGateMetaRefusesWhatWouldNotWait(t *testing.T) {
	gate := json.RawMessage(`{"tjcoder/sudoGate":true,"tjcoder/from":"Ergo"}`)
	for _, a := range []string{`{"command":"ls"}`, `{"command":"echo sudo"}`, `{"command":"sudo id","background":true}`} {
		if _, err := applyCallMeta(context.Background(), gate, "run_command", json.RawMessage(a)); err == nil {
			t.Errorf("%s must not run", a)
		}
	}
	if _, err := applyCallMeta(context.Background(), gate, "write_file", json.RawMessage(`{}`)); err == nil {
		t.Error("only run_command has the gate")
	}
	if _, err := applyCallMeta(context.Background(), gate, "run_command", json.RawMessage(`{"command":"sudo id"}`)); err != nil {
		t.Error(err)
	}
	for _, m := range []string{``, `null`, `"x"`, `{"progressToken":1}`} {
		if _, err := applyCallMeta(context.Background(), json.RawMessage(m), "run_command", json.RawMessage(`{"command":"ls"}`)); err != nil {
			t.Errorf("meta %q must change nothing: %v", m, err)
		}
	}
}
