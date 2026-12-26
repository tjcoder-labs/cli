package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/tjcoder-labs/cli/internal/appdir"
	"github.com/tjcoder-labs/cli/internal/tools"
)

var publicCapabilityURL = regexp.MustCompile(`^https://api\.tjcoder\.com/mcp/hosts/[A-Za-z0-9_-]{43}$`)

type Publication struct {
	ID         string `json:"id"`
	URL        string `json:"url"`
	ExpiresAt  string `json:"expiresAt"`
	RelayToken string `json:"relayToken"`
	// Plan details the relay reports when a tunnel opens. Never persisted.
	Plan         string             `json:"plan,omitempty"`
	Limits       *PublicationLimits `json:"limits,omitempty"`
	Usage        *TunnelUsage       `json:"usage,omitempty"`
	DashboardURL string             `json:"dashboardUrl,omitempty"`
}

// PublicationLimits is the part of the plan limits the CLI shows.
// MonthlyMinutes is nil on plans without a monthly cap.
type PublicationLimits struct {
	MonthlyMinutes *int `json:"monthlyMinutes"`
}

// TunnelUsage is the month's connected minutes as the relay reports them.
type TunnelUsage struct {
	UsedMinutes      float64  `json:"usedMinutes"`
	RemainingMinutes *float64 `json:"remainingMinutes"`
	ResetsAt         string   `json:"resetsAt,omitempty"`
}

// RelayNotice is a server notice sent on the stream (event: notice), such as
// the monthly quota running out or a plan change.
type RelayNotice struct {
	Code       string `json:"code"`
	Plan       string `json:"plan,omitempty"`
	Message    string `json:"message,omitempty"`
	UpgradeURL string `json:"upgradeUrl,omitempty"`
	ResetsAt   string `json:"resetsAt,omitempty"`
	ExpiresAt  string `json:"expiresAt,omitempty"`
}

// QuotaError is a 429 from the relay that carries plan details, so callers
// can tell the user how to upgrade instead of showing a bare status code.
type QuotaError struct {
	Message    string
	UpgradeURL string
	ResetsAt   string
}

func (e *QuotaError) Error() string {
	msg := "MCP tunnel minutes for this month are used up"
	if e.Message != "" && e.Message != "monthly minutes exhausted" {
		msg = "MCP tunnel refused: " + e.Message
	}
	if e.UpgradeURL != "" {
		msg += ". Upgrade at " + e.UpgradeURL
	}
	if e.ResetsAt != "" {
		msg += ", or wait until " + e.ResetsAt
	}
	return msg
}

func (e *QuotaError) Unwrap() error { return statusError(http.StatusTooManyRequests) }

// deviceID tells this install apart from another with the same name, such as
// two phones of one model. It is a hash, so the server never sees the id that
// telemetry carries.
func deviceID() string {
	id, _ := appdir.InstallID()
	sum := sha256.Sum256([]byte("mcp-device:" + id))
	return hex.EncodeToString(sum[:16])
}

// hostInfo is what the relay reports about this host so the owner can tell
// tunnels apart in the dashboard (mcp.tjcoder.com): host name, the workspace
// folder the tunnel exposes, OS and CLI version. It never contains secrets.
// CODER_MCP_HIDE_HOST=1 (or true) sends nothing.
func (r *Relay) hostInfo() map[string]any {
	if hostHidden() {
		return map[string]any{}
	}
	h := map[string]string{"os": runtime.GOOS, "client": "coder", "device": deviceID()}
	if name := ComputerName(); name != "" {
		h["hostname"] = name
	}
	if r.PhoneSudo {
		h["sudo"] = "phone"
	}
	if r.Server != nil {
		if r.Server.Env.WorkspaceRoot != "" {
			h["cwd"] = r.Server.Env.WorkspaceRoot
		}
		if r.Server.Version != "" {
			h["clientVersion"] = r.Server.Version
		}
	}
	if h["cwd"] == "" {
		if wd, err := os.Getwd(); err == nil {
			h["cwd"] = wd
		}
	}
	return map[string]any{"host": h}
}

