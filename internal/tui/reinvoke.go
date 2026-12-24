package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/rivo/tview"

	"github.com/tjcoder-labs/cli/internal/appdir"
)

// reinvoking is set from the moment /reinvoke starts until it fails or ends.
var reinvoking atomic.Bool

const reinvokePromptEnv = "CODER_REINVOKE_PROMPT"

const reinvokeContinuePrompt = `[Re-invocation] You successfully rebuilt, installed, and relaunched Coder CLI with /reinvoke. The session was restored. Acknowledge the successful restart briefly and continue the active work from the restored conversation. Do not run /reinvoke again unless the code changed or the user explicitly requests it.`

const relaunchContinuePrompt = `[Re-invocation] Coder CLI relaunched with /reinvoke (no build). The session was restored. Acknowledge the restart briefly and continue the active work from the restored conversation. Do not run /reinvoke again unless the user explicitly requests it or you have installed a new build.`

const reinvokeUsage = "/reinvoke relaunches; /reinvoke build [path] builds from source first"

type reinvokeOptions struct {
	build  bool
	source string // source folder as typed, for build
	noExec bool   // build and install, but do not relaunch
}

func parseReinvokeArgs(args []string) (reinvokeOptions, error) {
	var o reinvokeOptions
	if len(args) == 0 {
		return o, nil
	}
	if strings.ToLower(args[0]) != "build" {
		return o, fmt.Errorf("unknown option %s. %s", args[0], reinvokeUsage)
	}
	o.build = true
	var path []string
	for _, p := range args[1:] {
		switch {
		case p == "--no-exec" || p == "--no-relaunch" || p == "-n":
			o.noExec = true
		case strings.HasPrefix(p, "-"):
			return o, fmt.Errorf("unknown option %s. %s", p, reinvokeUsage)
		default:
			path = append(path, p)
		}
	}
	// The command line is split on spaces, so a path with spaces comes back
	// together here, with or without quotes.
	o.source = strings.Trim(strings.Join(path, " "), `"'`)
	return o, nil
}

// runReinvoke restarts coder in place: same folder, arguments, session and MCP
// tunnel link. On its own it never builds; it starts the newest installed
// binary, so a build installed beforehand takes effect.
//
// Usage:
//
//	/reinvoke                   relaunch
//	/reinvoke build [path]      build + install from source, then relaunch
//	/reinvoke build --no-exec   build + install only (report the new binary)
func (a *App) runReinvoke(parts []string) {
	fail := func(what string) {
		a.appendActivity(fmt.Sprintf("[%s::b]✗ reinvoke[-::B]: %s", a.palette.HexAlert, tview.Escape(what)))
	}
	opts, err := parseReinvokeArgs(parts[1:])
	if err != nil {
		fail(err.Error())
		return
	}
	exe, err := os.Executable()
	if err != nil {
		fail(err.Error())
		return
	}
	source := ""
	if opts.build {
		if source, err = a.reinvokeSource(opts.source, exe); err != nil {
			fail(err.Error())
			return
		}
	}

	if !reinvoking.CompareAndSwap(false, true) {
		a.appendActivity(fmt.Sprintf("[%s]reinvoke[-]: already running", a.palette.HexFaint))
		return
	}

	nextExe := ""
	plan := "Building from " + source + ", then relaunching"
	switch {
	case !opts.build:
		plan = "Relaunching"
		if nextExe = newestBinary(exe); nextExe != exe {
			plan = "Relaunching with " + nextExe
		}
	case opts.noExec:
		plan = "Building from " + source + " (no relaunch)"
	}
	a.appendActivity(fmt.Sprintf("[%s::b]⟳ reinvoke[-::B] [%s]%s[-]", a.palette.HexPurple, a.palette.HexDim, tview.Escape(plan)))

	// Persist session before we replace the process.
	if err := a.saveSession(); err != nil {
		reinvoking.Store(false)
		fail("session save failed: " + err.Error())
		return
	}

	if !opts.build {
		// Let the line above draw before the screen goes away.
		time.AfterFunc(300*time.Millisecond, func() {
			a.postUI(func() { a.relaunch(nextExe, relaunchContinuePrompt) })
		})
		return
	}

	go func() {
		built, out, err := buildAndInstall(source, exe)
		a.postUI(func() {
			if err != nil {
				reinvoking.Store(false)
				a.appendActivity(fmt.Sprintf("[%s::b]✗ reinvoke build failed[-::B]: %v. Still running the current version.\n%s",
					a.palette.HexAlert, err, tview.Escape(truncateLines(out, 6))))
				return
			}
			a.appendActivity(fmt.Sprintf("[%s::b]✓ reinvoke[-::B] [%s]built + installed %s[-]",
				a.palette.HexLavender, a.palette.HexDim, tview.Escape(built)))
			if opts.source != "" {
				if _, err := appdir.Update(func(s *appdir.Settings) { s.CLISource = source }); err != nil {
					a.appendActivity(fmt.Sprintf("[%s]reinvoke[-]: could not remember %s: %v", a.palette.HexFaint, tview.Escape(source), err))
				}
			}
			if opts.noExec {
				reinvoking.Store(false)
				a.appendActivity(fmt.Sprintf("[%s]reinvoke[-]: new binary is ready at %s. /reinvoke starts it.",
					a.palette.HexFaint, tview.Escape(built)))
				return
			}
			a.appendActivity(fmt.Sprintf("[%s::b]⟳ reinvoke[-::B] [%s]Relaunching[-]",
				a.palette.HexPurple, a.palette.HexDim))
			a.relaunch(built, reinvokeContinuePrompt)
		})
	}()
}

