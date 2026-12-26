package tools

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tjcoder-labs/cli/internal/session"
)

// run_command wait-then-promote.
//
// A foreground run_command starts the process, waits up to wait_ms for it
// to finish and, if it did, returns the same output and error as the old
// synchronous CombinedOutput path (no extra footer). If it is still
// running when the window closes, the SAME
// process is promoted to a background job: the output buffered so far is
// written to the job log, later output keeps streaming there, and the call
// returns the partial output plus the job id. Nothing is re-run. The job
// dir is only created on promotion, so fast commands never touch disk.
//
// This builds on TJ's async-run-command branch (c677157): the runner-side
// result queue and resume hook come from there; the wait window, in-place
// promotion, timeout handling and job-dir fallback are new.

const (
	// defaultWaitMS is how long a foreground command may run before it is
	// promoted to a background job.
	defaultWaitMS = 1500
	// maxWaitMS caps wait_ms so one call cannot hold a turn for too long.
	maxWaitMS = 300_000
	// liveOutputCap bounds the in-memory copy of a command's output. The
	// job log on disk (after promotion) keeps everything.
	liveOutputCap = 1 << 20
	// pipeWaitDelay bounds how long Wait keeps reading after the process
	// exits (or is killed) when a grandchild still holds the output pipe.
	pipeWaitDelay = 2 * time.Second
	// deadlineMargin is how long before the caller's context deadline a
	// still-running command is promoted, so the promotion result (and, over
	// the MCP relay, its reply POST) still reaches the caller in time.
	deadlineMargin = 5 * time.Second
)

type defaultWaitKey struct{}

// WithDefaultWait sets run_command's wait window for calls on ctx that give
// no wait_ms. MCP hosts use it: their callers cannot receive a promoted
// job's final result, so they should wait for the inline result.
func WithDefaultWait(ctx context.Context, d time.Duration) context.Context {
	return context.WithValue(ctx, defaultWaitKey{}, d)
}

// HasDefaultWait reports whether ctx carries wait window d (for tests of
// hosts that set it).
func HasDefaultWait(ctx context.Context, d time.Duration) bool {
	v, ok := ctx.Value(defaultWaitKey{}).(time.Duration)
	return ok && v == d
}

// defaultWaitFrom is the wait window for a call without wait_ms.
func defaultWaitFrom(ctx context.Context) time.Duration {
	if ctx != nil {
		if d, ok := ctx.Value(defaultWaitKey{}).(time.Duration); ok && d >= 0 {
			return d
		}
	}
	return time.Duration(defaultWaitMS) * time.Millisecond
}

// capWaitToDeadline keeps the wait window inside the caller's deadline:
// a command still running near the deadline is promoted (and keeps
// running) instead of being killed with the call and losing its result.
func capWaitToDeadline(ctx context.Context, wait time.Duration) time.Duration {
	if wait < 0 || ctx == nil {
		return wait
	}
	dl, ok := ctx.Deadline()
	if !ok {
		return wait
	}
	limit := time.Until(dl) - deadlineMargin
	if limit < 0 {
		limit = 0
	}
	if wait > limit {
		return limit
	}
	return wait
}

// liveOutput is the combined stdout/stderr sink of a running command. It
// is safe for concurrent use: exec's copy goroutine writes while the tool
// snapshots it, and attach hands the stream over to a job log on promotion.
type liveOutput struct {
	mu           sync.Mutex
	buf          []byte
	droppedFront bool
	file         *os.File
}

func (o *liveOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.file != nil {
		_, _ = o.file.Write(p) // a full disk must not kill the command
		// After promotion the job log holds the full stream; the
		// in-memory copy is only a snapshot, so it may cap.
		o.buf = append(o.buf, p...)
		if len(o.buf) > liveOutputCap {
			keep := liveOutputCap / 2
			o.buf = append([]byte(nil), o.buf[len(o.buf)-keep:]...)
			o.droppedFront = true
		}
		return len(p), nil
	}
	// Before promotion, keep everything so an inline finish is
	// byte-for-byte truncateOutput of the full combined output.
	o.buf = append(o.buf, p...)
	return len(p), nil
}

