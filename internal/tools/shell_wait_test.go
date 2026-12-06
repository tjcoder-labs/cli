package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/session"
)

type asyncCapture struct {
	toolName string
	res      Result
	err      error
}

// waitHarness is an interactive-style env: job tracking plus an
// AsyncResult sink (the runner's queue in the TUI).
func waitHarness(t *testing.T) (ExecEnv, <-chan asyncCapture) {
	t.Helper()
	ch := make(chan asyncCapture, 4)
	env := ExecEnv{
		WorkspaceRoot:   t.TempDir(),
		SessionState:    &session.State{},
		BackgroundJobMu: &sync.Mutex{},
		PersistSession:  func() error { return nil },
		AsyncResult: func(toolName string, res Result, err error) {
			ch <- asyncCapture{toolName, res, err}
		},
	}
	return env, ch
}

func runCmd(t *testing.T, env ExecEnv, args string) (Result, error, time.Duration) {
	t.Helper()
	start := time.Now()
	res, err := (runCommandTool{}).Execute(context.Background(), json.RawMessage(args), env)
	return res, err, time.Since(start)
}

func awaitAsync(t *testing.T, ch <-chan asyncCapture) asyncCapture {
	t.Helper()
	select {
	case got := <-ch:
		return got
	case <-time.After(15 * time.Second):
		t.Fatal("async result was never delivered")
	}
	return asyncCapture{}
}

func jobs(env ExecEnv) []session.BackgroundJob {
	env.BackgroundJobMu.Lock()
	defer env.BackgroundJobMu.Unlock()
	return append([]session.BackgroundJob(nil), env.SessionState.BackgroundJobs...)
}

func TestRunCommandFastReturnsInlineWithoutJob(t *testing.T) {
	env, ch := waitHarness(t)
	res, err, _ := runCmd(t, env, `{"command":"echo inline-hello"}`)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if res.Content != "inline-hello\n" {
		t.Fatalf("inline result = %q, want exact CombinedOutput of echo", res.Content)
	}
	if strings.Contains(res.Content, "job-") || len(jobs(env)) != 0 {
		t.Fatalf("fast command must not become a job: %q", res.Content)
	}
	// Job dir is created lazily: a fast command never touches disk.
	if _, err := os.Stat(filepath.Join(env.WorkspaceRoot, ".ergo-cli-go")); !os.IsNotExist(err) {
		t.Fatalf(".ergo-cli-go created for an inline command (stat err=%v)", err)
	}
	select {
	case got := <-ch:
		t.Fatalf("inline command must not post an async result: %+v", got)
	case <-time.After(200 * time.Millisecond):
	}
}

// TestRunCommandInlineMatchesMainSyncFormat is the contract: a command
// that finishes inside wait_ms returns the same content and error as
// main's synchronous CombinedOutput path, for success and failure.
func TestRunCommandInlineMatchesMainSyncFormat(t *testing.T) {
	dir := t.TempDir()
	env, _ := waitHarness(t)

	cases := []struct {
		name    string
		command string
	}{
		{"success", "echo inline-hello"},
		{"success no output", "true"},
		{"failure stdout and stderr", "echo oops-out; echo oops-err >&2; exit 3"},
		{"failure no output", "exit 7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wantRes, wantErr := mainSyncCombined(t, tc.command, dir, 20*time.Second, context.Background())
			res, err, _ := runCmd(t, env, `{"command":`+strconv.Quote(tc.command)+`,"cwd":`+strconv.Quote(dir)+`}`)
			assertInlineMatchesMain(t, res, err, wantRes, wantErr)
		})
	}

	// Headless (no session, never promotes) must match too.
	t.Run("headless success and failure", func(t *testing.T) {
		headless := ExecEnv{WorkspaceRoot: dir}
		for _, command := range []string{"echo headless-ok", "echo bad-out; exit 2"} {
			wantRes, wantErr := mainSyncCombined(t, command, dir, 20*time.Second, context.Background())
			res, err, _ := runCmd(t, headless, `{"command":`+strconv.Quote(command)+`,"cwd":`+strconv.Quote(dir)+`}`)
			assertInlineMatchesMain(t, res, err, wantRes, wantErr)
		}
	})
}

// mainSyncCombined is main's run_command CombinedOutput path: truncated
// output, and "command failed: %w" on any process error.
func mainSyncCombined(t *testing.T, command, dir string, timeout time.Duration, ctx context.Context) (Result, error) {
	t.Helper()
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "bash", "-lc", command)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	text := truncateOutput(string(out))
	res := Result{Content: text, Preview: preview(text)}
	if err != nil {
		return res, fmt.Errorf("command failed: %w", err)
	}
	return res, nil
}