// buildAndInstall runs `make install` in source and returns the installed
// binary and the build output. A failed build installs nothing. Tests replace it.
var buildAndInstall = func(source, exe string) (built, output string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	// `make install` builds bin/coder and installs to ~/.local/bin/coder
	// (and re-registers the browser native host).
	cmd := exec.CommandContext(ctx, "make", "install")
	cmd.Dir = source
	prefix := filepath.Dir(exe)
	// A development binary lives in <repo>/bin. Do not install over it
	// while it is still running; the canonical installed path is used
	// for the relaunch instead.
	if filepath.Base(prefix) == "bin" && filepath.Dir(prefix) == source {
		if home, homeErr := os.UserHomeDir(); homeErr == nil {
			prefix = filepath.Join(home, ".local", "bin")
		}
	}
	cmd.Env = append(os.Environ(), "PREFIX="+prefix)
	out, err := cmd.CombinedOutput()
	built = exe
	if prefix != filepath.Dir(exe) {
		built = filepath.Join(prefix, "coder")
	}
	return built, string(out), err
}

// processStart is close enough to when this program was started to tell a
// binary installed since then from an older one.
var processStart = time.Now()

// newestBinary returns the binary to relaunch: the running one's path, whose
// file a new install may have replaced, unless another installed coder is newer
// than both that file and this process (`make install` run from a development
// build, for example). A path an update has removed gives way to coder on PATH.
func newestBinary(exe string) string {
	modified := func(p string) (time.Time, bool) {
		fi, err := os.Stat(p)
		if err != nil || fi.IsDir() {
			return time.Time{}, false
		}
		return fi.ModTime(), true
	}
	best := exe
	bestTime, exists := modified(exe)
	var others []string
	if p, err := exec.LookPath("coder"); err == nil {
		others = append(others, p)
	}
	if home, err := os.UserHomeDir(); err == nil {
		others = append(others, filepath.Join(home, ".local", "bin", "coder"))
	}
	for _, p := range others {
		if t, ok := modified(p); ok && (!exists || t.After(bestTime) && t.After(processStart)) {
			best, bestTime, exists = p, t, true
		}
	}
	return best
}

// relaunch replaces this process with exe, with the same arguments, folder and
// terminal. The saved session is reloaded on startup. UI goroutine only.
func (a *App) relaunch(exe, prompt string) {
	a.tv.Stop()
	// Small delay lets the terminal restore before exec.
	time.Sleep(100 * time.Millisecond)
	env := append(os.Environ(), reinvokePromptEnv+"="+prompt)
	// Keep a running MCP tunnel across the restart: save it so the
	// new process reattaches to the same link, and tell it to reopen.
	if t := a.mcpTunnel; t != nil && t.ready && !t.stopping {
		if t.publication.ID != "" {
			_ = a.saveMCPTunnel(t.publication)
		}
		env = append(env, reinvokeTunnelEnv+"=1")
	}
	replaceProcess(exe, relaunchArgs(os.Args), env)
}

