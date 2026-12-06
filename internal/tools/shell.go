package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/creack/pty"
	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/session"
	"github.com/tjcoder-labs/cli/internal/workspace"
)

const maxOutput = 50000

func readOutput(path string, limit int) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	text := string(data)
	if limit > 0 && len(text) > limit {
		text = text[len(text)-limit:]
	}
	return text, nil
}

func truncateOutput(text string) string {
	if len(text) <= maxOutput {
		return text
	}
	head := text[:35000]
	tail := text[len(text)-10000:]
	return head + "\n...[truncated]...\n" + tail
}

// safeCommand rejects obviously destructive patterns. sudo is not in
// this list: it is routed through the sudo gate (sudo.go) instead.
func safeCommand(command string) error {
	lower := strings.ToLower(command)
	for _, banned := range []string{
		" rm -rf /",
		"rm -rf /",
		"shutdown",
		"reboot",
		"mkfs",
		"dd if=",
		"killall",
		"pkill",
		"${var@p}",
		"${!var}",
		"eval ",
	} {
		if strings.Contains(lower, banned) {
			return fmt.Errorf("command contains disallowed pattern %q", banned)
		}
	}
	return nil
}

type runCommandTool struct{}

func (runCommandTool) Definition() client.ToolDefinition {
	return client.ToolDefinition{
		Type: "function",
		Function: client.FunctionDefinition{
			Name:        "run_command",
			Description: "Run a shell command inside the workspace with timeout protection and read its result. Set background=true for long-running or parallel work that should continue after the current turn, then use background_job to read its status and output. For background work, set check_after_seconds to be notified of progress after that many seconds instead of running a blocking status check. Output may be truncated at about 50 KB (marked ...[truncated]...). Do not use this for output the user should follow live (dev servers, tail -f, test watchers); use ui_control canvas watch mode (command + optional interval_seconds) for that, and stop the watch when done.",
			Parameters: objectSchema([]string{"command"}, map[string]any{
				"command":             stringProp("Shell command to execute."),
				"cwd":                 stringProp("Optional working directory."),
				"timeout_seconds":     numberProp("Optional timeout in seconds. Default 20, max 1800."),
				"background":          boolProp("If true, start the command in the background and return immediately with a job id. For interactive scans, prefer a command's native timeout and set timeout_seconds slightly higher."),
				"check_after_seconds": numberProp("Background jobs only: seconds to wait before a progress update is injected into the conversation so you can see status without a blocking check. Omit to only be notified when the job finishes."),
				"use_pty":             boolProp("If true, run the command in a pseudo-terminal (PTY). This is required for tools that detect if they are running in a real terminal, like bluetoothctl."),
				"workspace":           workspaceProp(),
			}),
		},
	}
}

