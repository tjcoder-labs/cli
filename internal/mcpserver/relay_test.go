package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/tjcoder-labs/cli/internal/appdir"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestRelayRoundtripAndRevoke(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	deleted := make(chan struct{}, 1)
	answered := make(chan []byte, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/cli/mcp/sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer login-key" || r.Method != "POST" {
			t.Error("wrong creation auth")
		}
		fmt.Fprint(w, `{"id":"session-id","url":"https://api.tjcoder.com/mcp/hosts/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","expiresAt":"2026-11-07T08:00:00Z","relayToken":"relay"}`)
	})
	mux.HandleFunc("/cli/mcp/sessions/session-id/connect", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer relay" {
			t.Error("wrong relay auth")
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"requestId\":\"request-id\",\"body\":{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"echo\"}}}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("/cli/mcp/sessions/session-id/responses/request-id", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer relay" {
			t.Error("wrong response auth")
		}
		var b json.RawMessage
		if e := json.NewDecoder(r.Body).Decode(&b); e != nil {
			t.Error(e)
		}
		answered <- b
		w.WriteHeader(204)
	})
	mux.HandleFunc("/cli/mcp/sessions/session-id", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" || r.Header.Get("Authorization") != "Bearer relay" {
			t.Error("wrong delete auth")
		}
		deleted <- struct{}{}
		w.WriteHeader(204)
	})
	ts := httptest.NewTLSServer(mux)
	defer ts.Close()
	relay := &Relay{BaseURL: ts.URL, Key: "login-key", Server: &Server{Registry: &stub{}}, Client: ts.Client()}
	done := make(chan error, 1)
	go func() {
		done <- relay.Run(ctx, func(p Publication) {
			if !strings.HasSuffix(p.URL, strings.Repeat("A", 43)) {
				t.Error("bad publication")
			}
		})
	}()
	select {
	case b := <-answered:
		if !strings.Contains(string(b), `"isError":false`) {
			t.Fatalf("%s", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("missing tool result")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("didn't stop")
	}
	select {
	case <-deleted:
	case <-time.After(time.Second):
		t.Fatal("didn't revoke")
	}
}
func TestRelayRequiresTLS(t *testing.T) {
	r := Relay{BaseURL: "http://example.com", Key: "key"}
	if r.Run(context.Background(), func(Publication) {}) == nil {
		t.Fatal("allowed plaintext credential transport")
	}
}

func fastRelay(t *testing.T) {
	hb, idle, base := relayHeartbeatEvery, relayStreamIdle, relayBackoffBase
	relayHeartbeatEvery, relayStreamIdle, relayBackoffBase = 20*time.Millisecond, 300*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { relayHeartbeatEvery, relayStreamIdle, relayBackoffBase = hb, idle, base })
}

