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
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/tjcoder-labs/cli/internal/appdir"
	"github.com/tjcoder-labs/cli/internal/tools"
)

// Asking the owner's phone to approve sudo, over the tunnel's own relay.
//
// The relay passes the question and the answer on and can read neither the
// password nor change what it is for:
//
//   - Every question has a fresh P-256 key. The phone encrypts the password to
//     it (ECDH, HKDF-SHA256, AES-256-GCM), so only this process can read it,
//     and only until the question is over.
//   - The key and everything the phone shows (command, folder, user, computer)
//     are signed with this install's own key, which the phone remembers from
//     the first time. A relay that swapped the key or the command would fail
//     that check, and the encryption is bound to the same text.
//
// The format is shared with SudoSeal.kt in ergo-sentinel; change both.

const (
	sudoSealVersion  = "tjcoder-sudo-v1"
	sudoIdentityFile = "sudo-key.json"
	// sudoMaxCommand: longer ones could not be shown in full, so they are
	// asked on this computer only.
	sudoMaxCommand = 4000
	sudoPlainSize  = 256
)

// Tunables (overridden in tests).
var (
	sudoPhoneWait = 90 * time.Second
	// sudoRunMargin is kept free after the answer, for the command itself.
	sudoRunMargin  = 15 * time.Second
	sudoPollPause  = time.Second
	sudoPollErrors = 5
)

type sudoIdentity struct {
	Key string `json:"key"` // PKCS#8, base64
}

var sudoIdentityMu sync.Mutex

// loadSudoIdentity returns this install's signing key, made on first use and
// readable by its owner only.
func loadSudoIdentity() (*ecdsa.PrivateKey, error) {
	sudoIdentityMu.Lock()
	defer sudoIdentityMu.Unlock()
	var saved sudoIdentity
	err := appdir.ReadJSON(sudoIdentityFile, &saved)
	if err == nil {
		der, err := base64.StdEncoding.DecodeString(saved.Key)
		if err != nil {
			return nil, fmt.Errorf("read sudo key: %w", err)
		}
		k, err := x509.ParsePKCS8PrivateKey(der)
		if err != nil {
			return nil, fmt.Errorf("read sudo key: %w", err)
		}
		if ek, ok := k.(*ecdsa.PrivateKey); ok && ek.Curve == elliptic.P256() {
			return ek, nil
		}
		return nil, errors.New("read sudo key: not a P-256 key")
	}
	// Only a missing file gets a new key: replacing one that could not be
	// read would make the phone warn about a computer it knows.
	if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read sudo key: %w", err)
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return nil, err
	}
	return k, appdir.WriteJSON(sudoIdentityFile, sudoIdentity{Key: base64.StdEncoding.EncodeToString(der)})
}

// sudoKeyCode is what a person compares: "7F3A 19C2 B04E".
func sudoKeyCode(public []byte) string {
	sum := sha256.Sum256(public)
	h := strings.ToUpper(hex.EncodeToString(sum[:6]))
	return h[:4] + " " + h[4:8] + " " + h[8:]
}

// sudoTranscript is the exact text that is signed and that the password is
// bound to. Lengths first, so no field can run into the next.
func sudoTranscript(fields ...[]byte) []byte {
	var out []byte
	for _, f := range append([][]byte{[]byte(sudoSealVersion)}, fields...) {
		out = binary.BigEndian.AppendUint32(out, uint32(len(f)))
		out = append(out, f...)
	}
	return out
}

type sudoQuestion struct {
	ID            string `json:"id"`
	Command       string `json:"command"`
	Dir           string `json:"cwd"`
	User          string `json:"user"`
	Computer      string `json:"computer"`
	Device        string `json:"device"`
	From          string `json:"from,omitempty"`
	NeedsPassword bool   `json:"needsPassword"`
	Retry         bool   `json:"retry,omitempty"`
	Key           string `json:"key"`
	Identity      string `json:"identity"`
	Signature     string `json:"signature"`
	TimeoutMS     int64  `json:"timeoutMs"`
}

type sudoSealed struct {
	Key  string `json:"key"`
	Data string `json:"data"`
}

