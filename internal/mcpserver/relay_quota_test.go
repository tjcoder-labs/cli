package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRelayQuotaErrorCarriesUpgradeDetails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"monthly minutes exhausted","upgradeUrl":"https://mcp.tjcoder.com/plans","resetsAt":"2027-01-01T00:00:00Z"}`))
	}))
	defer srv.Close()
	r := &Relay{BaseURL: srv.URL, Client: srv.Client()}
	_, err := r.request(context.Background(), "POST", "/cli/mcp/sessions", "k", nil)
	var q *QuotaError
	if !errors.As(err, &q) || q.UpgradeURL != "https://mcp.tjcoder.com/plans" {
		t.Fatalf("want QuotaError with upgrade URL, got %v", err)
	}
	if !errors.Is(err, statusError(http.StatusTooManyRequests)) {
		t.Fatal("QuotaError should still match a 429")
	}
}