func assertInlineMatchesMain(t *testing.T, gotRes Result, gotErr error, wantRes Result, wantErr error) {
	t.Helper()
	if gotRes.Content != wantRes.Content {
		t.Fatalf("content %q, want %q (main sync format)", gotRes.Content, wantRes.Content)
	}
	if gotRes.Preview != wantRes.Preview {
		t.Fatalf("preview %q, want %q", gotRes.Preview, wantRes.Preview)
	}
	switch {
	case wantErr == nil && gotErr != nil:
		t.Fatalf("unexpected error: %v", gotErr)
	case wantErr != nil && gotErr == nil:
		t.Fatalf("expected error %v, got nil", wantErr)
	case wantErr != nil && gotErr.Error() != wantErr.Error():
		t.Fatalf("error %q, want %q", gotErr.Error(), wantErr.Error())
	}
}

// TestRunCommandPromotesSameProcess is the real non-blocking proof: a 2s
// command with wait_ms=200 returns in well under 2s with its partial
// output and a job id, then finishes in the same process (no re-run).
func TestRunCommandPromotesSameProcess(t *testing.T) {
	env, ch := waitHarness(t)
	runs := filepath.Join(t.TempDir(), "runs")
	cmd := `echo run >> ` + runs + `; echo before-promote; sleep 2; echo after-promote`
	res, err, elapsed := runCmd(t, env, `{"command":`+strconv.Quote(cmd)+`,"wait_ms":200,"timeout_seconds":20}`)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if elapsed > 1500*time.Millisecond {
		t.Fatalf("run_command blocked for %v; expected promotion after ~200ms", elapsed)
	}
	if !strings.Contains(res.Content, "promoted to background job job-") || !strings.Contains(res.Content, "before-promote") {
		t.Fatalf("promotion result missing job id or partial output: %q", res.Content)
	}
	if strings.Contains(res.Content, "after-promote") {
		t.Fatalf("partial output cannot include later output: %q", res.Content)
	}
	js := jobs(env)
	if len(js) != 1 || js[0].Status != "running" {
		t.Fatalf("jobs = %+v, want one running job", js)
	}
	got := awaitAsync(t, ch)
	if got.toolName != "run_command" || got.err != nil {
		t.Fatalf("async = %+v", got)
	}
	for _, want := range []string{"before-promote", "after-promote", "[exit code 0 · "} {
		if !strings.Contains(got.res.Content, want) {
			t.Fatalf("final result missing %q: %q", want, got.res.Content)
		}
	}
	data, _ := os.ReadFile(runs)
	if n := strings.Count(string(data), "run"); n != 1 {
		t.Fatalf("command ran %d times, want exactly 1 (promotion must not re-run)", n)
	}
	logData, _ := os.ReadFile(jobs(env)[0].OutputPath)
	if strings.Count(string(logData), "before-promote") != 1 || !strings.Contains(string(logData), "after-promote") {
		t.Fatalf("job log must carry buffered + later output exactly once: %q", logData)
	}
	if st := jobs(env)[0].Status; st != "completed" {
		t.Fatalf("job status = %q, want completed", st)
	}
}

func TestRunCommandWaitZeroAndBackgroundReturnImmediately(t *testing.T) {
	env, ch := waitHarness(t)
	res, err, elapsed := runCmd(t, env, `{"command":"sleep 1; echo zero","wait_ms":0}`)
	if err != nil || elapsed > 700*time.Millisecond || !strings.Contains(res.Content, "job-") {
		t.Fatalf("wait_ms=0: err=%v elapsed=%v content=%q", err, elapsed, res.Content)
	}
	if got := awaitAsync(t, ch); !strings.Contains(got.res.Content, "zero") {
		t.Fatalf("final output missing: %q", got.res.Content)
	}
	// background=true keeps its old contract (job id at once, notice on
	// completion rather than an async result).
	res, err, elapsed = runCmd(t, env, `{"command":"sleep 1","background":true}`)
	if err != nil || elapsed > 700*time.Millisecond || !strings.Contains(res.Content, "Started background job") {
		t.Fatalf("background=true: err=%v elapsed=%v content=%q", err, elapsed, res.Content)
	}
}