func newSudoQuestion(ask tools.SudoAsk, computer, from string, identity *ecdsa.PrivateKey) (*sudoQuestion, *ecdh.PrivateKey, []byte, error) {
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, nil, err
	}
	id := make([]byte, 16)
	if _, err := rand.Read(id); err != nil {
		return nil, nil, nil, err
	}
	idPub, err := identity.PublicKey.ECDH()
	if err != nil {
		return nil, nil, nil, err
	}
	q := &sudoQuestion{
		ID: hex.EncodeToString(id), Command: ask.Command, Dir: ask.Dir, User: ask.User, Computer: computer,
		Device: deviceID(), From: from, NeedsPassword: ask.NeedsPassword, Retry: ask.Retry,
		Key:      base64.StdEncoding.EncodeToString(priv.PublicKey().Bytes()),
		Identity: base64.StdEncoding.EncodeToString(idPub.Bytes()),
	}
	needs := "0"
	if q.NeedsPassword {
		needs = "1"
	}
	digest := sha256.Sum256(sudoTranscript([]byte(q.ID), priv.PublicKey().Bytes(), []byte(q.Command), []byte(q.Dir), []byte(q.User), []byte(q.Computer), []byte(needs)))
	sig, err := ecdsa.SignASN1(rand.Reader, identity, digest[:])
	if err != nil {
		return nil, nil, nil, err
	}
	q.Signature = base64.StdEncoding.EncodeToString(sig)
	return q, priv, digest[:], nil
}

// openSudoSeal decrypts the password that was sealed for one question.
func openSudoSeal(priv *ecdh.PrivateKey, digest []byte, s sudoSealed) ([]byte, error) {
	bad := errors.New("the answer from the phone could not be opened")
	raw, err := base64.StdEncoding.DecodeString(s.Key)
	if err != nil {
		return nil, bad
	}
	theirs, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, bad
	}
	shared, err := priv.ECDH(theirs)
	if err != nil {
		return nil, bad
	}
	key, err := hkdf.Key(sha256.New, shared, digest, sudoSealVersion+" password", 32)
	wipeBytes(shared)
	if err != nil {
		return nil, bad
	}
	defer wipeBytes(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, bad
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, bad
	}
	data, err := base64.StdEncoding.DecodeString(s.Data)
	if err != nil || len(data) != gcm.NonceSize()+sudoPlainSize+gcm.Overhead() {
		return nil, bad
	}
	plain, err := gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], digest)
	if err != nil {
		return nil, bad
	}
	defer wipeBytes(plain)
	n := int(binary.BigEndian.Uint16(plain))
	if n == 0 || n > sudoPlainSize-2 {
		return nil, bad
	}
	return append([]byte(nil), plain[2:2+n]...), nil
}

func wipeBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// phoneAsker asks over one tunnel session.
type phoneAsker struct {
	relay *Relay
	path  string
	token string
}

func (p *phoneAsker) KeyCode() string {
	k, err := loadSudoIdentity()
	if err != nil {
		return ""
	}
	pub, err := k.PublicKey.ECDH()
	if err != nil {
		return ""
	}
	return sudoKeyCode(pub.Bytes())
}

func (p *phoneAsker) AskSudo(ctx context.Context, ask tools.SudoAsk) tools.SudoReply {
	none := tools.SudoReply{Verdict: tools.SudoUnavailable}
	wait := sudoPhoneWait
	if dl, ok := ctx.Deadline(); ok {
		if left := time.Until(dl) - sudoRunMargin; left < wait {
			wait = left
		}
	}
	if wait < 10*time.Second && wait < sudoPhoneWait || len(ask.Command) > sudoMaxCommand {
		return none
	}
	identity, err := loadSudoIdentity()
	if err != nil {
		return none
	}
	from, _ := ctx.Value(callerNameKey{}).(string)
	q, priv, digest, err := newSudoQuestion(ask, SharedComputerName(), from, identity)
	if err != nil {
		return none
	}
	q.TimeoutMS = wait.Milliseconds()

	// Sent to its end even if it is answered here meanwhile: only then is
	// there an id to take it off the phone with.
	sent := make(chan string, 1)
	go func() { sent <- p.open(context.WithoutCancel(ctx), q) }()
	var path string
	select {
	case path = <-sent:
	case <-ctx.Done():
		how := settledHere(ctx)
		go func() { p.withdraw(context.WithoutCancel(ctx), <-sent, how) }()
		return none
	}
	if path == "" {
		return none // no phone, or a relay that does not know this yet
	}
	decided := false
	defer func() {
		if !decided {
			// Answered here, or nobody waits any more.
			go p.withdraw(context.WithoutCancel(ctx), path, settledHere(ctx))
		}
	}()

	until := time.Now().Add(wait)
	failures := 0
	for time.Now().Before(until) {
		c, cancel := context.WithTimeout(ctx, 35*time.Second)
		answer, err := p.poll(c, path)
		cancel()
		if ctx.Err() != nil {
			return tools.SudoReply{Verdict: tools.SudoUnanswered}
		}
		if err != nil {
			if failures++; failures >= sudoPollErrors || errors.Is(err, statusError(http.StatusNotFound)) || errors.Is(err, statusError(http.StatusUnauthorized)) {
				return none
			}
			select {
			case <-ctx.Done():
			case <-time.After(sudoPollPause):
			}
			continue
		}
		failures = 0
		switch answer.Status {
		case "approved":
			decided = true
			r := tools.SudoReply{Verdict: tools.SudoAllowed, Device: cleanComputerName(answer.Device)}
			if answer.Sealed != nil {
				pw, err := openSudoSeal(priv, digest, *answer.Sealed)
				if err != nil {
					// Not what this question asked for: that is no approval.
					return none
				}
				r.Password = pw
			}
			return r
		case "denied":
			decided = true
			return tools.SudoReply{Verdict: tools.SudoRefused, Device: cleanComputerName(answer.Device)}
		case "expired":
			decided = true
			return tools.SudoReply{Verdict: tools.SudoUnanswered}
		}
	}
	return tools.SudoReply{Verdict: tools.SudoUnanswered}
}