func (runCommandTool) Execute(ctx context.Context, raw json.RawMessage, env ExecEnv) (Result, error) {
	var args struct {
		Command           string `json:"command"`
		Cwd               string `json:"cwd"`
		TimeoutSeconds    int    `json:"timeout_seconds"`
		Background        bool   `json:"background"`
		CheckAfterSeconds int    `json:"check_after_seconds"`
		UsePty            bool   `json:"use_pty"`
		Workspace         string `json:"workspace"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{}, err
	}
	if err := safeCommand(args.Command); err != nil {
		return Result{}, err
	}
	if args.TimeoutSeconds <= 0 {
		args.TimeoutSeconds = 20
	}
	if args.TimeoutSeconds > 1800 {
		args.TimeoutSeconds = 1800
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// The target workspace: the "workspace" param, a name: prefix on
	// cwd, or the active one. cwd is not confined (the command could cd
	// anywhere anyway); file tools are.
	ws, dir, err := env.pickDir(args.Workspace, args.Cwd)
	if err != nil {
		return Result{}, err
	}
	if ws.Kind == workspace.KindSSH {
		return runRemoteCommand(ctx, ws, dir, args.Command, args.TimeoutSeconds, args.CheckAfterSeconds, args.Background, env)
	}
	shellCmd := args.Command
	var sudoGrantEnv []string
	sudoNote := ""
	if IsSudoCommand(args.Command) {
		if args.Background {
			return Result{}, fmt.Errorf("%w: sudo is not supported for background commands; run it in the foreground", errSudoDenied)
		}
		grant, err := authorizeSudo(ctx, args.Command, env)
		if err != nil {
			return Result{Content: err.Error(), Preview: "sudo denied"}, err
		}
		defer grant.Close()
		sudoGrantEnv = grant.Env
		sudoNote = grant.Note
		shellCmd = sudoPrelude + args.Command
	}
	// While a gate-primed sudo ticket may be live, run anything that was
	// not authorized for sudo in its own session (no controlling tty) so
	// it cannot reuse the ticket.
	detach := sudoGrantEnv == nil && env.Sudo.TicketMayBeLive()
	if args.Background {
		return startBackgroundJob(env, args.Command, args.Cwd, args.TimeoutSeconds, args.CheckAfterSeconds, func(runCtx context.Context) (*exec.Cmd, error) {
			cmd := exec.CommandContext(runCtx, "bash", "-lc", args.Command)
			if detach {
				detachFromTerminal(cmd, false)
			}
			cmd.Dir = dir
			return cmd, nil
		}, nil)
	}

	// Non-sudo foreground commands now run asynchronously: return a job
	// id immediately and deliver the terminal result via env.AsyncResult
	// so the runner feeds it back into the loop before the next model
	// call, or resumes the turn if it already ended. Sudo stays
	// synchronous — it already blocks on the user's inline grant, and the
	// grant ticket must stay open for the process lifetime.
	if sudoGrantEnv == nil && env.AsyncResult != nil {
		return startAsyncCommand(env, args.Command, args.Cwd, args.TimeoutSeconds, dir, shellCmd, detach)
	}

	runCtx, cancel := context.WithTimeout(ctx, time.Duration(args.TimeoutSeconds)*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "bash", "-lc", shellCmd)
	cmd.Dir = dir
	if sudoGrantEnv != nil {
		cmd.Env = append(os.Environ(), sudoGrantEnv...)
	}
	if detach {
		detachFromTerminal(cmd, args.UsePty)
	}

	if args.UsePty {
		ptmx, tty, err := pty.Open()
		if err != nil {
			return Result{}, fmt.Errorf("pty open: %w", err)
		}
		defer ptmx.Close()

		cmd.Stdout = tty
		cmd.Stdin = tty
		cmd.Stderr = tty
		if err := cmd.Start(); err != nil {
			tty.Close()
			return Result{}, fmt.Errorf("pty start: %w", err)
		}
		// Once the child has the slave fd, we can close it in the parent
		// so reads on ptmx EOF when the child exits.
		tty.Close()

		var buf bytes.Buffer
		done := make(chan error, 1)
		go func() {
			_, err := io.Copy(&buf, ptmx)
			done <- err
		}()

		waitErr := make(chan error, 1)
		go func() { waitErr <- cmd.Wait() }()

		select {
		case <-runCtx.Done():
			// Context timeout or cancellation. Best-effort SIGKILL the
			// child; closing the PTY alone does not stop the process.
			_ = cmd.Process.Kill()
			<-waitErr
		case err := <-waitErr:
			// Process exited; the io.Copy goroutine will close ptmx
			// once it sees EOF, which it will because the slave fd is
			// gone. Wait for the drain so the buffer is complete.
			_ = err
			<-done
		}

		text := withSudoNote(sudoNote, truncateOutput(buf.String()))
		if cmd.ProcessState != nil && !cmd.ProcessState.Success() {
			return Result{Content: text, Preview: preview(text)}, fmt.Errorf("command failed: exit code %d", cmd.ProcessState.ExitCode())
		}
		return Result{Content: text, Preview: preview(text)}, nil
	}

	out, err := cmd.CombinedOutput()
	text := withSudoNote(sudoNote, truncateOutput(string(out)))
	if err != nil {
		return Result{Content: text, Preview: preview(text)}, fmt.Errorf("command failed: %w", err)
	}
	return Result{Content: text, Preview: preview(text)}, nil
}

func persistBackgroundJobUpdate(env ExecEnv) error {
	if env.NotifyBackgroundJob != nil {
		// The callback has already handed the canonical snapshot to the UI.
		return nil
	}
	return env.PersistSession()
}

func notifyBackgroundJob(env ExecEnv, msg string) {
	if env.NotifyBackgroundJob != nil {
		env.NotifyBackgroundJob(client.Message{Role: "system", ToolName: "background_job", Content: msg})
		return
	}
	// Standalone MCP/headless callers have no live UI callback. Keep the
	// notice in their shared session for a subsequent turn.
	env.SessionState.History = append(env.SessionState.History, client.Message{
		Role: "system", ToolName: "background_job", Content: msg,
	})
}

// startBackgroundJob runs the command built by mk detached from the
// turn, logging to the job dir, and records it in the session. onDone,
// when non-nil, is invoked (after the job is marked terminal and
// persisted) with the final job record; it lets async foreground
// commands hand their result back to the runner without blocking it.
func startBackgroundJob(env ExecEnv, command, cwd string, timeoutSeconds, checkAfterSeconds int, mk func(context.Context) (*exec.Cmd, error), onDone func(session.BackgroundJob)) (Result, error) {
	if env.SessionState == nil || env.PersistSession == nil {
		return Result{Content: "Background execution unavailable: session persistence is not configured.", Preview: "background unavailable"}, nil
	}
	if env.BackgroundJobMu == nil {
		return Result{}, fmt.Errorf("background execution unavailable: job synchronization is not configured")
	}
	jobID := fmt.Sprintf("job-%d", time.Now().UnixNano())
	jobDir := filepath.Join(env.WorkspaceRoot, ".ergo-cli-go", "jobs", jobID)
	if err := os.MkdirAll(jobDir, 0o700); err != nil {
		return Result{}, fmt.Errorf("create job dir: %w", err)
	}
	logPath := filepath.Join(jobDir, "output.log")
	job := session.BackgroundJob{
		ID:          jobID,
		Command:     command,
		Cwd:         cwd,
		Status:      "running",
		StartedAt:   time.Now().UTC().Format(time.RFC3339),
		OutputPath:  logPath,
		SessionPath: filepath.Join(jobDir, "session.json"),
	}
	env.BackgroundJobMu.Lock()
	env.SessionState.BackgroundJobs = append(env.SessionState.BackgroundJobs, job)
	env.BackgroundJobMu.Unlock()
	if env.SyncSession != nil {
		env.SyncSession()
	} else if err := env.PersistSession(); err != nil {
		return Result{}, fmt.Errorf("persist background job: %w", err)
	}

	// Background jobs must outlive the current conversation turn, so
	// they are detached from the turn context. Tying them to ctx
	// caused the job to be cancelled the moment the turn ended,
	// defeating the purpose of background execution. A generous
	// independent timeout still guards against runaway processes.
	bgTimeout := time.Duration(timeoutSeconds) * time.Second
	if bgTimeout < time.Hour {
		bgTimeout = time.Hour
	}
	runCtx, cancel := context.WithTimeout(context.Background(), bgTimeout)
	cmd, err := mk(runCtx)
	if err != nil {
		cancel()
		job.Status = "failed"
		job.Error = err.Error()
		job.CompletedAt = time.Now().UTC().Format(time.RFC3339)
		updateBackgroundJob(env, jobID, job)
		return Result{}, err
	}
	logFile, err := os.Create(logPath)
	if err != nil {
		cancel()
		job.Status = "failed"
		job.Error = fmt.Sprintf("create log file: %v", err)
		job.CompletedAt = time.Now().UTC().Format(time.RFC3339)
		updateBackgroundJob(env, jobID, job)
		return Result{}, fmt.Errorf("create log file: %w", err)
	}
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		cancel()
		logFile.Close()
		job.Status = "failed"
		job.Error = fmt.Sprintf("start command: %v", err)
		job.CompletedAt = time.Now().UTC().Format(time.RFC3339)
		updateBackgroundJob(env, jobID, job)
		return Result{}, fmt.Errorf("start background command: %w", err)
	}
	go func() {
		defer logFile.Close()
		defer cancel()
		err := cmd.Wait()
		if err != nil {
			job.Status = "failed"
			job.Error = err.Error()
		} else {
			job.Status = "completed"
		}
		job.CompletedAt = time.Now().UTC().Format(time.RFC3339)
		updateBackgroundJob(env, jobID, job)
		if onDone != nil {
			onDone(job)
		}
	}()
	// Optional recurring, non-blocking progress: while the job runs, a
	// ticker injects a short progress system message every check_after_seconds
	// so the model sees status without a blocking status command. The user
	// keeps the conversation free the whole time.
	if checkAfterSeconds > 0 {
		go watchBackgroundJobProgress(env, jobID, time.Duration(checkAfterSeconds)*time.Second)
	}
	msg := fmt.Sprintf("Started background job %s. Use background_job with job_id %s to read its status and output.", jobID, jobID)
	return Result{Content: msg, Preview: msg}, nil
}

// startAsyncCommand runs a non-sudo foreground command through the same
// detached job machinery as background=true, but returns a job id
// immediately and hands the terminal result to env.AsyncResult so the
// runner can feed it back into the loop (or resume a finished turn). The
// command is detached from the turn context, so it survives the turn and
// only the job's own timeout bounds it.
func startAsyncCommand(env ExecEnv, command, cwd string, timeoutSeconds int, dir, shellCmd string, detach bool) (Result, error) {
	return startBackgroundJob(env, command, cwd, timeoutSeconds, 0, func(runCtx context.Context) (*exec.Cmd, error) {
		cmd := exec.CommandContext(runCtx, "bash", "-lc", shellCmd)
		if detach {
			detachFromTerminal(cmd, false)
		}
		cmd.Dir = dir
		return cmd, nil
	}, func(job session.BackgroundJob) {
		output, _ := readOutput(job.OutputPath, maxOutput)
		if output == "" && job.Error != "" {
			output = job.Error
		}
		res := Result{Content: output, Preview: preview(output)}
		var err error
		if job.Status == "failed" {
			err = fmt.Errorf("command failed: %s", job.Error)
		}
		env.AsyncResult("run_command", res, err)
	})
}

// watchBackgroundJobProgress periodically appends a progress system message
// while the job is still running, then stops once it reaches a terminal
// state (the completion notification is emitted by updateBackgroundJob).
func watchBackgroundJobProgress(env ExecEnv, jobID string, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for range t.C {
		if env.SessionState == nil || env.PersistSession == nil {
			return
		}
		env.BackgroundJobMu.Lock()
		var job *session.BackgroundJob
		for i := range env.SessionState.BackgroundJobs {
			if env.SessionState.BackgroundJobs[i].ID == jobID {
				job = &env.SessionState.BackgroundJobs[i]
				break
			}
		}
		if job == nil {
			env.BackgroundJobMu.Unlock()
			return
		}
		if isTerminal(job.Status) {
			env.BackgroundJobMu.Unlock()
			return
		}
		msg := fmt.Sprintf("Background job %s still %s (%s).", jobID, job.Status, time.Since(jobStartedAt(job)).Round(time.Second))
		env.BackgroundJobMu.Unlock()
		notifyBackgroundJob(env, msg)
		_ = persistBackgroundJobUpdate(env)
	}
}

// jobStartedAt parses the job's started-at timestamp; falls back to zero.
func jobStartedAt(job *session.BackgroundJob) time.Time {
	t, err := time.Parse(time.RFC3339, job.StartedAt)
	if err != nil {
		return time.Time{}
	}
	return t
}

// withSudoNote prefixes command output with the recorded sudo decision
// (never any credential) so the model and session history see it.
func withSudoNote(note, text string) string {
	if note == "" {
		return text
	}
	return note + "\n" + text
}

type backgroundJobTool struct{}

func (backgroundJobTool) Definition() client.ToolDefinition {
	return client.ToolDefinition{
		Type: "function",
		Function: client.FunctionDefinition{
			Name:        "background_job",
			Description: "Read the status and captured output of a background run_command job.",
			Parameters: objectSchema([]string{"job_id"}, map[string]any{
				"job_id":        stringProp("The job id returned by run_command."),
				"max_bytes":     numberProp("Optional maximum number of output bytes to return from the end of the log. Default 50000."),
				"include_empty": boolProp("If true, return an empty output field when the job has not produced output yet."),
			}),
		},
	}
}

func (backgroundJobTool) Execute(_ context.Context, raw json.RawMessage, env ExecEnv) (Result, error) {
	var args struct {
		JobID        string `json:"job_id"`
		MaxBytes     int    `json:"max_bytes"`
		IncludeEmpty bool   `json:"include_empty"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(args.JobID) == "" {
		return Result{}, fmt.Errorf("job_id is required")
	}
	if args.MaxBytes <= 0 || args.MaxBytes > maxOutput {
		args.MaxBytes = maxOutput
	}
	if env.SessionState == nil {
		return Result{}, fmt.Errorf("background job state is unavailable")
	}
	if env.BackgroundJobMu != nil {
		env.BackgroundJobMu.Lock()
		defer env.BackgroundJobMu.Unlock()
	}
	var job *session.BackgroundJob
	for i := range env.SessionState.BackgroundJobs {
		if env.SessionState.BackgroundJobs[i].ID == args.JobID {
			j := env.SessionState.BackgroundJobs[i]
			job = &j
			break
		}
	}
	if job == nil {
		return Result{}, fmt.Errorf("background job %q not found", args.JobID)
	}

	output, err := readOutput(job.OutputPath, args.MaxBytes)
	if err != nil && !os.IsNotExist(err) {
		return Result{}, fmt.Errorf("read background job output: %w", err)
	}
	if err != nil && !args.IncludeEmpty {
		output = "(no output yet)"
	}
	content := fmt.Sprintf("job_id: %s\nstatus: %s\nstarted_at: %s", job.ID, job.Status, job.StartedAt)
	if job.CompletedAt != "" {
		content += "\ncompleted_at: " + job.CompletedAt
	}
	if job.Error != "" {
		content += "\nerror: " + job.Error
	}
	content += "\noutput:\n" + output
	return Result{Content: content, Preview: preview(content)}, nil
}

func updateBackgroundJob(env ExecEnv, id string, job session.BackgroundJob) {
	if env.SessionState == nil || env.PersistSession == nil {
		return
	}
	var msg string
	found := false
	env.BackgroundJobMu.Lock()
	for i := range env.SessionState.BackgroundJobs {
		if env.SessionState.BackgroundJobs[i].ID == id {
			found = true
			prev := env.SessionState.BackgroundJobs[i]
			env.SessionState.BackgroundJobs[i] = job
			if isTerminal(job.Status) && !isTerminal(prev.Status) {
				msg = fmt.Sprintf("Background job %s %s.", id, job.Status)
				if job.Error != "" {
					msg += " Error: " + job.Error
				}
			}
			break
		}
	}
	env.BackgroundJobMu.Unlock()
	if !found {
		return
	}
	notifyBackgroundJob(env, msg)
	_ = persistBackgroundJobUpdate(env)
}

func isTerminal(status string) bool {
	switch status {
	case "completed", "failed":
		return true
	}
	return false
}

type gitStatusTool struct{}

func (gitStatusTool) Definition() client.ToolDefinition {
	return client.ToolDefinition{
		Type: "function",
		Function: client.FunctionDefinition{
			Name:        "git_status",
			Description: "Show concise git status and diff stat for the current workspace.",
			Parameters: objectSchema(nil, map[string]any{
				"path":      stringProp("Optional repository path."),
				"workspace": workspaceProp(),
			}),
		},
	}
}

func (gitStatusTool) Execute(ctx context.Context, raw json.RawMessage, env ExecEnv) (Result, error) {
	var args struct {
		Path      string `json:"path"`
		Workspace string `json:"workspace"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return Result{}, err
	}
	ws, cwd, err := env.pickDir(args.Workspace, args.Path)
	if err != nil {
		return Result{}, err
	}
	cmd, err := shellIn(ctx, ws, cwd, "git --no-pager status --short --branch && echo '---' && git --no-pager diff --stat")
	if err != nil {
		return Result{}, err
	}
	out, err := cmd.CombinedOutput()
	text := truncateOutput(string(out))
	if err != nil {
		return Result{Content: text, Preview: preview(text)}, fmt.Errorf("git status: %w", err)
	}
	return Result{Content: text, Preview: preview(text)}, nil
}

type runTestTool struct{}

func (runTestTool) Definition() client.ToolDefinition {
	return client.ToolDefinition{
		Type: "function",
		Function: client.FunctionDefinition{
			Name:        "run_test",
			Description: "Run an explicit test command such as `go test ./...` or `npm test -- auth`.",
			Parameters: objectSchema([]string{"command"}, map[string]any{
				"command":         stringProp("Test command to execute."),
				"cwd":             stringProp("Optional working directory."),
				"timeout_seconds": numberProp("Optional timeout in seconds."),
				"workspace":       workspaceProp(),
			}),
		},
	}
}

func (runTestTool) Execute(ctx context.Context, raw json.RawMessage, env ExecEnv) (Result, error) {
	// run_test stays synchronous: a test run's result must be in-hand
	// before the runner issues the next model call. Drop the async
	// callback so runCommandTool's foreground path blocks as before.
	env.AsyncResult = nil
	return runCommandTool{}.Execute(ctx, raw, env)
}