func TestRunCommandPromotedHonorsTimeoutAndKillsTree(t *testing.T) {
	env, ch := waitHarness(t)
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	cmd := `sleep 30 & echo $! > ` + pidFile + `; wait`
	start := time.Now()
	res, err, _ := runCmd(t, env, `{"command":`+strconv.Quote(cmd)+`,"wait_ms":100,"timeout_seconds":1}`)
	if err != nil || !strings.Contains(res.Content, "job-") {
		t.Fatalf("expected promotion: err=%v %q", err, res.Content)
	}
	got := awaitAsync(t, ch)
	if took := time.Since(start); took > 6*time.Second {
		t.Fatalf("timeout_seconds=1 not honored for a promoted job: took %v", took)
	}
	if got.err == nil || !strings.Contains(got.err.Error(), "timed out") || !strings.Contains(got.res.Content, "[timed out after 1s") {
		t.Fatalf("expected timeout failure, got err=%v content=%q", got.err, got.res.Content)
	}
	if st := jobs(env)[0].Status; st != "failed" {
		t.Fatalf("job status = %q, want failed", st)
	}
	assertProcessGone(t, pidFile)
}

func TestRunCommandSyncTimeoutWithoutJobTracking(t *testing.T) {
	// Headless callers (no session) never promote; timeout still kills.
	env := ExecEnv{WorkspaceRoot: t.TempDir()}
	res, err, elapsed := runCmd(t, env, `{"command":"echo started; sleep 30","timeout_seconds":1}`)
	if elapsed > 6*time.Second {
		t.Fatalf("timeout not honored: %v", elapsed)
	}
	// Same error as main's CombinedOutput+CommandContext path.
	if err == nil || !strings.Contains(err.Error(), "command failed:") || !strings.Contains(res.Content, "started") {
		t.Fatalf("err=%v content=%q", err, res.Content)
	}
	if strings.Contains(res.Content, "[timed out") || strings.Contains(res.Content, "[exit code") {
		t.Fatalf("inline timeout must not add a status footer: %q", res.Content)
	}
}

func TestRunCommandCancelBeforePromotionKills(t *testing.T) {
	env, _ := waitHarness(t)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(200*time.Millisecond, cancel)
	start := time.Now()
	_, err := (runCommandTool{}).Execute(ctx, json.RawMessage(`{"command":"sleep 30","wait_ms":10000}`), env)
	if err == nil || !strings.Contains(err.Error(), "command failed:") || time.Since(start) > 5*time.Second {
		t.Fatalf("cancel: err=%v after %v", err, time.Since(start))
	}
	if strings.Contains(err.Error(), "cancelled") {
		t.Fatalf("inline cancel must use the process error, not a custom cancelled wrapper: %v", err)
	}
	if len(jobs(env)) != 0 {
		t.Fatal("a cancelled command must not be promoted")
	}
}

func TestRunCommandFailedOutputPreserved(t *testing.T) {
	env, ch := waitHarness(t)
	res, err, _ := runCmd(t, env, `{"command":"echo oops-out; echo oops-err >&2; exit 3"}`)
	if err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Fatalf("err = %v", err)
	}
	if res.Content != "oops-out\noops-err\n" {
		t.Fatalf("failed inline content = %q, want CombinedOutput of stdout+stderr", res.Content)
	}
	if strings.Contains(res.Content, "[exit code") {
		t.Fatalf("inline failure must not add a status footer: %q", res.Content)
	}
	// Promoted failure keeps its output too.
	if _, err, _ := runCmd(t, env, `{"command":"sleep 0.5; echo late-bad >&2; exit 4","wait_ms":50}`); err != nil {
		t.Fatalf("promotion err: %v", err)
	}
	got := awaitAsync(t, ch)
	if got.err == nil || !strings.Contains(got.res.Content, "late-bad") || !strings.Contains(got.res.Content, "[exit code 4 · ") {
		t.Fatalf("promoted failure: err=%v content=%q", got.err, got.res.Content)
	}
}

func TestRunCommandUsePtyStaysSynchronous(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no pty")
	}
	env, _ := waitHarness(t)
	res, err, elapsed := runCmd(t, env, `{"command":"sleep 0.4; test -t 1 && echo is-a-tty","use_pty":true,"wait_ms":0}`)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !strings.Contains(res.Content, "is-a-tty") || strings.Contains(res.Content, "job-") || elapsed < 400*time.Millisecond {
		t.Fatalf("use_pty must run synchronously in a tty: elapsed=%v %q", elapsed, res.Content)
	}
	if len(jobs(env)) != 0 {
		t.Fatal("use_pty must not promote")
	}
}

func TestRunCommandStdinIsNotAttached(t *testing.T) {
	env, _ := waitHarness(t)
	// cat with no input must see EOF, not hang until its timeout.
	res, err, elapsed := runCmd(t, env, `{"command":"cat; echo stdin-eof","timeout_seconds":5}`)
	if err != nil || !strings.Contains(res.Content, "stdin-eof") || elapsed > 2*time.Second {
		t.Fatalf("err=%v elapsed=%v %q", err, elapsed, res.Content)
	}
}

