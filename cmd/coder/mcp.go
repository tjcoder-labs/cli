package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/tjcoder-labs/cli/internal/auth"
	"github.com/tjcoder-labs/cli/internal/client"
	"github.com/tjcoder-labs/cli/internal/mcpserver"
	"github.com/tjcoder-labs/cli/internal/nativehost"
	"github.com/tjcoder-labs/cli/internal/tools"
	"github.com/tjcoder-labs/cli/internal/tui"
	"golang.org/x/term"
)

// mcpTUILaunch asks main to start the interactive TUI with a tunnel that
// opens right away (and signs in first when needed).
type mcpTUILaunch struct {
	workspaceRoot string
	save          bool
}

// mcpCommand runs `coder mcp`. For `coder mcp tunnel` on a terminal it
// returns a launch for the interactive TUI instead of running headless;
// --headless (or no terminal) keeps the standalone stderr tunnel.
func mcpCommand(args []string) (*mcpTUILaunch, error) {
	tunnel := len(args) > 0 && args[0] == "tunnel"
	if tunnel {
		args = args[1:]
	}
	flags := flag.NewFlagSet("mcp", flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprintln(flags.Output(), mcpUsage); flags.PrintDefaults() }
	stdio := flags.Bool("stdio", false, "serve newline-delimited JSON-RPC only (no public relay)")
	root := flags.String("workspace-root", mustCWD(), "workspace exposed to the consuming agent")
	showCommands := flags.Bool("show-commands", false, "print full commands and argument values in the activity log (secret-looking values still redacted); also CODER_MCP_SHOW_COMMANDS=1")
	save := flags.Bool("save", false, "persist the RelayToken and detach (not revoke) on exit, so a later --save run reattaches to the same URL")
	computerName := flags.String("name", "", "what to call this computer in your AI app (saved; default: the system's name for it)")
	headless := flags.Bool("headless", false, "run the tunnel without the interactive TUI (activity on stderr; needs a prior /login). Automatic when there is no terminal")
	phoneSudo := flags.Bool("phone-sudo", false, "with --headless: let sudo commands be approved, with the password, in Ergo Sentinel on your phone (default: sudo is denied)")
	code := flags.String("code", "", "one-time setup code from the TJ Coder connect page; signs this computer in before the tunnel opens")
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil, nil
		}
		return nil, err
	}
	if flags.NArg() != 0 {
		return nil, fmt.Errorf("%s", mcpUsage)
	}
	local, err := mcpLocalMode(tunnel, *stdio, term.IsTerminal(int(os.Stdin.Fd())), term.IsTerminal(int(os.Stdout.Fd())))
	if err != nil {
		return nil, err
	}
	if *code != "" && (!tunnel || local) {
		return nil, fmt.Errorf("--code works with coder mcp tunnel in a terminal")
	}
	abs, err := filepath.Abs(*root)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("workspace must be a directory")
	}
	if *computerName != "" {
		if err := mcpserver.SetComputerName(*computerName); err != nil {
			return nil, fmt.Errorf("could not save the computer name: %w", err)
		}
	}
	if *code != "" {
		dc := &auth.DeviceClient{BaseURL: client.ErgoDefaultBaseURL, ClientName: "ergo-cli"}
		if err := signInWithCode(context.Background(), dc, *code, abs, os.Stdin, os.Stderr); err != nil {
			return nil, err
		}
	}
	if mcpWantsTUI(tunnel, local, *headless, term.IsTerminal(int(os.Stderr.Fd()))) {
		return &mcpTUILaunch{workspaceRoot: abs, save: *save}, nil
	}
	key := auth.ResolveErgoToken()
	server, err := mcpserver.NewLocalServer(abs, key, version)
	if err != nil {
		return nil, err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	if local {
		go func() { <-ctx.Done(); _ = os.Stdin.Close() }()
		return nil, server.ServeStdio(ctx, os.Stdin, os.Stdout)
	}
	if !term.IsTerminal(int(os.Stderr.Fd())) {
		return nil, fmt.Errorf("public MCP requires a terminal on stderr to display its credential safely; use --stdio for local consumers")
	}
	if key == "" {
		return nil, fmt.Errorf("sign in with /login in interactive coder before starting an MCP tunnel")
	}
	// Operator-only activity goes to terminal stderr, never the MCP stream.
	printer := &mcpToolPrinter{cwd: server.Env.WorkspaceRoot, env: cliEnv{stderr: os.Stderr, color: colorEnabled(os.Stderr)}, showCommands: *showCommands || mcpShowCommandsEnv()}
	if printer.showCommands {
		fmt.Fprintln(os.Stderr, "Showing full commands in this activity log (secret-looking values redacted). They stay in this terminal's scrollback.")
	}
	server.OnToolCall = printer.started
	// Foreground invocation is explicit delegation of this toolset, not a sandbox.
	sudoLine := "Sudo remains denied."
	if *phoneSudo {
		sudoLine = "Sudo asks on your phone (Ergo Sentinel) every time."
		// So that commands without approval cannot use a ticket the gate primed.
		server.Env.Sudo = &tools.SudoPolicy{}
	}
	fmt.Fprintf(os.Stderr, "Tunneling %d local tools in %s. Anyone holding the secret URL can use them until exit/expiry. %s Ctrl-C revokes.\n", len(server.Registry.Names()), abs, sudoLine)
	relay := &mcpserver.Relay{BaseURL: client.ErgoDefaultBaseURL, Key: key, Server: server, PhoneSudo: *phoneSudo, Events: func(ev mcpserver.RelayEvent) {
		switch ev.Kind {
		case mcpserver.RelayReconnecting:
			if ev.Attempt == 1 {
				fmt.Fprintln(os.Stderr, "MCP tunnel connection dropped; reconnecting (same URL)…")
			}
		case mcpserver.RelayReconnected:
			fmt.Fprintln(os.Stderr, "MCP tunnel reconnected; the same URL is live again.")
		}
	}}
	// Own lifecycle here: the TUI browser wrapper re-raises signals, while MCP
	// needs graceful cancellation and best-effort revocation on those signals.
	exe, browserErr := os.Executable()
	if browserErr == nil {
		var browserSession *nativehost.Session
		browserSession, browserErr = nativehost.StartInteractive(exe)
		if browserErr == nil {
			defer browserSession.Close()
		}
	}
	if browserErr != nil {
		fmt.Fprintf(os.Stderr, "Browser relay unavailable (CDP unchanged): %v\n", browserErr)
	}

	cfgPath := filepath.Join(abs, ".ergo-cli-go", "config.json")
	saved, cfgErr := loadSavedTunnel(cfgPath)
	if cfgErr != nil {
		// Never rewrite a config we could not parse: that would wipe it.
		fmt.Fprintf(os.Stderr, "Cannot read %s (%v); saved tunnels are disabled for this run.\n", cfgPath, cfgErr)
		saved = nil
	}

	// With --save, a signal (Ctrl-C, closed terminal, SIGTERM) detaches
	// without revoking, so a later run can reattach with the same URL
	// within the relay's reconnect grace. Without --save, exit revokes the
	// link and clears any saved credentials, as before. Previously the
	// process always DELETEd the session and wiped the saved entry on
	// exit, so --save could never be reattached.
	var kept atomic.Bool // a saved entry for the live session is on disk
	tunnelCtx, cancelTunnel := context.WithCancelCause(context.Background())
	defer cancelTunnel(nil)
	go func() {
		<-ctx.Done()
		if *save && kept.Load() {
			cancelTunnel(mcpserver.ErrLeaveOpen)
			return
		}
		cancelTunnel(nil)
	}()
	announce := func(p mcpserver.Publication) {
		printPublication(os.Stderr, p)
		if n := mcpserver.SharedComputerName(); n != "" {
			fmt.Fprintf(os.Stderr, "Tunnel is live. This computer is \"%s\": ask your AI app to work on \"%s\".\n", n, n)
		}
		if !*save || cfgErr != nil {
			return
		}
		if err := writeSavedTunnel(cfgPath, savedFromPublication(p)); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to save MCP tunnel (%v); it will be revoked on exit.\n", err)
			return
		}
		kept.Store(true)
		fmt.Fprintln(os.Stderr, "MCP tunnel saved. Ctrl-C detaches and keeps this URL; rerun with --save within the relay's outage grace (30 minutes by default) to reattach. Run without --save to revoke it on exit.")
	}

	var runErr error
	reattached := false
	if pub, ok := reusableSavedTunnel(saved, time.Now()); ok {
		reattached = true
		fmt.Fprintln(os.Stderr, "Attempting to reattach to saved MCP tunnel…")
		runErr = relay.RunWithPublication(tunnelCtx, pub, announce)
		if runErr != nil && tunnelCtx.Err() == nil && (stringsContains(runErr.Error(), "tunnel session ended") || stringsContains(runErr.Error(), "401")) {
			kept.Store(false)
			if cfgErr == nil {
				_ = writeSavedTunnel(cfgPath, nil)
			}
			fmt.Fprintln(os.Stderr, "Saved tunnel is no longer valid (revoked, or not reattached within the relay grace); cleared. Opening a new tunnel with a NEW URL.")
			reattached, runErr = false, nil
		}
	} else if saved != nil && cfgErr == nil {
		// Expired or incomplete entry: drop it so the create path runs.
		_ = writeSavedTunnel(cfgPath, nil)
	}
	if !reattached && runErr == nil && tunnelCtx.Err() == nil {
		runErr = relay.Run(tunnelCtx, announce)
	}
	if errors.Is(context.Cause(tunnelCtx), mcpserver.ErrLeaveOpen) {
		fmt.Fprintln(os.Stderr, "MCP tunnel detached; its saved URL stays valid until the relay grace or its expiry ends.")
		return nil, runErr
	}
	// Revoked (or never saved): make sure no stale credentials remain.
	if cfgErr == nil {
		if err := writeSavedTunnel(cfgPath, nil); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to clear saved MCP tunnel: %v\n", err)
		}
	}
	return nil, runErr
}