// open sends the question and returns the path of its answer, or "".
func (p *phoneAsker) open(ctx context.Context, q *sudoQuestion) string {
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	resp, err := p.relay.request(c, "POST", p.path+"/sudo", p.token, q)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var opened struct {
		ID string `json:"id"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&opened) != nil || opened.ID == "" || strings.ContainsAny(opened.ID, "/\\?#%") {
		return ""
	}
	return p.path + "/sudo/" + opened.ID
}

type sudoSettled struct {
	Outcome string `json:"outcome"`
	By      string `json:"by,omitempty"`
}

// settledHere is how the question ended on this computer.
func settledHere(ctx context.Context) sudoSettled {
	var here *tools.AnsweredElsewhere
	if !errors.As(context.Cause(ctx), &here) {
		return sudoSettled{Outcome: "expired"}
	}
	s := sudoSettled{Outcome: "denied", By: SharedComputerName()}
	if here.Allowed {
		s.Outcome = "approved"
	}
	return s
}

// withdraw takes the question off the phone, which shows how it ended.
func (p *phoneAsker) withdraw(ctx context.Context, path string, how sudoSettled) {
	if path == "" {
		return
	}
	c, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	v, err := p.relay.request(c, "POST", path+"/closed", p.token, how)
	if err != nil {
		// A relay from before 1.1.850.
		v, err = p.relay.request(c, "DELETE", path, p.token, nil)
	}
	if err == nil {
		v.Body.Close()
	}
}

type sudoAnswer struct {
	Status string      `json:"status"`
	Sealed *sudoSealed `json:"sealed"`
	Device string      `json:"device"`
}

func (p *phoneAsker) poll(ctx context.Context, path string) (*sudoAnswer, error) {
	resp, err := p.relay.request(ctx, "GET", path, p.token, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var a sudoAnswer
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8192)).Decode(&a); err != nil {
		return nil, err
	}
	return &a, nil
}

type callerNameKey struct{}

// callMeta is what the relay says about a call. The relay can only make the
// gate stricter with it, never skip it.
type callMeta struct {
	// SudoGate: the caller did not ask for an approval of its own, because
	// this command waits at the sudo gate. If it would not, it must not run.
	SudoGate bool   `json:"tjcoder/sudoGate"`
	From     string `json:"tjcoder/from"`
}

func applyCallMeta(ctx context.Context, meta json.RawMessage, tool string, args json.RawMessage) (context.Context, error) {
	var m callMeta
	if len(meta) > 0 {
		_ = json.Unmarshal(meta, &m) // anything else in there is not for us
	}
	if m.From != "" {
		ctx = context.WithValue(ctx, callerNameKey{}, cleanComputerName(m.From))
	}
	if !m.SudoGate {
		return ctx, nil
	}
	var a struct {
		Command    string `json:"command"`
		Background bool   `json:"background"`
	}
	if tool != "run_command" || json.Unmarshal(args, &a) != nil || a.Background || !tools.IsSudoCommand(a.Command) {
		return ctx, errors.New("this command would not wait for an approval on this computer, so it was not run")
	}
	return tools.WithSudoAlwaysAsk(ctx), nil
}