// attach writes everything buffered so far to f and makes f receive all
// later output, under the same lock as Write so no bytes are lost or
// duplicated across the handover.
func (o *liveOutput) attach(f *os.File) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.droppedFront {
		if _, err := f.WriteString("...[earlier output dropped]...\n"); err != nil {
			return err
		}
	}
	if _, err := f.Write(o.buf); err != nil {
		return err
	}
	o.file = f
	return nil
}

// detach stops writing to the job log (the caller closes it).
func (o *liveOutput) detach() {
	o.mu.Lock()
	o.file = nil
	o.mu.Unlock()
}

func (o *liveOutput) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	text := string(o.buf)
	if o.droppedFront {
		text = "...[earlier output dropped]...\n" + text
	}
	return truncateOutput(text)
}

// liveCommand is a started foreground command. done closes after Wait has
// reaped the process, so no zombie outlives it.
type liveCommand struct {
	cmd     *exec.Cmd
	out     *liveOutput
	timeout time.Duration
	started time.Time
	cancel  context.CancelFunc
	runCtx  context.Context
	done    chan struct{}
	// Set before done closes.
	waitErr error
	ended   time.Time
}

// startLiveCommand starts bash -lc shellCmd in its own process group with
// a timeout that is independent of the caller's context, so the process
// can outlive a turn once promoted. timeout kills the whole group.
func startLiveCommand(shellCmd, dir string, timeout time.Duration, extraEnv []string, detach bool) (*liveCommand, error) {
	runCtx, cancel := context.WithTimeout(context.Background(), timeout)
	cmd := exec.CommandContext(runCtx, "bash", "-lc", shellCmd)
	cmd.Dir = dir
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	isolateProcessGroup(cmd, detach)
	cmd.Cancel = func() error { return killProcessTree(cmd) }
	cmd.WaitDelay = pipeWaitDelay
	out := &liveOutput{}
	cmd.Stdout = out
	cmd.Stderr = out
	// Stdin stays nil (/dev/null): a command that reads input gets EOF
	// instead of hanging until its timeout. use_pty covers real terminals.
	lc := &liveCommand{cmd: cmd, out: out, timeout: timeout, cancel: cancel, runCtx: runCtx, done: make(chan struct{})}
	lc.started = time.Now()
	if err := cmd.Start(); err != nil {
		cancel()
		return nil, err
	}
	go func() {
		lc.waitErr = cmd.Wait()
		lc.ended = time.Now()
		cancel()
		close(lc.done)
	}()
	return lc, nil
}

// kill stops the command (and its group) and waits for it to be reaped.
func (lc *liveCommand) kill() {
	lc.cancel()
	<-lc.done
}

// timedOut reports whether the command was killed by its own timeout.
func (lc *liveCommand) timedOut() bool {
	return errors.Is(lc.runCtx.Err(), context.DeadlineExceeded) && lc.waitErr != nil
}

func (lc *liveCommand) exitCode() int {
	if lc.cmd.ProcessState == nil {
		return -1
	}
	return lc.cmd.ProcessState.ExitCode()
}

// status is the one-line footer for a finished command.
func (lc *liveCommand) status() string {
	d := lc.ended.Sub(lc.started).Round(time.Millisecond)
	if lc.timedOut() {
		return fmt.Sprintf("[timed out after %s and was killed · ran %s]", lc.timeout, d)
	}
	return fmt.Sprintf("[exit code %d · %s]", lc.exitCode(), d)
}

// failure is the tool error for a finished command, nil on success. It
// matches the synchronous path's "command failed: ..." wording.
func (lc *liveCommand) failure() error {
	if lc.timedOut() {
		return fmt.Errorf("command failed: timed out after %s", lc.timeout)
	}
	if lc.waitErr != nil {
		return fmt.Errorf("command failed: %w", lc.waitErr)
	}
	return nil
}

// inlineResult is the result of a command that finished without being
// promoted. Content and error match main's CombinedOutput path: truncated
// output only (no exit-code footer), and "command failed: %w" wrapping
// the process error, including a timeout or cancel kill.
func (lc *liveCommand) inlineResult(note string) (Result, error) {
	text := withSudoNote(note, lc.out.String())
	if lc.waitErr != nil {
		return Result{Content: text, Preview: preview(text)}, fmt.Errorf("command failed: %w", lc.waitErr)
	}
	return Result{Content: text, Preview: preview(text)}, nil
}

