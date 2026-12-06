package tooling

import (
	"strings"
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/tools"
)

// TestDrainAsyncFeedsResultsIntoHistory verifies that a terminal async
// tool result is queued and drained exactly once, preserving order.
func TestDrainAsyncQueuesAndClears(t *testing.T) {
	var r Runner
	if got := r.drainAsync(); len(got) != 0 {
		t.Fatalf("expected empty queue, got %d", len(got))
	}
	r.enqueueAsync("run_command", tools.Result{Content: "out-1", Preview: "p1"}, nil)
	r.enqueueAsync("run_command", tools.Result{Content: "out-2"}, nil)

	got := r.drainAsync()
	if len(got) != 2 {
		t.Fatalf("drained %d results, want 2", len(got))
	}
	if got[0].res.Content != "out-1" || got[1].res.Content != "out-2" {
		t.Fatalf("order not preserved: %+v", got)
	}
	if again := r.drainAsync(); len(again) != 0 {
		t.Fatalf("second drain returned %d results, want 0", len(again))
	}
}

// TestEnqueueAsyncInvokesOnAsyncReadyWhenIdle makes sure a result that
// arrives after the turn ended triggers the resume hook.
func TestEnqueueAsyncInvokesOnAsyncReadyWhenIdle(t *testing.T) {
	ready := make(chan struct{}, 1)
	var r Runner
	r.OnAsyncReady = func() { ready <- struct{}{} }

	r.enqueueAsync("run_command", tools.Result{Content: "late"}, nil)

	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("OnAsyncReady was not invoked for an idle runner")
	}
}

// TestEnqueueAsyncSkipsResumeDuringTurn ensures we do not resume while a
// turn is already running; the loop drains the result itself.
func TestEnqueueAsyncSkipsResumeDuringTurn(t *testing.T) {
	ready := make(chan struct{}, 1)
	var r Runner
	r.OnAsyncReady = func() { ready <- struct{}{} }
	r.inTurn.Store(true)

	r.enqueueAsync("run_command", tools.Result{Content: "during"}, nil)

	select {
	case <-ready:
		t.Fatal("OnAsyncReady must not fire while a turn is running")
	case <-timeAfter():
		// correct
	}
	r.inTurn.Store(false)
}

// timeAfter returns a channel that fires after a short grace period; it
// is a small helper so the negative assertion above stays readable.
func timeAfter() <-chan time.Time { return time.After(50 * time.Millisecond) }

// TestEnqueueAsyncNeverBlocks guards the callback contract: enqueueing
// from a tool goroutine must never block, even with a full backlog.
func TestEnqueueAsyncNeverBlocks(t *testing.T) {
	var r Runner
	for i := 0; i < 1000; i++ {
		r.enqueueAsync("run_command", tools.Result{Content: strings.Repeat("x", 10)}, nil)
	}
	if got := len(r.drainAsync()); got != 1000 {
		t.Fatalf("drained %d, want 1000", got)
	}
}