// Relay opens one outbound HTTPS SSE stream; results and heartbeats go back via
// bounded POSTs. No local network listener or inbound firewall access is needed.
type Relay struct {
	BaseURL string
	Key     string
	Server  *Server
	Client  *http.Client
	// Events, when set, receives reconnect and consumer notices. Events never
	// carry the capability URL, relay token or caller identity, only the
	// server-assigned opaque consumer id.
	Events func(RelayEvent)
	// PhoneSudo also asks the owner's phone when a call through this tunnel
	// needs sudo. The approval on this computer stays as it is.
	PhoneSudo bool

	httpOnce sync.Once
	http     *http.Client
}

type RelayEventKind int

const (
	// RelayReconnecting: the stream dropped; the same URL stays valid while the
	// relay dials back in, for as long as the server's outage grace allows
	// (30 minutes by default; longer on paid and unlimited plans).
	RelayReconnecting RelayEventKind = iota
	// RelayReconnected: the same session is attached again.
	RelayReconnected
	// RelayConsumer: a request arrived from an opaque consumer id.
	RelayConsumer
	// RelayUsage: plan and monthly usage, when the tunnel opens and on any
	// heartbeat that carries them.
	RelayUsage
	// RelayServerNotice: a notice from the relay (quota reached, plan changed).
	RelayServerNotice
	// RelayHeartbeat: a heartbeat succeeded; lets the UI refresh live counters.
	RelayHeartbeat
)

type RelayEvent struct {
	Kind       RelayEventKind
	Attempt    int
	ConsumerID string
	Err        error
	// Set on RelayUsage. MonthlyMinutes is nil on uncapped plans.
	Plan           string
	MonthlyMinutes *int
	Usage          *TunnelUsage
	DashboardURL   string
	// Set on RelayServerNotice.
	Notice *RelayNotice
}

// Tunables (overridden in tests).
var (
	relayHeartbeatEvery = 10 * time.Second
	relayStreamIdle     = 35 * time.Second // server keepalive is every 10s
	relayBackoffBase    = time.Second
	relayBackoffMax     = 30 * time.Second
	// relayConnectTimeout bounds one /connect attempt until the server's
	// response headers arrive (the stream idle timer only starts after
	// that). Without it a connect queued on a connection that died during
	// sleep or a network change waited forever, and the tunnel only came
	// back after the process was restarted.
	relayConnectTimeout = 30 * time.Second
	// relayHandlerTimeout bounds one tool call. It stays under the server's
	// 120s pending timeout so the reply can still land; tools such as
	// run_command promote to a job before it rather than being killed.
	relayHandlerTimeout = 110 * time.Second
	// relayReplyTimeout bounds the reply POST on its own context, so a call
	// that used its whole handler budget can still deliver its result.
	relayReplyTimeout = 15 * time.Second
)

// relayBusyReply answers a request that arrives while every local slot is
// taken. The server substitutes the caller's JSON-RPC id.
var relayBusyReply = json.RawMessage(`{"jsonrpc":"2.0","id":null,"error":{"code":-32000,"message":"host busy: too many calls in flight; retry shortly"}}`)

var opaqueConsumer = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// errSessionGone means the relay no longer knows this session (401): it was
// revoked or expired. The CLI never silently mints a replacement URL.
var errSessionGone = errors.New("tunnel session ended (revoked or expired); start a new tunnel for a new link")

// ErrLeaveOpen is a context cause meaning the local client is detaching but
// the remote session should stay alive so a later RunWithPublication can
// reattach (after /mcp tunnel save). Heartbeats stop; the lease still expires
// if nothing reattaches in time.
var ErrLeaveOpen = errors.New("leave tunnel session open")

type statusError int

func (e statusError) Error() string { return fmt.Sprintf("relay returned HTTP %d", int(e)) }

func (r *Relay) emit(ev RelayEvent) {
	if r.Events != nil {
		r.Events(ev)
	}
}