// finishedResult is the final result of a promoted job: output plus a
// status footer (exit code or timeout, and duration).
func (lc *liveCommand) finishedResult(note string) (Result, error) {
	text := lc.out.String()
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	text = withSudoNote(note, text+lc.status())
	return Result{Content: text, Preview: preview(text)}, lc.failure()
}

// usableJobRoot reports whether root can host .ergo-cli-go/jobs: it must
// be set and must not be a filesystem root. A tunnel started from / on
// macOS has / as its workspace, which is read-only (sealed system volume).
func usableJobRoot(root string) bool {
	root = strings.TrimSpace(root)
	if root == "" {
		return false
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return false
	}
	return abs != filepath.VolumeName(abs)+string(filepath.Separator)
}

// jobsBaseDir returns (and creates) the directory that holds job dirs:
// <workspace>/.ergo-cli-go/jobs, else <UserCacheDir>/coder/jobs, else
// <TempDir>/coder/jobs. It never creates anything at a filesystem root.
func jobsBaseDir(workspaceRoot string) (string, error) {
	var candidates []string
	if usableJobRoot(workspaceRoot) {
		candidates = append(candidates, filepath.Join(workspaceRoot, ".ergo-cli-go", "jobs"))
	}
	if cache, err := os.UserCacheDir(); err == nil && usableJobRoot(cache) {
		candidates = append(candidates, filepath.Join(cache, "coder", "jobs"))
	}
	if tmp := os.TempDir(); usableJobRoot(tmp) {
		candidates = append(candidates, filepath.Join(tmp, "coder", "jobs"))
	}
	var lastErr error = errors.New("no usable job directory (workspace, user cache and temp dirs all unavailable)")
	for _, dir := range candidates {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			lastErr = err
			continue
		}
		return dir, nil
	}
	return "", lastErr
}

// canPromote reports whether env can track a background job.
func canPromote(env ExecEnv) bool {
	return env.SessionState != nil && env.PersistSession != nil && env.BackgroundJobMu != nil
}

// runForeground runs a local, non-PTY foreground command with the wait
// window. wait < 0 means never promote (run_test, headless callers):
// wait for the command, its timeout, or ctx.
func runForeground(ctx context.Context, env ExecEnv, command, cwd, dir, shellCmd string, timeout, wait time.Duration, extraEnv []string, detach bool, note string, ended ...func()) (Result, error) {
	lc, err := startLiveCommand(shellCmd, dir, timeout, extraEnv, detach)
	if err != nil {
		for _, fn := range ended {
			fn()
		}
		return Result{}, fmt.Errorf("command failed: %w", err)
	}
	if len(ended) > 0 {
		// Once the process is gone, however it ended and whoever waits.
		go func() {
			<-lc.done
			for _, fn := range ended {
				fn()
			}
		}()
	}
	if !canPromote(env) {
		wait = -1
	}
	wait = capWaitToDeadline(ctx, wait)
	var window <-chan time.Time
	if wait >= 0 {
		t := time.NewTimer(wait)
		defer t.Stop()
		window = t.C
	}
	select {
	case <-lc.done:
		return lc.inlineResult(note)
	case <-ctx.Done():
		// Cancelled before promotion: same as the old CombinedOutput
		// path, the command dies with the call and the error is the
		// process error (typically "command failed: signal: killed").
		lc.kill()
		return lc.inlineResult(note)
	case <-window:
	}
	res, promoted, perr := promoteLiveCommand(env, lc, command, cwd)
	if promoted {
		return res, nil
	}
	// Could not create a job (no writable job dir, persistence failed):
	// keep waiting synchronously rather than abandoning the process.
	select {
	case <-lc.done:
		res, err := lc.inlineResult(note)
		if perr != nil {
			res.Content += "\n[not promoted to a background job: " + perr.Error() + "]"
		}
		return res, err
	case <-ctx.Done():
		lc.kill()
		return lc.inlineResult(note)
	}
}

