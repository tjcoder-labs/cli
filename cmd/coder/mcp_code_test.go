package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tjcoder-labs/cli/internal/auth"
)

func TestSignInWithCode(t *testing.T) {
	for _, tc := range []struct {
		answer string
		saved  bool
	}{{"\n", true}, {"y\n", true}, {"n\n", false}, {"", false}, {"what\n", false}} {
		t.Run(tc.answer, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			t.Setenv("AppData", home)
			t.Setenv("ERGO_NO_KEYRING", "1")
			t.Setenv("ERGO_API_KEY", "")
			revoked := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/cli/auth/logout" {
					revoked = r.Header.Get("Authorization") == "Bearer secret-key"
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "api_key": "secret-key", "email": "me@example.com"})
			}))
			defer srv.Close()
			var out bytes.Buffer
			err := signInWithCode(context.Background(), &auth.DeviceClient{BaseURL: srv.URL}, "edc_abcdefghijklmnop", "/work", strings.NewReader(tc.answer), &out)
			if !strings.Contains(out.String(), "me@example.com") || strings.Contains(out.String(), "secret-key") {
				t.Fatalf("must name the account and never the key: %q", out.String())
			}
			if tc.saved {
				id, _ := auth.LoadErgoIdentity()
				if err != nil || revoked || auth.ResolveErgoToken() != "secret-key" || id.Email != "me@example.com" {
					t.Fatalf("not saved: %v revoked=%v", err, revoked)
				}
				return
			}
			if !errors.Is(err, errConnectDeclined) || !revoked || auth.ResolveErgoToken() != "" {
				t.Fatalf("declining must save nothing and cancel the sign-in: %v revoked=%v", err, revoked)
			}
		})
	}
}

func TestCodeNeedsATerminalTunnel(t *testing.T) {
	if _, err := mcpCommand([]string{"--stdio", "--code", "edc_abcdefghijklmnop"}); err == nil || !strings.Contains(err.Error(), "--code") {
		t.Fatalf("got %v", err)
	}
}