func (r *Relay) client() *http.Client {
	r.httpOnce.Do(func() {
		c := &http.Client{}
		if r.Client != nil {
			*c = *r.Client
		} else {
			c.Transport = newRelayTransport()
		}
		// Credentials must never follow redirects to a different service (or downgrade).
		c.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
		r.http = c
	})
	return r.http
}

// newRelayTransport is the relay's own transport, never the process-wide
// default. Over HTTPS the stream, heartbeats and replies share one HTTP/2
// connection; after sleep or a network change that connection can be dead
// with no error. Health-check pings detect that within ~25s and close it, so
// the next attempt dials fresh instead of queueing behind the dead one.
func newRelayTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.ForceAttemptHTTP2 = true
	t.ResponseHeaderTimeout = relayConnectTimeout
	t.HTTP2 = &http.HTTP2Config{
		SendPingTimeout:  15 * time.Second,
		PingTimeout:      10 * time.Second,
		WriteByteTimeout: 15 * time.Second,
	}
	return t
}

// dropIdleConns closes pooled connections before a redial, so a retry never
// reuses a connection that went stale while we were offline.
func (r *Relay) dropIdleConns() {
	r.client().CloseIdleConnections()
}
func (r *Relay) request(ctx context.Context, method, path, token string, body any) (*http.Response, error) {
	var reader io.Reader
	if body != nil {
		b, e := json.Marshal(body)
		if e != nil {
			return nil, e
		}
		reader = bytes.NewReader(b)
	}
	req, e := http.NewRequestWithContext(ctx, method, strings.TrimRight(r.BaseURL, "/")+path, reader)
	if e != nil {
		return nil, e
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, e := r.client().Do(req)
	if e != nil {
		return nil, fmt.Errorf("relay connection failed")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode == http.StatusTooManyRequests {
			var q struct {
				Error      string `json:"error"`
				UpgradeURL string `json:"upgradeUrl"`
				ResetsAt   string `json:"resetsAt"`
			}
			_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&q)
			resp.Body.Close()
			if q.UpgradeURL != "" {
				return nil, &QuotaError{Message: q.Error, UpgradeURL: q.UpgradeURL, ResetsAt: q.ResetsAt}
			}
			return nil, statusError(resp.StatusCode)
		}
		resp.Body.Close()
		return nil, statusError(resp.StatusCode)
	}
	return resp, nil
}

// Run creates a new publication then runs the session. Prefer RunWithPublication
// when reusing a saved token.
func (r *Relay) Run(ctx context.Context, announce func(Publication)) error {
	return r.runCreate(ctx, announce)
}

// RunWithPublication reattaches to an existing session using a previously saved
// Publication (ID + RelayToken). It does not create a new capability URL.
// On 401 the caller must clear any saved credentials.
func (r *Relay) RunWithPublication(ctx context.Context, p Publication, announce func(Publication)) error {
	if p.ID == "" || p.RelayToken == "" {
		return fmt.Errorf("saved publication missing id or relay token")
	}
	if strings.ContainsAny(p.ID, "/\\?#%") {
		return fmt.Errorf("invalid publication id")
	}
	if p.URL != "" && !publicCapabilityURL.MatchString(p.URL) {
		return fmt.Errorf("invalid saved capability URL")
	}
	return r.runSession(ctx, p, announce)
}

func (r *Relay) runCreate(ctx context.Context, announce func(Publication)) error {
	u, e := url.Parse(r.BaseURL)
	if e != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("relay requires an HTTPS base URL")
	}
	if r.Key == "" {
		return fmt.Errorf("sign in with /login in interactive coder before starting an MCP tunnel")
	}
	createCtx, stop := context.WithTimeout(ctx, 15*time.Second)
	resp, e := r.request(createCtx, "POST", "/cli/mcp/sessions", r.Key, r.hostInfo())
	if e != nil {
		stop()
		return e
	}
	var p Publication
	e = json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&p)
	resp.Body.Close()
	stop()
	if e != nil || p.ID == "" || p.RelayToken == "" || p.URL == "" {
		return fmt.Errorf("invalid publication response")
	}
	if strings.ContainsAny(p.ID, "/\\?#%") {
		return fmt.Errorf("invalid publication id")
	}
	if !publicCapabilityURL.MatchString(p.URL) {
		return fmt.Errorf("relay requires secret-URL MCP access (server 1.1.750+)")
	}
	return r.runSession(ctx, p, announce)
}