func TestRunTestStaysSynchronous(t *testing.T) {
	env, ch := waitHarness(t)
	res, err := (runTestTool{}).Execute(context.Background(), json.RawMessage(`{"command":"sleep 2; echo sync-test"}`), env)
	if err != nil || !strings.Contains(res.Content, "sync-test") || strings.Contains(res.Content, "job-") {
		t.Fatalf("run_test must wait for its result: err=%v %q", err, res.Content)
	}
	select {
	case got := <-ch:
		t.Fatalf("run_test must not use the async path: %+v", got)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestJobsBaseDirFallsBackFromEmptyAndRoot(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache) // darwin: UserCacheDir is $HOME/Library/Caches
	want, err := os.UserCacheDir()
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range []string{"", "/", "  ", string(filepath.Separator)} {
		dir, err := jobsBaseDir(root)
		if err != nil {
			t.Fatalf("root %q: %v", root, err)
		}
		if dir != filepath.Join(want, "coder", "jobs") {
			t.Fatalf("root %q: dir = %q, want under user cache %q", root, dir, want)
		}
	}
	// No usable cache dir: fall back to the temp dir.
	tmp := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("HOME", "")
	t.Setenv("TMPDIR", tmp)
	if runtime.GOOS == "linux" {
		dir, err := jobsBaseDir("/")
		if err != nil || dir != filepath.Join(tmp, "coder", "jobs") {
			t.Fatalf("temp fallback: dir=%q err=%v", dir, err)
		}
	}
	// A real workspace keeps the old layout.
	ws := t.TempDir()
	if dir, err := jobsBaseDir(ws); err != nil || dir != filepath.Join(ws, ".ergo-cli-go", "jobs") {
		t.Fatalf("workspace: dir=%q err=%v", dir, err)
	}
}

// TestRunCommandPromotesWithRootWorkspace reproduces the macOS tunnel
// started from /: promotion must use the fallback, never /.ergo-cli-go.
func TestRunCommandPromotesWithRootWorkspace(t *testing.T) {
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache)
	t.Setenv("HOME", cache)
	env, ch := waitHarness(t)
	env.WorkspaceRoot = "/"
	res, err, _ := runCmd(t, env, `{"command":"sleep 0.5; echo from-root","wait_ms":50,"cwd":"`+t.TempDir()+`"}`)
	if err != nil || !strings.Contains(res.Content, "job-") {
		t.Fatalf("err=%v %q", err, res.Content)
	}
	out := jobs(env)[0].OutputPath
	if strings.HasPrefix(out, "/.ergo-cli-go") || !strings.HasPrefix(out, cache) {
		t.Fatalf("job log %q must live under the user cache %q", out, cache)
	}
	if got := awaitAsync(t, ch); !strings.Contains(got.res.Content, "from-root") {
		t.Fatalf("final output: %q", got.res.Content)
	}
	// background=true uses the same fallback.
	res, err, _ = runCmd(t, env, `{"command":"true","background":true}`)
	if err != nil || !strings.Contains(res.Content, "Started background job") {
		t.Fatalf("background from /: err=%v %q", err, res.Content)
	}
}

// TestRunCommandPromotedWithoutAsyncSinkPostsNotice covers MCP callers:
// no AsyncResult, so the final result becomes a background_job notice.
func TestRunCommandPromotedWithoutAsyncSinkPostsNotice(t *testing.T) {
	env, _ := waitHarness(t)
	env.AsyncResult = nil
	notices := make(chan string, 2)
	env.NotifyBackgroundJob = func(m client.Message) { notices <- m.Content }
	res, err, _ := runCmd(t, env, `{"command":"sleep 0.3; echo noticed","wait_ms":50}`)
	if err != nil || strings.Contains(res.Content, "delivered to this conversation") {
		t.Fatalf("err=%v %q", err, res.Content)
	}
	select {
	case n := <-notices:
		if !strings.Contains(n, "noticed") || !strings.Contains(n, "finished: completed") {
			t.Fatalf("notice = %q", n)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no notice for promoted job without async sink")
	}
}

func assertProcessGone(t *testing.T, pidFile string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("read pid: %v", err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !processAlive(pid) {
			return
		}
		// Reparented zombies count as gone (killed, awaiting init).
		if st, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat"); err == nil && strings.Contains(string(st), ") Z ") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("grandchild %d survived the timeout kill", pid)
}
