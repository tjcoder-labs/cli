package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/tui"
)

// Saving and clearing a tunnel changes only mcp_tunnel and keeps every
// other setting, including ones another process wrote meanwhile.
func TestWriteSavedTunnelKeepsOtherSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".ergo-cli-go", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"model":"m1","toolMax":12,"someFutureKey":{"a":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	exp := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if err := writeSavedTunnel(path, &tui.SavedMCPTunnel{SessionID: "s1", RelayToken: "r1", ExpiresAt: exp}); err != nil {
		t.Fatal(err)
	}
	got, err := loadSavedTunnel(path)
	if err != nil || got == nil || got.SessionID != "s1" {
		t.Fatalf("load = %+v, %v", got, err)
	}
	if _, ok := reusableSavedTunnel(got, time.Now()); !ok {
		t.Fatal("saved tunnel should be reusable before expiry")
	}
	if err := writeSavedTunnel(path, nil); err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	data, _ := os.ReadFile(path)
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, ok := raw["mcp_tunnel"]; ok {
		t.Fatal("mcp_tunnel not cleared")
	}
	if raw["model"] != "m1" || raw["someFutureKey"] == nil || raw["toolMax"] != float64(12) {
		t.Fatalf("other settings lost: %v", raw)
	}
}

// An unparseable config is never overwritten.
func TestWriteSavedTunnelRefusesCorruptConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{not json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSavedTunnel(path); err == nil {
		t.Fatal("expected a parse error")
	}
	if err := writeSavedTunnel(path, nil); err == nil {
		t.Fatal("expected refusal to rewrite a corrupt config")
	}
	if data, _ := os.ReadFile(path); string(data) != `{not json` {
		t.Fatalf("corrupt config was rewritten: %q", data)
	}
}

func TestReusableSavedTunnelRejectsExpired(t *testing.T) {
	old := &tui.SavedMCPTunnel{SessionID: "s", RelayToken: "r", ExpiresAt: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)}
	if _, ok := reusableSavedTunnel(old, time.Now()); ok {
		t.Fatal("expired tunnel must not be reused")
	}
}