func (r *Relay) runSession(ctx context.Context, p Publication, announce func(Publication)) error {
	path := "/cli/mcp/sessions/" + p.ID
	gone := false
	defer func() {
		if gone || errors.Is(context.Cause(ctx), ErrLeaveOpen) {
			return // nothing left to revoke, or the caller is leaving the session open
		}
		c, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if v, err := r.request(c, "DELETE", path, p.RelayToken, nil); err == nil {
			v.Body.Close()
		}
	}()
	// The relay decides when a session ends (401): plans and unlimited
	// grants can extend a session past the expiry it was created with, so
	// the CLI no longer gives up on its own copy of that time.

	runCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	// Heartbeats run for the session's whole life, independent of the stream,
	// so the lease is renewed while reconnecting. Only 401 ends the session.
	// Sent with every heartbeat, so a reattached tunnel (and one opened by an
	// older CLI) shows current details after the first beat.
	host := r.hostInfo()
	if p.Plan != "" || p.Usage != nil {
		ev := RelayEvent{Kind: RelayUsage, Plan: p.Plan, Usage: p.Usage, DashboardURL: p.DashboardURL}
		if p.Limits != nil {
			ev.MonthlyMinutes = p.Limits.MonthlyMinutes
		}
		r.emit(ev)
	}
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		tick := time.NewTicker(relayHeartbeatEvery)
		defer tick.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case <-tick.C:
				c, stop := context.WithTimeout(runCtx, 10*time.Second)
				v, err := r.request(c, "POST", path+"/heartbeat", p.RelayToken, host)
				if err == nil {
					r.readHeartbeat(v)
				}
				stop()
				if err != nil && errors.Is(err, statusError(http.StatusUnauthorized)) {
					cancel(errSessionGone)
					return
				}
			}
		}
	}()
	slots := make(chan struct{}, 8)
	var wg sync.WaitGroup
	defer func() { cancel(nil); <-heartbeatDone; wg.Wait() }()

	announced, attempt, backoff := false, 0, relayBackoffBase
	for {
		err := r.serve(runCtx, path, p.RelayToken, slots, &wg, func() {
			if !announced {
				announced = true
				announce(p)
			} else {
				r.emit(RelayEvent{Kind: RelayReconnected, Attempt: attempt})
			}
			attempt, backoff = 0, relayBackoffBase
		})
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, statusError(http.StatusUnauthorized)) || errors.Is(context.Cause(runCtx), errSessionGone) {
			gone = true
			return errSessionGone
		}
		attempt++
		r.dropIdleConns()
		r.emit(RelayEvent{Kind: RelayReconnecting, Attempt: attempt, Err: err})
		select {
		case <-runCtx.Done():
			if ctx.Err() != nil {
				return nil
			}
			gone = true
			return errSessionGone
		case <-time.After(backoff):
		}
		if backoff *= 2; backoff > relayBackoffMax {
			backoff = relayBackoffMax
		}
	}
}

