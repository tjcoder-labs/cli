package tools

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/session"
)

// asyncHarness builds an ExecEnv whose AsyncResult callback records the
// terminal result and signals a channel, so tests can assert that
// run_command returned immediately and delivered its output later.
func asyncHarness(t *testing.T) (ExecEnv, <-chan asyncCapture) {
	t.Helper()
	state := &session.State{}
	ch := make(chan asyncCapture, 4)
	env := ExecEnv{
		WorkspaceRoot:   t.TempDir(),
		SessionState:    state,
		BackgroundJobMu: &sync.Mutex{},
		PersistSession:  func() error { return nil },
		AsyncResult: func(toolName string, res Result, err error) {
			ch <- asyncCapture{toolName: toolName, res: res, err: err}
		},
	}
	return env, ch
}

type asyncCapture struct {
	toolName string
	res      Result
	err      error
}

// TestRunCommandReturnsImmediatelyWithJobID is the core contract: a plain
// (non-background) run_command must return at once with a job id instead
// of blocking the turn for timeout_seconds.
func TestRunCommandReturnsImmediatelyWithJobID(t *testing.T) {
	env, ch := asyncHarness(t)

	start := time.Now()
	res, err := (runCommandTool{}).Execute(context.Background(), json.RawMessage(`{
		"command": "echo async-hello",
		"timeout_seconds": 30
	}`), env)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	// The command sleeps 30s if it were synchronous; returning in under a
	// couple of seconds proves the call did not block.
	if elapsed > 5*time.Second {
		t.Fatalf("run_command blocked for %v; expected immediate return", elapsed)
	}
	if !strings.Contains(res.Content, "job-") {
		t.Fatalf("result should reference a job id: %q", res.Content)
	}

	select {
	case got := <-ch:
		if got.toolName != "run_command" {
			t.Fatalf("toolName = %q, want run_command", got.toolName)
		}
		if got.err != nil {
			t.Fatalf("async result error: %v", got.err)
		}
		if !strings.Contains(got.res.Content, "async-hello") {
			t.Fatalf("async output missing command output: %q", got.res.Content)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("async result was never delivered")
	}
}

// TestRunCommandAsyncRecordsJobInSession verifies the job is tracked so
// background_job can read it, exactly like background=true.
func TestRunCommandAsyncRecordsJobInSession(t *testing.T) {
	env, ch := asyncHarness(t)

	if _, err := (runCommandTool{}).Execute(context.Background(), json.RawMessage(`{
		"command": "echo tracked"
	}`), env); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	select {
	case <-ch:
	case <-time.After(20 * time.Second):
		t.Fatal("async result was never delivered")
	}

	env.BackgroundJobMu.Lock()
	jobs := append([]session.BackgroundJob(nil), env.SessionState.BackgroundJobs...)
	env.BackgroundJobMu.Unlock()
	if len(jobs) != 1 {
		t.Fatalf("got %d background jobs, want 1", len(jobs))
	}
	if jobs[0].Status != "completed" {
		t.Fatalf("job status = %q, want completed", jobs[0].Status)
	}
	if jobs[0].Command != "echo tracked" {
		t.Fatalf("job command = %q", jobs[0].Command)
	}
}

// TestRunCommandAsyncReportsFailure verifies a non-zero exit is delivered
// as an error through AsyncResult rather than silently succeeding.
func TestRunCommandAsyncReportsFailure(t *testing.T) {
	env, ch := asyncHarness(t)

	if _, err := (runCommandTool{}).Execute(context.Background(), json.RawMessage(`{
		"command": "exit 3"
	}`), env); err != nil {
		t.Fatalf("Execute itself should not fail for an async command: %v", err)
	}
	select {
	case got := <-ch:
		if got.err == nil {
			t.Fatal("expected an async error for a non-zero exit")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("async result was never delivered")
	}
}

// TestRunTestStaysSynchronous guards the deliberate exception: run_test
// must block so its result is in-hand before the next model call.
func TestRunTestStaysSynchronous(t *testing.T) {
	env, ch := asyncHarness(t)

	res, err := (runTestTool{}).Execute(context.Background(), json.RawMessage(`{
		"command": "echo sync-test"
	}`), env)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(res.Content, "sync-test") {
		t.Fatalf("run_test should return output synchronously, got %q", res.Content)
	}
	select {
	case got := <-ch:
		t.Fatalf("run_test must not use the async path, but AsyncResult fired: %+v", got)
	case <-time.After(500 * time.Millisecond):
		// correct: nothing queued
	}
}

// TestRunCommandFallsBackToSyncWithoutAsyncResult ensures headless callers
// (no AsyncResult wired) keep the original blocking behaviour.
func TestRunCommandFallsBackToSyncWithoutAsyncResult(t *testing.T) {
	env := ExecEnv{
		WorkspaceRoot:   t.TempDir(),
		SessionState:    &session.State{},
		BackgroundJobMu: &sync.Mutex{},
		PersistSession:  func() error { return nil },
	}
	res, err := (runCommandTool{}).Execute(context.Background(), json.RawMessage(`{
		"command": "echo headless"
	}`), env)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(res.Content, "headless") {
		t.Fatalf("headless run_command should return output synchronously, got %q", res.Content)
	}
}