// relaunchArgs drops flags that must not run twice: a --code setup code works
// once, and --name is already saved and may since have been changed by /rename.
func relaunchArgs(args []string) []string {
	kept := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		flag, _, inline := strings.Cut(strings.TrimLeft(args[i], "-"), "=")
		if strings.HasPrefix(args[i], "-") && (flag == "code" || flag == "name") {
			if !inline {
				i++
			}
			continue
		}
		kept = append(kept, args[i])
	}
	return kept
}

// replaceProcess runs exe in place of this process. Tests replace it.
var replaceProcess = func(exe string, args, env []string) {
	err := syscall.Exec(exe, args, env)
	// Exec failed (or is not supported, as on Windows): spawn a child.
	fmt.Fprintf(os.Stderr, "reinvoke: exec failed (%v); starting new process\n", err)
	nc := exec.Command(exe, args[1:]...)
	nc.Env = env
	nc.Stdin, nc.Stdout, nc.Stderr = os.Stdin, os.Stdout, os.Stderr
	if serr := nc.Start(); serr != nil {
		fmt.Fprintf(os.Stderr, "reinvoke: start failed: %v\n", serr)
		os.Exit(1)
	}
	os.Exit(0)
}

// submitAfterReinvoke consumes a one-shot handoff left by the previous
// process. It queues normal submission until the UI event loop is ready;
// existing busy/steering behavior keeps it single-flight.
// reinvokeTunnelEnv tells the relaunched process to reopen the MCP tunnel
// that was running before /reinvoke.
const reinvokeTunnelEnv = "CODER_REINVOKE_MCP_TUNNEL"

// reopenTunnelAfterReinvoke consumes reinvokeTunnelEnv and schedules the
// tunnel to reopen (reattaching to the saved link) once the UI is up.
func (a *App) reopenTunnelAfterReinvoke() {
	if os.Getenv(reinvokeTunnelEnv) == "" {
		return
	}
	_ = os.Unsetenv(reinvokeTunnelEnv)
	if a.startupTunnel == nil {
		a.startupTunnel = &startupMCPTunnel{}
	}
}

func (a *App) submitAfterReinvoke() {
	prompt := strings.TrimSpace(os.Getenv(reinvokePromptEnv))
	if prompt == "" {
		return
	}
	_ = os.Unsetenv(reinvokePromptEnv)
	a.postUI(func() {
		a.input.SetText(prompt)
		a.submit()
	})
}

// reinvokeSource finds the CLI source to build. In order: the folder the user
// typed (which must be the source), the workspace, the checkout this program was
// built in, and the folder remembered from an earlier `/reinvoke build PATH`.
func (a *App) reinvokeSource(typed, exe string) (string, error) {
	if typed != "" {
		dir := typed
		if dir == "~" || strings.HasPrefix(dir, "~/") || strings.HasPrefix(dir, `~\`) {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			dir = filepath.Join(home, dir[1:])
		} else if !filepath.IsAbs(dir) {
			dir = filepath.Join(a.workspaceRoot, dir)
		}
		if root := cliSourceRoot(dir); root != "" {
			return root, nil
		}
		return "", fmt.Errorf("%s is not the CLI source (a clone of github.com/tjcoder-labs/cli). Not relaunching", typed)
	}
	dirs := []string{a.workspaceRoot}
	if exe != "" {
		dirs = append(dirs, filepath.Dir(exe))
	}
	for _, dir := range append(dirs, appdir.Load().CLISource) {
		if root := cliSourceRoot(dir); root != "" {
			return root, nil
		}
	}
	return "", errors.New("no CLI source found, so nothing was built or relaunched. Give its folder once and it is remembered: /reinvoke build ~/cli. To relaunch without building: /reinvoke")
}

// cliSourceRoot returns the CLI checkout that holds dir, or "".
func cliSourceRoot(dir string) string {
	if dir == "" {
		return ""
	}
	for dir = filepath.Clean(dir); ; dir = filepath.Dir(dir) {
		if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
			first, _, _ := strings.Cut(string(data), "\n")
			if strings.TrimSpace(first) == "module github.com/tjcoder-labs/cli" {
				if _, err := os.Stat(filepath.Join(dir, "Makefile")); err == nil {
					return dir
				}
			}
		}
		if filepath.Dir(dir) == dir {
			return ""
		}
	}
}

// truncateLines returns the last n lines of s.
func truncateLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) <= n {
		return s
	}
	return strings.Join(lines[len(lines)-n:], "\n")
}