// serve attaches one SSE stream (replacing any half-open one server-side) and
// dispatches requests until it ends. Tool calls use the session context, not
// the stream's, so a stream swap does not cancel local work.
func (r *Relay) serve(ctx context.Context, path, token string, slots chan struct{}, wg *sync.WaitGroup, connected func()) error {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// Bound the wait for response headers; the idle timer below covers the
	// stream once it is open.
	headers := time.AfterFunc(relayConnectTimeout, cancel)
	resp, e := r.request(streamCtx, "GET", path+"/connect", token, nil)
	headers.Stop()
	if e != nil {
		return e
	}
	defer resp.Body.Close()
	connected()
	// A half-open TCP stream (sleep, network switch) produces no error; the
	// server's 10s keepalive comments let us detect silence and redial.
	idle := time.AfterFunc(relayStreamIdle, cancel)
	defer idle.Stop()
	scan := bufio.NewScanner(resp.Body)
	scan.Buffer(make([]byte, 4096), MaxMessage+4096)
	event := ""
	for scan.Scan() {
		idle.Reset(relayStreamIdle)
		line := scan.Text()
		if line == "" {
			event = ""
			continue
		}
		if strings.HasPrefix(line, "event:") {
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
			continue
		}
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		if event == "notice" {
			var n RelayNotice
			if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &n) == nil && n.Code != "" {
				r.emit(RelayEvent{Kind: RelayServerNotice, Notice: &n})
			}
			continue
		}
		var msg struct {
			RequestID  string          `json:"requestId"`
			ConsumerID string          `json:"consumerId"`
			Body       json.RawMessage `json:"body"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &msg) != nil || msg.RequestID == "" || strings.ContainsAny(msg.RequestID, "/\\?#%") {
			// Skip it: tearing the stream down would make the server fail
			// every other in-flight request on reconnect.
			continue
		}
		if opaqueConsumer.MatchString(msg.ConsumerID) {
			r.emit(RelayEvent{Kind: RelayConsumer, ConsumerID: msg.ConsumerID})
		}
		// Never block the reader. A blocked reader stops seeing the
		// server's keepalives, the idle timer then kills a healthy stream,
		// and the server fails everything pending. When every slot is in
		// use, answer "busy" at once instead.
		select {
		case slots <- struct{}{}:
		default:
			wg.Add(1)
			go func(id string) {
				defer wg.Done()
				r.reply(ctx, path, token, id, relayBusyReply)
			}(msg.RequestID)
			continue
		}
		wg.Add(1)
		go func(id string, body json.RawMessage) {
			defer wg.Done()
			defer func() { <-slots }()
			c, stop := context.WithTimeout(ctx, relayHandlerTimeout)
			if r.PhoneSudo {
				c = tools.WithSudoAsker(c, &phoneAsker{relay: r, path: path, token: token})
			}
			b := r.Server.Handle(c, body)
			stop()
			if b == nil {
				b = json.RawMessage(`{}`)
			}
			r.reply(ctx, path, token, id, b)
		}(msg.RequestID, msg.Body)
	}
	return fmt.Errorf("relay stream ended")
}

// reply POSTs one result on its own short context derived from the session
// (not the handler's), so a call that ran up to its budget still answers.
func (r *Relay) reply(ctx context.Context, path, token, id string, body json.RawMessage) {
	c, stop := context.WithTimeout(ctx, relayReplyTimeout)
	defer stop()
	if v, err := r.request(c, "POST", path+"/responses/"+id, token, body); err == nil {
		v.Body.Close()
	}
}

// readHeartbeat closes a heartbeat response. A 204 carries nothing; a relay
// that answers 200 with plan or usage JSON gets those passed on to the UI.
func (r *Relay) readHeartbeat(v *http.Response) {
	defer v.Body.Close()
	ev := RelayEvent{Kind: RelayHeartbeat}
	if v.StatusCode == http.StatusOK {
		var b struct {
			Plan   string             `json:"plan"`
			Limits *PublicationLimits `json:"limits"`
			Usage  *TunnelUsage       `json:"usage"`
		}
		if json.NewDecoder(io.LimitReader(v.Body, 4096)).Decode(&b) == nil && (b.Usage != nil || b.Plan != "") {
			ev = RelayEvent{Kind: RelayUsage, Plan: b.Plan, Usage: b.Usage}
			if b.Limits != nil {
				ev.MonthlyMinutes = b.Limits.MonthlyMinutes
			}
		}
	}
	r.emit(ev)
}
