package tools

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDefaultWaitFrom(t *testing.T) {
	if got := defaultWaitFrom(context.Background()); got != defaultWaitMS*time.Millisecond {
		t.Fatalf("default = %v", got)
	}
	if got := defaultWaitFrom(WithDefaultWait(context.Background(), 90*time.Second)); got != 90*time.Second {
		t.Fatalf("MCP default = %v", got)
	}
}

func TestCapWaitToDeadline(t *testing.T) {
	if got := capWaitToDeadline(context.Background(), time.Minute); got != time.Minute {
		t.Fatalf("no deadline: %v", got)
	}
	if got := capWaitToDeadline(context.Background(), -1); got != -1 {
		t.Fatalf("never-promote must stay -1, got %v", got)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	got := capWaitToDeadline(ctx, 5*time.Minute)
	if got > 15*time.Second || got < 14*time.Second {
		t.Fatalf("capped wait = %v, want about 15s (deadline minus margin)", got)
	}
	short, cancel2 := context.WithTimeout(context.Background(), time.Second)
	defer cancel2()
	if got := capWaitToDeadline(short, time.Minute); got != 0 {
		t.Fatalf("deadline inside margin should promote at once, got %v", got)
	}
}

// A command still running near the caller's deadline is promoted, not
// killed with the call.
func TestRunForegroundPromotesBeforeDeadline(t *testing.T) {
	env, async := waitHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), deadlineMargin+300*time.Millisecond)
	defer cancel()
	res, err := runForeground(ctx, env, "sleep 2", "", env.WorkspaceRoot, "sleep 2", 10*time.Second, time.Minute, nil, false, "")
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(res.Content, "promoted to background job") {
		t.Fatalf("expected promotion before the deadline, got %q", res.Content)
	}
	if got := awaitAsync(t, async); got.err != nil {
		t.Fatalf("promoted command should finish cleanly after the call's deadline: %v", got.err)
	}
}