var errConnectDeclined = errors.New("not connected; nothing was changed on this computer")

// signInWithCode redeems a setup code and saves the login. It names the
// account and asks first: the command may have been sent by someone else, and
// saying yes gives that account's AI apps access to this computer.
func signInWithCode(ctx context.Context, dc *auth.DeviceClient, code, folder string, in io.Reader, out io.Writer) error {
	res, err := dc.Redeem(ctx, code)
	if err != nil {
		return err
	}
	discard := func(cause error) error {
		if err := dc.Logout(ctx, res.APIKey); err != nil {
			fmt.Fprintf(out, "The unused sign-in could not be cancelled (%v).\n", err)
		}
		return cause
	}
	fmt.Fprint(out, linkPrompt(res, folder))
	if !answerYes(in) {
		return discard(errConnectDeclined)
	}
	if err := auth.SaveErgoToken(res.APIKey); err != nil {
		return discard(fmt.Errorf("could not save the sign-in: %w", err))
	}
	_ = auth.SaveErgoIdentity(auth.Identity{Email: res.Email, Name: res.Name})
	if auth.ResolveErgoToken() != res.APIKey {
		return fmt.Errorf("signed in as %s, but ERGO_API_KEY is set to a different account; unset it, then run coder mcp tunnel", res.Email)
	}
	return nil
}