func TestRelayReconnectsSameSessionWithoutNewURL(t *testing.T) {
	fastRelay(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var mu sync.Mutex
	creates, connects, deletes := 0, 0, 0
	mux := http.NewServeMux()
	mux.HandleFunc("/cli/mcp/sessions", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		creates++
		mu.Unlock()
		fmt.Fprint(w, `{"id":"sid","url":"https://api.tjcoder.com/mcp/hosts/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","expiresAt":"2999-01-01T00:00:00Z","relayToken":"relay"}`)
	})
	mux.HandleFunc("/cli/mcp/sessions/sid/connect", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		connects++
		n := connects
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer relay" {
			t.Error("wrong relay auth")
		}
		if n == 2 {
			w.WriteHeader(502) // transient failure while offline
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": connected\n\ndata: {\"requestId\":\"r1\",\"consumerId\":\"c0ffee00-0000-4000-8000-000000000001\",\"body\":{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}}\n\n")
		w.(http.Flusher).Flush()
		if n == 1 {
			return // dropout
		}
		<-r.Context().Done()
	})
	mux.HandleFunc("/cli/mcp/sessions/sid/heartbeat", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("/cli/mcp/sessions/sid/responses/r1", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("/cli/mcp/sessions/sid", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		deletes++
		mu.Unlock()
		w.WriteHeader(204)
	})
	ts := httptest.NewTLSServer(mux)
	defer ts.Close()
	events := make(chan RelayEvent, 32)
	announced := 0
	relay := &Relay{BaseURL: ts.URL, Key: "k", Server: &Server{Registry: &stub{}}, Client: ts.Client(), Events: func(e RelayEvent) { events <- e }}
	done := make(chan error, 1)
	go func() { done <- relay.Run(ctx, func(Publication) { announced++ }) }()
	var sawReconnecting, sawConsumer bool
	deadline := time.After(5 * time.Second)
	for wait := true; wait; {
		select {
		case e := <-events:
			switch e.Kind {
			case RelayReconnecting:
				sawReconnecting = true
			case RelayConsumer:
				sawConsumer = e.ConsumerID != ""
			case RelayReconnected:
				wait = false
			}
		case <-deadline:
			t.Fatal("never reconnected")
		}
	}
	mu.Lock()
	if creates != 1 || deletes != 0 || connects < 3 {
		t.Fatalf("creates=%d deletes=%d connects=%d", creates, deletes, connects)
	}
	mu.Unlock()
	if !sawReconnecting || !sawConsumer {
		t.Fatal("missing reconnecting/consumer events")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if announced != 1 || deletes != 1 {
		t.Fatalf("announced=%d deletes=%d", announced, deletes)
	}
}

func TestRelayStopsOnSessionGone(t *testing.T) {
	fastRelay(t)
	mux := http.NewServeMux()
	creates := 0
	mux.HandleFunc("/cli/mcp/sessions", func(w http.ResponseWriter, r *http.Request) {
		creates++
		fmt.Fprint(w, `{"id":"sid","url":"https://api.tjcoder.com/mcp/hosts/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","expiresAt":"2999-01-01T00:00:00Z","relayToken":"relay"}`)
	})
	n := 0
	mux.HandleFunc("/cli/mcp/sessions/sid/connect", func(w http.ResponseWriter, r *http.Request) {
		n++
		if n > 1 {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": connected\n\n")
	})
	mux.HandleFunc("/cli/mcp/sessions/sid/heartbeat", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	ts := httptest.NewTLSServer(mux)
	defer ts.Close()
	relay := &Relay{BaseURL: ts.URL, Key: "k", Server: &Server{Registry: &stub{}}, Client: ts.Client()}
	err := relay.Run(context.Background(), func(Publication) {})
	if !errors.Is(err, errSessionGone) || creates != 1 {
		t.Fatalf("err=%v creates=%d", err, creates)
	}
}

func TestRelayLeaveOpenSkipsRevoke(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	var mu sync.Mutex
	deletes := 0
	connected := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/cli/mcp/sessions", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"id":"sid","url":"https://api.tjcoder.com/mcp/hosts/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","expiresAt":"2999-01-01T00:00:00Z","relayToken":"relay"}`)
	})
	mux.HandleFunc("/cli/mcp/sessions/sid/connect", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": connected\n\n")
		w.(http.Flusher).Flush()
		select {
		case connected <- struct{}{}:
		default:
		}
		<-r.Context().Done()
	})
	mux.HandleFunc("/cli/mcp/sessions/sid/heartbeat", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("/cli/mcp/sessions/sid", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "DELETE" {
			return
		}
		mu.Lock()
		deletes++
		mu.Unlock()
		w.WriteHeader(204)
	})
	ts := httptest.NewTLSServer(mux)
	defer ts.Close()
	relay := &Relay{BaseURL: ts.URL, Key: "k", Server: &Server{Registry: &stub{}}, Client: ts.Client()}
	done := make(chan error, 1)
	go func() { done <- relay.Run(ctx, func(Publication) {}) }()
	select {
	case <-connected:
	case <-time.After(5 * time.Second):
		t.Fatal("never connected")
	}
	cancel(ErrLeaveOpen)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("leave-open returned an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("leave-open did not return")
	}
	time.Sleep(100 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if deletes != 0 {
		t.Fatalf("leave-open revoked the session (deletes=%d)", deletes)
	}
}