// promoteLiveCommand turns a running command into a background job without
// restarting it. It returns promoted=false (and leaves the process alone)
// when the job cannot be recorded.
func promoteLiveCommand(env ExecEnv, lc *liveCommand, command, cwd string) (Result, bool, error) {
	base, err := jobsBaseDir(env.WorkspaceRoot)
	if err != nil {
		return Result{}, false, fmt.Errorf("create job dir: %w", err)
	}
	jobID := fmt.Sprintf("job-%d", time.Now().UnixNano())
	jobDir := filepath.Join(base, jobID)
	if err := os.MkdirAll(jobDir, 0o700); err != nil {
		return Result{}, false, fmt.Errorf("create job dir: %w", err)
	}
	logPath := filepath.Join(jobDir, "output.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		return Result{}, false, fmt.Errorf("create log file: %w", err)
	}
	if err := lc.out.attach(logFile); err != nil {
		logFile.Close()
		return Result{}, false, fmt.Errorf("write log file: %w", err)
	}
	partial := lc.out.String()
	job := session.BackgroundJob{
		ID:          jobID,
		Command:     command,
		Cwd:         cwd,
		Status:      "running",
		StartedAt:   lc.started.UTC().Format(time.RFC3339),
		OutputPath:  logPath,
		SessionPath: filepath.Join(jobDir, "session.json"),
	}
	env.BackgroundJobMu.Lock()
	env.SessionState.BackgroundJobs = append(env.SessionState.BackgroundJobs, job)
	env.BackgroundJobMu.Unlock()
	syncJobState(env)

	go func() {
		<-lc.done
		lc.out.detach()
		logFile.Close()
		final := job
		final.CompletedAt = lc.ended.UTC().Format(time.RFC3339)
		ferr := lc.failure()
		if ferr != nil {
			final.Status = "failed"
			final.Error = ferr.Error()
		} else {
			final.Status = "completed"
		}
		setBackgroundJob(env, jobID, final)
		syncJobState(env)
		res, _ := lc.finishedResult("")
		head := fmt.Sprintf("run_command job %s (promoted after the wait window) finished: %s\n$ %s\n", jobID, final.Status, command)
		res.Content = head + res.Content
		res.Preview = preview(res.Content)
		if env.AsyncResult != nil {
			env.AsyncResult("run_command", res, ferr)
			return
		}
		msg := res.Content
		if ferr != nil {
			msg += "\nerror: " + ferr.Error()
		}
		notifyBackgroundJob(env, msg)
		_ = persistBackgroundJobUpdate(env)
	}()

	var b strings.Builder
	fmt.Fprintf(&b, "Still running after %s; promoted to background job %s (same process, not restarted; killed after timeout %s).\n", time.Since(lc.started).Round(time.Millisecond), jobID, lc.timeout)
	if env.AsyncResult != nil {
		b.WriteString("Its final output and exit code will be delivered to this conversation when it finishes. ")
	}
	fmt.Fprintf(&b, "Use background_job with job_id %s to read its status and output.\n", jobID)
	if strings.TrimSpace(partial) == "" {
		b.WriteString("No output yet.")
	} else {
		b.WriteString("Output so far:\n")
		b.WriteString(partial)
	}
	text := b.String()
	return Result{Content: text, Preview: preview(text)}, true, nil
}

// syncJobState persists the session's job list without a conversation
// notice (the TUI saves on its event loop; others save directly).
func syncJobState(env ExecEnv) {
	if env.SyncSession != nil {
		env.SyncSession()
		return
	}
	if env.PersistSession != nil {
		_ = env.PersistSession()
	}
}

// setBackgroundJob replaces job id's record without emitting the generic
// "Background job X completed." notice; promoted commands deliver their
// own, richer result.
func setBackgroundJob(env ExecEnv, id string, job session.BackgroundJob) {
	env.BackgroundJobMu.Lock()
	defer env.BackgroundJobMu.Unlock()
	for i := range env.SessionState.BackgroundJobs {
		if env.SessionState.BackgroundJobs[i].ID == id {
			env.SessionState.BackgroundJobs[i] = job
			return
		}
	}
}