// linkPrompt says both things a yes does, signing in and linking this
// computer, and shows what is sent with it.
func linkPrompt(res *auth.DeviceResult, folder string) string {
	name := mcpserver.SharedComputerName()
	app := "AI apps you allow on that account"
	if a := strings.TrimSpace(res.App); a != "" && len(a) <= 40 && !strings.ContainsAny(a, "\x1b\r\n") {
		app = a + ", and any other AI app you allow on that account,"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nSign in as %s and link this computer to that TJ Coder account?\n\n", res.Email)
	fmt.Fprintf(&b, "  Account:  %s\n", res.Email)
	if name != "" {
		fmt.Fprintf(&b, "  Computer: %s  (change with --name)\n", name)
		fmt.Fprintf(&b, "  Folder:   %s\n", folder)
	}
	fmt.Fprintf(&b, "  System:   %s\n\n", runtime.GOOS)
	fmt.Fprintf(&b, "%s will be able to work on this computer while the tunnel runs. [Y/n] ", app)
	return b.String()
}

// answerYes reads one line a byte at a time, so nothing typed ahead for the
// TUI is swallowed. Enter means yes; no input at all means no.
func answerYes(in io.Reader) bool {
	var line []byte
	b := make([]byte, 1)
	for len(line) < 64 {
		n, err := in.Read(b)
		if n == 1 {
			if b[0] == '\n' || b[0] == '\r' {
				break
			}
			line = append(line, b[0])
		}
		if err != nil {
			if len(line) == 0 {
				return false
			}
			break
		}
	}
	a := strings.ToLower(strings.TrimSpace(string(line)))
	return a == "" || a == "y" || a == "yes"
}

func savedFromPublication(p mcpserver.Publication) *tui.SavedMCPTunnel {
	return &tui.SavedMCPTunnel{
		SessionID:  p.ID,
		RelayToken: p.RelayToken,
		URL:        p.URL,
		ExpiresAt:  p.ExpiresAt,
		SavedAt:    time.Now().UTC().Format(time.RFC3339),
	}
}

// reusableSavedTunnel mirrors the TUI's check: complete and not expired.
func reusableSavedTunnel(s *tui.SavedMCPTunnel, now time.Time) (mcpserver.Publication, bool) {
	if s == nil || s.SessionID == "" || s.RelayToken == "" {
		return mcpserver.Publication{}, false
	}
	exp, err := time.Parse(time.RFC3339, s.ExpiresAt)
	if err != nil || !now.Before(exp) {
		return mcpserver.Publication{}, false
	}
	return mcpserver.Publication{ID: s.SessionID, RelayToken: s.RelayToken, URL: s.URL, ExpiresAt: s.ExpiresAt}, true
}

// loadSavedTunnel reads only the mcp_tunnel entry. A missing file is not
// an error; an unparseable one is (so it is never overwritten).
func loadSavedTunnel(path string) (*tui.SavedMCPTunnel, error) {
	raw, err := readConfigMap(path)
	if err != nil || raw["mcp_tunnel"] == nil {
		return nil, err
	}
	var s tui.SavedMCPTunnel
	if err := json.Unmarshal(raw["mcp_tunnel"], &s); err != nil {
		return nil, nil // a malformed entry is simply not reusable
	}
	return &s, nil
}

func readConfigMap(path string) (map[string]json.RawMessage, error) {
	raw := map[string]json.RawMessage{}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return raw, nil
	}
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return raw, nil
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// writeSavedTunnel sets (or, with nil, removes) the mcp_tunnel entry by
// re-reading the file and changing only that key, so settings another
// coder process wrote in the meantime are kept. It used to write back a
// snapshot read at startup, undoing any config change made while the
// tunnel ran (and, after a failed parse, wiping the file).
func writeSavedTunnel(path string, s *tui.SavedMCPTunnel) error {
	raw, err := readConfigMap(path)
	if err != nil {
		return err
	}
	if s == nil {
		if _, ok := raw["mcp_tunnel"]; !ok {
			return nil
		}
		delete(raw, "mcp_tunnel")
	} else {
		b, err := json.Marshal(s)
		if err != nil {
			return err
		}
		raw["mcp_tunnel"] = b
	}
	data, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func printPublication(w *os.File, p mcpserver.Publication) {
	expiry := p.ExpiresAt
	if t, e := time.Parse(time.RFC3339, p.ExpiresAt); e == nil {
		expiry = t.Local().Format("2006-01-02 15:04:05 MST")
	}
	fmt.Fprintf(w, "MCP URL: %s\nExpires: %s\nKeep this URL private; it alone grants tool access.\n", p.URL, expiry)
}

func stringsContains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || len(sub) == 0 || (len(s) > 0 && contains(s, sub)))
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

const mcpUsage = "Usage: coder mcp tunnel [--code CODE] [--workspace-root DIR] [--save] [--headless] (public secret URL)\nOn a terminal, coder mcp tunnel opens the interactive TUI, signs you in if needed, then opens the tunnel; sudo uses the TUI approval gate. --headless (automatic with no terminal) runs it without the TUI, needs a prior /login, and runs with sudo denied.\n       coder mcp --stdio [--workspace-root DIR] (local MCP server)\nPiped stdin or stdout always selects local stdio; bare coder mcp on a terminal shows this help.\n--save persists the RelayToken; Ctrl-C then detaches without revoking, and a later --save run reattaches to the same URL (within the relay's outage grace, 30 minutes by default, and the link's lifetime). Without --save, exit revokes the link and clears any saved token.\nPublic tunnels print themed, secret-safe tool activity to stderr; --show-commands (or CODER_MCP_SHOW_COMMANDS=1) prints full commands and argument values, still redacting secret-looking values; NO_COLOR disables ANSI."

// mcpWantsTUI reports whether `coder mcp tunnel` should open the interactive
// TUI: a public tunnel (stdin and stdout are terminals), not forced headless,
// with a terminal on stderr too.
func mcpWantsTUI(tunnel, local, headless, stderrTTY bool) bool {
	return tunnel && !local && !headless && stderrTTY
}

func mcpLocalMode(tunnel, stdio, stdinTTY, stdoutTTY bool) (bool, error) {
	if tunnel && stdio {
		return false, fmt.Errorf("tunnel and --stdio cannot be combined; %s", mcpUsage)
	}
	if stdio || !stdinTTY || !stdoutTTY {
		return true, nil
	}
	if !tunnel {
		return false, fmt.Errorf("%s", mcpUsage)
	}
	return false, nil
}