func TestRelayReportsHostInfoOnCreateAndHeartbeat(t *testing.T) {
	old := relayHeartbeatEvery
	relayHeartbeatEvery = 20 * time.Millisecond
	defer func() { relayHeartbeatEvery = old }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	created := make(chan map[string]any, 1)
	beat := make(chan map[string]any, 4)
	decode := func(r *http.Request) map[string]any {
		var m map[string]any
		_ = json.NewDecoder(r.Body).Decode(&m)
		return m
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/cli/mcp/sessions", func(w http.ResponseWriter, r *http.Request) {
		created <- decode(r)
		fmt.Fprint(w, `{"id":"sid","url":"https://api.tjcoder.com/mcp/hosts/AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","expiresAt":"2126-11-07T08:00:00Z","relayToken":"relay"}`)
	})
	mux.HandleFunc("/cli/mcp/sessions/sid/connect", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": connected\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("/cli/mcp/sessions/sid/heartbeat", func(w http.ResponseWriter, r *http.Request) {
		select {
		case beat <- decode(r):
		default:
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("/cli/mcp/sessions/sid", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	ts := httptest.NewTLSServer(mux)
	defer ts.Close()
	srv := &Server{Registry: &stub{}, Version: "9.9.9"}
	srv.Env.WorkspaceRoot = "/tmp/ws-root"
	relay := &Relay{BaseURL: ts.URL, Key: "k", Server: srv, Client: ts.Client()}
	go func() { _ = relay.Run(ctx, func(Publication) {}) }()
	check := func(what string, m map[string]any) {
		h, _ := m["host"].(map[string]any)
		if h == nil || h["cwd"] != "/tmp/ws-root" || h["clientVersion"] != "9.9.9" || h["client"] != "coder" || h["os"] == "" {
			t.Fatalf("%s: bad host info %v", what, m)
		}
		if name := ComputerName(); name != "" && h["hostname"] != name {
			t.Fatalf("%s: hostname %v, want %s", what, h["hostname"], name)
		}
	}
	select {
	case m := <-created:
		check("create", m)
	case <-time.After(5 * time.Second):
		t.Fatal("no create")
	}
	select {
	case m := <-beat:
		check("heartbeat", m)
	case <-time.After(5 * time.Second):
		t.Fatal("no heartbeat")
	}
}

func TestRelayHostInfoCanBeHidden(t *testing.T) {
	t.Setenv("CODER_MCP_HIDE_HOST", "1")
	if got := (&Relay{Server: &Server{}}).hostInfo(); len(got) != 0 {
		t.Fatalf("want empty, got %v", got)
	}
}

// A /connect that never answers (a connection that died during sleep or a
// network change) must time out and redial, not wait forever.
func TestRelayRedialsWhenConnectHangs(t *testing.T) {
	oldConnect, oldBase := relayConnectTimeout, relayBackoffBase
	relayConnectTimeout, relayBackoffBase = 300*time.Millisecond, 10*time.Millisecond
	defer func() { relayConnectTimeout, relayBackoffBase = oldConnect, oldBase }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var connects atomic.Int32
	answered := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/cli/mcp/sessions/sid/connect", func(w http.ResponseWriter, r *http.Request) {
		if connects.Add(1) == 1 {
			<-r.Context().Done() // never send headers
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"requestId\":\"r1\",\"body\":{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/call\",\"params\":{\"name\":\"echo\"}}}\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	})
	mux.HandleFunc("/cli/mcp/sessions/sid/responses/r1", func(w http.ResponseWriter, r *http.Request) {
		select {
		case answered <- struct{}{}:
		default:
		}
		w.WriteHeader(204)
	})
	mux.HandleFunc("/cli/mcp/sessions/sid/heartbeat", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("/cli/mcp/sessions/sid", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	ts := httptest.NewTLSServer(mux)
	defer ts.Close()
	defer cancel() // stop the relay before ts.Close waits on its stream
	relay := &Relay{BaseURL: ts.URL, Key: "k", Server: &Server{Registry: &stub{}}, Client: ts.Client()}
	pub := Publication{ID: "sid", RelayToken: "relay", URL: "https://api.tjcoder.com/mcp/hosts/" + strings.Repeat("A", 43), ExpiresAt: "2126-01-01T00:00:00Z"}
	go func() { _ = relay.RunWithPublication(ctx, pub, func(Publication) {}) }()
	select {
	case <-answered:
	case <-time.After(5 * time.Second):
		t.Fatalf("relay did not redial after a hung connect (connects=%d)", connects.Load())
	}
}

// The relay, not the CLI's copy of the creation-time expiry, decides when a
// session ends: a session the server extended keeps reconnecting.
func TestRelayKeepsReconnectingPastOriginalExpiry(t *testing.T) {
	oldBase := relayBackoffBase
	relayBackoffBase = 10 * time.Millisecond
	defer func() { relayBackoffBase = oldBase }()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var connects atomic.Int32
	mux := http.NewServeMux()
	mux.HandleFunc("/cli/mcp/sessions/sid/connect", func(w http.ResponseWriter, r *http.Request) {
		connects.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, ": connected\n\n")
		w.(http.Flusher).Flush() // then end the stream at once
	})
	mux.HandleFunc("/cli/mcp/sessions/sid/heartbeat", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	mux.HandleFunc("/cli/mcp/sessions/sid", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
	ts := httptest.NewTLSServer(mux)
	defer ts.Close()
	defer cancel() // stop the relay before ts.Close waits on its stream
	relay := &Relay{BaseURL: ts.URL, Key: "k", Server: &Server{Registry: &stub{}}, Client: ts.Client()}
	pub := Publication{ID: "sid", RelayToken: "relay", URL: "https://api.tjcoder.com/mcp/hosts/" + strings.Repeat("A", 43), ExpiresAt: "2000-01-01T00:00:00Z"}
	done := make(chan error, 1)
	go func() { done <- relay.RunWithPublication(ctx, pub, func(Publication) {}) }()
	deadline := time.After(5 * time.Second)
	for connects.Load() < 3 {
		select {
		case err := <-done:
			t.Fatalf("relay gave up on a live session: %v", err)
		case <-deadline:
			t.Fatalf("only %d connects", connects.Load())
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func TestRelayTransportHasHealthChecks(t *testing.T) {
	tr := newRelayTransport()
	if tr.HTTP2 == nil || tr.HTTP2.SendPingTimeout <= 0 || tr.HTTP2.PingTimeout <= 0 || tr.ResponseHeaderTimeout <= 0 || !tr.ForceAttemptHTTP2 {
		t.Fatalf("relay transport lacks health checks: %+v", tr.HTTP2)
	}
	if d := http.DefaultTransport.(*http.Transport); d == tr || (d.HTTP2 != nil && d.HTTP2 == tr.HTTP2) {
		t.Fatal("relay must not share or modify the process-wide default transport")
	}
}

func TestHostInfoSendsAStableHashedDeviceID(t *testing.T) {
	t.Setenv("CODER_MCP_HIDE_HOST", "")
	first, second := deviceID(), deviceID()
	id, _ := appdir.InstallID()
	if first != second || len(first) != 32 || strings.Contains(first, strings.ReplaceAll(id, "-", "")) {
		t.Fatalf("device id = %q then %q", first, second)
	}
}
